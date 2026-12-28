package rulelist_test

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/AdguardTeam/AdGuardHome/internal/filtering/rulelist"
	"github.com/AdguardTeam/golibs/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDefaultStorage_Refresh(t *testing.T) {
	t.Parallel()

	cacheDir := t.TempDir()

	allowedFileURL, _ := newFilterLocations(t, cacheDir, testRuleTextAllowed, "")
	allowedFlt := newFilter(t, allowedFileURL, "Allowed 1")

	blockedFileURL, _ := newFilterLocations(t, cacheDir, testRuleTextBlocked, "")
	blockedFlt := newFilter(t, blockedFileURL, "Blocked 1")

	strg, err := rulelist.NewDefaultStorage(&rulelist.DefaultStorageConfig{
		Logger: testLogger,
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
		MaxRuleListTextSize: testMaxRuleListTextSize,
	})
	require.NoError(t, err)
	testutil.CleanupAndRequireSuccess(t, strg.Close)

	ctx := testutil.ContextWithTimeout(t, testTimeout)
	err = strg.Refresh(ctx)
	assert.NoError(t, err)
}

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
		MaxRuleListTextSize: testMaxRuleListTextSize,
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

	cacheDir := t.TempDir()
	uid := rulelist.NewUID()

	existingURL, _ := newFilterLocations(t, cacheDir, testRuleTextBlocked, "")
	existingFlt := newFilterWithUID(t, existingURL, uid, "existing")

	strg, err := rulelist.NewDefaultStorage(&rulelist.DefaultStorageConfig{
		Logger:              testLogger,
		HTTPClient:          &http.Client{Timeout: testTimeout},
		CacheDir:            cacheDir,
		BlockFilters:        []*rulelist.Filter{existingFlt},
		MaxRuleListTextSize: testMaxRuleListTextSize,
	})
	require.NoError(t, err)
	testutil.CleanupAndRequireSuccess(t, strg.Close)

	ctx := testutil.ContextWithTimeout(t, testTimeout)
	require.NoError(t, strg.Refresh(ctx))

	duplicateURL, _ := newFilterLocations(t, cacheDir, testRuleTextBlocked2, "")
	duplicateFlt := newFilterWithUID(t, duplicateURL, uid, "duplicate")

	require.Error(t, strg.AddFilters(ctx, []*rulelist.Filter{duplicateFlt}, nil))

	// The existing filter must remain usable after the failed add.
	require.NoError(t, strg.Refresh(ctx))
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
		MaxRuleListTextSize: testMaxRuleListTextSize,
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
		MaxRuleListTextSize: testMaxRuleListTextSize,
	})
	require.NoError(t, err)
	testutil.CleanupAndRequireSuccess(t, strg.Close)

	require.NoError(t, strg.SetCustomRules([]string{
		testRuleTextBlocked,
		testRuleTextBlocked2,
	}))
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
		MaxRuleListTextSize: testMaxRuleListTextSize,
	})
	require.NoError(t, err)
	testutil.CleanupAndRequireSuccess(t, strg.Close)

	ctx := testutil.ContextWithTimeout(t, testTimeout)
	require.NoError(t, strg.AddFilters(ctx, []*rulelist.Filter{flt}, nil))

	// A disabled filter must not be refreshed, so no cache file is created.
	_, err = os.Stat(filepath.Join(cacheDir, uid.String()+".txt"))
	require.ErrorIs(t, err, os.ErrNotExist)
}
