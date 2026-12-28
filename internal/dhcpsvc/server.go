package dhcpsvc

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/AdguardTeam/golibs/container"
	"github.com/AdguardTeam/golibs/errors"
	"github.com/AdguardTeam/golibs/netutil"
	"github.com/gopacket/gopacket"
	"github.com/gopacket/gopacket/layers"
)

// DHCPServer is a DHCP server for both IPv4 and IPv6 address families.
//
// TODO(e.burkov):  Rename to Default.
type DHCPServer struct {
	// enabled indicates whether the DHCP server is enabled and can provide
	// information about its clients.
	enabled *atomic.Bool

	// logger logs common DHCP events.
	logger *slog.Logger

	// deviceManager is the manager of network devices.
	deviceManager NetworkDeviceManager

	// addrChecker is used to check the availability of IP addresses.
	addrChecker AddressChecker

	// opened are context cancel functions for the network devices opened in
	// [DHCPServer.Start].  Those are canceled in [DHCPServer.Shutdown].
	//
	// TODO(e.burkov):  Consider storing those within interfaces.
	opened container.KeyValues[string, context.CancelFunc]

	// localTLD is the top-level domain name to use for resolving DHCP clients'
	// hostnames.
	localTLD string

	// serveWG is used to wait for all serving goroutines to finish in
	// [DHCPServer.Shutdown].
	serveWG *sync.WaitGroup

	// leasesMu protects the leases index as well as leases in the interfaces.
	leasesMu *sync.RWMutex

	// leases stores the DHCP leases for quick lookups.
	leases *leaseIndex

	// interfaces4 is the set of IPv4 interfaces sorted by interface name.
	interfaces4 dhcpInterfacesV4

	// interfaces6 is the set of IPv6 interfaces sorted by interface name.
	interfaces6 dhcpInterfacesV6
}

// New creates a new DHCP server with the given configuration.  conf must be
// valid.
//
// TODO(e.burkov):  Use.
func New(ctx context.Context, conf *Config) (srv *DHCPServer, err error) {
	// TODO(e.burkov):  Consider using [Empty] and get rid of the boolean.
	if !conf.Enabled {
		return srv, nil
	}

	l := conf.Logger

	enabled := &atomic.Bool{}
	enabled.Store(conf.Enabled)

	srv = &DHCPServer{
		enabled:       enabled,
		logger:        l,
		addrChecker:   conf.AddressChecker,
		deviceManager: conf.NetworkDeviceManager,
		localTLD:      conf.LocalDomainName,
		serveWG:       &sync.WaitGroup{},
		leasesMu:      &sync.RWMutex{},
		leases:        newLeaseIndex(conf.Database),
	}

	srv.interfaces4, srv.interfaces6, err = srv.newInterfaces(ctx, l, conf.Interfaces)
	if err != nil {
		return nil, fmt.Errorf("creating interfaces: %w", err)
	}

	err = srv.leases.dbLoad(ctx, l, srv.interfaces4, srv.interfaces6)
	if err != nil {
		// Don't wrap the error since it's informative enough as is.
		return nil, err
	}

	return srv, nil
}

// newInterfaces creates interfaces for the given map of interface names to
// their configurations.  ifaces must be valid, baseLogger must not be nil.
func (srv *DHCPServer) newInterfaces(
	ctx context.Context,
	baseLogger *slog.Logger,
	ifaces map[string]*InterfaceConfig,
) (v4 dhcpInterfacesV4, v6 dhcpInterfacesV6, err error) {
	// TODO(e.burkov):  Add validations scoped to the network interfaces set.
	v4 = make(dhcpInterfacesV4, 0, len(ifaces))
	v6 = make(dhcpInterfacesV6, 0, len(ifaces))

	for _, name := range slices.Sorted(maps.Keys(ifaces)) {
		iface := ifaces[name]
		v4Logger := baseLogger.With(keyInterface, name, keyFamily, netutil.AddrFamilyIPv4)
		v6Logger := baseLogger.With(keyInterface, name, keyFamily, netutil.AddrFamilyIPv6)

		var iface4 *dhcpInterfaceV4
		iface4, err = srv.newDHCPInterfaceV4(ctx, v4Logger, name, iface.IPv4)
		if err != nil {
			return nil, nil, fmt.Errorf("ipv4: %w", err)
		}

		if iface4 != nil {
			v4 = append(v4, iface4)
		}

		var iface6 *dhcpInterfaceV6
		iface6, err = srv.newDHCPInterfaceV6(ctx, v6Logger, name, iface.IPv6)
		if err != nil {
			return nil, nil, fmt.Errorf("ipv6: %w", err)
		}

		if iface6 != nil {
			v6 = append(v6, iface6)
		}
	}

	return v4, v6, nil
}

