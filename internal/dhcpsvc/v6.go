package dhcpsvc

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"log/slog"
	"math"
	"net"
	"net/netip"
	"slices"
	"time"

	"github.com/AdguardTeam/AdGuardHome/internal/aghnet"
	"github.com/AdguardTeam/golibs/errors"
	"github.com/AdguardTeam/golibs/logutil/slogutil"
	"github.com/AdguardTeam/golibs/netutil"
	"github.com/AdguardTeam/golibs/timeutil"
	"github.com/AdguardTeam/golibs/validate"
	"github.com/gopacket/gopacket/layers"
)

// Port numbers for DHCPv6.
//
// See RFC 9915 Section 7.2.
const (
	// ServerPortV6 is the standard DHCPv6 server port.
	ServerPortV6 layers.UDPPort = 547

	// ClientPortV6 is the standard DHCPv6 client port.
	ClientPortV6 layers.UDPPort = 546
)

// HardwareTypeEthernet is the IANA hardware type number for Ethernet, used in
// DUID-LL and DUID-LLT construction.  Its value is 1, encoded as a big-endian
// uint16.
//
// See https://www.iana.org/assignments/arp-parameters/arp-parameters.xhtml#arp-parameters-2.
var HardwareTypeEthernet = []byte{0x00, 0x01}

// DHCPv6 multicast addresses.
//
// See RFC 9915 Section 7.1.
var (
	// AllDHCPRelayAgentsAndServers is the well-known IPv6 multicast address
	// All_DHCP_Relay_Agents_and_Servers.  Clients send messages to this address
	// to reach all servers on the local link.
	AllDHCPRelayAgentsAndServers = netip.MustParseAddr("ff02::1:2")

	// AllDHCPServers is the well-known IPv6 multicast address All_DHCP_Servers.
	// Relay agents use this to reach all servers.
	AllDHCPServers = netip.MustParseAddr("ff05::1:3")
)

// IPv6Config is the interface-specific configuration for DHCPv6.
type IPv6Config struct {
	// Clock is used to get the current time.  It should not be nil.
	Clock timeutil.Clock

	// RangeStart is the first address in the range to assign to DHCP clients.
	// It should be a valid IPv6 address.
	RangeStart netip.Addr

	// RangeEnd is the last address in the range to assign to DHCP clients.  It
	// should be a valid IPv6 address greater than RangeStart according to
	// [netip.Addr.Compare].
	//
	// TODO(e.burkov):  The current implementation only supports prefix up to 64
	// bits.  Support longer ones.
	RangeEnd netip.Addr

	// SubnetPrefix is the on-link prefix.  It should be a valid IPv6 prefix.
	SubnetPrefix netip.Prefix

	// Options is the list of explicit DHCP options to send to clients.  The
	// options with zero length are treated as deletions of the corresponding
	// options, either implicit or explicit.
	Options layers.DHCPv6Options

	// LeaseDuration is the TTL of a DHCP lease.  It should be positive.
	LeaseDuration time.Duration

	// ReadTimeout is the maximum duration to wait for incoming packets on the
	// network device.  It should be positive.
	ReadTimeout time.Duration

	// RASlaacOnly defines whether the DHCP clients should only use SLAAC for
	// address assignment.
	RASLAACOnly bool

	// RAAllowSlaac defines whether the DHCP clients may use SLAAC for address
	// assignment.
	RAAllowSLAAC bool

	// Enabled is the state of the DHCPv6 service, whether it is enabled or not
	// on the specific interface.
	Enabled bool
}

// type check
var _ validate.Interface = (*IPv6Config)(nil)

// Validate implements the [validate.Interface] interface for *IPv6Config.
func (c *IPv6Config) Validate() (err error) {
	if c == nil {
		return errors.ErrNoValue
	} else if !c.Enabled {
		return nil
	}

	errs := []error{
		validate.NotNilInterface("Clock", c.Clock),
		validate.Positive("LeaseDuration", c.LeaseDuration),
		validate.Positive("ReadTimeout", c.ReadTimeout),
	}

	errs = c.validateRange(errs)
	errs = append(errs, validateOptions6(c.Options)...)

	return errors.Join(errs...)
}

// validateRange validates the address range and the on-link prefix.
func (c *IPv6Config) validateRange(orig []error) (errs []error) {
	errs = orig

	// TODO(e.burkov): Validate using [aghnet.IsIPv6].
	startOK := c.RangeStart.Is6()
	if !startOK {
		errs = append(errs, fmt.Errorf("range start: %s: must be a valid ipv6", c.RangeStart))
	}

	endOK := c.RangeEnd.Is6()
	if !endOK {
		errs = append(errs, fmt.Errorf("range end: %s: must be a valid ipv6", c.RangeEnd))
	}

	prefixOK := isValidIPv6Prefix(c.SubnetPrefix)
	if !prefixOK {
		errs = append(
			errs,
			fmt.Errorf("subnet prefix: %s: must be a valid ipv6 prefix", c.SubnetPrefix),
		)
	}

	if !startOK || !endOK || !prefixOK {
		return errs
	}

	if c.RangeStart.Compare(c.RangeEnd) >= 0 {
		return append(
			errs,
			fmt.Errorf(
				"range end: %s: must be greater than range start %s",
				c.RangeEnd,
				c.RangeStart,
			),
		)
	}

	return c.validateRangeAddrs(errs)
}

