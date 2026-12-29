//go:build linux

package dhcpsvc

import (
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/AdguardTeam/golibs/timeutil"
	"github.com/mdlayher/packet"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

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

	dev := &packetDevice{
		closeOnce: &sync.Once{},
		closed:    &atomic.Bool{},
	}
	err := dev.WritePacketData(make([]byte, ethernetHeaderLen-1))
	require.ErrorIs(t, err, io.ErrShortBuffer)
}

func TestPacketDevice_ReadPacketData_closed(t *testing.T) {
	t.Parallel()

	dev := &packetDevice{
		clock:     timeutil.SystemClock{},
		closeOnce: &sync.Once{},
		closed:    &atomic.Bool{},
	}
	dev.closed.Store(true)

	data, ci, err := dev.ReadPacketData()
	require.ErrorIs(t, err, io.EOF)

	assert.Nil(t, data)
	assert.Zero(t, ci)
}