// type check
var _ Interface = (*DHCPServer)(nil)

// Start implements the [Interface] interface for *DHCPServer.
func (srv *DHCPServer) Start(ctx context.Context) (err error) {
	srv.logger.DebugContext(ctx, "starting dhcp server")

	// TODO(e.burkov):  Create a single device for each network interface with
	// dual-stack support when possible.

	var errs []error

	for _, iface := range srv.interfaces4 {
		err = srv.startDevice4(ctx, iface)
		if err != nil {
			errs = append(errs, err)
		}
	}

	for _, iface := range srv.interfaces6 {
		err = srv.startDevice6(ctx, iface)
		if err != nil {
			errs = append(errs, err)
		}
	}

	// TODO(e.burkov):  On error, consider closing all started devices.

	return errors.Join(errs...)
}

// startDevice4 opens the network device for the given interface and starts
// serving it in a separate goroutine.  iface must not be nil.
func (srv *DHCPServer) startDevice4(ctx context.Context, iface *dhcpInterfaceV4) (err error) {
	netDevName := iface.common.name

	var netDev NetworkDevice
	netDev, err = srv.deviceManager.Open(ctx, &NetworkDeviceConfig{
		Name:        netDevName,
		ReadTimeout: iface.common.readTimeout,
	})
	if err != nil {
		return fmt.Errorf("opening ipv4 device %q: %w", netDevName, err)
	}

	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))

	srv.opened = append(srv.opened, container.KeyValue[string, context.CancelFunc]{
		Key:   netDevName,
		Value: cancel,
	})

	srv.serveWG.Go(func() { srv.serveEther4(ctx, iface, netDev) })

	return nil
}

// startDevice6 opens the network device for the given interface and starts
// serving it in a separate goroutine.  iface must not be nil.
func (srv *DHCPServer) startDevice6(ctx context.Context, iface *dhcpInterfaceV6) (err error) {
	netDevName := iface.common.name

	var netDev NetworkDevice
	netDev, err = srv.deviceManager.Open(ctx, &NetworkDeviceConfig{
		Name:        netDevName,
		ReadTimeout: iface.common.readTimeout,
	})
	if err != nil {
		return fmt.Errorf("opening ipv6 device %q: %w", netDevName, err)
	}

	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))

	srv.opened = append(srv.opened, container.KeyValue[string, context.CancelFunc]{
		Key:   netDevName,
		Value: cancel,
	})

	srv.serveWG.Go(func() { srv.serveEther6(ctx, iface, netDev) })

	return nil
}

// Shutdown implements the [Interface] interface for *DHCPServer.
func (srv *DHCPServer) Shutdown(ctx context.Context) (err error) {
	l := srv.logger
	l.DebugContext(ctx, "shutting down dhcp server")

	closeCh := make(chan struct{})
	go func() {
		srv.serveWG.Wait()
		close(closeCh)
	}()

	for _, dev := range srv.opened {
		dev.Value()
	}

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-closeCh:
		l.DebugContext(ctx, "dhcp server shut down")

		return nil
	}
}

// Enabled implements the [Interface] interface for *DHCPServer.
func (srv *DHCPServer) Enabled() (ok bool) {
	return srv.enabled.Load()
}

// Leases implements the [Interface] interface for *DHCPServer.
func (srv *DHCPServer) Leases(ctx context.Context) (leases []*Lease) {
	leases = srv.cloneLeases(ctx)

	slices.SortStableFunc(leases, compareLeases)

	return leases
}

// cloneLeases returns a copy of all valid, non-blocked leases.  It's safe for
// concurrent use.
func (srv *DHCPServer) cloneLeases(ctx context.Context) (leases []*Lease) {
	srv.leasesMu.RLock()
	defer srv.leasesMu.RUnlock()

	leases = make([]*Lease, 0, len(srv.leases.byAddr))

	for l := range srv.leases.rangeLeases {
		if l.IsBlocked() || !srv.isValidLease(ctx, l) {
			continue
		}

		leases = append(leases, l.Clone())
	}

	return leases
}

// HostByIP implements the [Interface] interface for *DHCPServer.
func (srv *DHCPServer) HostByIP(ctx context.Context, ip netip.Addr) (host string) {
	srv.leasesMu.RLock()
	defer srv.leasesMu.RUnlock()

	l, ok := srv.leases.leaseByAddr(ip)
	if !ok || l.IsBlocked() {
		return ""
	}

	if srv.isValidLease(ctx, l) {
		return l.Hostname
	}

	return ""
}

