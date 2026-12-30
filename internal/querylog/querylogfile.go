package querylog

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/AdguardTeam/AdGuardHome/internal/aghos"
	"github.com/AdguardTeam/golibs/errors"
	"github.com/AdguardTeam/golibs/logutil/slogutil"
	"github.com/c2h5oh/datasize"
)

// flushRetryInterval limits failed automatic writes to one per interval.
const flushRetryInterval = 5 * time.Second

// errUnexpectedTail indicates that appending would corrupt an unfinished record.
const errUnexpectedTail errors.Error = "unexpected incomplete query log record"

// flushLogBuffer retries a failed batch first, then flushes the live ring.
// Only one writer can detach entries, write, or restore a batch at a time.
func (l *queryLog) flushLogBuffer(ctx context.Context) (err error) {
	l.fileFlushLock.Lock()
	defer l.fileFlushLock.Unlock()

	l.bufferLock.Lock()
	defer l.bufferLock.Unlock()

	// Drain only the batches present at entry.  Release the writer lock
	// between flushes even if new queries keep the ring full.
	drain := len(l.buffer.pending.entries) != 0 && l.buffer.RingBuffer.Len() > 0
	l.retryAt = time.Time{}
	l.flushPending = true
	for {
		l.buffer.stage()
		batch := l.buffer.pending
		l.buffer.pending = logBatch{}
		if len(batch.entries) == 0 {
			break
		}

		l.bufferLock.Unlock()
		err = l.writeBatch(ctx, &batch)
		l.bufferLock.Lock()
		if err != nil {
			l.buffer.pending = batch
			l.flushPending = false
			l.retryAt = time.Now().Add(flushRetryInterval)

			return fmt.Errorf("flushing log buffer: %w", err)
		}

		if !drain {
			break
		}

		drain = false
	}

	l.flushPending = false
	if l.shouldFlush() {
		l.scheduleFlush(ctx)
	}

	return nil
}

// writeBatch appends the batch and removes committed entries from it.
// The caller must hold fileFlushLock.
func (l *queryLog) writeBatch(ctx context.Context, batch *logBatch) (err error) {
	start := time.Now()
	b := &bytes.Buffer{}
	enc := json.NewEncoder(b)
	for _, entry := range batch.entries {
		err = enc.Encode(entry)
		if err != nil {
			return fmt.Errorf("encoding entry: %w", err)
		}
	}

	bufLen := len(batch.entries)
	size := b.Len()
	elapsed := time.Since(start)
	l.logger.DebugContext(
		ctx,
		"serialized elements via json",
		"count", bufLen,
		"elapsed", elapsed,
		"size", datasize.ByteSize(size),
		"size_per_entry", datasize.ByteSize(float64(size)/float64(bufLen)),
		"time_per_entry", elapsed/time.Duration(bufLen),
	)

	filename := l.logFile
	f, err := os.OpenFile(filename, os.O_RDWR|os.O_CREATE|os.O_APPEND, aghos.DefaultPermFile)
	if err != nil {
		return fmt.Errorf("creating file %q: %w", filename, err)
	}
	defer func() { err = errors.WithDeferred(err, f.Close()) }()

	n, err := batch.appendTo(f, b.Bytes())
	if err != nil {
		return fmt.Errorf("writing to file %q: %w", filename, err)
	}

	l.logger.DebugContext(ctx, "flushed to file", "file", filename, "size", datasize.ByteSize(n))

	return nil
}

// checkPartial permits a fresh append at a line boundary, or a retry after
// the exact prefix acknowledged by the previous write.  Check the boundary
// even on the first write after a restart.
func (b *logBatch) checkPartial(f *os.File, data []byte) (err error) {
	info, err := f.Stat()
	if err != nil {
		return err
	}

	size := info.Size()
	if size == 0 {
		b.partial = 0

		return nil
	}

	// Include the byte before the prefix so a matching suffix of a longer
	// fragment cannot be mistaken for the start of our record.
	n := min(size, int64(b.partial)+1)
	tail := make([]byte, n)
	_, err = f.ReadAt(tail, size-n)
	if err != nil {
		return err
	}

	fragment := tail[bytes.LastIndexByte(tail, '\n')+1:]
	if len(fragment) == 0 {
		b.partial = 0

		return nil
	}

	if len(fragment) != b.partial || !bytes.HasPrefix(data, fragment) {
		return errUnexpectedTail
	}

	return nil
}

