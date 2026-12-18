package querylog

import (
	"slices"

	"github.com/AdguardTeam/golibs/container"
)

// logBuffer keeps at most one pending batch in addition to the live ring.
// New arrivals can overwrite older entries in the ring during a prolonged
// outage, but never overwrite a failed batch.
type logBuffer struct {
	*container.RingBuffer[*logEntry]

	pending logBatch
	size    uint
}

// logBatch contains immutable entries in chronological order.  After a short
// write, partial is the number of bytes of the first remaining entry already
// appended to the file.
type logBatch struct {
	entries []*logEntry
	partial int
}

// Len returns the number of searchable entries.
func (b *logBuffer) Len() (n uint) {
	return b.RingBuffer.Len() + uint(len(b.pending.entries))
}

// Clear discards both live and failed entries.
func (b *logBuffer) Clear() {
	b.RingBuffer.Clear()
	b.pending = logBatch{}
}

// ReverseRange visits the live ring first, then any older failed entries.
func (b *logBuffer) ReverseRange(visit func(*logEntry) bool) {
	if len(b.pending.entries) == 0 {
		b.RingBuffer.ReverseRange(visit)

		return
	}

	more := true
	b.RingBuffer.ReverseRange(func(e *logEntry) (cont bool) {
		more = visit(e)

		return more
	})

	if !more {
		return
	}

	for _, e := range slices.Backward(b.pending.entries) {
		if !visit(e) {
			return
		}
	}
}

// stage protects the oldest batch from being overwritten before the writer
// starts.  Only copy pointers, since log entries are immutable.
func (b *logBuffer) stage() {
	if len(b.pending.entries) != 0 || b.RingBuffer.Len() == 0 {
		return
	}

	b.pending.entries = make([]*logEntry, 0, b.RingBuffer.Len())
	b.RingBuffer.Range(func(e *logEntry) (cont bool) {
		b.pending.entries = append(b.pending.entries, e)

		return true
	})
	b.RingBuffer.Clear()
}
