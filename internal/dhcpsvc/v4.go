package dhcpsvc

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"time"

	"github.com/AdguardTeam/AdGuardHome/internal/aghnet"
	"github.com/AdguardTeam/golibs/errors"
	"github.com/AdguardTeam/golibs/netutil"
	"github.com/AdguardTeam/golibs/timeutil"
	"github.com/AdguardTeam/golibs/validate"
	"github.com/gopacket/gopacket/layers"
	"golang.org/x/net/ipv4"
)

// Port numbers for DHCPv4.
//
// See RFC 2131 Section 4.1.
const (
	// ServerPortV4 is the standard DHCPv4 server port.
	ServerPortV4 layers.UDPPort = 67

	// ClientPortV4 is the standard DHCPv4 client port.
	ClientPortV4 layers.UDPPort = 68
)

const (
	// IPv4DefaultTTL is the default Time to Live value in seconds as
	// recommended by RFC 1700.
	IPv4DefaultTTL = 64
)

// IPv4Config is the interface-specific configuration for DHCPv4.
type IPv4Config struct {
	// Clock is used to get current time.  It should not be nil.
	Clock timeutil.Clock

	// GatewayIP is the IPv4 address of the network's gateway.  It is used as
	// the default gateway for DHCP clients and also used for calculating the
	// network-specific broadcast address.  It should be a valid IPv4 address,
	// should be within the subnet, and should be outside the address range.
	GatewayIP netip.Addr

	// SubnetMask is the IPv4 subnet mask of the network.  It should be a valid
	// IPv4 CIDR (i.e. all 1s followed by all 0s).
	//
	// TODO(e.burkov):  Use the a unsinged integer type for the mask length
	// instead of [netip.Addr] to reduce the chance of misconfiguration.
	SubnetMask netip.Addr

	// RangeStart is the first address in the range to assign to DHCP clients.
	// It should be a valid IPv4 address, should be within the subnet, and
	// should be less or equal to RangeEnd.
	RangeStart netip.Addr

	// RangeEnd is the last address in the range to assign to DHCP clients.  It
	// should be a valid IPv4 address, should be within the subnet, and should
	// be greater or equal to RangeStart.
	RangeEnd netip.Addr

	// Options is the list of explicitly configured DHCP options to send to
	// clients.  Options with nil Data field are removed from responses.
	Options layers.DHCPOptions

	// LeaseDuration is the TTL of a DHCP lease.  It should be positive.
	LeaseDuration time.Duration

	// ReadTimeout is the maximum duration to wait for incoming packets on the
	// network device.  It should be positive.
	ReadTimeout time.Duration

	// Enabled is the state of the DHCPv4 service, whether it is enabled or not
	// on the specific interface.
	Enabled bool
}

// type check
var _ validate.Interface = (*IPv4Config)(nil)

// Validate implements the [validate.Interface] interface for *IPv4Config.
func (c *IPv4Config) Validate() (err error) {
	if c == nil {
		return errors.ErrNoValue
	} else if !c.Enabled {
		// Don't validate the configuration for disabled interface.
		return nil
	}

	errs := []error{
		validate.NotNilInterface("Clock", c.Clock),
		validate.Positive("LeaseDuration", c.LeaseDuration),
		validate.Positive("ReadTimeout", c.ReadTimeout),
	}

	errs = c.validateSubnet(errs)

	for i, opt := range c.Options {
		err = validateOption(uint16(opt.Type), opt.Data, int(opt.Length))
		if err != nil {
			errs = append(errs, fmt.Errorf("options: at index: %d: %w", i, err))
		}
	}

	return errors.Join(errs...)
}

// validateSubnet validates the subnet configuration.
func (c *IPv4Config) validateSubnet(orig []error) (errs []error) {
	errs = c.validateGateway(orig)
	errs = c.validateSubnetMask(errs)
	errs = c.validateRangeAddrs(errs)
	errs = c.validateSubnetOverlap(errs)

	return errs
}