// validateRangeAddrs validates that the range belongs to the on-link prefix and
// doesn't contain the addresses with reserved interface identifiers.  The range
// bounds must be valid IPv6 addresses, and the range start must be less than
// the range end.
func (c *IPv6Config) validateRangeAddrs(orig []error) (errs []error) {
	errs = orig

	if !c.SubnetPrefix.Contains(c.RangeStart) {
		errs = append(
			errs,
			fmt.Errorf("range start %s is not within %s", c.RangeStart, c.SubnetPrefix),
		)
	}

	if !c.SubnetPrefix.Contains(c.RangeEnd) {
		errs = append(
			errs,
			fmt.Errorf("range end %s is not within %s", c.RangeEnd, c.SubnetPrefix),
		)
	}

	addrSpace, err := newIPRange(c.RangeStart, c.RangeEnd)
	if err != nil {
		return append(errs, err)
	}

	if addr, ok := firstReservedAddr(c.RangeStart, c.RangeEnd); ok {
		errs = append(errs, fmt.Errorf("reserved address %s in the ip range %s", addr, addrSpace))
	}

	return errs
}

// iidRange is an inclusive range of IPv6 interface identifiers.
type iidRange struct {
	start uint64
	end   uint64
}

// reservedIIDs are the reserved IPv6 interface identifiers, sorted by the
// start.  The server must not assign the addresses that use them.
//
// See RFC 9915 Section 13.1 and
// https://www.iana.org/assignments/ipv6-interface-ids.
var reservedIIDs = []iidRange{{
	// Subnet-Router Anycast, see RFC 4291.
	start: 0x0000_0000_0000_0000,
	end:   0x0000_0000_0000_0000,
}, {
	// The interface identifiers of the IANA Ethernet Block, see RFC 4291,
	// and Proxy Mobile IPv6, see RFC 6543.
	start: 0x0200_5EFF_FE00_0000,
	end:   0x0200_5EFF_FEFF_FFFF,
}, {
	// Reserved Subnet Anycast Addresses, see RFC 2526.
	start: 0xFDFF_FFFF_FFFF_FF80,
	end:   0xFDFF_FFFF_FFFF_FFFF,
}}

// splitIPv6 returns the higher 64 bits of addr, which contain the network
// prefix, and the lower 64 bits of addr, which are the interface identifier.
// addr must be a valid IPv6 address.
func splitIPv6(addr netip.Addr) (hi, iid uint64) {
	b := addr.As16()

	return binary.BigEndian.Uint64(b[:8]), binary.BigEndian.Uint64(b[8:])
}

// joinIPv6 returns the IPv6 address from hi and iid, see [splitIPv6].
func joinIPv6(hi, iid uint64) (addr netip.Addr) {
	var b [16]byte
	binary.BigEndian.PutUint64(b[:8], hi)
	binary.BigEndian.PutUint64(b[8:], iid)

	return netip.AddrFrom16(b)
}

// isReservedAddr returns true if addr uses a reserved IPv6 interface
// identifier.  addr must be a valid IPv6 address.
func isReservedAddr(addr netip.Addr) (ok bool) {
	_, iid := splitIPv6(addr)

	return slices.ContainsFunc(reservedIIDs, func(r iidRange) (contains bool) {
		return r.start <= iid && iid <= r.end
	})
}

// firstReservedAddr returns the first address from start to end inclusive that
// uses a reserved IPv6 interface identifier.  start and end must be valid IPv6
// addresses, start must be less than end, and the range must not be greater
// than [maxRangeLen].
func firstReservedAddr(start, end netip.Addr) (addr netip.Addr, ok bool) {
	startHi, startIID := splitIPv6(start)
	endHi, endIID := splitIPv6(end)

	// The range is not greater than [maxRangeLen], so it can only continue to
	// the next 64-bit prefix.  Search the reserved addresses within the first
	// prefix first.
	nextPrefix := startHi != endHi
	if nextPrefix {
		endIID = math.MaxUint64
	}

	for _, r := range reservedIIDs {
		iid := max(r.start, startIID)
		if iid <= min(r.end, endIID) {
			return joinIPv6(startHi, iid), true
		}
	}

	if nextPrefix {
		// The first address of the next prefix uses the Subnet-Router Anycast
		// interface identifier.
		return joinIPv6(endHi, 0), true
	}

	return netip.Addr{}, false
}

// isValidIPv6Prefix returns true if p is a valid IPv6 prefix.
func isValidIPv6Prefix(p netip.Prefix) (ok bool) {
	return p.IsValid() && p.Addr().Is6()
}

// validateOptions6 validates opts.
func validateOptions6(opts layers.DHCPv6Options) (errs []error) {
	for i, opt := range opts {
		err := validateOption(uint16(opt.Code), opt.Data, int(opt.Length))
		if err != nil {
			errs = append(errs, fmt.Errorf("options: at index: %d: %w", i, err))
		}
	}

	return errs
}

