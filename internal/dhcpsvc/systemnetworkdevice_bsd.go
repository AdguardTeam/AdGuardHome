//go:build darwin || freebsd || openbsd

package dhcpsvc

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/AdguardTeam/golibs/errors"
	"github.com/AdguardTeam/golibs/netutil"
	"github.com/AdguardTeam/golibs/timeutil"
	"github.com/AdguardTeam/golibs/validate"
	"github.com/gopacket/gopacket"
	"github.com/gopacket/gopacket/layers"
	"golang.org/x/sys/unix"
)

// bpfDevicePath is the path to the BPF clone device.
const bpfDevicePath = "/dev/bpf"

const (
	// bpfDeviceLimit is the number of BPF devices to try opening.
	bpfDeviceLimit = 256

	// bpfBufLen is the requested BPF buffer length in bytes.
	bpfBufLen = maxPacketLen
)

// bpfReadTimeout is the maximum duration of a single BPF read syscall.
const bpfReadTimeout = 200 * time.Millisecond

const (
	// bpfCaplenOffset is the offset of the captured length field in a BPF
	// record header.
	bpfCaplenOffset = int(unsafe.Offsetof(unix.BpfHdr{}.Caplen))

	// bpfHdrLenOffset is the offset of the header length field in a BPF record
	// header.
	bpfHdrLenOffset = int(unsafe.Offsetof(unix.BpfHdr{}.Hdrlen))

	// bpfHdrLenSize is the size of the header length field in a BPF record
	// header.
	bpfHdrLenSize = int(unsafe.Sizeof(unix.BpfHdr{}.Hdrlen))

	// bpfMinHdrLen is the minimum length of a BPF record header, including the
	// header length field.
	bpfMinHdrLen = bpfHdrLenOffset + bpfHdrLenSize
)

// errShortBPFHeader is returned when a BPF record header is truncated.
const errShortBPFHeader errors.Error = "short bpf header"

// bpfIfreq is the layout of the interface request structure passed to the
// BIOCSETIF ioctl.  Only the name field is used, and the size of the structure
// is 32 bytes on all supported BSD systems.
type bpfIfreq struct {
	name [unix.IFNAMSIZ]byte
	_    [32 - unix.IFNAMSIZ]byte
}

// Compile-time checks that the structures passed to BPF ioctls are at least as
// large as [unix.Winsize], which is used as the pointer ioctl trampoline.
var (
	_ [32 - unsafe.Sizeof(bpfIfreq{})]byte
	_ [unsafe.Sizeof(bpfIfreq{}) - 32]byte
	_ [unsafe.Sizeof(bpfIfreq{}) - unsafe.Sizeof(unix.Winsize{})]byte
	_ [unsafe.Sizeof(unix.BpfProgram{}) - unsafe.Sizeof(unix.Winsize{})]byte
	_ [unsafe.Sizeof(unix.Timeval{}) - unsafe.Sizeof(unix.Winsize{})]byte
)

// bpfConn is a BPF device connection.
type bpfConn struct {
	// file is the opened BPF device.
	file *os.File

	// mu protects fd from being closed during a syscall.
	mu *sync.RWMutex

	// closed is set when the connection is closing or closed.
	closed *atomic.Bool

	// buf is the buffer for reading BPF records.
	buf []byte

	// fd is the file descriptor of file.
	fd int
}

// openBPFConn opens and configures a BPF device bound to the interface with
// the given name.
func openBPFConn(
	ifiName string,
	family netutil.AddrFamily,
) (c *bpfConn, err error) {
	f, err := openBPFFile()
	if err != nil {
		return nil, fmt.Errorf("opening bpf device: %w", err)
	}
	defer func() {
		if err != nil {
			err = errors.WithDeferred(err, f.Close())
		}
	}()

	fd := int(f.Fd())

	var bufLen int
	bufLen, err = configureBPF(fd, ifiName, family)
	if err != nil {
		return nil, fmt.Errorf("configuring bpf: %w", err)
	}

	return &bpfConn{
		file:   f,
		mu:     &sync.RWMutex{},
		closed: &atomic.Bool{},
		buf:    make([]byte, bufLen),
		fd:     fd,
	}, nil
}

