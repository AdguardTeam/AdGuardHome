package dhcpsvc

import (
	"net"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/AdguardTeam/golibs/errors"
	"github.com/AdguardTeam/golibs/logutil/slogutil"
	"github.com/AdguardTeam/golibs/netutil"
	"github.com/AdguardTeam/golibs/timeutil"
	"github.com/gopacket/gopacket"
	"github.com/gopacket/gopacket/layers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
)

// Frame addresses and hardware addresses used in internal network device
// tests.
var (
	testFrameSrcHW = net.HardwareAddr{0x00, 0x00, 0x5E, 0x00, 0x53, 0x01}
	testFrameDstHW = net.HardwareAddr{0x00, 0x00, 0x5E, 0x00, 0x53, 0xFF}

	testFrameAddrV4     = netip.MustParseAddr("192.0.2.200")
	testFrameAddrV4Else = netip.MustParseAddr("198.51.100.200")
	testFrameAddrV6     = netip.MustParseAddr("2001:db8::2")
	testFrameAddrV6LLA  = netip.MustParseAddr("fe80::2")
)

// newTestEthernetPacket creates an Ethernet packet with ip as its payload.
func newTestEthernetPacket(
	tb testing.TB,
	ethType layers.EthernetType,
	ip gopacket.SerializableLayer,
) (pkt gopacket.Packet) {
	tb.Helper()

	eth := &layers.Ethernet{
		SrcMAC:       testFrameSrcHW,
		DstMAC:       testFrameDstHW,
		EthernetType: ethType,
	}

	buf := gopacket.NewSerializeBuffer()
	opts := gopacket.SerializeOptions{FixLengths: true}

	err := gopacket.SerializeLayers(buf, opts, eth, ip)
	require.NoError(tb, err)

	return gopacket.NewPacket(buf.Bytes(), layers.LayerTypeEthernet, gopacket.Default)
}

func TestNetworkDeviceConfig_Validate(t *testing.T) {
	t.Parallel()

	valid := &NetworkDeviceConfig{
		Clock:       timeutil.SystemClock{},
		Logger:      slogutil.NewDiscardLogger(),
		Name:        "iface0",
		ReadTimeout: time.Second,
		Family:      netutil.AddrFamilyIPv4,
	}
	require.NoError(t, valid.Validate())

	confBadFamily := *valid
	confBadFamily.Family = 0

	confBadTimeout := *valid
	confBadTimeout.ReadTimeout = 0

	confNoClock := *valid
	confNoClock.Clock = nil

	testCases := []struct {
		conf    *NetworkDeviceConfig
		wantErr error
		name    string
	}{{
		conf:    valid,
		wantErr: nil,
		name:    "valid",
	}, {
		conf:    &confBadFamily,
		wantErr: errors.ErrBadEnumValue,
		name:    "bad_family",
	}, {
		conf:    &confBadTimeout,
		wantErr: errors.ErrNotPositive,
		name:    "bad_timeout",
	}, {
		conf:    &confNoClock,
		wantErr: errors.ErrNoValue,
		name:    "no_clock",
	}}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			assert.ErrorIs(t, tc.conf.Validate(), tc.wantErr)
		})
	}
}

func TestNewFrameData4_addresses(t *testing.T) {
	t.Parallel()

	ipBroadcast := netip.MustParseAddr("255.255.255.255")

	testCases := []struct {
		want   netip.Addr
		dstIP  netip.Addr
		subnet netip.Prefix
		name   string
		addrs  []netip.Addr
	}{{
		name:   "v4_only",
		want:   testFrameAddrV4,
		addrs:  []netip.Addr{testFrameAddrV4},
		subnet: netip.Prefix{},
		dstIP:  ipBroadcast,
	}, {
		name:   "subnet_preferred",
		want:   testFrameAddrV4,
		addrs:  []netip.Addr{testFrameAddrV4Else, testFrameAddrV4},
		subnet: netip.MustParsePrefix("192.0.2.0/24"),
		dstIP:  ipBroadcast,
	}, {
		name:   "unicast",
		want:   testFrameAddrV4Else,
		addrs:  []netip.Addr{testFrameAddrV4, testFrameAddrV4Else},
		subnet: netip.Prefix{},
		dstIP:  testFrameAddrV4Else,
	}}

	for _, tc := range testCases {
		pkt := newTestEthernetPacket(t, layers.EthernetTypeIPv4, &layers.IPv4{
			Version:  ipv4.Version,
			TTL:      64,
			Protocol: layers.IPProtocolUDP,
			SrcIP:    net.IP{192, 0, 2, 2},
			DstIP:    tc.dstIP.AsSlice(),
		})

		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fd, err := newFrameData4(pkt, nil, slices.Clone(tc.addrs), tc.subnet)
			require.NoError(t, err)

			assert.Equal(t, tc.want, fd.localAddr)
		})
	}
}

func TestNewFrameData6_addresses(t *testing.T) {
	t.Parallel()

	pkt := newTestEthernetPacket(t, layers.EthernetTypeIPv6, &layers.IPv6{
		Version:    ipv6.Version,
		HopLimit:   IPv6DefaultHopLimit,
		NextHeader: layers.IPProtocolUDP,
		SrcIP:      net.ParseIP("fe80::1"),
		DstIP:      net.ParseIP("ff02::1:2"),
	})

	testCases := []struct {
		want  netip.Addr
		name  string
		addrs []netip.Addr
	}{{
		name:  "v6_only",
		want:  testFrameAddrV6,
		addrs: []netip.Addr{testFrameAddrV6},
	}, {
		name:  "link_local_preferred",
		want:  testFrameAddrV6LLA,
		addrs: []netip.Addr{testFrameAddrV6, testFrameAddrV6LLA},
	}}

	duid := newServerDUID(testFrameDstHW)

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fd, err := newFrameData6(pkt, nil, tc.addrs, duid)
			require.NoError(t, err)

			assert.Equal(t, tc.want, fd.localAddr)
		})
	}
}