// dhcpInterfaceV6 is a DHCP interface for IPv6 address family.
type dhcpInterfaceV6 struct {
	// common is the common part of any network interface within the DHCP
	// server.
	common *netInterface

	// implicitOpts are the DHCPv6 options listed in RFC 8415 (and others) and
	// initialized with default values.  It must not have intersections with
	// explicitOpts.
	implicitOpts layers.DHCPv6Options

	// explicitOpts are the user-configured options.  It must not have
	// intersections with implicitOpts.
	explicitOpts layers.DHCPv6Options

	// t1 is the pre-computed T1 value (0.5 × LeaseDuration) per RFC 9915 §21.4.
	// It is the time after which the client should contact the same server to
	// extend the lease.
	t1 time.Duration

	// t2 is the pre-computed T2 value (0.8 × LeaseDuration) per RFC 9915 §21.4.
	// It is the time after which the client may contact any server to extend
	// the lease.
	t2 time.Duration

	// raSLAACOnly defines if DHCP should send ICMPv6.RA packets without MO
	// flags.
	raSLAACOnly bool

	// raAllowSLAAC defines if DHCP should send ICMPv6.RA packets with MO flags.
	raAllowSLAAC bool
}

// newDHCPInterfaceV6 creates a new DHCP interface for IPv6 address family with
// the given configuration.  If the interface is disabled, it returns nil.  conf
// must be valid.  hwAddr must not be empty.
func (srv *DHCPServer) newDHCPInterfaceV6(
	ctx context.Context,
	l *slog.Logger,
	name string,
	conf *IPv6Config,
) (iface *dhcpInterfaceV6, err error) {
	if !conf.Enabled {
		l.DebugContext(ctx, "disabled")

		return nil, nil
	}

	addrSpace, err := newIPRange(conf.RangeStart, conf.RangeEnd)
	if err != nil {
		// Don't wrap the error since it's informative enough as is.
		return nil, err
	}

	iface = &dhcpInterfaceV6{
		common: &netInterface{
			logger:         l,
			addressChecker: srv.addrChecker,
			subnet:         conf.SubnetPrefix.Masked(),
			leases:         map[macKey]*Lease{},
			indexMu:        srv.leasesMu,
			index:          srv.leases,
			name:           name,
			addrSpace:      addrSpace,
			leasedOffsets:  newBitSet(),
			leaseTTL:       conf.LeaseDuration,
			readTimeout:    conf.ReadTimeout,
			clock:          conf.Clock,
			family:         netutil.AddrFamilyIPv6,
		},
		// Recommended values for T1 and T2 are 0.5 and 0.8 times the shortest
		// preferred lifetime of the addresses in the IA that the server is
		// willing to extend, respectively.
		//
		// See RFC 9915 Section 21.4.
		//
		// TODO(e.burkov):  Consider making configurable.
		t1:           conf.LeaseDuration / 2,
		t2:           conf.LeaseDuration * 4 / 5,
		raSLAACOnly:  conf.RASLAACOnly,
		raAllowSLAAC: conf.RAAllowSLAAC,
	}
	iface.implicitOpts, iface.explicitOpts = conf.options(ctx, l)

	return iface, nil
}

// dhcpInterfacesV6 is a slice of network interfaces of IPv6 address family.
type dhcpInterfacesV6 []*dhcpInterfaceV6

// findByAddr returns the first network interface within ifaces whose address
// space contains ip.  It returns false if there is no such interface.
//
// TODO(e.burkov):  Consider DRYing with generics.
func (ifaces dhcpInterfacesV6) findByAddr(ip netip.Addr) (iface6 *dhcpInterfaceV6, ok bool) {
	i := slices.IndexFunc(ifaces, func(iface *dhcpInterfaceV6) (contains bool) {
		return iface.common.addrSpace.contains(ip)
	})
	if i < 0 {
		return nil, false
	}

	return ifaces[i], true
}

// findBySubnet returns the first network interface within ifaces whose subnet
// prefix contains ip.  It returns false if there is no such interface.
//
// TODO(e.burkov):  Consider DRYing with generics.
func (ifaces dhcpInterfacesV6) findBySubnet(ip netip.Addr) (iface6 *dhcpInterfaceV6, ok bool) {
	i := slices.IndexFunc(ifaces, func(iface *dhcpInterfaceV6) (contains bool) {
		return iface.common.subnet.Contains(ip)
	})
	if i < 0 {
		return nil, false
	}

	return ifaces[i], true
}

// validateStaticAddr returns an error if addr cannot be assigned to a static
// lease.  addr must be within iface.subnet.
//
// See RFC 9915 Section 13.1.
func (iface *dhcpInterfaceV6) validateStaticAddr(addr netip.Addr) (err error) {
	if isReservedAddr(addr) {
		return fmt.Errorf("lease IP %q can't use a reserved interface identifier", addr)
	}

	return nil
}