// validateGateway validates the gateway address.
func (c *IPv4Config) validateGateway(orig []error) (errs []error) {
	errs = orig
	if !c.GatewayIP.Is4() {
		errs = append(errs, fmt.Errorf("gateway ip: %s: must be a valid ipv4", c.GatewayIP))
	}

	return errs
}

// validateSubnetMask validates the subnet mask.
func (c *IPv4Config) validateSubnetMask(orig []error) (errs []error) {
	errs = orig
	if !c.SubnetMask.Is4() {
		err := fmt.Errorf("subnet mask: %s: must be a valid ipv4 cidr mask", c.SubnetMask)
		errs = append(errs, err)
	} else if _, bits := net.IPMask(c.SubnetMask.AsSlice()).Size(); bits == 0 &&
		!c.SubnetMask.IsUnspecified() {
		err := fmt.Errorf("subnet mask: %s: must be a valid ipv4 cidr mask", c.SubnetMask)
		errs = append(errs, err)
	}

	return errs
}

// validateRangeAddrs validates the address families of the range bounds.
func (c *IPv4Config) validateRangeAddrs(orig []error) (errs []error) {
	errs = orig
	if !c.RangeStart.Is4() {
		errs = append(errs, fmt.Errorf("range start: %s: must be a valid ipv4", c.RangeStart))
	}

	if !c.RangeEnd.Is4() {
		errs = append(errs, fmt.Errorf("range end: %s: must be a valid ipv4", c.RangeEnd))
	}

	return errs
}

// validateSubnetOverlap validates that the range belongs to the subnet and
// doesn't contain the gateway, the network address, and the broadcast address.
func (c *IPv4Config) validateSubnetOverlap(orig []error) (errs []error) {
	errs = orig

	maskLen, _ := net.IPMask(c.SubnetMask.AsSlice()).Size()
	subnet := netip.PrefixFrom(c.GatewayIP, maskLen).Masked()

	switch {
	case !subnet.Contains(c.RangeStart):
		err := fmt.Errorf("range start %s is not within %s", c.RangeStart, subnet)
		errs = append(errs, err)
	case !subnet.Contains(c.RangeEnd):
		err := fmt.Errorf("range end %s is not within %s", c.RangeEnd, subnet)
		errs = append(errs, err)
	}

	addrSpace, err := newIPRange(c.RangeStart, c.RangeEnd)
	if err != nil {
		return append(errs, err)
	}

	if addrSpace.contains(c.GatewayIP) {
		err = fmt.Errorf("gateway ip %s in the ip range %s", c.GatewayIP, addrSpace)
		errs = append(errs, err)
	}

	if !hasNetworkAndBroadcast(subnet) {
		return errs
	}

	if netAddr := subnet.Addr(); addrSpace.contains(netAddr) {
		err = fmt.Errorf("network address %s in the ip range %s", netAddr, addrSpace)
		errs = append(errs, err)
	}

	if bcAddr := aghnet.BroadcastFromPref(subnet); addrSpace.contains(bcAddr) {
		err = fmt.Errorf("broadcast address %s in the ip range %s", bcAddr, addrSpace)
		errs = append(errs, err)
	}

	return errs
}

// hasNetworkAndBroadcast returns true if the IPv4 subnet has the network and
// the broadcast addresses, which can't be assigned to the hosts.  The /31 and
// /32 subnets don't have them, so all their addresses can be assigned.
//
// See RFC 3021.
func hasNetworkAndBroadcast(subnet netip.Prefix) (ok bool) {
	return subnet.Addr().BitLen()-subnet.Bits() >= 2
}

// dhcpInterfaceV4 is a DHCP interface for IPv4 address family.
type dhcpInterfaceV4 struct {
	// common is the common part of any network interface within the DHCP
	// server.
	common *netInterface

	// gateway is the IP address of the network gateway.
	gateway netip.Addr

	// implicitOpts are the options listed in Appendix A of RFC 2131 and
	// initialized with default values.  It must not have intersections with
	// explicitOpts.
	implicitOpts layers.DHCPOptions

	// explicitOpts are the user-configured options.  It must not have
	// intersections with implicitOpts.  Options with nil Data field are removed
	// from responses.
	explicitOpts layers.DHCPOptions
}