// appendTo resumes a short write only if the file still ends with the
// incomplete JSON line.  Leave the batch pending if the tail has changed.
func (b *logBatch) appendTo(f *os.File, data []byte) (n int, err error) {
	err = b.checkPartial(f, data)
	if err != nil {
		return 0, err
	}

	n, err = f.Write(data[b.partial:])
	if err == nil {
		// A later close error must not replay an acknowledged write.
		*b = logBatch{}
	} else if n > 0 {
		b.recordProgress(data[:b.partial+n])
	}

	return n, err
}

// recordProgress drops complete JSON lines and remembers a partial line.
// Each call to json.Encoder.Encode emits exactly one newline.
func (b *logBatch) recordProgress(written []byte) {
	lines := bytes.Count(written, []byte{'\n'})
	b.entries = b.entries[lines:]
	b.partial = len(written) - bytes.LastIndexByte(written, '\n') - 1
}

func (l *queryLog) rotate(ctx context.Context) error {
	l.fileFlushLock.Lock()
	defer l.fileFlushLock.Unlock()

	l.bufferLock.RLock()
	partial := l.buffer.pending.partial
	l.bufferLock.RUnlock()
	if partial > 0 {
		// Finish the interrupted line before archiving the current file.
		return nil
	}

	from := l.logFile
	to := l.logFile + ".1"

	err := os.Rename(from, to)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			l.logger.DebugContext(ctx, "no log to rotate")

			return nil
		}

		return fmt.Errorf("failed to rename old file: %w", err)
	}

	l.logger.DebugContext(ctx, "renamed log file", "from", from, "to", to)

	return nil
}

func (l *queryLog) readFileFirstTimeValue(ctx context.Context) (first time.Time, err error) {
	var f *os.File
	f, err = os.Open(l.logFile)
	if err != nil {
		return time.Time{}, err
	}

	defer func() { err = errors.WithDeferred(err, f.Close()) }()

	buf := make([]byte, 512)
	var r int
	r, err = f.Read(buf)
	if err != nil {
		return time.Time{}, err
	}

	val := readJSONValue(string(buf[:r]), `"T":"`)
	t, err := time.Parse(time.RFC3339Nano, val)
	if err != nil {
		return time.Time{}, err
	}

	l.logger.DebugContext(ctx, "oldest log entry", "entry_time", val)

	return t, nil
}

func (l *queryLog) periodicRotate(ctx context.Context) {
	defer slogutil.RecoverAndLog(ctx, l.logger)

	l.checkAndRotate(ctx)

	// rotationCheckIvl is the period of time between checking the need for
	// rotating log files.  It's smaller of any available rotation interval to
	// increase time accuracy.
	//
	// See https://github.com/AdguardTeam/AdGuardHome/issues/3823.
	const rotationCheckIvl = 1 * time.Hour

	rotations := time.NewTicker(rotationCheckIvl)
	defer rotations.Stop()

	for range rotations.C {
		l.checkAndRotate(ctx)
	}
}

// checkAndRotate rotates log files if those are older than the specified
// rotation interval.
func (l *queryLog) checkAndRotate(ctx context.Context) {
	var rotationIvl time.Duration
	func() {
		l.confMu.RLock()
		defer l.confMu.RUnlock()

		rotationIvl = l.conf.RotationIvl
	}()

	oldest, err := l.readFileFirstTimeValue(ctx)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		l.logger.ErrorContext(ctx, "reading oldest record for rotation", slogutil.KeyError, err)

		return
	}

	if rotTime, now := oldest.Add(rotationIvl), time.Now(); rotTime.After(now) {
		l.logger.DebugContext(
			ctx,
			"not rotating",
			"now", now.Format(time.RFC3339),
			"rotate_time", rotTime.Format(time.RFC3339),
		)

		return
	}

	err = l.rotate(ctx)
	if err != nil {
		l.logger.ErrorContext(ctx, "rotating", slogutil.KeyError, err)

		return
	}

	l.logger.DebugContext(ctx, "rotated successfully")
}