// options returns the implicit and explicit options for the interface.  The two
// lists are disjoint and the implicit options are initialized with default
// values.
//
// TODO(e.burkov):  Add implicit options according to RFC.
func (c *IPv6Config) options(ctx context.Context, l *slog.Logger) (imp, exp layers.DHCPv6Options) {
	// Set default values of host configuration parameters listed in RFC 8415.
	imp = layers.DHCPv6Options{}
	slices.SortFunc(imp, compareV6OptionCodes)

	// Set values for explicitly configured options.
	for _, e := range c.Options {
		i, found := slices.BinarySearchFunc(imp, e, compareV6OptionCodes)
		if found {
			imp = slices.Delete(imp, i, i+1)
		}

		exp = append(exp, e)
	}

	l.DebugContext(ctx, "options", "implicit", imp, "explicit", exp)

	return imp, exp
}

// compareV6OptionCodes compares option codes of a and b.
func compareV6OptionCodes(a, b layers.DHCPv6Option) (res int) {
	return int(a.Code) - int(b.Code)
}

// appendRequestedOptions adds the options to opts in accordance with the
// requested parameters.  req must not be nil.
//
// See RFC 9915 Section 21.7.
func (iface *dhcpInterfaceV6) appendRequestedOptions(
	opts layers.DHCPv6Options,
	req *layers.DHCPv6,
) (res layers.DHCPv6Options) {
	optWithCode := layers.DHCPv6Option{}
	for _, code := range requestedOptions6(req) {
		optWithCode.Code = code
		i, has := slices.BinarySearchFunc(iface.implicitOpts, optWithCode, compareV6OptionCodes)
		if has {
			opts = append(opts, iface.implicitOpts[i])
		}
	}

	for _, opt := range iface.explicitOpts {
		if len(opt.Data) > 0 {
			opts = append(opts, opt)

			continue
		}

		// Remove options explicitly configured to be removed, in case they are
		// already set.
		opts = slices.DeleteFunc(opts, func(o layers.DHCPv6Option) (ok bool) {
			return o.Code == opt.Code
		})
	}

	return opts
}

// clientIDNoServer extracts the client identifier from opts and checks that
// there is no server identifier.  It returns an error if the client identifier
// is not found or if the server identifier is found.
func clientIDNoServer(opts layers.DHCPv6Options) (cliID *layers.DHCPv6DUID, err error) {
	_, ok := serverDUID6(opts)
	if ok {
		return nil, fmt.Errorf("dhcpv6: server id: %w", errors.ErrUnexpectedValue)
	}

	cliIDData, ok := clientDUID6(opts)
	if !ok {
		return nil, fmt.Errorf("dhcpv6: client id: %w", errors.ErrNoValue)
	}

	cliID = &layers.DHCPv6DUID{}
	err = cliID.DecodeFromBytes(cliIDData)
	if err != nil {
		return nil, fmt.Errorf("dhcpv6: client id: %w", err)
	}

	return cliID, nil
}

// clientIDMatchingServer extracts the client identifier from opts and checks
// that the server identifier matches serverDUID.  It returns an error if the
// client identifier is not found, if the server identifier is not found, or if
// the server identifier does not match serverDUID.
func clientIDMatchingServer(
	opts layers.DHCPv6Options,
	serverDUID []byte,
) (cliID *layers.DHCPv6DUID, err error) {
	srvID, ok := serverDUID6(opts)
	if !ok {
		return nil, fmt.Errorf("dhcpv6: server id: %w", errors.ErrNoValue)
	}

	// TODO(e.burkov):  Add validate.EqualFunc.
	if !bytes.Equal(srvID, serverDUID) {
		return nil, fmt.Errorf(
			"dhcpv6: server id: got %v, want %v: %w",
			srvID,
			serverDUID,
			errors.ErrNotEqual,
		)
	}

	cliIDData, ok := clientDUID6(opts)
	if !ok {
		return nil, fmt.Errorf("dhcpv6: client id: %w", errors.ErrNoValue)
	}

	cliID = &layers.DHCPv6DUID{}
	err = cliID.DecodeFromBytes(cliIDData)
	if err != nil {
		return nil, fmt.Errorf("dhcpv6: client id: %w", err)
	}

	return cliID, nil
}

// IPv6DefaultHopLimit is the default hop limit for relaying DHCPv6 response
// packets.
//
// See RFC 9915 Section 7.6.
const IPv6DefaultHopLimit = 8

// respond6 constructs and sends a DHCPv6 response to the client.
func respond6(fd *frameData6, resp *layers.DHCPv6) (err error) {
	eth := &layers.Ethernet{
		SrcMAC:       fd.ether.DstMAC,
		DstMAC:       fd.ether.SrcMAC,
		EthernetType: layers.EthernetTypeIPv6,
	}

	ip := &layers.IPv6{
		Version:    6,
		NextHeader: layers.IPProtocolUDP,
		HopLimit:   IPv6DefaultHopLimit,
		SrcIP:      fd.localAddr.AsSlice(),
		// If the original message was received directly by the server, the
		// server unicasts the Advertise or Reply message directly to the client
		// using the address in the source address field from the IP datagram in
		// which the original message was received.
		//
		// See RFC 9915 Section 18.3.10.
		DstIP: fd.ip.SrcIP,
	}

	udp := &layers.UDP{
		SrcPort: ServerPortV6,
		DstPort: ClientPortV6,
	}

	// It only returns an error if the network layer is not an IP layer.
	err = udp.SetNetworkLayerForChecksum(ip)
	if err != nil {
		panic(err)
	}

	err = respond(fd.device, eth, udp, ip, resp)
	if err != nil {
		return fmt.Errorf("writing dhcpv6 response: %w", err)
	}

	return nil
}