// newDHCPInterfaceV4 creates a new DHCP interface for IPv4 address family with
// the given configuration.  If the interface is disabled, it returns nil.
// baseLogger must not be nil, name must be a valid network interface name, conf
// must be valid.
func (srv *DHCPServer) newDHCPInterfaceV4(
	ctx context.Context,
	baseLogger *slog.Logger,
	name string,
	conf *IPv4Config,
) (iface *dhcpInterfaceV4, err error) {
	if !conf.Enabled {
		baseLogger.DebugContext(ctx, "disabled")

		return nil, nil
	}

	maskLen, _ := net.IPMask(conf.SubnetMask.AsSlice()).Size()

	addrSpace, err := newIPRange(conf.RangeStart, conf.RangeEnd)
	if err != nil {
		// Don't wrap the error since it's informative enough as is.
		return nil, err
	}

	iface = &dhcpInterfaceV4{
		gateway: conf.GatewayIP,
		common: &netInterface{
			logger:         baseLogger,
			addressChecker: srv.addrChecker,
			subnet:         netip.PrefixFrom(conf.GatewayIP, maskLen).Masked(),
			indexMu:        srv.leasesMu,
			index:          srv.leases,
			leases:         map[macKey]*Lease{},
			leasedOffsets:  newBitSet(),
			name:           name,
			addrSpace:      addrSpace,
			leaseTTL:       conf.LeaseDuration,
			readTimeout:    conf.ReadTimeout,
			clock:          conf.Clock,
			family:         netutil.AddrFamilyIPv4,
		},
	}
	iface.implicitOpts, iface.explicitOpts = conf.options(ctx, baseLogger)

	return iface, nil
}

// updateLease updates lease in the database.  lease must be valid and not
// expired.
//
// TODO(e.burkov):  Consider simplifying the wrapping.
func (iface *dhcpInterfaceV4) updateLease(ctx context.Context, lease *Lease) (err error) {
	return iface.common.index.update(ctx, lease, iface.common)
}

// respondOffer sends a DHCPOFFER message to the client.  idOpt is expected to
// be the value of the DHCP option Client Identifier, nil if not present.  req
// and lease must not be nil, fd must be valid
//
// TODO(e.burkov):  Consider merging with [respondACK].
func (iface *dhcpInterfaceV4) respondOffer(
	ctx context.Context,
	req *layers.DHCPv4,
	fd *frameData4,
	lease *Lease,
	idOpt []byte,
) {
	opts := newRespOptions(layers.DHCPMsgTypeOffer, fd, idOpt)
	opts = iface.appendTimeOptions(opts, lease)
	opts = appendHostnameOption(opts, lease.Hostname)
	opts = iface.appendRequestedOptions(opts, req)

	resp := buildResponse(req, lease.IP, net.IPv4zero, req.Flags, opts)
	err := respond4(fd, req, resp)
	if err != nil {
		iface.common.logger.ErrorContext(ctx, "writing offer", "error", err)
	}
}

// respondACK sends a DHCPACK message to the client.  idOpt is expected to be
// the value of the DHCP option Client Identifier, nil if not present.  req and
// lease must not be nil, fd must be valid.
//
// TODO(e.burkov):  Implement according to RFC, answer to DHCPINFORM
// differently, when it's supported.
func (iface *dhcpInterfaceV4) respondACK(
	ctx context.Context,
	req *layers.DHCPv4,
	fd *frameData4,
	lease *Lease,
	idOpt []byte,
) {
	opts := newRespOptions(layers.DHCPMsgTypeAck, fd, idOpt)
	opts = iface.appendTimeOptions(opts, lease)
	opts = iface.appendRequestedOptions(opts, req)
	opts = appendHostnameOption(opts, lease.Hostname)

	resp := buildResponse(req, lease.IP, req.ClientIP, req.Flags, opts)
	err := respond4(fd, req, resp)
	if err != nil {
		iface.common.logger.ErrorContext(ctx, "writing ack", "error", err)
	}
}

