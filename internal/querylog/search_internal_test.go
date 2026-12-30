package querylog

import (
	"net"
	"os"
	"testing"
	"time"

	"github.com/AdguardTeam/AdGuardHome/internal/aghnet"
	"github.com/AdguardTeam/golibs/testutil"
	"github.com/AdguardTeam/golibs/timeutil"
	"github.com/miekg/dns"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestQueryLog_Search_findClient(t *testing.T) {
	const knownClientID = "client-1"
	const knownClientName = "Known Client 1"
	const unknownClientID = "client-2"

	knownClient := &Client{
		Name: knownClientName,
	}

	findClientCalls := 0
	findClient := func(ids []string) (c *Client, _ error) {
		defer func() { findClientCalls++ }()

		if len(ids) == 0 {
			return nil, nil
		}

		if ids[0] == knownClientID {
			return knownClient, nil
		}

		return nil, nil
	}

	l, err := newQueryLog(Config{
		Logger:            testLogger,
		FindClient:        findClient,
		BaseDir:           t.TempDir(),
		RotationIvl:       timeutil.Day,
		MemSize:           100,
		Enabled:           true,
		FileEnabled:       true,
		AnonymizeClientIP: false,
	})
	require.NoError(t, err)

	ctx := testutil.ContextWithTimeout(t, testTimeout)
	testutil.CleanupAndRequireSuccess(t, func() (err error) {
		return l.Shutdown(ctx)
	})

	q := &dns.Msg{
		Question: []dns.Question{{
			Name: "example.com",
		}},
	}

	l.Add(&AddParams{
		Question: q,
		ClientID: knownClientID,
		ClientIP: net.IP{1, 2, 3, 4},
	})

	// Add the same thing again to test the cache.
	l.Add(&AddParams{
		Question: q,
		ClientID: knownClientID,
		ClientIP: net.IP{1, 2, 3, 4},
	})

	l.Add(&AddParams{
		Question: q,
		ClientID: unknownClientID,
		ClientIP: net.IP{1, 2, 3, 5},
	})

	sp := &searchParams{
		// Add some time to the "current" one to protect against
		// low-resolution timers on some Windows machines.
		//
		// TODO(a.garipov): Use some kind of timeSource interface
		// instead of relying on time.Now() in tests.
		olderThan: time.Now().Add(10 * time.Second),
		limit:     3,
	}
	entries, _ := l.search(ctx, sp)
	assert.Equal(t, 2, findClientCalls)

	require.Len(t, entries, 3)

	assert.Nil(t, entries[0].client)

	gotClient := entries[2].client
	require.NotNil(t, gotClient)

	assert.Equal(t, knownClientName, gotClient.Name)
}

func TestQueryLog_search_diskBoundary(t *testing.T) {
	ctx := t.Context()
	l, err := newQueryLog(Config{
		Logger:      testLogger,
		BaseDir:     t.TempDir(),
		RotationIvl: timeutil.Day,
		MemSize:     4,
		Enabled:     true,
		FileEnabled: true,
	})
	require.NoError(t, err)

	// Use different timestamps even on systems with coarse clocks.
	add := func(i int) {
		l.buffer.Push(&logEntry{
			Time:  time.Unix(int64(i), 0).UTC(),
			QHost: "example.org",
			IP:    net.IPv4(192, 0, 2, byte(i)),
		})
	}
	add(1)
	add(2)
	require.NoError(t, l.flushLogBuffer(ctx))
	add(3)

	// The first cursor is in memory.  The second is an exact disk match.
	params := &searchParams{limit: 1, maxFileScanEntries: 1}
	for i := 3; i > 0; i-- {
		entries, oldest := l.search(ctx, params)
		require.Len(t, entries, 1)
		require.Equal(t, int64(i), entries[0].Time.Unix())
		assert.Equal(t, int64(i), oldest.Unix())
		params.olderThan = oldest
	}

	entries, oldest := l.search(ctx, params)
	assert.Empty(t, entries)
	assert.True(t, oldest.IsZero())

	// A cursor between rotated files should start with the newest entry
	// in the older file, even with a one-record disk scan budget.
	l.buffer.Clear()
	require.NoError(t, l.rotate(ctx))
	params.olderThan = time.Unix(3, 0)

	// After rotation the new file can exist before its first write.
	require.NoError(t, os.WriteFile(l.logFile, nil, 0o600))
	entries, oldest = l.search(ctx, params)
	require.Len(t, entries, 1)
	assert.Equal(t, int64(2), entries[0].Time.Unix())
	assert.Equal(t, int64(2), oldest.Unix())

	add(4)
	add(5)
	require.NoError(t, l.flushLogBuffer(ctx))
	entries, oldest = l.search(ctx, params)
	require.Len(t, entries, 1)
	assert.Equal(t, int64(2), entries[0].Time.Unix())
	assert.Equal(t, int64(2), oldest.Unix())
}

func TestQueryLog_search_ignoredEntries(t *testing.T) {
	ctx := t.Context()
	ignored, err := aghnet.NewIgnoreEngine([]string{"ignored.example"}, true)
	require.NoError(t, err)
	l, err := newQueryLog(Config{
		Logger:      testLogger,
		BaseDir:     t.TempDir(),
		RotationIvl: timeutil.Day,
		MemSize:     4,
		Enabled:     true,
		FileEnabled: true,
		Ignored:     ignored,
		FindClient: func(ids []string) (c *Client, err error) {
			return &Client{IgnoreQueryLog: ids[0] == "192.0.2.2"}, nil
		},
	})
	require.NoError(t, err)

	// Simulate applying new exclusions after these records were logged.
	for i, host := range []string{"visible.example", "other.example", "ignored.example"} {
		l.buffer.Push(&logEntry{
			Time:  time.Unix(int64(i+1), 0).UTC(),
			QHost: host,
			IP:    net.IPv4(192, 0, 2, byte(i+1)),
		})
	}

	check := func() {
		t.Helper()

		entries, _ := l.search(ctx, &searchParams{limit: 1})
		require.Len(t, entries, 1)
		assert.Equal(t, "visible.example", entries[0].QHost)
	}
	check()
	require.NoError(t, l.flushLogBuffer(ctx))
	check()

	// A page ending on an ignored hostname must still advance the cursor.
	entries, oldest := l.search(ctx, &searchParams{limit: 1, maxFileScanEntries: 1})
	assert.Empty(t, entries)
	assert.Equal(t, int64(3), oldest.Unix())
}

func TestQueryLog_search_pageLookups(t *testing.T) {
	var lookups int
	var ignoreClient bool
	l, err := newQueryLog(Config{
		Logger:      testLogger,
		BaseDir:     t.TempDir(),
		RotationIvl: timeutil.Day,
		MemSize:     8,
		Enabled:     true,
		FileEnabled: true,
		FindClient: func(_ []string) (c *Client, err error) {
			lookups++

			return &Client{IgnoreQueryLog: ignoreClient}, nil
		},
	})
	require.NoError(t, err)

	ctx := t.Context()
	for i := 1; i <= 8; i++ {
		l.buffer.Push(&logEntry{
			Time:  time.Unix(int64(i), 0).UTC(),
			QHost: "example.org",
			IP:    net.IPv4(192, 0, 2, byte(i)),
		})
		if i == 4 {
			require.NoError(t, l.flushLogBuffer(ctx))
		}
	}

	// Six and five fit in memory after skipping seven for the offset.
	// With the next cursor, only four and three are needed from disk.
	params := &searchParams{offset: 1, limit: 2, olderThan: time.Unix(8, 0)}
	entries, oldest := l.search(ctx, params)
	require.Len(t, entries, 2)
	assert.Equal(t, int64(6), entries[0].Time.Unix())
	assert.Equal(t, int64(5), oldest.Unix())
	assert.Equal(t, 3, lookups)

	lookups = 0
	params.offset = 0
	params.olderThan = oldest
	entries, oldest = l.search(ctx, params)
	require.Len(t, entries, 2)
	assert.Equal(t, int64(4), entries[0].Time.Unix())
	assert.Equal(t, int64(3), oldest.Unix())
	assert.Equal(t, 2, lookups)

	// Two hits in memory leave room for one more in the file.
	lookups = 0
	params.limit = 3
	params.olderThan = time.Unix(7, 0)
	entries, oldest = l.search(ctx, params)
	require.Len(t, entries, 3)
	assert.Equal(t, int64(6), entries[0].Time.Unix())
	assert.Equal(t, int64(4), oldest.Unix())
	assert.Equal(t, 3, lookups)

	// A discarded disk entry still consumes the scan budget.  Keep its
	// timestamp so the caller can continue beyond it.
	ignoreClient = true
	params.maxFileScanEntries = 1
	params.olderThan = time.Unix(5, 0)
	entries, oldest = l.search(ctx, params)
	assert.Empty(t, entries)
	assert.Equal(t, int64(4), oldest.Unix())

	ignoreClient = false
	params.olderThan = oldest
	entries, _ = l.search(ctx, params)
	require.Len(t, entries, 1)
	assert.Equal(t, int64(3), entries[0].Time.Unix())
}

func BenchmarkQueryLog_search_memoryPage(b *testing.B) {
	var lookups int
	l, err := newQueryLog(Config{
		Logger:      testLogger,
		BaseDir:     b.TempDir(),
		RotationIvl: timeutil.Day,
		MemSize:     1000,
		Enabled:     true,
		FileEnabled: true,
		FindClient: func(_ []string) (c *Client, err error) {
			lookups++

			return nil, nil
		},
	})
	require.NoError(b, err)

	// Give each entry a distinct address so the client cache cannot
	// hide redundant lookups.  Leave 100 records on disk and 1000 in memory.
	ctx := b.Context()
	for i := 1; i <= 1100; i++ {
		l.buffer.Push(&logEntry{
			Time:  time.Unix(int64(i), 0).UTC(),
			QHost: "example.org",
			IP:    net.IPv4(192, 0, byte(i>>8), byte(i)),
		})
		if i == 100 {
			require.NoError(b, l.flushLogBuffer(ctx))
		}
	}

	params := &searchParams{limit: 20}
	b.ReportAllocs()
	for b.Loop() {
		entries, oldest := l.search(ctx, params)
		if len(entries) != 20 || oldest.Unix() != 1081 {
			b.Fatalf("got %d entries with oldest timestamp %v", len(entries), oldest)
		}
	}

	b.ReportMetric(float64(lookups)/float64(b.N), "lookups/op")
}