// MACByIP implements the [Interface] interface for *DHCPServer.
func (srv *DHCPServer) MACByIP(ctx context.Context, ip netip.Addr) (mac net.HardwareAddr) {
	srv.leasesMu.RLock()
	defer srv.leasesMu.RUnlock()

	l, ok := srv.leases.leaseByAddr(ip)
	if !ok || l.IsBlocked() {
		return nil
	}

	if srv.isValidLease(ctx, l) {
		return l.HWAddr
	}

	return nil
}

// IPByHost implements the [Interface] interface for *DHCPServer.
func (srv *DHCPServer) IPByHost(ctx context.Context, host string) (ip netip.Addr) {
	srv.leasesMu.RLock()
	defer srv.leasesMu.RUnlock()

	l, ok := srv.leases.leaseByName(host)
	if !ok || l.IsBlocked() {
		return netip.Addr{}
	}

	if srv.isValidLease(ctx, l) {
		return l.IP
	}

	return netip.Addr{}
}

// Reset implements the [Interface] interface for *DHCPServer.  It frees every
// address in every range.
func (srv *DHCPServer) Reset(ctx context.Context) (err error) {
	defer func() { err = errors.Annotate(err, "resetting leases: %w") }()

	srv.leasesMu.Lock()
	defer srv.leasesMu.Unlock()

	for _, iface := range srv.interfaces4 {
		iface.common.reset()
	}
	for _, iface := range srv.interfaces6 {
		iface.common.reset()
	}
	err = srv.leases.clear(ctx)
	if err != nil {
		// Don't wrap the error since there is already an annotation deferred.
		return err
	}

	srv.logger.DebugContext(ctx, "reset leases")

	return nil
}

// AddLease implements the [Interface] interface for *DHCPServer.
func (srv *DHCPServer) AddLease(ctx context.Context, l *Lease) (err error) {
	defer func() { err = errors.Annotate(err, "adding lease: %w") }()

	iface, err := ifaceForLease(l, srv.interfaces4, srv.interfaces6)
	if err != nil {
		// Don't wrap the error since it's already informative enough as is.
		return err
	}

	srv.leasesMu.Lock()
	defer srv.leasesMu.Unlock()

	err = srv.leases.add(l, iface)
	if err != nil {
		// Don't wrap the error since there is already an annotation deferred.
		return err
	}

	err = srv.leases.dbStore(ctx)
	if err != nil {
		return fmt.Errorf("storing leases: %w", err)
	}

	iface.logger.DebugContext(
		ctx, "added lease",
		"hostname", l.Hostname,
		"ip", l.IP,
		"mac", l.HWAddr,
		"is_static", l.IsStatic,
	)

	return nil
}

// UpdateStaticLease implements the [Interface] interface for *DHCPServer.
//
// TODO(e.burkov):  Support moving leases between interfaces.
func (srv *DHCPServer) UpdateStaticLease(ctx context.Context, l *Lease) (err error) {
	defer func() { err = errors.Annotate(err, "updating static lease: %w") }()

	iface, err := ifaceForLease(l, srv.interfaces4, srv.interfaces6)
	if err != nil {
		// Don't wrap the error since it's already informative enough as is.
		return err
	}

	srv.leasesMu.Lock()
	defer srv.leasesMu.Unlock()

	err = srv.leases.update(ctx, l, iface)
	if err != nil {
		// Don't wrap the error since there is already an annotation deferred.
		return err
	}

	iface.logger.DebugContext(
		ctx, "updated lease",
		"hostname", l.Hostname,
		"ip", l.IP,
		"mac", l.HWAddr,
		"is_static", l.IsStatic,
	)

	return nil
}

// RemoveLease implements the [Interface] interface for *DHCPServer.
func (srv *DHCPServer) RemoveLease(ctx context.Context, l *Lease) (err error) {
	defer func() { err = errors.Annotate(err, "removing lease: %w") }()

	iface, err := ifaceForAddr(l.IP, srv.interfaces4, srv.interfaces6)
	if err != nil {
		// Don't wrap the error since it's already informative enough as is.
		return err
	}

	srv.leasesMu.Lock()
	defer srv.leasesMu.Unlock()

	err = srv.leases.remove(ctx, l, iface)
	if err != nil {
		// Don't wrap the error since there is already an annotation deferred.
		return err
	}

	iface.logger.DebugContext(
		ctx, "removed lease",
		"hostname", l.Hostname,
		"ip", l.IP,
		"mac", l.HWAddr,
		"is_static", l.IsStatic,
	)

	return nil
}