// allocateForSolicit returns the lease of the client identified by mac, either
// the already existing one or a newly allocated one.  It returns nil if there
// is no address available for leasing.  mac must be a valid MAC address
// according to [netutil.ValidateMAC], iface.common.indexMu must be locked.
func (iface *dhcpInterfaceV6) allocateForSolicit(
	ctx context.Context,
	mac net.HardwareAddr,
	hostname string,
) (lease *Lease) {
	l := iface.common.logger
	key := iface.common.indexKey(mac)

	lease, ok := iface.common.leases[key]
	if ok {
		return lease
	}

	lease, err := iface.common.allocateLease(ctx, mac, key, hostname, iface.common.clock.Now())
	if err != nil {
		l.DebugContext(ctx, "no address available", slogutil.KeyError, err)

		return nil
	}

	return lease
}

// firstIANAAddr returns the IAID and the first address of the first valid
// IA_NA option in req.  It returns zero values if there is no IA_NA option or
// if all options are malformed.  req must not be nil.
//
// See RFC 9915 Sections 18.3.7 and 18.3.8.
func (iface *dhcpInterfaceV6) firstIANAAddr(
	ctx context.Context,
	req *layers.DHCPv6,
) (iaid uint32, ip netip.Addr) {
	l := iface.common.logger

	for i, reqOpt := range req.Options {
		if reqOpt.Code != layers.DHCPv6OptIANA {
			continue
		}

		iana := &IANAOption{}
		err := iana.UnmarshalBinary(reqOpt.Data)
		if err != nil {
			l.DebugContext(ctx, "malformed ia_na", "idx", i, slogutil.KeyError, err)

			continue
		}

		reqIP, hasReqIP := iana.requestedAddr()
		if !hasReqIP {
			l.DebugContext(ctx, "no ip in ia_na", "iaid", iana.ID)

			continue
		}

		return iana.ID, reqIP
	}

	return 0, netip.Addr{}
}

// leaseForIANAAddr returns the IAID and the lease binding for the first IA_NA
// option with an address in req.  If ok is true but the returned lease is nil,
// there is no binding for the client and the address.  req must be a valid
// DHCPv6 request, mac must be a valid MAC address according to
// [netutil.ValidateMAC].  iface.common.indexMu must be locked.
func (iface *dhcpInterfaceV6) leaseForIANAAddr(
	ctx context.Context,
	req *layers.DHCPv6,
	mac net.HardwareAddr,
) (iaid uint32, lease *Lease, ok bool) {
	iaid, ip := iface.firstIANAAddr(ctx, req)
	if ip == (netip.Addr{}) {
		return 0, nil, false
	}

	lease, hasLease := iface.common.leases[iface.common.indexKey(mac)]
	if !hasLease || lease.IP != ip {
		return iaid, nil, true
	}

	return iaid, lease, true
}

// firstIANA returns the first valid IA_NA option in req.  It returns false if
// there is no such option.  req must not be nil.
func (iface *dhcpInterfaceV6) firstIANA(
	ctx context.Context,
	req *layers.DHCPv6,
) (iana *IANAOption, ok bool) {
	l := iface.common.logger

	for i, reqOpt := range req.Options {
		if reqOpt.Code != layers.DHCPv6OptIANA {
			continue
		}

		iana = &IANAOption{}
		err := iana.UnmarshalBinary(reqOpt.Data)
		if err != nil {
			l.DebugContext(ctx, "malformed ia_na", "idx", i, slogutil.KeyError, err)

			continue
		}

		return iana, true
	}

	return nil, false
}

// confirmAddrsOnLink checks whether every address in every IA_NA option of req
// is appropriate for the link, i.e., lies within iface.subnetPrefix.  Note that
// an address is not required to be within the lease range, nor to be assigned
// by this server, to be appropriate for the link.  It returns true in hasAddrs
// if at least one address was found across all IA_NA options.  If all addresses
// are on-link, allOnLink is true.  req must be a valid DHCPv6 message of
// CONFIRM type.
//
// See RFC 9915 Section 18.3.3.
func (iface *dhcpInterfaceV6) confirmAddrsOnLink(
	ctx context.Context,
	req *layers.DHCPv6,
) (allOnLink, hasAddrs bool) {
	logger := iface.common.logger

	for i, reqOpt := range req.Options {
		if reqOpt.Code != layers.DHCPv6OptIANA {
			continue
		}

		var iana IANAOption
		err := iana.UnmarshalBinary(reqOpt.Data)
		if err != nil {
			logger.DebugContext(ctx, "malformed ia_na", "idx", i, slogutil.KeyError, err)

			continue
		}

		for _, addr := range iana.Nested {
			hasAddrs = true
			if !iface.common.subnet.Contains(addr.Addr) {
				return false, true
			}
		}
	}

	return true, hasAddrs
}