// openBPFFile opens the first available BPF device.  It tries the /dev/bpf
// clone device first, since some systems don't provide numbered devices.
func openBPFFile() (f *os.File, err error) {
	f, err = openBPFDevice(bpfDevicePath)
	if err == nil {
		return f, nil
	} else if !isBPFDeviceUnavailable(err) {
		return nil, err
	}

	var busyErr error
	if errors.Is(err, unix.EBUSY) {
		busyErr = err
	}

	for i := range bpfDeviceLimit {
		f, err = openBPFDevice(bpfDevicePath + strconv.Itoa(i))
		if err == nil {
			return f, nil
		} else if errors.Is(err, unix.EBUSY) {
			busyErr = err

			continue
		} else if errors.Is(err, unix.ENOENT) {
			// Numbered devices are sequential, so stop at the first missing
			// one.
			break
		}

		return nil, err
	}

	if busyErr != nil {
		return nil, busyErr
	}

	return nil, err
}

// openBPFDevice opens the BPF device at path.
func openBPFDevice(path string) (f *os.File, err error) {
	// #nosec G304 -- The path is a constant BPF device path.
	return os.OpenFile(path, os.O_RDWR, 0)
}

// isBPFDeviceUnavailable reports whether err means that the BPF device is busy
// or absent.
func isBPFDeviceUnavailable(err error) (ok bool) {
	return errors.Is(err, unix.EBUSY) || errors.Is(err, unix.ENOENT)
}

// configureBPF configures the BPF device with the given file descriptor and
// returns its buffer length.
func configureBPF(
	fd int,
	ifiName string,
	family netutil.AddrFamily,
) (bufLen int, err error) {
	err = unix.IoctlSetPointerInt(fd, unix.BIOCSBLEN, bpfBufLen)
	if err != nil {
		return 0, fmt.Errorf("setting buffer length: %w", err)
	}

	var bufLenU uint32
	// #nosec G103 -- The BIOCGBLEN ioctl requires passing a C structure.
	err = ioctlPtr(fd, unix.BIOCGBLEN, unsafe.Pointer(&bufLenU))
	if err != nil {
		return 0, fmt.Errorf("getting buffer length: %w", err)
	}

	bufLen = int(bufLenU)

	err = setBPFInterface(fd, ifiName)
	if err != nil {
		return 0, fmt.Errorf("setting interface: %w", err)
	}

	err = unix.IoctlSetPointerInt(fd, unix.BIOCIMMEDIATE, 1)
	if err != nil {
		return 0, fmt.Errorf("setting immediate mode: %w", err)
	}

	err = unix.IoctlSetPointerInt(fd, unix.BIOCSHDRCMPLT, 1)
	if err != nil {
		return 0, fmt.Errorf("setting header completion: %w", err)
	}

	err = unix.IoctlSetPointerInt(fd, bpfDirectionIOCTL, bpfDirectionValue)
	if err != nil {
		return 0, fmt.Errorf("setting direction: %w", err)
	}

	err = setBPFFilter(fd, family)
	if err != nil {
		return 0, fmt.Errorf("setting filter: %w", err)
	}

	err = unix.IoctlSetInt(fd, unix.BIOCFLUSH, 0)
	if err != nil {
		return 0, fmt.Errorf("flushing buffer: %w", err)
	}

	return bufLen, nil
}

// setBPFInterface binds the BPF device with the given file descriptor to the
// interface with the given name.
func setBPFInterface(fd int, ifiName string) (err error) {
	// TODO(e.burkov):  Validate this at the configuration level.
	err = validate.NoGreaterThan("interface name length", len(ifiName), unix.IFNAMSIZ-1)
	if err != nil {
		// Don't wrap the error, because it's informative enough as is.
		return err
	}

	var ifr bpfIfreq
	copy(ifr.name[:], ifiName)

	// #nosec G103 -- The BIOCSETIF ioctl requires passing a C structure.
	return ioctlPtr(fd, unix.BIOCSETIF, unsafe.Pointer(&ifr))
}

