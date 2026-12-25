//go:build linux

package dhcpsvc

import (
	"context"
	"io"
	"net"
	"testing"
	"time"

	"github.com/AdguardTeam/golibs/logutil/slogutil"
	"github.com/AdguardTeam/golibs/netutil"
	"github.com/AdguardTeam/golibs/timeutil"
	"github.com/gopacket/gopacket"
	"github.com/mdlayher/packet"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpenPacketDevice_loopback(t *testing.T) {
	t.Parallel()

	const ifiName = "lo"

	ifi, err := net.InterfaceByName(ifiName)
	if err != nil {
		t.Skipf("loopback interface is not available: %v", err)
	} else if ifi.Flags&net.FlagLoopback == 0 {
		t.Skipf("interface %q is not a loopback interface", ifiName)
	}

	conf := &NetworkDeviceConfig{
		Clock:       timeutil.SystemClock{},
		Logger:      slogutil.NewDiscardLogger(),
		Name:        ifiName,
		ReadTimeout: time.Second,
		Family:      netutil.AddrFamilyIPv4,
	}

	dev, err := openPacketDevice(context.Background(), conf)
	require.Error(t, err)
	assert.Nil(t, dev)
	assert.ErrorContains(t, err, "loopback")
}

func TestIsOwnPacket(t *testing.T) {
	t.Parallel()

	hw := net.HardwareAddr{0x00, 0x00, 0x5E, 0x00, 0x53, 0xFF}

	testCases := []struct {
		addr net.Addr
		want assert.BoolAssertionFunc
		name string
		n    int
	}{{
		addr: &packet.Addr{HardwareAddr: hw},
		want: assert.True,
		name: "own",
		n:    ethernetHeaderLen,
	}, {
		addr: &packet.Addr{HardwareAddr: net.HardwareAddr{0x00, 0x00, 0x5E, 0x00, 0x53, 0x01}},
		want: assert.False,
		name: "other",
		n:    ethernetHeaderLen,
	}, {
		addr: &packet.Addr{HardwareAddr: net.HardwareAddr{0x00, 0x00, 0x5E, 0x00, 0x53, 0x01}},
		want: assert.True,
		name: "empty",
		n:    0,
	}, {
		addr: &packet.Addr{HardwareAddr: net.HardwareAddr{0x00, 0x00, 0x5E, 0x00, 0x53, 0x01}},
		want: assert.True,
		name: "short",
		n:    ethernetHeaderLen - 1,
	}, {
		addr: &net.UDPAddr{},
		want: assert.True,
		name: "wrong_addr_type",
		n:    ethernetHeaderLen,
	}, {
		addr: (*packet.Addr)(nil),
		want: assert.True,
		name: "typed_nil_addr",
		n:    ethernetHeaderLen,
	}}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			tc.want(t, isOwnPacket(tc.addr, tc.n, hw))
		})
	}
}

func TestPacketDevice_WritePacketData_short(t *testing.T) {
	t.Parallel()

	dev := &packetDevice{}
	err := dev.WritePacketData(make([]byte, ethernetHeaderLen-1))
	require.ErrorIs(t, err, io.ErrShortBuffer)
}

func TestPacketDevice_ReadPacketData_closed(t *testing.T) {
	t.Parallel()

	dev := &packetDevice{
		clock: timeutil.SystemClock{},
	}
	dev.closed.Store(true)

	data, ci, err := dev.ReadPacketData()
	require.ErrorIs(t, err, io.EOF)
	assert.Nil(t, data)
	assert.Equal(t, gopacket.CaptureInfo{}, ci)
}