// newSolicitRespOpts returns the common option list for Advertise and
// rapid-commit Reply responses to a Solicit request.  If lease is nil, it
// creates an IA_NA option with no addresses and the encapsulated Status Code
// [layers.DHCPv6StatusCodeNoAddrsAvail].  rapidCommit defines whether the
// response should include the Rapid Commit option.  fd, req, and cliID must not
// be nil.
//
// See RFC 9915 Section 18.3.9.
func (iface *dhcpInterfaceV6) newSolicitRespOpts(
	fd *frameData6,
	req *layers.DHCPv6,
	cliID *layers.DHCPv6DUID,
	iaid uint32,
	lease *Lease,
	rapidCommit bool,
) (opts layers.DHCPv6Options) {
	opts = append(opts, layers.NewDHCPv6Option(layers.DHCPv6OptServerID, fd.duidData))
	opts = append(opts, layers.NewDHCPv6Option(layers.DHCPv6OptClientID, cliID.Encode()))

	// If the server will not assign any addresses to an IA_NA in subsequent
	// Request messages from the client, the server MUST include the IA option
	// in the Advertise message with no addresses in that IA and a Status Code
	// option encapsulated in the IA option containing status code NoAddrsAvail.
	//
	// See RFC 9915 Section 18.3.9.
	opts = append(opts, iface.iaNAFromLease(lease, iaid))

	// The server preference value MUST default to 0 unless otherwise configured
	// by the server administrator.
	//
	// See RFC 9915 Section 18.3.9.
	opts = append(opts, newPreferenceOption(0))
	opts = append(opts, newSOLMaxRTOption(DefaultSolMaxRT))

	if rapidCommit {
		opts = append(opts, layers.NewDHCPv6Option(layers.DHCPv6OptRapidCommit, nil))
	}

	return iface.appendRequestedOptions(opts, req)
}

// newRequestRespOpts returns the common option list for Reply responses to a
// Request message.  fd, req, and cliID must not be nil.  iana must be a valid
// IA_NA option, or have a zero code if the response should not contain an IA_NA
// option.
//
// TODO(e.burkov):  Keep the Reply option set aligned with the current Advertise
// response shape until the wider DHCPv6 implementation is completed.
func (iface *dhcpInterfaceV6) newRequestRespOpts(
	fd *frameData6,
	req *layers.DHCPv6,
	cliID *layers.DHCPv6DUID,
	iana layers.DHCPv6Option,
) (opts layers.DHCPv6Options) {
	opts = append(opts, layers.NewDHCPv6Option(layers.DHCPv6OptServerID, fd.duidData))
	opts = append(opts, layers.NewDHCPv6Option(layers.DHCPv6OptClientID, cliID.Encode()))
	if iana.Code != 0 {
		opts = append(opts, iana)
	}

	// The server preference value MUST default to 0 unless otherwise configured
	// by the server administrator.
	//
	// See RFC 9915 Section 18.3.9.
	opts = append(opts, newPreferenceOption(0))
	opts = append(opts, newSOLMaxRTOption(DefaultSolMaxRT))

	return iface.appendRequestedOptions(opts, req)
}

// newConfirmRespOpts returns the common option list for Reply responses to a
// Confirm message.  fd and cliID must not be nil.  If status is
// [layers.DHCPv6StatusCodeSuccess], the response will not include a Status Code
// option.
//
// See RFC 9915 Section 18.3.3.
func (iface *dhcpInterfaceV6) newConfirmRespOpts(
	fd *frameData6,
	req *layers.DHCPv6,
	cliID *layers.DHCPv6DUID,
	status layers.DHCPv6StatusCode,
) (opts layers.DHCPv6Options) {
	opts = layers.DHCPv6Options{
		layers.NewDHCPv6Option(layers.DHCPv6OptServerID, fd.duidData),
		layers.NewDHCPv6Option(layers.DHCPv6OptClientID, cliID.Encode()),
	}

	// If the Status Code option does not appear in a message in which the
	// option could appear, the status of the message is assumed to be Success.
	//
	// See RFC 9915 Section 21.13.
	if status != layers.DHCPv6StatusCodeSuccess {
		opts = append(opts, newStatusCodeOption(status))
	}

	return iface.appendRequestedOptions(opts, req)
}

