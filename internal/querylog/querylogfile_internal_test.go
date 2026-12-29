package querylog

import (
	"bytes"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/AdguardTeam/AdGuardHome/internal/filtering"
	"github.com/AdguardTeam/golibs/timeutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newFlushLog uses a missing parent directory so that opening the log fails
// even when tests run with elevated privileges.
func newFlushLog(t *testing.T, size uint) (l *queryLog) {
	t.Helper()

	l, err := newQueryLog(Config{
		Logger:      testLogger,
		BaseDir:     filepath.Join(t.TempDir(), "missing"),
		Enabled:     true,
		FileEnabled: true,
		RotationIvl: timeutil.Day,
		MemSize:     size,
	})
	require.NoError(t, err)

	return l
}

func pushLogEntry(l *queryLog, host string, ts int64) {
	l.buffer.Push(&logEntry{
		Time:  time.Unix(ts, 0).UTC(),
		QHost: host,
		IP:    net.IPv4(192, 0, 2, 1),
	})
}

func readLogHosts(t *testing.T, path string) (hosts []string) {
	t.Helper()

	data, err := os.ReadFile(path)
	require.NoError(t, err)
	for line := range bytes.Lines(data) {
		var e logEntry
		require.NoError(t, json.Unmarshal(line, &e))
		hosts = append(hosts, e.QHost)
	}

	return hosts
}

func TestQueryLog_flushLogBuffer_recovery(t *testing.T) {
	ctx := t.Context()
	l := newFlushLog(t, 2)
	pushLogEntry(l, "first.example", 1)
	pushLogEntry(l, "second.example", 2)
	require.ErrorIs(t, l.flushLogBuffer(ctx), os.ErrNotExist)
	pushLogEntry(l, "third.example", 3)
	require.ErrorIs(t, l.flushLogBuffer(ctx), os.ErrNotExist)

	entries, _ := l.search(ctx, &searchParams{limit: 5})
	require.Len(t, entries, 3)
	assert.Equal(t, "third.example", entries[0].QHost)
	assert.Equal(t, "second.example", entries[1].QHost)
	assert.Equal(t, "first.example", entries[2].QHost)

	require.NoError(t, os.Mkdir(l.conf.BaseDir, 0o700))
	require.NoError(t, l.Shutdown(ctx))
	require.NoError(t, l.flushLogBuffer(ctx))
	want := []string{"first.example", "second.example", "third.example"}
	assert.Equal(t, want, readLogHosts(t, l.logFile))
	assert.Zero(t, l.buffer.Len())
}

func TestQueryLog_flushLogBuffer_clear(t *testing.T) {
	ctx := t.Context()
	l := newFlushLog(t, 2)
	pushLogEntry(l, "discard.example", 1)
	require.ErrorIs(t, l.flushLogBuffer(ctx), os.ErrNotExist)
	l.clear(ctx)
	require.NoError(t, os.Mkdir(l.conf.BaseDir, 0o700))
	require.NoError(t, l.flushLogBuffer(ctx))
	assert.NoFileExists(t, l.logFile)
}

func TestQueryLog_flushLogBuffer_fileOnly(t *testing.T) {
	ctx := t.Context()
	l := newFlushLog(t, 0)
	pushLogEntry(l, "file.example", 1)
	require.ErrorIs(t, l.flushLogBuffer(ctx), os.ErrNotExist)
	entries, _ := l.search(ctx, &searchParams{limit: 1})
	assert.Empty(t, entries)

	require.NoError(t, os.Mkdir(l.conf.BaseDir, 0o700))
	require.NoError(t, l.Shutdown(ctx))
	assert.Equal(t, []string{"file.example"}, readLogHosts(t, l.logFile))
}

func TestQueryLog_flushLogBuffer_automatic(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newFlushLog(t, 2)
		add := func(host string) {
			addTestEntry(l, host, testAnswerIPv4, testClientIPv4, filtering.Rewritten)
		}

		// Hold the writer back until the first entry of the next batch
		// arrives.  It must not overwrite the first entry of this batch.
		l.fileFlushLock.Lock()
		add("one.example")
		add("two.example")
		add("three.example")
		l.fileFlushLock.Unlock()
		synctest.Wait()
		assert.False(t, l.flushPending)
		assert.Equal(t, uint(3), l.buffer.Len())

		require.NoError(t, os.Mkdir(l.conf.BaseDir, 0o700))
		add("four.example")
		synctest.Wait()
		assert.NoFileExists(t, l.logFile)
		assert.Equal(t, uint(4), l.buffer.Len())

		// The live ring remains bounded during an outage.  Its oldest
		// entry rolls off, but the failed batch stays intact.
		time.Sleep(flushRetryInterval)
		add("five.example")
		synctest.Wait()
		want := []string{"one.example", "two.example", "four.example", "five.example"}
		assert.Equal(t, want, readLogHosts(t, l.logFile))
		assert.False(t, l.flushPending)
		assert.Zero(t, l.buffer.Len())
	})
}

