//go:build linux

package dhcpsvc

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/AdguardTeam/golibs/errors"
	"github.com/AdguardTeam/golibs/logutil/slogutil"
	"github.com/AdguardTeam/golibs/netutil"
	"github.com/AdguardTeam/golibs/timeutil"
	"github.com/gopacket/gopacket"
	"github.com/gopacket/gopacket/layers"
	"github.com/mdlayher/packet"
	"golang.org/x/sys/unix"
)

// ethernetProtocolAll is the protocol value that requests all Ethernet
// protocols.  [packet.Listen] expects it in host byte order.
const ethernetProtocolAll = unix.ETH_P_ALL

// packetDevice is the [NetworkDevice] implementation based on Linux packet
// sockets.
type packetDevice struct {
	// clock is used for obtaining the current time.
	clock timeutil.Clock

	// multicast holds the socket memberships in the DHCPv6 multicast groups,
	// if any.  It's nil for IPv4 devices.
	multicast io.Closer

	// closeErr is the error returned by Close.
	closeErr error

	// conn is the underlying packet socket.
	conn *packet.Conn

	// ifi is the network interface the device is bound to.
	ifi *net.Interface

	// closeOnce ensures that the device is closed only once.
	closeOnce *sync.Once

	// closed is set when the device is closing or closed.
	closed *atomic.Bool

	// addrs are the IP addresses of the network interface.  They are captured
	// when the device is opened.
	addrs []netip.Addr

	// buf is the buffer for reading packets.
	buf []byte

	// readTimeout is the maximum duration to wait for a packet.
	readTimeout time.Duration
}

// type check
var _ NetworkDevice = (*packetDevice)(nil)

// openPacketDevice opens a raw packet socket on the network interface
// described by conf.  conf must be valid.
func openPacketDevice(
	ctx context.Context,
	conf *NetworkDeviceConfig,
) (dev NetworkDevice, err error) {
	ifi, err := lookupInterface(conf.Name)
	if err != nil {
		return nil, err
	}

	conn, multicast, err := listenPacket(ctx, conf, ifi)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			err = errors.WithDeferred(err, closePacket(conn, multicast))
		}
	}()

	var addrs []netip.Addr
	addrs, err = ifaceAddrs(ifi)
	if err != nil {
		return nil, fmt.Errorf("interface %q: addresses: %w", conf.Name, err)
	}

	conf.Logger.DebugContext(ctx, "opened network device", keyInterface, ifi.Name)

	return &packetDevice{
		clock:       conf.Clock,
		multicast:   multicast,
		conn:        conn,
		ifi:         ifi,
		closeOnce:   &sync.Once{},
		closed:      &atomic.Bool{},
		addrs:       addrs,
		buf:         make([]byte, maxPacketLen),
		readTimeout: conf.ReadTimeout,
	}, nil
}

