package dhcpsvc_test

import (
	"context"
	"io"
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/AdguardTeam/AdGuardHome/internal/dhcpsvc"
	"github.com/AdguardTeam/golibs/errors"
	"github.com/AdguardTeam/golibs/logutil/slogutil"
	"github.com/AdguardTeam/golibs/netutil"
	"github.com/AdguardTeam/golibs/testutil"
	"github.com/AdguardTeam/golibs/timeutil"
	"github.com/gopacket/gopacket"
	"github.com/gopacket/gopacket/layers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testNetworkDeviceManager is a mock implementation of the
// [dhcpsvc.NetworkDeviceManager] interface.
//
// TODO(e.burkov):  Move to aghtest.
type testNetworkDeviceManager struct {
	onOpen func(
		ctx context.Context,
		conf *dhcpsvc.NetworkDeviceConfig,
	) (nd dhcpsvc.NetworkDevice, err error)
}

// type check
var _ dhcpsvc.NetworkDeviceManager = (*testNetworkDeviceManager)(nil)

// Open implements the [dhcpsvc.NetworkDeviceManager] interface for
// *testNetworkDeviceManager.
func (ndm *testNetworkDeviceManager) Open(
	ctx context.Context,
	conf *dhcpsvc.NetworkDeviceConfig,
) (dev dhcpsvc.NetworkDevice, err error) {
	return ndm.onOpen(ctx, conf)
}

// testNetworkDevice is a mock implementation of the [dhcpsvc.NetworkDevice]
// interface.
//
// TODO(e.burkov):  Move to aghtest.
type testNetworkDevice struct {
	onReadPacketData  func() (data []byte, ci gopacket.CaptureInfo, err error)
	onClose           func() (err error)
	onAddresses       func() (ips []netip.Addr)
	onHardwareAddr    func() (hw net.HardwareAddr)
	onLinkType        func() (lt layers.LinkType)
	onWritePacketData func(data []byte) (err error)
}

// type check
var _ dhcpsvc.NetworkDevice = (*testNetworkDevice)(nil)

// ReadPacketData implements the [gopacket.PacketDataSource] interface for
// *testNetworkDevice.
func (nd *testNetworkDevice) ReadPacketData() (data []byte, ci gopacket.CaptureInfo, err error) {
	return nd.onReadPacketData()
}

// Close implements the [io.Closer] interface for *testNetworkDevice.
func (nd *testNetworkDevice) Close() (err error) {
	return nd.onClose()
}

// Addresses implements the [dhcpsvc.NetworkDevice] interface for
// *testNetworkDevice.
func (nd *testNetworkDevice) Addresses() (ips []netip.Addr) {
	return nd.onAddresses()
}

// HardwareAddr implements the [dhcpsvc.NetworkDevice] interface for
// *testNetworkDevice.
func (nd *testNetworkDevice) HardwareAddr() (hw net.HardwareAddr) {
	return nd.onHardwareAddr()
}

// WritePacketData implements the [dhcpsvc.NetworkDevice] interface for
// *testNetworkDevice.
func (nd *testNetworkDevice) WritePacketData(data []byte) (err error) {
	return nd.onWritePacketData(data)
}

// LinkType implements the [dhcpsvc.NetworkDevice] interface for
// *testNetworkDevice.
func (nd *testNetworkDevice) LinkType() (lt layers.LinkType) {
	return nd.onLinkType()
}

// newTestNetworkDevice creates a network device for testing.  It has a link
// type [layers.LinkTypeEthernet] and a hardware address [testIfaceHWAddr].
// Incoming packets are received from inCh and outgoing packets are sent to
// outCh.
func newTestNetworkDevice(
	tb testing.TB,
	addr netip.Addr,
	timeout time.Duration,
	inCh <-chan gopacket.Packet,
	outCh chan<- []byte,
	done chan struct{},
) (netDev *testNetworkDevice) {
	tb.Helper()

	onReadPacketData := func() (data []byte, ci gopacket.CaptureInfo, err error) {
		var pkt gopacket.Packet
		var ok bool
		select {
		case pkt, ok = <-inCh:
			// Go on.
		case <-time.After(timeout):
			return nil, gopacket.CaptureInfo{}, context.DeadlineExceeded
		case <-done:
			return nil, gopacket.CaptureInfo{}, net.ErrClosed
		}

		if !ok {
			return nil, gopacket.CaptureInfo{}, io.EOF
		}

		data = pkt.Data()
		ci = gopacket.CaptureInfo{
			Length:        len(data),
			CaptureLength: len(data),
		}

		return data, ci, nil
	}

	var closeOnce sync.Once

	onClose := func() (err error) {
		closeOnce.Do(func() {
			close(done)
		})

		return nil
	}

	onAddresses := func() (ips []netip.Addr) {
		return []netip.Addr{addr}
	}

	onHardwareAddr := func() (hw net.HardwareAddr) {
		return testIfaceHWAddr
	}

	onLinkType := func() (lt layers.LinkType) {
		return layers.LinkTypeEthernet
	}

	onWritePacketData := func(data []byte) (err error) {
		select {
		case outCh <- data:
			return nil
		case <-done:
			return net.ErrClosed
		}
	}

	return &testNetworkDevice{
		onReadPacketData:  onReadPacketData,
		onClose:           onClose,
		onAddresses:       onAddresses,
		onHardwareAddr:    onHardwareAddr,
		onLinkType:        onLinkType,
		onWritePacketData: onWritePacketData,
	}
}

// newTestNetworkDeviceManager creates a network device manager for testing and
// returns it.  It requires that the only device opened have [testIfaceName]
// name.  The device itself has the [layers.LinkTypeEthernet] link type and the
// [testIfaceHWAddr] hardware address.  Incoming packets are received from inCh
// and outgoing packets are sent to outCh.  doneCh is closed when the device is
// closed.  Close the inCh to signal the network device to stop reading and
// processing incoming packets.  doneCh will be closed eventually after inCh is
// closed.
func newTestNetworkDeviceManager(
	tb testing.TB,
	addr netip.Addr,
) (
	ndMgr *testNetworkDeviceManager,
	inCh chan<- gopacket.Packet,
	outCh <-chan []byte,
	doneCh <-chan struct{},
) {
	tb.Helper()

	in := make(chan gopacket.Packet)
	out := make(chan []byte, 1)
	done := make(chan struct{})

	pt := testutil.NewPanicT(tb)

	onOpen := func(
		_ context.Context,
		conf *dhcpsvc.NetworkDeviceConfig,
	) (netDev dhcpsvc.NetworkDevice, err error) {
		require.Equal(pt, testIfaceName, conf.Name)

		return newTestNetworkDevice(tb, addr, conf.ReadTimeout, in, out, done), nil
	}

	ndMgr = &testNetworkDeviceManager{
		onOpen: onOpen,
	}

	return ndMgr, in, out, done
}

// assertNoResponse asserts that no response is received on the outCh channel.
// If a response is received, it fails the test.
//
// Note, that it is only useful after the server shuts down, as it guarantees
// that no more responses will be sent.
func assertNoResponse(tb testing.TB, outCh <-chan []byte) {
	select {
	case val := <-outCh:
		assert.Failf(tb, "unexpected response received", "response: %v", val)
	default:
		// No response received, as expected.
	}
}

func TestNetworkDeviceConfig_Validate(t *testing.T) {
	t.Parallel()

	valid := &dhcpsvc.NetworkDeviceConfig{
		Clock:       timeutil.SystemClock{},
		Logger:      slogutil.NewDiscardLogger(),
		Name:        "iface0",
		ReadTimeout: time.Second,
		Family:      netutil.AddrFamilyIPv4,
	}
	require.NoError(t, valid.Validate())

	badFamily := *valid
	badFamily.Family = 0

	badTimeout := *valid
	badTimeout.ReadTimeout = 0

	badClock := *valid
	badClock.Clock = nil

	testCases := []struct {
		conf    *dhcpsvc.NetworkDeviceConfig
		wantErr error
		name    string
	}{{
		conf:    valid,
		wantErr: nil,
		name:    "valid",
	}, {
		conf:    &badFamily,
		wantErr: errors.ErrBadEnumValue,
		name:    "bad_family",
	}, {
		conf:    &badTimeout,
		wantErr: errors.ErrNotPositive,
		name:    "bad_timeout",
	}, {
		conf:    &badClock,
		wantErr: errors.ErrNoValue,
		name:    "no_clock",
	}}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			err := tc.conf.Validate()
			assert.ErrorIs(t, err, tc.wantErr)
		})
	}
}