// setBPFFilter sets the BPF program that accepts DHCP packets of the given
// family on the BPF device with the given file descriptor.
func setBPFFilter(fd int, family netutil.AddrFamily) (err error) {
	raw, err := assembleEthernetFilter(family)
	if err != nil {
		return err
	}

	insns := make([]unix.BpfInsn, 0, len(raw))
	for _, ins := range raw {
		insns = append(insns, unix.BpfInsn{
			Code: ins.Op,
			Jt:   ins.Jt,
			Jf:   ins.Jf,
			K:    ins.K,
		})
	}

	prog := unix.BpfProgram{
		Len:   uint32(len(insns)),
		Insns: &insns[0],
	}

	// #nosec G103 -- The BIOCSETF ioctl requires passing a C structure.
	return ioctlPtr(fd, unix.BIOCSETF, unsafe.Pointer(&prog))
}

// ioctlPtr performs an ioctl call with the pointer argument arg on fd.  It
// uses [unix.IoctlSetWinsize] as a generic pointer ioctl wrapper, since [unix]
// doesn't export any other and direct syscalls are deprecated on darwin.  The
// kernel copies the number of bytes encoded in req, so the pointer type doesn't
// matter as long as the allocation is not smaller than [unix.Winsize].
func ioctlPtr(fd int, req uint, arg unsafe.Pointer) (err error) {
	// #nosec G103 -- The BPF ioctls require passing C structures to the
	// kernel.
	return unix.IoctlSetWinsize(fd, req, (*unix.Winsize)(arg))
}

// read reads a single BPF buffer from the device, waiting at most timeout.  It
// returns n == 0 and a nil error if the timeout expires.
func (c *bpfConn) read(buf []byte, timeout time.Duration) (n int, err error) {
	if c.closed.Load() {
		return 0, io.EOF
	}

	tv := unix.NsecToTimeval(timeout.Nanoseconds())

	c.mu.RLock()
	defer c.mu.RUnlock()

	if c.closed.Load() {
		return 0, io.EOF
	}

	// #nosec G103 -- The BIOCSRTIMEOUT ioctl requires passing a C structure.
	err = ioctlPtr(c.fd, unix.BIOCSRTIMEOUT, unsafe.Pointer(&tv))
	if err != nil {
		return 0, fmt.Errorf("setting read timeout: %w", err)
	}

	return c.readLocked(buf)
}

// readLocked reads a single BPF buffer from the device.  c.mu must be
// read-locked.
func (c *bpfConn) readLocked(buf []byte) (n int, err error) {
	for {
		n, err = unix.Read(c.fd, buf)
		if err == nil {
			if c.closed.Load() {
				return 0, io.EOF
			}

			return n, nil
		} else if errors.Is(err, unix.EINTR) {
			continue
		}

		return 0, c.readError(err)
	}
}

// readError converts a BPF read error into a more suitable one.  It returns
// nil if the error means a read timeout expired.
func (c *bpfConn) readError(err error) (converted error) {
	switch {
	case c.closed.Load() || errors.Is(err, unix.EBADF):
		return io.EOF
	case errors.Is(err, unix.EAGAIN) || errors.Is(err, unix.EWOULDBLOCK):
		return nil
	default:
		return fmt.Errorf("reading packet: %w", err)
	}
}

// write writes an Ethernet frame to the BPF device.
func (c *bpfConn) write(data []byte) (err error) {
	if c.closed.Load() {
		return net.ErrClosed
	}

	c.mu.RLock()
	defer c.mu.RUnlock()

	if c.closed.Load() {
		return net.ErrClosed
	}

	var n int
	for {
		n, err = unix.Write(c.fd, data)
		if err != nil && errors.Is(err, unix.EINTR) {
			continue
		}

		break
	}

	switch {
	case err == nil:
		if n != len(data) {
			return io.ErrShortWrite
		}

		return nil
	case c.closed.Load() || errors.Is(err, unix.EBADF):
		return net.ErrClosed
	default:
		return err
	}
}

