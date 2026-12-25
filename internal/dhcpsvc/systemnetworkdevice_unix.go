//go:build darwin || freebsd || linux || openbsd

package dhcpsvc

import (
	"fmt"
	"io"
	"net"
	"net/netip"

	"github.com/AdguardTeam/golibs/errors"
	"github.com/AdguardTeam/golibs/netutil"
	"github.com/gopacket/gopacket/layers"
	"golang.org/x/net/bpf"
	"golang.org/x/net/ipv6"
)

// Constants related to Ethernet and IP headers, as well as BPF filtering.
//
// See RFC 791 for IPv4 and RFC 8200 for IPv6.
const (
	// ethernetHeaderLen is the length of an Ethernet frame header in bytes.
	ethernetHeaderLen = 14

	// etherTypeOffset is the offset of the EtherType field in an Ethernet
	// frame header.
	etherTypeOffset = 12

	// ethernetSrcMACOffset is the offset of the source MAC address field in an
	// Ethernet frame header.
	//
	//lint:ignore U1000 TODO(e.burkov):  Use.
	ethernetSrcMACOffset = 6

	// maxPacketLen is the maximum size of a packet read from a network device,
	// in bytes.
	maxPacketLen = 1 << 16

	// ethernetFilterSnapLen is the snapshot length returned by the Ethernet
	// BPF filter for accepted frames.
	ethernetFilterSnapLen = maxPacketLen - 1

	// ipv4ProtocolOffset is the offset of the Protocol field in an IPv4
	// header within an Ethernet frame.
	ipv4ProtocolOffset = ethernetHeaderLen + 9

	// ipv4FlagsOffset is the offset of the Flags and Fragment Offset fields
	// in an IPv4 header within an Ethernet frame.
	ipv4FlagsOffset = ethernetHeaderLen + 6

	// ipv4UDPDestPortOffset is the offset added to the IPv4 header length to
	// reach the UDP destination port field.
	ipv4UDPDestPortOffset = ethernetHeaderLen + 2

	// ipv4FragmentMask is the mask of IPv4 flags and fragment offset bits that
	// make a packet fragmented.
	ipv4FragmentMask = 0b0011_1111_1111_1111

	// ipv6NextHeaderOffset is the offset of the Next Header field in an IPv6
	// header within an Ethernet frame.
	ipv6NextHeaderOffset = ethernetHeaderLen + 6

	// ipv6UDPDestPortOffset is the offset of the UDP destination port in an
	// IPv6 DHCP packet within an Ethernet frame.
	ipv6UDPDestPortOffset = ethernetHeaderLen + ipv6.HeaderLen + 2
)

var (
	// ethernetBPFProgIPv4 is the BPF program that accepts IPv4 DHCP packets.
	// It represents the following algorithm:
	//
	//  if etherType != IPv4: reject
	//  if protocol != UDP: reject
	//  if fragmented: reject
	//  if udpDestPort != ServerPortV4: reject
	//  accept
	ethernetBPFProgIPv4 = []bpf.Instruction{
		bpf.LoadAbsolute{Off: etherTypeOffset, Size: 2},
		bpf.JumpIf{
			Cond:     bpf.JumpEqual,
			Val:      uint32(layers.EthernetTypeIPv4),
			SkipTrue: 1,
		},
		bpf.RetConstant{Val: 0},
		bpf.LoadAbsolute{Off: ipv4ProtocolOffset, Size: 1},
		bpf.JumpIf{
			Cond:     bpf.JumpEqual,
			Val:      uint32(layers.IPProtocolUDP),
			SkipTrue: 1,
		},
		bpf.RetConstant{Val: 0},
		bpf.LoadAbsolute{Off: ipv4FlagsOffset, Size: 2},
		bpf.JumpIf{
			Cond:      bpf.JumpBitsSet,
			Val:       ipv4FragmentMask,
			SkipFalse: 1,
		},
		bpf.RetConstant{Val: 0},
		bpf.LoadMemShift{Off: ethernetHeaderLen},
		bpf.LoadIndirect{Off: ipv4UDPDestPortOffset, Size: 2},
		bpf.JumpIf{
			Cond:     bpf.JumpEqual,
			Val:      uint32(ServerPortV4),
			SkipTrue: 1,
		},
		bpf.RetConstant{Val: 0},
		bpf.RetConstant{Val: ethernetFilterSnapLen},
	}

	// ethernetBPFProgIPv6 is the BPF program that accepts IPv6 DHCP packets.
	// It represents the following algorithm:
	//
	//  if etherType != IPv6: reject
	//  if nextHeader != UDP: reject
	//  if udpDestPort != ServerPortV6: reject
	//  accept
	ethernetBPFProgIPv6 = []bpf.Instruction{
		bpf.LoadAbsolute{Off: etherTypeOffset, Size: 2},
		bpf.JumpIf{
			Cond:     bpf.JumpEqual,
			Val:      uint32(layers.EthernetTypeIPv6),
			SkipTrue: 1,
		},
		bpf.RetConstant{Val: 0},
		bpf.LoadAbsolute{Off: ipv6NextHeaderOffset, Size: 1},
		bpf.JumpIf{
			Cond:     bpf.JumpEqual,
			Val:      uint32(layers.IPProtocolUDP),
			SkipTrue: 1,
		},
		bpf.RetConstant{Val: 0},
		bpf.LoadAbsolute{Off: ipv6UDPDestPortOffset, Size: 2},
		bpf.JumpIf{
			Cond:     bpf.JumpEqual,
			Val:      uint32(ServerPortV6),
			SkipTrue: 1,
		},
		bpf.RetConstant{Val: 0},
		bpf.RetConstant{Val: ethernetFilterSnapLen},
	}
)

