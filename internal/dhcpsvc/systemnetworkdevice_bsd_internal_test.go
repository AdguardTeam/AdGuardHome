//go:build darwin || freebsd || openbsd

package dhcpsvc

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AdguardTeam/golibs/errors"
	"github.com/AdguardTeam/golibs/testutil/faketime"
	"github.com/AdguardTeam/golibs/timeutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

// makeBPFRecord returns a BPF record containing frame with the given header
// length.
func makeBPFRecord(tb testing.TB, frame []byte, hdrLen int) (rec []byte) {
	tb.Helper()

	hdr := unix.BpfHdr{
		Caplen:  uint32(len(frame)),
		Datalen: uint32(len(frame)),
		Hdrlen:  uint16(hdrLen),
	}

	var hdrBuf bytes.Buffer
	require.NoError(tb, binary.Write(&hdrBuf, binary.NativeEndian, &hdr))

	hdrBytes := hdrBuf.Bytes()
	require.LessOrEqual(tb, len(hdrBytes), hdrLen)

	rec = make([]byte, bpfWordAlign(hdrLen+len(frame)))
	copy(rec, hdrBytes)
	copy(rec[hdrLen:], frame)

	return rec
}

func TestIsOwnFrame(t *testing.T) {
	t.Parallel()

	hw := net.HardwareAddr{0x00, 0x00, 0x5E, 0x00, 0x53, 0xFF}

	frame := make([]byte, ethernetHeaderLen)
	copy(frame[ethernetSrcMACOffset:], hw)

	testCases := []struct {
		want  assert.BoolAssertionFunc
		name  string
		frame []byte
	}{{
		want:  assert.True,
		name:  "own",
		frame: frame,
	}, {
		want:  assert.False,
		name:  "other",
		frame: make([]byte, ethernetHeaderLen),
	}, {
		want:  assert.True,
		name:  "short",
		frame: frame[:ethernetHeaderLen-1],
	}}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			tc.want(t, isOwnFrame(tc.frame, hw))
		})
	}
}

func TestPacketDevice_WritePacketData_short(t *testing.T) {
	t.Parallel()

	dev := &packetDevice{
		closeOnce: &sync.Once{},
	}
	err := dev.WritePacketData(make([]byte, ethernetHeaderLen-1))
	require.ErrorIs(t, err, io.ErrShortBuffer)
}

func TestParseBPFFrames(t *testing.T) {
	t.Parallel()

	hdrLen := binary.Size(unix.BpfHdr{})

	frame := []byte{
		0, 1, 2, 3, 4, 5, 6,
		7, 8, 9, 10, 11, 12, 13,
		14, 15, 16, 17, 18, 19, 20,
		21, 22, 23, 24, 25, 26, 27,
	}
	frame1 := frame[:len(frame)/2]
	frame2 := frame[len(frame)/2:]

	rec1 := makeBPFRecord(t, frame1, hdrLen)
	rec2 := makeBPFRecord(t, frame2, hdrLen+2)

	unpadded := rec1[:hdrLen+len(frame1)]

	badHdrLen := makeBPFRecord(t, frame1, hdrLen)
	binary.NativeEndian.PutUint16(badHdrLen[bpfHdrLenOffset:], uint16(bpfMinHdrLen-1))

	badCapLen := makeBPFRecord(t, frame1, hdrLen)
	binary.NativeEndian.PutUint32(badCapLen[bpfCaplenOffset:], uint32(len(badCapLen)+1))

	testCases := []struct {
		wantErrIs error
		name      string
		in        []byte
		want      [][]byte
	}{{
		in:        []byte{},
		name:      "empty",
		want:      nil,
		wantErrIs: nil,
	}, {
		in:        rec1,
		name:      "single",
		want:      [][]byte{frame1},
		wantErrIs: nil,
	}, {
		in:        unpadded,
		name:      "single_unpadded",
		want:      [][]byte{frame1},
		wantErrIs: nil,
	}, {
		in:        slices.Concat(rec1, rec2),
		name:      "multiple",
		want:      [][]byte{frame1, frame2},
		wantErrIs: nil,
	}, {
		in:        []byte{1, 2, 3},
		name:      "short_header",
		want:      nil,
		wantErrIs: errors.ErrOutOfRange,
	}, {
		in:        badHdrLen,
		name:      "bad_header_length",
		want:      nil,
		wantErrIs: errors.ErrOutOfRange,
	}, {
		in:        badCapLen,
		name:      "bad_captured_length",
		want:      nil,
		wantErrIs: errors.ErrOutOfRange,
	}}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			frames, err := parseBPFFrames(tc.in)
			require.ErrorIs(t, err, tc.wantErrIs)

			assert.Equal(t, tc.want, frames)
		})
	}
}

func TestPacketDevice_ReadPacketData_closed(t *testing.T) {
	t.Parallel()

	conn := &bpfConn{
		closed: &atomic.Bool{},
	}
	conn.closed.Store(true)

	dev := &packetDevice{
		clock:       timeutil.SystemClock{},
		closeOnce:   &sync.Once{},
		conn:        conn,
		ifi:         &net.Interface{},
		pending:     [][]byte{{1}},
		readTimeout: testTimeout,
	}

	data, ci, err := dev.ReadPacketData()
	require.ErrorIs(t, err, io.EOF)

	assert.Nil(t, data)
	assert.Zero(t, ci)
}

func TestPacketDevice_ReadPacketData_pending(t *testing.T) {
	t.Parallel()

	frame1 := []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13}
	frame2 := []byte{14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27}

	dev := &packetDevice{
		clock: timeutil.SystemClock{},
		conn: &bpfConn{
			closed: &atomic.Bool{},
		},
		closeOnce: &sync.Once{},
		ifi: &net.Interface{
			HardwareAddr: net.HardwareAddr{0x00, 0x00, 0x5E, 0x00, 0x53, 0xFF},
		},
		pending:     [][]byte{frame1, frame2},
		readTimeout: testTimeout,
	}

	require.True(t, t.Run("first_frame", func(t *testing.T) {
		data, ci, err := dev.ReadPacketData()
		require.NoError(t, err)

		assert.Equal(t, frame1, data)
		assert.Equal(t, len(frame1), ci.CaptureLength)
		assert.Equal(t, len(frame1), ci.Length)
	}))

	require.True(t, t.Run("second_frame", func(t *testing.T) {
		data, ci, err := dev.ReadPacketData()
		require.NoError(t, err)

		assert.Equal(t, frame2, data)
		assert.Equal(t, len(frame2), ci.CaptureLength)
		assert.Equal(t, len(frame2), ci.Length)
	}))
}

func TestPacketDevice_readFrames_timeout(t *testing.T) {
	t.Parallel()

	now := time.Now()
	clock := &faketime.Clock{
		OnNow: func() (n time.Time) {
			return now.Add(testTimeout)
		},
	}

	dev := &packetDevice{
		clock:     clock,
		closeOnce: &sync.Once{},
	}

	_, err := dev.readFrames(now)

	var netErr net.Error
	require.ErrorAs(t, err, &netErr)
	assert.True(t, netErr.Timeout())
}