// close closes the BPF device.
func (c *bpfConn) close() (err error) {
	if c.closed.Swap(true) {
		return nil
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	err = c.file.Close()
	if errors.Is(err, os.ErrClosed) {
		return nil
	}

	return err
}

// packetDevice is the [NetworkDevice] implementation based on BSD BPF
// devices.
type packetDevice struct {
	// clock is used for obtaining the current time.
	clock timeutil.Clock

	// multicast holds the socket memberships in the DHCPv6 multicast groups, if
	// any.  It's nil for IPv4 devices.
	multicast io.Closer

	// closeErr is the error returned by Close.
	closeErr error

	// conn is the underlying BPF device connection.
	conn *bpfConn

	// ifi is the network interface the device is bound to.
	ifi *net.Interface

	// closeOnce ensures that the device is closed only once.
	closeOnce *sync.Once

	// addrs are the IP addresses of the network interface.  They are captured
	// when the device is opened.
	addrs []netip.Addr

	// pending are the frames parsed from the last BPF read but not yet
	// returned to the caller.
	pending [][]byte

	// readTimeout is the maximum duration to wait for a packet.
	readTimeout time.Duration
}

// type check
var _ NetworkDevice = (*packetDevice)(nil)

// openPacketDevice opens a BPF device on the network interface described by
// conf.  conf must be valid.
func openPacketDevice(
	ctx context.Context,
	conf *NetworkDeviceConfig,
) (dev NetworkDevice, err error) {
	ifi, err := lookupInterface(conf.Name)
	if err != nil {
		return nil, err
	}

	conn, err := openBPFConn(ifi.Name, conf.Family)
	if err != nil {
		return nil, fmt.Errorf("interface %q: opening bpf: %w", conf.Name, err)
	}
	defer func() {
		if err != nil {
			err = errors.WithDeferred(err, conn.close())
		}
	}()

	var addrs []netip.Addr
	addrs, err = ifaceAddrs(ifi)
	if err != nil {
		return nil, fmt.Errorf("interface %q: addresses: %w", conf.Name, err)
	}

	var multicast io.Closer
	if conf.Family == netutil.AddrFamilyIPv6 {
		multicast, err = joinDHCPv6Multicast(ifi)
		if err != nil {
			return nil, fmt.Errorf("interface %q: joining multicast groups: %w", conf.Name, err)
		}
	}

	conf.Logger.DebugContext(ctx, "opened network device", keyInterface, ifi.Name)

	return &packetDevice{
		clock:       conf.Clock,
		conn:        conn,
		ifi:         ifi,
		addrs:       addrs,
		multicast:   multicast,
		readTimeout: conf.ReadTimeout,
	}, nil
}

// ReadPacketData implements the [gopacket.PacketDataSource] interface for
// *packetDevice.
func (c *packetDevice) ReadPacketData() (data []byte, ci gopacket.CaptureInfo, err error) {
	if c.conn.closed.Load() {
		return nil, gopacket.CaptureInfo{}, io.EOF
	}

	deadline := c.clock.Now().Add(c.readTimeout)

	for {
		var frame []byte
		frame, err = c.nextFrame(deadline)
		if err != nil {
			return nil, gopacket.CaptureInfo{}, err
		}

		if isOwnFrame(frame, c.ifi.HardwareAddr) {
			continue
		}

		n := len(frame)

		return slices.Clone(frame), gopacket.CaptureInfo{
			Timestamp:     c.clock.Now(),
			CaptureLength: n,
			Length:        n,
		}, nil
	}
}

// nextFrame returns the next frame from the pending frames or reads a new
// portion of frames from the device.
func (c *packetDevice) nextFrame(deadline time.Time) (frame []byte, err error) {
	for len(c.pending) == 0 {
		var frames [][]byte
		frames, err = c.readFrames(deadline)
		if err != nil {
			return nil, err
		}

		c.pending = frames
	}

	frame = c.pending[0]
	c.pending[0] = nil
	c.pending = c.pending[1:]

	return frame, nil
}

// readFrames reads and parses BPF records until at least one frame is
// received or deadline expires.
func (c *packetDevice) readFrames(deadline time.Time) (frames [][]byte, err error) {
	for {
		remaining := deadline.Sub(c.clock.Now())
		if remaining <= 0 {
			return nil, fmt.Errorf("reading packet: %w", os.ErrDeadlineExceeded)
		}

		timeout := max(min(remaining, bpfReadTimeout), time.Millisecond)

		var n int
		n, err = c.conn.read(c.conn.buf, timeout)
		if err != nil {
			return nil, err
		} else if n == 0 {
			continue
		}

		frames, err = parseBPFFrames(c.conn.buf[:n])
		if err != nil {
			return nil, fmt.Errorf("parsing bpf records: %w", err)
		} else if len(frames) > 0 {
			return frames, nil
		}
	}
}

// parseBPFFrames parses all BPF records from buf and returns the captured
// Ethernet frames.  The returned frames share memory with buf.
func parseBPFFrames(buf []byte) (frames [][]byte, err error) {
	var off int
	for off < len(buf) {
		remaining := len(buf) - off
		if remaining < bpfMinHdrLen {
			return nil, fmt.Errorf("at offset %d: %w", off, errShortBPFHeader)
		}

		record := buf[off:]
		caplenU := binary.NativeEndian.Uint32(record[bpfCaplenOffset:])
		hdrlen := int(binary.NativeEndian.Uint16(record[bpfHdrLenOffset:]))

		if hdrlen < bpfMinHdrLen || hdrlen > remaining {
			return nil, fmt.Errorf("at offset %d: invalid header length %d", off, hdrlen)
		}

		// #nosec G115 -- The difference is non-negative and bounded by the
		// buffer length.
		if caplenU > uint32(remaining-hdrlen) {
			return nil, fmt.Errorf("at offset %d: captured length %d exceeds buffer", off, caplenU)
		}

		caplen := int(caplenU)
		frameStart := off + hdrlen
		frames = append(frames, buf[frameStart:frameStart+caplen])

		off += bpfWordAlign(hdrlen + caplen)
	}

	return frames, nil
}

// bpfWordAlign rounds n up to a multiple of [unix.BPF_ALIGNMENT].
func bpfWordAlign(n int) (aligned int) {
	const align int = unix.BPF_ALIGNMENT

	return (n + align - 1) &^ (align - 1)
}

// isOwnFrame reports whether frame has the source hardware address of the
// device itself or is too short to be an Ethernet frame.
func isOwnFrame(frame []byte, hw net.HardwareAddr) (own bool) {
	if len(frame) < ethernetHeaderLen {
		return true
	}

	// TODO(e.burkov):  Consider supporting other types of MAC addresses.
	return bytes.Equal(frame[ethernetSrcMACOffset:ethernetSrcMACOffset+EUI48AddrLen], hw)
}

// Close implements the [io.Closer] interface for *packetDevice.
func (c *packetDevice) Close() (err error) {
	c.closeOnce.Do(func() {
		c.closeErr = c.close()
	})

	return c.closeErr
}

// close closes the underlying BPF connection and multicast memberships.
func (c *packetDevice) close() (err error) {
	connErr := c.conn.close()

	if c.multicast != nil {
		multicastErr := c.multicast.Close()
		if !errors.Is(multicastErr, net.ErrClosed) && !errors.Is(multicastErr, os.ErrClosed) {
			err = errors.Join(err, multicastErr)
		}
	}

	return errors.Join(connErr, err)
}

// Addresses implements the [NetworkDevice] interface for *packetDevice.  It
// may return an empty slice if the interface has no IP addresses.
func (c *packetDevice) Addresses() (ips []netip.Addr) {
	return c.addrs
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

	err = c.conn.write(data)
	if err != nil {
		if errors.Is(err, net.ErrClosed) {
			return net.ErrClosed
		}

		return fmt.Errorf("writing packet: %w", err)
	}

	return nil
}
