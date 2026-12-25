//go:build unix

package dhcpsvc

import (
	"encoding/binary"
	"testing"

	"github.com/AdguardTeam/golibs/errors"
	"github.com/gopacket/gopacket/layers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/bpf"
)

// newTestIPv4UDPFrame returns an Ethernet frame with an IPv4 header and a UDP
// header, with the given protocol, flags, and UDP destination port.
func newTestIPv4UDPFrame(
	proto layers.IPProtocol,
	flags uint16,
	dstPort uint16,
) (frame []byte) {
	const (
		ipv4HdrLen = 20
		udpHdrLen  = 8
	)

	frame = make([]byte, ethernetHeaderLen+ipv4HdrLen+udpHdrLen)
	binary.BigEndian.PutUint16(frame[etherTypeOffset:], uint16(layers.EthernetTypeIPv4))
	frame[ethernetHeaderLen] = 0x45
	frame[ipv4ProtocolOffset] = byte(proto)
	binary.BigEndian.PutUint16(frame[ipv4FlagsOffset:], flags)
	binary.BigEndian.PutUint16(frame[ethernetHeaderLen+ipv4HdrLen+2:], dstPort)

	return frame
}

// newTestIPv6UDPFrame returns an Ethernet frame with an IPv6 header and a UDP
// header, with the given next header and UDP destination port.
func newTestIPv6UDPFrame(next layers.IPProtocol, dstPort uint16) (frame []byte) {
	const (
		ipv6HdrLen = 40
		udpHdrLen  = 8
	)

	frame = make([]byte, ethernetHeaderLen+ipv6HdrLen+udpHdrLen)
	binary.BigEndian.PutUint16(frame[etherTypeOffset:], uint16(layers.EthernetTypeIPv6))
	frame[ethernetHeaderLen] = 0x60
	frame[ipv6NextHeaderOffset] = byte(next)
	binary.BigEndian.PutUint16(frame[ipv6UDPDestPortOffset:], dstPort)

	return frame
}

func TestEthernetBPFProgIPv4(t *testing.T) {
	t.Parallel()

	vm := errors.Must(bpf.NewVM(ethernetBPFProgIPv4))

	testCases := []struct {
		name  string
		frame []byte
		want  int
	}{{
		name:  "success",
		frame: newTestIPv4UDPFrame(layers.IPProtocolUDP, 0, uint16(ServerPortV4)),
		want:  ethernetFilterSnapLen,
	}, {
		name:  "wrong_port",
		frame: newTestIPv4UDPFrame(layers.IPProtocolUDP, 0, uint16(ClientPortV4)),
		want:  0,
	}, {
		name:  "wrong_protocol",
		frame: newTestIPv4UDPFrame(layers.IPProtocolTCP, 0, uint16(ServerPortV4)),
		want:  0,
	}, {
		name:  "fragment",
		frame: newTestIPv4UDPFrame(layers.IPProtocolUDP, 0x2000, uint16(ServerPortV4)),
		want:  0,
	}, {
		name:  "wrong_ethertype",
		frame: newTestIPv6UDPFrame(layers.IPProtocolUDP, uint16(ServerPortV6)),
		want:  0,
	}}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			n, err := vm.Run(tc.frame)
			require.NoError(t, err)

			assert.Equal(t, tc.want, n)
		})
	}
}

func TestEthernetBPFProgIPv6(t *testing.T) {
	t.Parallel()

	vm := errors.Must(bpf.NewVM(ethernetBPFProgIPv6))

	testCases := []struct {
		name  string
		frame []byte
		want  int
	}{{
		name:  "success",
		frame: newTestIPv6UDPFrame(layers.IPProtocolUDP, uint16(ServerPortV6)),
		want:  ethernetFilterSnapLen,
	}, {
		name:  "wrong_port",
		frame: newTestIPv6UDPFrame(layers.IPProtocolUDP, uint16(ClientPortV6)),
		want:  0,
	}, {
		name:  "wrong_next_header",
		frame: newTestIPv6UDPFrame(layers.IPProtocolTCP, uint16(ServerPortV6)),
		want:  0,
	}, {
		name:  "wrong_ethertype",
		frame: newTestIPv4UDPFrame(layers.IPProtocolUDP, 0, uint16(ServerPortV4)),
		want:  0,
	}}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			n, err := vm.Run(tc.frame)
			require.NoError(t, err)

			assert.Equal(t, tc.want, n)
		})
	}
}
