package querylog

import (
	"io"
	"testing"
	"time"

	"github.com/AdguardTeam/golibs/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newTestQLogReader creates new *qLogReader for tests and registers the
// required cleanup functions.
func newTestQLogReader(tb testing.TB, filesNum, linesNum int) (reader *qLogReader) {
	tb.Helper()

	testFiles := prepareTestFiles(tb, filesNum, linesNum)
	ctx := testutil.ContextWithTimeout(tb, testTimeout)

	// Create the new qLogReader instance.
	reader, err := newQLogReader(ctx, testLogger, testFiles)
	require.NoError(tb, err)

	assert.NotNil(tb, reader)
	testutil.CleanupAndRequireSuccess(tb, reader.Close)

	return reader
}

func TestQLogReader(t *testing.T) {
	testCases := []struct {
		name     string
		filesNum int
		linesNum int
	}{{
		name:     "empty",
		filesNum: 0,
		linesNum: 0,
	}, {
		name:     "one_file",
		filesNum: 1,
		linesNum: 10,
	}, {
		name:     "multiple_files",
		filesNum: 5,
		linesNum: 10000,
	}}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			r := newTestQLogReader(t, tc.filesNum, tc.linesNum)

			// Seek to the start.
			err := r.SeekStart()
			require.NoError(t, err)

			// Read everything.
			var read int
			var line string
			for err == nil {
				line, err = r.ReadNext()
				if err == nil {
					assert.NotEmpty(t, line)
					read++
				}
			}

			require.Equal(t, io.EOF, err)
			assert.Equal(t, tc.filesNum*tc.linesNum, read)
		})
	}
}

func TestQLogReader_Seek(t *testing.T) {
	r := newTestQLogReader(t, 2, 10000)
	ctx := testutil.ContextWithTimeout(t, testTimeout)

	testCases := []struct {
		want error
		name string
		time string
	}{{
		name: "not_too_old",
		time: "2020-02-18T22:39:35.920973+03:00",
		want: nil,
	}, {
		name: "old",
		time: "2020-02-19T01:28:16.920973+03:00",
		want: nil,
	}, {
		name: "first",
		time: "2020-02-18T22:36:36.920973+03:00",
		want: nil,
	}, {
		name: "last",
		time: "2020-02-19T01:23:16.920973+03:00",
		want: nil,
	}, {
		name: "non-existent_long_ago",
		time: "2000-02-19T01:23:16.920973+03:00",
		want: errTSNotFound,
	}, {
		name: "non-existent_far_ahead",
		time: "2100-02-19T01:23:16.920973+03:00",
		want: nil,
	}, {
		name: "between_records",
		time: "2020-02-18T22:36:37.000000+03:00",
		want: nil,
	}}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			ts, err := time.Parse(time.RFC3339Nano, tc.time)
			require.NoError(t, err)

			err = r.seekRecord(ctx, ts)
			assert.ErrorIs(t, err, tc.want)
		})
	}
}

func TestQLogReader_seekRecord_between(t *testing.T) {
	const lines = 5
	ctx := t.Context()
	r := newTestQLogReader(t, 1, lines)
	for i := 1; i <= lines; i++ {
		want, err := getQLogFileLine(r.qFiles[0], i)
		require.NoError(t, err)
		ts := readQLogTimestamp(ctx, testLogger, want)

		// Moving the exclusive cursor just past a record must include
		// that record, even when no entry has the cursor's timestamp.
		require.NoError(t, r.seekRecord(ctx, time.Unix(0, ts+1)))
		got, err := r.ReadNext()
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}
}

func TestQLogReader_ReadNext(t *testing.T) {
	const linesNum = 10
	const filesNum = 1
	r := newTestQLogReader(t, filesNum, linesNum)

	testCases := []struct {
		want  error
		name  string
		start int
	}{{
		name:  "ok",
		start: 0,
		want:  nil,
	}, {
		name:  "too_big",
		start: linesNum + 1,
		want:  io.EOF,
	}}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			err := r.SeekStart()
			require.NoError(t, err)

			for i := 1; i < tc.start; i++ {
				_, err = r.ReadNext()
				require.NoError(t, err)
			}

			_, err = r.ReadNext()
			assert.Equal(t, tc.want, err)
		})
	}
}