// respondNAK constructs and sends a DHCPNAK message to the client.  idOpt is
// expected to be the value of the DHCP option Client Identifier, nil if not
// present.  req and resp must not be nil, fd must be valid.
//
// See https://datatracker.ietf.org/doc/html/rfc2131#section-4.3.1.
//
// TODO(e.burkov):  Add a message according to RFC 2131.
func (iface *dhcpInterfaceV4) respondNAK(
	ctx context.Context,
	req *layers.DHCPv4,
	fd *frameData4,
	idOpt []byte,
) {
	opts := newRespOptions(layers.DHCPMsgTypeNak, fd, idOpt)

	// If 'giaddr' is set in the DHCPREQUEST message, the client is on a
	// different subnet.  The server MUST set the broadcast bit in the DHCPNAK,
	// so that the relay agent will broadcast the DHCPNAK to the client, because
	// the client may not have a correct network address or subnet mask, and the
	// client may not be answering ARP requests.
	flags := req.Flags
	if isSpecified(req.RelayAgentIP) {
		flags = flags | FlagsBroadcast
	}

	resp := buildResponse(req, netip.Addr{}, net.IPv4zero, flags, opts)
	err := respond4(fd, req, resp)
	if err != nil {
		iface.common.logger.ErrorContext(ctx, "writing nak", "error", err)
	}
}

// buildResponse constructs a DHCPv4 response message.  req must not be nil.
// Note that in order to be a valid response, opts must contain some mandatory
// options, e.g. a message type.
func buildResponse(
	req *layers.DHCPv4,
	yiaddr netip.Addr,
	ciaddr net.IP,
	flags uint16,
	opts layers.DHCPOptions,
) (resp *layers.DHCPv4) {
	return &layers.DHCPv4{
		Operation:    layers.DHCPOpReply,
		HardwareType: layers.LinkTypeEthernet,
		HardwareLen:  uint8(len(req.ClientHWAddr)),
		Xid:          req.Xid,
		Secs:         0,
		Flags:        flags,
		ClientIP:     ciaddr,
		RelayAgentIP: req.RelayAgentIP,
		ClientHWAddr: req.ClientHWAddr,
		YourClientIP: yiaddr.AsSlice(),
		Options:      opts,
	}
}

// dhcpInterfacesV4 is a slice of network interfaces of IPv4 address family.
type dhcpInterfacesV4 []*dhcpInterfaceV4

// findByAddr returns the first network interface within ifaces containing ip.
// It returns false if there is no such interface.  ip must be valid.
//
// TODO(e.burkov):  Consider DRYing with generics.
func (ifaces dhcpInterfacesV4) findByAddr(ip netip.Addr) (iface4 *dhcpInterfaceV4, ok bool) {
	i := slices.IndexFunc(ifaces, func(iface *dhcpInterfaceV4) (contains bool) {
		return iface.common.addrSpace.contains(ip)
	})
	if i < 0 {
		return nil, false
	}

	return ifaces[i], true
}

// findBySubnet returns the first network interface within ifaces whose subnet
// contains ip.  It returns false if there is no such interface.
//
// TODO(e.burkov):  Consider DRYing with generics.
func (ifaces dhcpInterfacesV4) findBySubnet(ip netip.Addr) (iface4 *dhcpInterfaceV4, ok bool) {
	i := slices.IndexFunc(ifaces, func(iface *dhcpInterfaceV4) (contains bool) {
		return iface.common.subnet.Contains(ip)
	})
	if i < 0 {
		return nil, false
	}

	return ifaces[i], true
}

// validateStaticAddr returns an error if addr cannot be assigned to a static
// lease.  addr must be within iface.subnet.
func (iface *dhcpInterfaceV4) validateStaticAddr(addr netip.Addr) (err error) {
	subnet := iface.common.subnet

	switch addr {
	case iface.gateway:
		return fmt.Errorf("lease IP %q can't be the interface gateway", addr)
	case subnet.Addr():
		return fmt.Errorf("lease IP %q can't be the network address", addr)
	case aghnet.BroadcastFromPref(subnet):
		return fmt.Errorf("lease IP %q can't be the broadcast address", addr)
	default:
		return nil
	}
}