// newUpdateRespOpts returns the common option list for Reply responses to
// RENEW, REBIND, RELEASE, and DECLINE messages.  fd, req, and cliID must not be
// nil.  iana is the IA_NA option to include in the response, or a zero-value
// option if the response should not contain one.  extra are additional options
// to include in the response before iana, e.g. a top-level Status Code option.
//
// See RFC 9915 Sections 18.3.4, 18.3.5, 18.3.7, and 18.3.8.
//
// TODO(e.burkov):  DRY with other options builders
//
// TODO(e.burkov):  Use internal types for options.
func (iface *dhcpInterfaceV6) newUpdateRespOpts(
	fd *frameData6,
	req *layers.DHCPv6,
	cliID *layers.DHCPv6DUID,
	iana layers.DHCPv6Option,
	extra ...layers.DHCPv6Option,
) (opts layers.DHCPv6Options) {
	opts = append(opts, layers.NewDHCPv6Option(layers.DHCPv6OptServerID, fd.duidData))
	opts = append(opts, layers.NewDHCPv6Option(layers.DHCPv6OptClientID, cliID.Encode()))

	// A zero-code option is used as a sentinel for "no IA_NA in the response".
	// The IAID is client-controlled and may legitimately be zero, so a
	// zero-value [IANAOption] cannot be used for that purpose.
	if iana.Code != 0 {
		opts = append(opts, iana)
	}

	opts = append(opts, extra...)

	// The server preference value MUST default to 0 unless otherwise configured
	// by the server administrator.
	//
	// See RFC 9915 Section 18.3.9.
	opts = append(opts, newPreferenceOption(0))
	opts = append(opts, newSOLMaxRTOption(DefaultSolMaxRT))

	return iface.appendRequestedOptions(opts, req)
}

// newNoBindingRespOpts returns the option list for a Reply to a RENEW, REBIND,
// RELEASE, or DECLINE message when the server has no binding for the client.
// fd, req, and cliID must not be nil.  iaid is the client-controlled IAID from
// the request, which may be zero.
//
// See RFC 9915 Sections 18.3.4, 18.3.5, 18.3.7, and 18.3.8.
func (iface *dhcpInterfaceV6) newNoBindingRespOpts(
	fd *frameData6,
	req *layers.DHCPv6,
	cliID *layers.DHCPv6DUID,
	iaid uint32,
) (opts layers.DHCPv6Options) {
	respIANA := newIANAWithStatus(iaid, layers.DHCPv6StatusCodeNoBinding)

	return iface.newUpdateRespOpts(fd, req, cliID, respIANA)
}

// newSuccessRespOpts returns the option list for a Reply to a RELEASE or a
// DECLINE message which the server has processed successfully.  The Reply
// carries the top-level Status Code option with the value Success and, if iana
// is a valid IA_NA option, that IA_NA option with no addresses, since the
// binding of the client is not valid anymore.  fd, req, and cliID must not be
// nil.
//
// See RFC 9915 Sections 18.3.7 and 18.3.8.
func (iface *dhcpInterfaceV6) newSuccessRespOpts(
	fd *frameData6,
	req *layers.DHCPv6,
	cliID *layers.DHCPv6DUID,
	iana layers.DHCPv6Option,
) (opts layers.DHCPv6Options) {
	status := newStatusCodeOption(layers.DHCPv6StatusCodeSuccess)

	return iface.newUpdateRespOpts(fd, req, cliID, iana, status)
}

// newInfoRespOpts returns the option list for a Reply to an INFORMATION-REQUEST
// message.  The Client Identifier option is echoed back only if the request
// contained one.  fd and req must not be nil.
//
// See RFC 9915 Section 18.3.6.
func (iface *dhcpInterfaceV6) newInfoRespOpts(
	fd *frameData6,
	req *layers.DHCPv6,
) (opts layers.DHCPv6Options) {
	opts = append(opts, layers.NewDHCPv6Option(layers.DHCPv6OptServerID, fd.duidData))

	// Client ID is optional in INFORMATION-REQUEST but must be echoed if
	// present.
	//
	// See RFC 9915 Section 18.3.6.
	if cliIDData, ok := clientDUID6(req.Options); ok {
		opts = append(opts, layers.NewDHCPv6Option(layers.DHCPv6OptClientID, cliIDData))
	}

	return iface.appendRequestedOptions(opts, req)
}

// iaNAFromLease returns an IA_NA option with a single IA Address sub-option
// corresponding to lease and with the given iaid.  The T1 and T2 values are set
// according to iface.t1 and iface.t2.  If lease is nil, it returns an IA_NA
// option with no addresses and the encapsulated Status Code
// [layers.DHCPv6StatusCodeNoAddrsAvail].  iaid is the client-controlled IAID
// from the request, which may be zero.
func (iface *dhcpInterfaceV6) iaNAFromLease(lease *Lease, iaid uint32) (iana layers.DHCPv6Option) {
	if lease == nil {
		return newIANAWithStatus(iaid, layers.DHCPv6StatusCodeNoAddrsAvail)
	}

	opt := IANAOption{
		Nested: []IAAddrOption{{
			Addr:              lease.IP,
			PreferredLifetime: iface.common.leaseTTL,
			ValidLifetime:     iface.common.leaseTTL,
		}},
		ID: iaid,
		T1: iface.t1,
		T2: iface.t2,
	}

	return opt.Encode()
}

