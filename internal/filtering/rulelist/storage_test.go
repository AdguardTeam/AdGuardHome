package rulelist_test

import (
	"net/http"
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
	t.Cleanup(func() { _ = strg.Close() })

	ctx := testutil.ContextWithTimeout(t, testTimeout)
	require.NoError(t, strg.Refresh(ctx))

	addedFileURL, _ := newFilterLocations(t, cacheDir, testRuleTextBlocked2, "")
	addedFlt := newFilter(t, addedFileURL, "Added")

	require.NoError(t, strg.AddFilters(ctx, []*rulelist.Filter{addedFlt}, nil))
}

func TestDefaultStorage_RemoveFilters(t *testing.T) {
	t.Parallel()

	cacheDir := t.TempDir()

	fileURLA, _ := newFilterLocations(t, cacheDir, testRuleTextBlocked, "")
	uidA := rulelist.NewUID()
	fltA, err := rulelist.NewFilter(&rulelist.FilterConfig{
		URL:         fileURLA,
		Name:        "A",
		UID:         uidA,
		URLFilterID: newURLFilterID(),
		Enabled:     true,
	})
	require.NoError(t, err)

	fileURLB, _ := newFilterLocations(t, cacheDir, testRuleTextBlocked2, "")
	uidB := rulelist.NewUID()
	fltB, err := rulelist.NewFilter(&rulelist.FilterConfig{
		URL:         fileURLB,
		Name:        "B",
		UID:         uidB,
		URLFilterID: newURLFilterID(),
		Enabled:     true,
	})
	require.NoError(t, err)

	strg, err := rulelist.NewDefaultStorage(&rulelist.DefaultStorageConfig{
		Logger:              testLogger,
		HTTPClient:          &http.Client{Timeout: testTimeout},
		CacheDir:            cacheDir,
		BlockFilters:        []*rulelist.Filter{fltA, fltB},
		MaxRuleListTextSize: maxRuleListTextSize,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = strg.Close() })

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
	t.Cleanup(func() { _ = strg.Close() })

	require.NoError(t, strg.SetCustomRules(nil))
}