// removeLeaseByAddr removes the lease with the given IP address from the
// server.  It returns an error if the lease can't be removed.
//
//lint:ignore U1000 TODO(e.burkov):  Use or remove.
func (srv *DHCPServer) removeLeaseByAddr(ctx context.Context, addr netip.Addr) (err error) {
	defer func() { err = errors.Annotate(err, "removing lease by address: %w") }()

	iface, err := ifaceForAddr(addr, srv.interfaces4, srv.interfaces6)
	if err != nil {
		// Don't wrap the error since it's already informative enough as is.
		return err
	}

	srv.leasesMu.Lock()
	defer srv.leasesMu.Unlock()

	l, ok := srv.leases.leaseByAddr(addr)
	if !ok {
		return fmt.Errorf("no lease for ip %s", addr)
	}

	err = srv.leases.remove(ctx, l, iface)
	if err != nil {
		// Don't wrap the error since there is already an annotation deferred.
		return err
	}

	iface.logger.DebugContext(
		ctx, "removed lease",
		"hostname", l.Hostname,
		"ip", l.IP,
		"mac", l.HWAddr,
		"is_static", l.IsStatic,
	)

	return nil
}

// isValidLease returns true if the lease is valid.  Static leases are always
// valid, and dynamic leases are valid only if they haven't expired.  l must not
// be nil.  srv.leasesMu must be locked.
func (srv *DHCPServer) isValidLease(ctx context.Context, l *Lease) (ok bool) {
	if l.IsStatic {
		return true
	}

	iface, err := ifaceForAddr(l.IP, srv.interfaces4, srv.interfaces6)
	if err != nil {
		srv.logger.DebugContext(ctx, "failed to find interface for lease ip", "ip", l.IP)

		// If we can't find the interface, consider the lease invalid.
		return false
	}

	return l.Expiry.After(iface.clock.Now())
}

// ifaceForAddr returns the handled network interface for the given IP address,
// or an error if no such interface exists.
//
// TODO(e.burkov):  Use a proper golibs error.
func ifaceForAddr(
	addr netip.Addr,
	ifaces4 dhcpInterfacesV4,
	ifaces6 dhcpInterfacesV6,
) (iface *netInterface, err error) {
	if addr.Is4() {
		dhcpIface, ok := ifaces4.findByAddr(addr)
		if ok {
			return dhcpIface.common, nil
		}
	} else {
		dhcpIface, ok := ifaces6.findByAddr(addr)
		if ok {
			return dhcpIface.common, nil
		}
	}

	return nil, fmt.Errorf("no interface for ip %s: %w", addr, errors.ErrOutOfRange)
}

// ifaceForLease returns the handled network interface for the given lease, or
// an error if no such interface exists.  Static leases are looked up by subnet,
// since they may lie outside the dynamic range.  l must not be nil.
func ifaceForLease(
	l *Lease,
	ifaces4 dhcpInterfacesV4,
	ifaces6 dhcpInterfacesV6,
) (iface *netInterface, err error) {
	if !l.IsStatic {
		return ifaceForAddr(l.IP, ifaces4, ifaces6)
	}

	if l.IP.Is4() {
		dhcpIface, ok := ifaces4.findBySubnet(l.IP)
		if ok {
			return dhcpIface.common, dhcpIface.validateStaticAddr(l.IP)
		}
	} else {
		dhcpIface, ok := ifaces6.findBySubnet(l.IP)
		if ok {
			// TODO(e.burkov):  Implement validation for IPv6 static addresses.
			return dhcpIface.common, nil
		}
	}

	return nil, fmt.Errorf("no interface for ip %s: %w", l.IP, errors.ErrOutOfRange)
}

// respond constructs a response packet with eth, udp, ip and resp layers, and
// writes it.  All arguments must not be nil, ip must be either [*layers.IPv4]
// or [*layers.IPv6], and resp must be either [*layers.DHCPv4] or
// [*layers.DHCPv6].  Additionally, udp's checksum must use ip.
//
// TODO(e.burkov):  Pool buffers.
//
// TODO(e.burkov):  Consider adding context.
func respond(
	nd NetworkDevice,
	eth *layers.Ethernet,
	udp *layers.UDP,
	ip gopacket.SerializableLayer,
	resp gopacket.SerializableLayer,
) (err error) {
	buf := gopacket.NewSerializeBuffer()

	opts := gopacket.SerializeOptions{
		FixLengths:       true,
		ComputeChecksums: true,
	}

	err = gopacket.SerializeLayers(buf, opts, eth, ip, udp, resp)
	if err != nil {
		return fmt.Errorf("serializing layers: %w", err)
	}

	return nd.WritePacketData(buf.Bytes())
}