// ianaForRequest returns the IANA filled with committed lease data for req.  It
// reuses an already reserved lease for the client when possible, or allocates
// and commits the new address.  req must be a valid DHCPv6 message of type
// REQUEST, and mac must be a valid MAC address according to
// [netutil.ValidateMAC].  iface.common.indexMu must be locked.
func (iface *dhcpInterfaceV6) ianaForRequest(
	ctx context.Context,
	req *layers.DHCPv6,
	iaid uint32,
	mac net.HardwareAddr,
) (iana layers.DHCPv6Option) {
	key := iface.common.indexKey(mac)
	l := iface.common.logger

	lease, ok := iface.common.leases[key]
	if !ok {
		now := iface.common.clock.Now()

		hostname := clientFQDN6(req)
		err := netutil.ValidateHostname(hostname)
		if err != nil {
			l.DebugContext(ctx, "requested hostname", slogutil.KeyError, err)
			hostname = ""
		}

		lease, err = iface.common.allocateLease(ctx, mac, key, hostname, now)
		if err != nil {
			l.ErrorContext(ctx, "allocating lease", slogutil.KeyError, err)

			return newIANAWithStatus(iaid, layers.DHCPv6StatusCodeNoAddrsAvail)
		}
	}

	// A Request may come without a preceding Solicit, so commit the lease to
	// make it visible to the lease index and the database.
	lease, err := iface.commit(ctx, req, lease)
	if err != nil {
		l.WarnContext(ctx, "committing lease", slogutil.KeyError, err)

		// Don't wrap the error, because it's informative enough as is.
		return newIANAWithStatus(iaid, layers.DHCPv6StatusCodeNoAddrsAvail)
	}

	return iface.iaNAFromLease(lease, iaid)
}

// ianaForUpdate returns the IANA filled with committed lease data for req.  It
// reuses an already reserved lease for the client, if it exists.  req must be a
// valid DHCPv6 message of type RENEW or REBIND, reqIANA must not be nil and its
// ID is the client-controlled IAID from the request and may be zero, and mac
// must be a valid MAC address according to [netutil.ValidateMAC].
// iface.common.indexMu must be locked.
func (iface *dhcpInterfaceV6) ianaForUpdate(
	ctx context.Context,
	req *layers.DHCPv6,
	reqIANA *IANAOption,
	mac net.HardwareAddr,
) (iana layers.DHCPv6Option) {
	key := iface.common.indexKey(mac)
	l := iface.common.logger

	reqIP, hasReqIP := reqIANA.requestedAddr()
	if !hasReqIP {
		// With no requested addresses there's nothing to renew.  Respond with
		// no IA options similarly to how the Request handler does.
		//
		// See RFC 9915 Section 18.3.4 and 18.3.5.
		return layers.DHCPv6Option{}
	}

	lease, hasLease := iface.common.leases[key]
	if !hasLease || lease.IP != reqIP {
		// No binding found for this client.  The server returns the IA with a
		// NoBinding status code.
		//
		// See RFC 9915 Section 18.3.4 and 18.3.5.
		return newIANAWithStatus(reqIANA.ID, layers.DHCPv6StatusCodeNoBinding)
	}

	lease, err := iface.commit(ctx, req, lease)
	if err != nil {
		l.WarnContext(ctx, "committing lease", slogutil.KeyError, err)

		return newIANAWithStatus(reqIANA.ID, layers.DHCPv6StatusCodeNoAddrsAvail)
	}

	return iface.iaNAFromLease(lease, reqIANA.ID)
}

// commit updates the lease allocated previously via a SOLICIT, or during
// handling the Rapid Commit option, assigning a hostname according to req and
// extending the expiry of a dynamic lease.  It returns the committed lease,
// which replaces lease within iface.  If the commit fails, iface keeps lease as
// it was before the call, and the address stays reserved for the client.
// lease must be non-nil and allocated for the client corresponding to req,
// iface.common.indexMu mutex must be locked.
func (iface *dhcpInterfaceV6) commit(
	ctx context.Context,
	req *layers.DHCPv6,
	lease *Lease,
) (committed *Lease, err error) {
	l := iface.common.logger

	// Don't modify the stored lease, so that it stays the same if the commit
	// fails.
	committed = lease.Clone()

	// Don't change the hostname if it's already set and not requested by the
	// client.
	hostname := clientFQDN6(req)
	if netutil.IsValidHostname(hostname) {
		committed.Hostname = hostname
	} else if !netutil.IsValidHostname(committed.Hostname) {
		committed.Hostname = aghnet.GenerateHostname(committed.IP)
	}

	l.DebugContext(ctx, "updated lease hostname", "hostname", committed.Hostname, "ip", committed.IP)

	// Every successful commit extends the lifetimes of the addresses of a
	// dynamic lease, in particular, on receiving the RENEW and REBIND messages.
	// Static leases have no expiry.
	//
	// See RFC 9915 Sections 18.3.4 and 18.3.5.
	committed.setExpiry(iface.common.clock.Now().Add(iface.common.leaseTTL))

	err = iface.common.index.update(ctx, committed, iface.common)
	if err != nil {
		return nil, fmt.Errorf("committing lease for ip %s: %w", committed.IP, err)
	}

	return committed, nil
}