// assembleEthernetFilter returns the assembled BPF program that accepts DHCP
// packets of the given family.  family must be either [netutil.AddrFamilyIPv4]
// or [netutil.AddrFamilyIPv6].
//
//lint:ignore U1000 TODO(e.burkov):  Use.
func assembleEthernetFilter(family netutil.AddrFamily) (prog []bpf.RawInstruction, err error) {
	var insts []bpf.Instruction
	switch family {
	case netutil.AddrFamilyIPv4:
		insts = ethernetBPFProgIPv4
	case netutil.AddrFamilyIPv6:
		insts = ethernetBPFProgIPv6
	default:
		panic(fmt.Errorf("family: %w: %v", errors.ErrBadEnumValue, family))
	}

	prog, err = bpf.Assemble(insts)
	if err != nil {
		return nil, fmt.Errorf("assembling ethernet filter: %w", err)
	}

	return prog, nil
}

// lookupInterface looks up the network interface with the given name and
// validates that it is suitable for serving DHCP.
func lookupInterface(name string) (ifi *net.Interface, err error) {
	ifi, err = net.InterfaceByName(name)
	if err != nil {
		return nil, fmt.Errorf("looking up interface %q: %w", name, err)
	}

	switch {
	case ifi.Flags&net.FlagLoopback != 0:
		return nil, fmt.Errorf("interface %q: %w: loopback device", name, errors.ErrUnsupported)
	case ifi.Flags&net.FlagUp == 0:
		return nil, fmt.Errorf("interface %q: %w: interface is down", name, errors.ErrUnsupported)
	}

	err = netutil.ValidateMAC(ifi.HardwareAddr)
	if err != nil {
		return nil, fmt.Errorf("interface %q: hardware address: %w", name, err)
	} else if len(ifi.HardwareAddr) != EUI48AddrLen {
		return nil, fmt.Errorf(
			"interface %q: hardware address %s: %w: not an ethernet address",
			name,
			ifi.HardwareAddr,
			errors.ErrUnsupported,
		)
	}

	return ifi, nil
}

// ifaceAddrs returns the IP addresses assigned to ifi.  Addresses that cannot
// be converted to [netip.Addr] are skipped.
func ifaceAddrs(ifi *net.Interface) (addrs []netip.Addr, err error) {
	ips, err := ifi.Addrs()
	if err != nil {
		return nil, fmt.Errorf("getting addresses: %w", err)
	}

	addrs = make([]netip.Addr, 0, len(ips))
	for _, netAddr := range ips {
		var ip net.IP
		switch a := netAddr.(type) {
		case *net.IPAddr:
			ip = a.IP
		case *net.IPNet:
			ip = a.IP
		default:
			continue
		}

		var addr netip.Addr
		addr, err = netutil.IPToAddrNoMapped(ip)
		if err != nil {
			continue
		}

		addrs = append(addrs, addr)
	}

	return addrs, nil
}

// joinDHCPv6Multicast joins the DHCPv6 multicast groups on ifi and returns a
// closer that leaves them.  ifi must not be nil.
func joinDHCPv6Multicast(ifi *net.Interface) (c io.Closer, err error) {
	conn, err := net.ListenPacket("udp6", "[::]:0")
	if err != nil {
		return nil, fmt.Errorf("listening udp6: %w", err)
	}

	pc := ipv6.NewPacketConn(conn)

	var errs []error
	for _, addr := range []netip.Addr{AllDHCPRelayAgentsAndServers, AllDHCPServers} {
		joinErr := pc.JoinGroup(ifi, &net.UDPAddr{IP: addr.AsSlice()})
		if joinErr != nil {
			errs = append(errs, fmt.Errorf("joining %s: %w", addr, joinErr))
		}
	}

	err = errors.Join(errs...)
	if err != nil {
		closeErr := conn.Close()
		if closeErr != nil {
			err = errors.Join(err, closeErr)
		}

		return nil, err
	}

	return conn, nil
}