// FlagsBroadcast is the DHCPv4 message flags field with the broadcast bit set.
const FlagsBroadcast uint16 = 1 << 15

// respond4 sends a DHCPv4 response.  req and resp must not be nil, fd must be
// valid.
func respond4(fd *frameData4, req, resp *layers.DHCPv4) (err error) {
	ip, udp := newIPv4UDPLayers(fd, req, resp)

	dstMAC := fd.ether.SrcMAC
	if ip.DstIP.Equal(net.IPv4bcast) {
		dstMAC = layers.EthernetBroadcast
	}

	eth := &layers.Ethernet{
		SrcMAC:       fd.device.HardwareAddr(),
		DstMAC:       dstMAC,
		EthernetType: layers.EthernetTypeIPv4,
	}

	err = respond(fd.device, eth, udp, ip, resp)
	if err != nil {
		return fmt.Errorf("writing dhcpv4 response: %w", err)
	}

	return nil
}

// newIPv4UDPLayers creates new UDP and IP layers for DHCPv4 response.  req and
// resp must not be nil, fd must be valid.
func newIPv4UDPLayers(fd *frameData4, req, resp *layers.DHCPv4) (ip *layers.IPv4, udp *layers.UDP) {
	msgType, _ := msg4Type(resp)

	var dstIP net.IP
	dstPort := ClientPortV4
	switch {
	case isSpecified(req.RelayAgentIP.To4()):
		// If the 'giaddr' field in a DHCP message from a client is non-zero,
		// the server sends any return messages to the 'DHCP server' port on the
		// BOOTP relay agent whose address appears in 'giaddr'.
		dstIP, dstPort = req.RelayAgentIP.To4(), ServerPortV4
	case msgType == layers.DHCPMsgTypeNak:
		// In all cases, when 'giaddr' is zero, the server broadcasts any
		// DHCPNAK messages to 0xffffffff.
		//
		// See RFC 2131 Section 4.1.
		dstIP = net.IPv4bcast.To4()
	case isSpecified(req.ClientIP.To4()):
		// If the 'giaddr' field is zero and the 'ciaddr' field is nonzero, then
		// the server unicasts DHCPOFFER and DHCPACK messages to the address in
		// 'ciaddr'.
		dstIP = req.ClientIP.To4()
	case req.Flags&FlagsBroadcast != 0:
		// If 'giaddr' is zero and 'ciaddr' is zero, and the broadcast bit is
		// set, then the server broadcasts DHCPOFFER and DHCPACK messages to
		// 0xffffffff.
		dstIP = net.IPv4bcast.To4()
	case isSpecified(resp.YourClientIP.To4()):
		// If the broadcast bit is not set and 'giaddr' is zero and 'ciaddr' is
		// zero, then the server unicasts DHCPOFFER and DHCPACK messages to the
		// client's hardware address and 'yiaddr' address.
		dstIP = resp.YourClientIP.To4()
	default:
		// Broadcast as the safest fallback for a response that has no valid
		// destination.
		dstIP = net.IPv4bcast.To4()
	}

	ip = &layers.IPv4{
		Version:  ipv4.Version,
		TTL:      IPv4DefaultTTL,
		SrcIP:    fd.localAddr.AsSlice(),
		DstIP:    dstIP,
		Protocol: layers.IPProtocolUDP,
	}
	udp = &layers.UDP{
		SrcPort: ServerPortV4,
		DstPort: dstPort,
	}

	// It only returns an error if the network layer is not an IP layer.
	err := udp.SetNetworkLayerForChecksum(ip)
	if err != nil {
		panic(err)
	}

	return ip, udp
}

// isSpecified checks if the IP is not nil and not unspecified.
func isSpecified(ip net.IP) (ok bool) {
	return ip != nil && !ip.IsUnspecified()
}