func TestQueryLog_flushLogBuffer_busyWriter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newFlushLog(t, 2)
		ctx := t.Context()
		require.NoError(t, os.Mkdir(l.conf.BaseDir, 0o700))
		hosts := []string{
			"one.example", "two.example", "three.example",
			"four.example", "five.example", "six.example",
		}

		// The writer cannot drain the pending batch before the next
		// full ring is displaced.  Add must still return immediately.
		l.fileFlushLock.Lock()
		for _, host := range hosts {
			addTestEntry(l, host, testAnswerIPv4, testClientIPv4, filtering.Rewritten)
		}
		l.fileFlushLock.Unlock()
		synctest.Wait()

		require.NoError(t, l.Shutdown(ctx))
		assert.Equal(t, hosts, readLogHosts(t, l.logFile))
		assert.Zero(t, l.buffer.Len())
	})
}

func TestQueryLog_flushLogBuffer_overflow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newFlushLog(t, 2)
		ctx := t.Context()
		l.fileFlushLock.Lock()
		for _, host := range []string{"a", "b", "c", "d", "e", "f", "g"} {
			addTestEntry(l, host, testAnswerIPv4, testClientIPv4, filtering.Rewritten)
		}
		l.fileFlushLock.Unlock()
		synctest.Wait()

		// Once the extra batch fills, only the live ring rolls over.
		// The missing directory keeps both older batches in memory.
		require.Equal(t, uint(6), l.buffer.Len())
		var hosts []string
		l.buffer.ReverseRange(func(e *logEntry) (cont bool) {
			hosts = append(hosts, e.QHost)

			return true
		})
		assert.Equal(t, []string{"g", "f", "d", "c", "b", "a"}, hosts)

		entries, total := l.searchMemory(ctx, &searchParams{limit: 3}, clientCache{})
		assert.Equal(t, len(hosts), total)
		require.Len(t, entries, 3)
		assert.Equal(t, "d", entries[2].QHost)

		l.clear(ctx)
		assert.Zero(t, l.buffer.Len())
	})
}

func TestQueryLog_flushLogBuffer_partial(t *testing.T) {
	for _, mode := range []string{"line_boundary", "prefix", "mid_line", "replaced"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			l := newFlushLog(t, 2)
			require.NoError(t, os.Mkdir(l.conf.BaseDir, 0o700))
			pushLogEntry(l, "first.example", 1)
			pushLogEntry(l, "second.example", 2)
			l.buffer.stage()
			batch := &l.buffer.pending
			buf := &bytes.Buffer{}
			enc := json.NewEncoder(buf)
			require.NoError(t, enc.Encode(batch.entries[0]))
			n := buf.Len()
			require.NoError(t, enc.Encode(batch.entries[1]))
			switch mode {
			case "prefix":
				n += 2
			case "mid_line", "replaced":
				n = buf.Len() - 3
			}

			// Simulate the prefix acknowledged by a short file write.
			written := buf.Bytes()[:n]
			require.NoError(t, os.WriteFile(l.logFile, written, 0o600))
			batch.recordProgress(written)
			require.Len(t, batch.entries, 1)
			want := []string{"first.example", "second.example"}
			switch mode {
			case "replaced":
				require.NoError(t, os.Rename(l.logFile, l.logFile+".old"))
				want = want[1:]
			case "mid_line":
				require.NoError(t, l.rotate(ctx))
				assert.NoFileExists(t, l.logFile+".1")
				entries, _ := l.search(ctx, &searchParams{limit: 5})
				require.Len(t, entries, 2)
				assert.Equal(t, "second.example", entries[0].QHost)
				assert.Equal(t, "first.example", entries[1].QHost)
			}

			if mode != "replaced" {
				// The pending cursor must not hide the last complete line.
				params := &searchParams{limit: 1, maxFileScanEntries: 1}
				page, cursor := l.search(ctx, params)
				require.Len(t, page, 1)
				assert.Equal(t, "second.example", page[0].QHost)
				params.olderThan = cursor
				page, _ = l.search(ctx, params)
				require.Len(t, page, 1)
				assert.Equal(t, "first.example", page[0].QHost)
			}

			require.NoError(t, l.flushLogBuffer(ctx))
			require.NoError(t, l.flushLogBuffer(ctx))
			assert.Equal(t, want, readLogHosts(t, l.logFile))
		})
	}
}

