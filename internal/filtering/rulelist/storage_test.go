package rulelist_test

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/AdguardTeam/AdGuardHome/internal/filtering/rulelist"
	"github.com/AdguardTeam/golibs/logutil/slogutil"
	"github.com/AdguardTeam/golibs/testutil"
	"github.com/c2h5oh/datasize"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// maxRuleListTextSize is the maximum size of rule list text for tests.
const maxRuleListTextSize = 1 * datasize.KB

// testLogger is a logger used in tests.
var testLogger = slogutil.NewDiscardLogger()

func TestStorage_Refresh(t *testing.T) {
	t.Parallel()

	cacheDir := t.TempDir()

	allowedFileURL, _ := newFilterLocations(t, cacheDir, testRuleTextAllowed, "")
	allowedFlt := newFilter(t, allowedFileURL, "Allowed 1")

	blockedFileURL, _ := newFilterLocations(t, cacheDir, testRuleTextBlocked, "")
	blockedFlt := newFilter(t, blockedFileURL, "Blocked 1")

	strg, err := rulelist.NewDefaultStorage(&rulelist.DefaultStorageConfig{
		Logger: slogutil.NewDiscardLogger(),
		HTTPClient: &http.Client{
			Timeout: testTimeout,
		},
		CacheDir: cacheDir,
		AllowFilters: []*rulelist.Filter{
			allowedFlt,
		},
		BlockFilters: []*rulelist.Filter{
			blockedFlt,
		},
		CustomRules: []string{
			testRuleTextBlocked2,
		},
		MaxRuleListTextSize: 1 * datasize.KB,
	})
	require.NoError(t, err)
	testutil.CleanupAndRequireSuccess(t, strg.Close)

	ctx := testutil.ContextWithTimeout(t, testTimeout)
	err = strg.Refresh(ctx)
	assert.NoError(t, err)
}

// TODO(d.kolyshev):  Improve tests.

func TestDefaultStorage_AddFilters(t *testing.T) {
	t.Parallel()

	cacheDir := t.TempDir()

	blockedFileURL, _ := newFilterLocations(t, cacheDir, testRuleTextBlocked, "")
	blockedFlt := newFilter(t, blockedFileURL, "Blocked")

	strg, err := rulelist.NewDefaultStorage(&rulelist.DefaultStorageConfig{
		Logger:              testLogger,
		HTTPClient:          &http.Client{Timeout: testTimeout},
		CacheDir:            cacheDir,
		BlockFilters:        []*rulelist.Filter{blockedFlt},
		MaxRuleListTextSize: maxRuleListTextSize,
	})
	require.NoError(t, err)
	testutil.CleanupAndRequireSuccess(t, strg.Close)

	ctx := testutil.ContextWithTimeout(t, testTimeout)
	require.NoError(t, strg.Refresh(ctx))

	addedFileURL, _ := newFilterLocations(t, cacheDir, testRuleTextBlocked2, "")
	addedFlt := newFilter(t, addedFileURL, "Added")

	require.NoError(t, strg.AddFilters(ctx, []*rulelist.Filter{addedFlt}, nil))
}

func TestDefaultStorage_AddFilters_DuplicateUID(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name    string
		isAllow bool
	}{{
		name:    "block",
		isAllow: false,
	}, {
		name:    "allow",
		isAllow: true,
	}}

	cacheDir := t.TempDir()

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			uid := rulelist.NewUID()

			existingURL, _ := newFilterLocations(t, cacheDir, testRuleTextBlocked, "")
			existingFlt := newFilterWithUID(t, existingURL, uid, "existing")

			c := &rulelist.DefaultStorageConfig{
				Logger:              testLogger,
				HTTPClient:          &http.Client{Timeout: testTimeout},
				CacheDir:            cacheDir,
				MaxRuleListTextSize: maxRuleListTextSize,
			}
			if tc.isAllow {
				c.AllowFilters = []*rulelist.Filter{existingFlt}
			} else {
				c.BlockFilters = []*rulelist.Filter{existingFlt}
			}

			strg, err := rulelist.NewDefaultStorage(c)
			require.NoError(t, err)
			testutil.CleanupAndRequireSuccess(t, strg.Close)

			ctx := testutil.ContextWithTimeout(t, testTimeout)
			require.NoError(t, strg.Refresh(ctx))

			duplicateURL, _ := newFilterLocations(t, cacheDir, testRuleTextBlocked2, "")
			duplicateFlt := newFilterWithUID(t, duplicateURL, uid, "duplicate")

			var addErr error
			if tc.isAllow {
				addErr = strg.AddFilters(ctx, nil, []*rulelist.Filter{duplicateFlt})
			} else {
				addErr = strg.AddFilters(ctx, []*rulelist.Filter{duplicateFlt}, nil)
			}

			require.Error(t, addErr)

			// The existing filter must remain usable after the failed add.
			require.NoError(t, strg.Refresh(ctx))
		})
	}
}