// listenPacket opens and configures a raw packet socket for ifi and conf.
func listenPacket(
	ctx context.Context,
	conf *NetworkDeviceConfig,
	ifi *net.Interface,
) (conn *packet.Conn, multicast io.Closer, err error) {
	filter, err := assembleEthernetFilter(conf.Family)
	if err != nil {
		// Don't wrap the error since it's informative enough as is.
		return nil, nil, err
	}

	conn, err = packet.Listen(ifi, packet.Raw, ethernetProtocolAll, &packet.Config{
		Filter: filter,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("listening on interface %q: %w", conf.Name, err)
	}
	defer func() {
		if err != nil {
			err = errors.WithDeferred(err, conn.Close())
		}
	}()

	ignoreErr := ignoreOutgoing(conn)
	if ignoreErr != nil {
		conf.Logger.DebugContext(ctx, "setting ignore outgoing", slogutil.KeyError, ignoreErr)
	}

	if conf.Family == netutil.AddrFamilyIPv6 {
		multicast, err = joinDHCPv6Multicast(ifi)
		if err != nil {
			return nil, nil, fmt.Errorf("interface %q: joining multicast: %w", conf.Name, err)
		}
	}

	return conn, multicast, nil
}

// closePacket closes conn and multicast and joins their errors, ignoring
// already-closed errors.  multicast may be nil.
func closePacket(conn *packet.Conn, multicast io.Closer) (err error) {
	connErr := conn.Close()
	if errors.Is(connErr, net.ErrClosed) || errors.Is(connErr, fs.ErrClosed) {
		connErr = nil
	}

	var multicastErr error
	if multicast != nil {
		multicastErr = multicast.Close()
		if errors.Is(multicastErr, net.ErrClosed) || errors.Is(multicastErr, fs.ErrClosed) {
			multicastErr = nil
		}
	}

	return errors.Join(connErr, multicastErr)
}

// ignoreOutgoing asks the kernel to not deliver outgoing packets to conn.  It
// is best-effort, since the corresponding socket option is only available on
// Linux 4.20 and later.
func ignoreOutgoing(conn *packet.Conn) (err error) {
	rawConn, err := conn.SyscallConn()
	if err != nil {
		return fmt.Errorf("getting syscall conn: %w", err)
	}

	var setErr error
	err = rawConn.Control(func(fd uintptr) {
		setErr = unix.SetsockoptInt(int(fd), unix.SOL_PACKET, unix.PACKET_IGNORE_OUTGOING, 1)
	})
	if err != nil {
		return fmt.Errorf("controlling socket: %w", err)
	} else if setErr != nil {
		return fmt.Errorf("setting option: %w", setErr)
	}

	return nil
}

// ReadPacketData implements the [gopacket.PacketDataSource] interface for
// *packetDevice.
func (c *packetDevice) ReadPacketData() (data []byte, ci gopacket.CaptureInfo, err error) {
	if c.closed.Load() {
		return nil, gopacket.CaptureInfo{}, io.EOF
	}

	var n int
	n, err = c.readPacket(c.buf)
	if err != nil {
		return nil, gopacket.CaptureInfo{}, err
	}

	return slices.Clone(c.buf[:n]), gopacket.CaptureInfo{
		Timestamp:     c.clock.Now(),
		CaptureLength: n,
		Length:        n,
	}, nil
}

// readPacket reads the next incoming packet into buf, skipping the device's
// own outgoing frames.  It returns the number of bytes read.
func (c *packetDevice) readPacket(buf []byte) (n int, err error) {
	deadline := c.clock.Now().Add(c.readTimeout)

	err = c.setReadDeadline(deadline)
	if err != nil {
		return 0, err
	}

	for {
		var addr net.Addr
		n, addr, err = c.readFrom(buf)
		if err != nil {
			return 0, err
		} else if isOwnPacket(addr, n, c.ifi.HardwareAddr) {
			continue
		}

		return n, nil
	}
}

// setReadDeadline sets the read deadline on the packet socket unless the
// device is closed.
func (c *packetDevice) setReadDeadline(deadline time.Time) (err error) {
	if c.closed.Load() {
		return io.EOF
	}

	err = c.conn.SetReadDeadline(deadline)
	if err != nil {
		return c.readError(fmt.Errorf("setting read deadline: %w", err))
	}

	return nil
}

// readFrom reads a single packet from the packet socket unless the device is
// closed.
func (c *packetDevice) readFrom(buf []byte) (n int, addr net.Addr, err error) {
	if c.closed.Load() {
		return 0, nil, io.EOF
	}

	n, addr, err = c.conn.ReadFrom(buf)
	if err != nil {
		return 0, nil, c.readError(fmt.Errorf("reading packet: %w", err))
	} else if c.closed.Load() {
		return 0, nil, io.EOF
	}

	return n, addr, nil
}

// readError converts errors caused by closing the device into [io.EOF].  It
// returns the error as is otherwise.
func (c *packetDevice) readError(err error) (converted error) {
	switch {
	case
		c.closed.Load(),
		errors.Is(err, net.ErrClosed),
		errors.Is(err, fs.ErrClosed):
		return io.EOF
	default:
		return err
	}
}

// isOwnPacket reports whether addr and n describe a packet sent by the device
// itself or a malformed packet.
func isOwnPacket(addr net.Addr, n int, hw net.HardwareAddr) (own bool) {
	pktAddr, ok := addr.(*packet.Addr)

	return !ok || pktAddr == nil || n < ethernetHeaderLen || slices.Equal(pktAddr.HardwareAddr, hw)
}

// Close implements the [io.Closer] interface for *packetDevice.
func (c *packetDevice) Close() (err error) {
	c.closed.Store(true)
	c.closeOnce.Do(func() {
		c.closeErr = c.close()
	})

	return c.closeErr
}

// close closes the underlying packet socket and multicast memberships.
func (c *packetDevice) close() (err error) {
	return closePacket(c.conn, c.multicast)
}

// Addresses implements the [NetworkDevice] interface for *packetDevice.  It
// may return an empty slice if the interface has no IP addresses.
func (c *packetDevice) Addresses() (ips []netip.Addr) {
	return slices.Clone(c.addrs)
}

// HardwareAddr implements the [NetworkDevice] interface for *packetDevice.
func (c *packetDevice) HardwareAddr() (hw net.HardwareAddr) {
	return c.ifi.HardwareAddr
}

// LinkType implements the [NetworkDevice] interface for *packetDevice.
func (c *packetDevice) LinkType() (lt layers.LinkType) {
	return layers.LinkTypeEthernet
}

// WritePacketData implements the [NetworkDevice] interface for *packetDevice.
func (c *packetDevice) WritePacketData(data []byte) (err error) {
	if len(data) < ethernetHeaderLen {
		return fmt.Errorf("frame length %d: %w", len(data), io.ErrShortBuffer)
	}

	dst := net.HardwareAddr(data[:EUI48AddrLen])

	_, err = c.conn.WriteTo(data, &packet.Addr{HardwareAddr: dst})
	if err != nil {
		if c.closed.Load() || errors.Is(err, net.ErrClosed) || errors.Is(err, fs.ErrClosed) {
			return net.ErrClosed
		}

		return fmt.Errorf("writing packet: %w", err)
	}

	return nil
}
