package querylog

import (
	"slices"

	"github.com/AdguardTeam/golibs/container"
)

// logBuffer keeps one pending batch and a live ring.  While a writer is
// busy, the next batch can grow by at most one ring's worth of entries.
type logBuffer struct {
	*container.RingBuffer[*logEntry]

	// spill holds entries displaced from the live ring, oldest first.
	spill []*logEntry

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

// push saves the entry about to be overwritten during a slow flush.  Don't
// block DNS requests or grow the buffer indefinitely if writes stall.
func (b *logBuffer) push(entry *logEntry, writing bool) {
	if writing && b.RingBuffer.Len() == b.size && uint(len(b.spill)) < b.size {
		b.spill = append(b.spill, b.RingBuffer.Current())
	}

	b.RingBuffer.Push(entry)
}

// Len returns the number of searchable entries.
func (b *logBuffer) Len() (n uint) {
	return b.RingBuffer.Len() + uint(len(b.spill)) + uint(len(b.pending.entries))
}

// Clear discards both live and failed entries.
func (b *logBuffer) Clear() {
	b.RingBuffer.Clear()
	b.spill = nil
	b.pending = logBatch{}
}

// ReverseRange visits the live ring first, then any older failed entries.
func (b *logBuffer) ReverseRange(visit func(*logEntry) bool) {
	if len(b.spill) == 0 && len(b.pending.entries) == 0 {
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

	for _, entries := range [][]*logEntry{b.spill, b.pending.entries} {
		for _, e := range slices.Backward(entries) {
			if !visit(e) {
				return
			}
		}
	}
}

// stage protects the oldest batch from being overwritten before the writer
// starts.  Only copy pointers, since log entries are immutable.
func (b *logBuffer) stage() {
	if len(b.pending.entries) != 0 || b.RingBuffer.Len() == 0 {
		return
	}

	b.pending.entries = slices.Grow(b.spill, int(b.RingBuffer.Len()))
	b.spill = nil
	b.RingBuffer.Range(func(e *logEntry) (cont bool) {
		b.pending.entries = append(b.pending.entries, e)

		return true
	})
	b.RingBuffer.Clear()
}