func TestQueryLog_flushLogBuffer_unexpectedTail(t *testing.T) {
	for _, mode := range []string{"truncated", "changed", "misaligned", "reopened"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			l := newFlushLog(t, 2)
			require.NoError(t, os.Mkdir(l.conf.BaseDir, 0o700))
			pushLogEntry(l, "first.example", 1)
			require.NoError(t, l.flushLogBuffer(ctx))
			complete, err := os.ReadFile(l.logFile)
			require.NoError(t, err)

			pushLogEntry(l, "second.example", 2)
			l.buffer.stage()
			batch := &l.buffer.pending
			line, err := json.Marshal(batch.entries[0])
			require.NoError(t, err)
			prefix := line[:len(line)/2]
			batch.recordProgress(prefix)

			switch mode {
			case "truncated":
				prefix = prefix[:len(prefix)-1]
			case "changed":
				prefix[len(prefix)-1] = 'X'
			case "misaligned":
				// The suffix matches, but does not start on a line boundary.
				prefix = append([]byte{'X'}, prefix...)
			case "reopened":
				// A new writer has no record of the previous partial write.
				batch.partial = 0
			}

			broken := append(complete, prefix...)
			require.NoError(t, os.WriteFile(l.logFile, broken, 0o600))
			for range 2 {
				require.ErrorIs(t, l.flushLogBuffer(ctx), errUnexpectedTail)
				got, readErr := os.ReadFile(l.logFile)
				require.NoError(t, readErr)
				assert.Equal(t, broken, got)
				assert.Equal(t, uint(1), l.buffer.Len())
			}

			// A repair that restores the line boundary permits a full retry.
			require.NoError(t, os.Truncate(l.logFile, int64(len(complete))))
			require.NoError(t, l.flushLogBuffer(ctx))
			assert.Equal(t, []string{"first.example", "second.example"}, readLogHosts(t, l.logFile))
			assert.Zero(t, l.buffer.Len())
		})
	}
}

func TestQueryLog_search_flush(t *testing.T) {
	ctx := t.Context()
	l := newFlushLog(t, 2)
	require.NoError(t, os.Mkdir(l.conf.BaseDir, 0o700))
	pushLogEntry(l, "first.example", 1)
	require.NoError(t, l.flushLogBuffer(ctx))
	pushLogEntry(l, "second.example", 2)

	params := &searchParams{limit: 2}
	cache := clientCache{}
	memory, _, r := l.searchMemoryAndSeek(ctx, params, cache)
	require.NotNil(t, r)
	defer func() { require.NoError(t, r.Close()) }()
	require.Len(t, memory, 1)
	assert.Equal(t, "second.example", memory[0].QHost)

	// Complete a flush before the first disk read.  The new line was
	// already returned from memory and must not displace the older one.
	require.NoError(t, l.flushLogBuffer(ctx))
	disk, _, _ := l.readEntries(ctx, r, params, cache, 1)
	require.Len(t, disk, 1)
	assert.Equal(t, "first.example", disk[0].QHost)
}