func TestDefaultStorage_RemoveFilters(t *testing.T) {
	t.Parallel()

	cacheDir := t.TempDir()

	fileURLA, _ := newFilterLocations(t, cacheDir, testRuleTextBlocked, "")
	fltA := newFilter(t, fileURLA, "A")

	fileURLB, _ := newFilterLocations(t, cacheDir, testRuleTextBlocked2, "")
	uidB := rulelist.NewUID()
	fltB := newFilterWithUID(t, fileURLB, uidB, "B")

	strg, err := rulelist.NewDefaultStorage(&rulelist.DefaultStorageConfig{
		Logger:              testLogger,
		HTTPClient:          &http.Client{Timeout: testTimeout},
		CacheDir:            cacheDir,
		BlockFilters:        []*rulelist.Filter{fltA, fltB},
		MaxRuleListTextSize: maxRuleListTextSize,
	})
	require.NoError(t, err)
	testutil.CleanupAndRequireSuccess(t, strg.Close)

	ctx := testutil.ContextWithTimeout(t, testTimeout)
	require.NoError(t, strg.Refresh(ctx))

	err = strg.RemoveFilters(ctx, []rulelist.UID{uidB})
	require.NoError(t, err)
}

func TestDefaultStorage_SetCustomRules(t *testing.T) {
	t.Parallel()

	strg, err := rulelist.NewDefaultStorage(&rulelist.DefaultStorageConfig{
		Logger:              testLogger,
		HTTPClient:          &http.Client{Timeout: testTimeout},
		CacheDir:            t.TempDir(),
		MaxRuleListTextSize: maxRuleListTextSize,
	})
	require.NoError(t, err)
	testutil.CleanupAndRequireSuccess(t, strg.Close)

	require.NoError(t, strg.SetCustomRules([]string{
		testRuleTextBlocked,
		testRuleTextBlocked2,
	}))
}

func TestDefaultStorage_Closed(t *testing.T) {
	t.Parallel()

	strg, err := rulelist.NewDefaultStorage(&rulelist.DefaultStorageConfig{
		Logger:              testLogger,
		HTTPClient:          &http.Client{Timeout: testTimeout},
		CacheDir:            t.TempDir(),
		MaxRuleListTextSize: maxRuleListTextSize,
	})
	require.NoError(t, err)

	require.NoError(t, strg.Close())

	ctx := testutil.ContextWithTimeout(t, testTimeout)
	require.ErrorIs(t, strg.AddFilters(ctx, nil, nil), rulelist.ErrClosed)
	require.ErrorIs(t, strg.RemoveFilters(ctx, nil), rulelist.ErrClosed)
	require.ErrorIs(t, strg.SetCustomRules(nil), rulelist.ErrClosed)
}

func TestDefaultStorage_AddFilters_Disabled(t *testing.T) {
	t.Parallel()

	cacheDir := t.TempDir()

	fileURL, _ := newFilterLocations(t, cacheDir, testRuleTextBlocked, "")
	uid := rulelist.NewUID()
	flt, err := rulelist.NewFilter(&rulelist.FilterConfig{
		URL:         fileURL,
		Name:        "Disabled",
		UID:         uid,
		URLFilterID: newURLFilterID(),
		Enabled:     false,
	})
	require.NoError(t, err)

	strg, err := rulelist.NewDefaultStorage(&rulelist.DefaultStorageConfig{
		Logger:              testLogger,
		HTTPClient:          &http.Client{Timeout: testTimeout},
		CacheDir:            cacheDir,
		MaxRuleListTextSize: maxRuleListTextSize,
	})
	require.NoError(t, err)
	testutil.CleanupAndRequireSuccess(t, strg.Close)

	ctx := testutil.ContextWithTimeout(t, testTimeout)
	require.NoError(t, strg.AddFilters(ctx, []*rulelist.Filter{flt}, nil))

	// A disabled filter must not be refreshed, so no cache file is created.
	_, err = os.Stat(filepath.Join(cacheDir, uid.String()+".txt"))
	require.ErrorIs(t, err, os.ErrNotExist)
}
