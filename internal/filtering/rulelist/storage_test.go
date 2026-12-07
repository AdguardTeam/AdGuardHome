package rulelist_test

import (
	"net/http"
	"net/netip"
	"testing"

	"github.com/AdguardTeam/AdGuardHome/internal/filtering/rulelist"
	"github.com/AdguardTeam/golibs/testutil"
	"github.com/AdguardTeam/urlfilter"
	"github.com/c2h5oh/datasize"
	"github.com/miekg/dns"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// maxRuleListTextSize is the maximum size of rule list text for tests.
const maxRuleListTextSize = 1 * datasize.KB

func TestStorage_Refresh(t *testing.T) {
	t.Parallel()

	cacheDir := t.TempDir()

	allowedFileURL, _ := newFilterLocations(t, cacheDir, testRuleTextAllowed, "")
	allowedFlt := newFilter(t, allowedFileURL, "Allowed 1")

	blockedFileURL, _ := newFilterLocations(t, cacheDir, testRuleTextBlocked, "")
	blockedFlt := newFilter(t, blockedFileURL, "Blocked 1")

	strg, err := rulelist.NewStorage(&rulelist.StorageConfig{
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
		MaxRuleListTextSize: maxRuleListTextSize,
	})
	require.NoError(t, err)
	testutil.CleanupAndRequireSuccess(t, strg.Close)

	ctx := testutil.ContextWithTimeout(t, testTimeout)
	err = strg.Refresh(ctx)
	assert.NoError(t, err)
}

func TestStorage_FilterRequest_customRewrite(t *testing.T) {
	t.Parallel()

	const (
		host          = "rewrite.example"
		blockRuleText = "||" + host + "^"
	)

	var (
		addr       = netip.MustParseAddr("127.0.0.1")
		rwRuleText = "||" + host + "^$dnsrewrite=NOERROR;A;" + addr.String() + "\n"
	)

	req := &urlfilter.DNSRequest{
		Hostname: host,
		DNSType:  dns.TypeA,
	}

	httpClient := &http.Client{Timeout: testTimeout}

	t.Run("no_block", func(t *testing.T) {
		t.Parallel()

		strg, err := rulelist.NewStorage(&rulelist.StorageConfig{
			Logger:              testLogger,
			HTTPClient:          httpClient,
			CacheDir:            t.TempDir(),
			CustomRules:         []string{rwRuleText},
			MaxRuleListTextSize: maxRuleListTextSize,
		})
		require.NoError(t, err)
		testutil.CleanupAndRequireSuccess(t, strg.Close)

		res, matched := strg.FilterRequest(req)
		assert.False(t, matched)

		require.NotNil(t, res)

		rw := res.DNSRewrites()
		require.Len(t, rw, 1)

		dr := rw[0].DNSRewrite
		require.NotNil(t, dr)

		assert.Equal(t, dns.TypeA, dr.RRType)
		assert.Equal(t, addr, dr.Value)
	})

	t.Run("with_block", func(t *testing.T) {
		t.Parallel()

		cacheDir := t.TempDir()
		blockURL, _ := newFilterLocations(t, cacheDir, blockRuleText+"\n", "")
		blockFlt := newFilter(t, blockURL, "Block")

		strg, err := rulelist.NewStorage(&rulelist.StorageConfig{
			Logger:              testLogger,
			HTTPClient:          httpClient,
			CacheDir:            cacheDir,
			BlockFilters:        []*rulelist.Filter{blockFlt},
			CustomRules:         []string{rwRuleText},
			MaxRuleListTextSize: maxRuleListTextSize,
		})
		require.NoError(t, err)
		testutil.CleanupAndRequireSuccess(t, strg.Close)

		ctx := testutil.ContextWithTimeout(t, testTimeout)
		require.NoError(t, strg.Refresh(ctx))

		res, matched := strg.FilterRequest(req)
		assert.True(t, matched)

		require.NotNil(t, res)
		require.NotNil(t, res.NetworkRule)

		assert.Equal(t, blockRuleText, res.NetworkRule.Text())
		assert.False(t, res.NetworkRule.Whitelist)

		rw := res.DNSRewrites()
		require.Len(t, rw, 1)

		dr := rw[0].DNSRewrite
		require.NotNil(t, dr)

		assert.Equal(t, dns.TypeA, dr.RRType)
		assert.Equal(t, addr, dr.Value)
	})
}

// TODO(d.kolyshev):  Improve tests.

func TestStorage_AddFilters(t *testing.T) {
	t.Parallel()

	cacheDir := t.TempDir()

	blockedFileURL, _ := newFilterLocations(t, cacheDir, testRuleTextBlocked, "")
	blockedFlt := newFilter(t, blockedFileURL, "Blocked")

	strg, err := rulelist.NewStorage(&rulelist.StorageConfig{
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

	req := &urlfilter.DNSRequest{Hostname: "blocked.example", DNSType: dns.TypeA}
	_, matched := strg.FilterRequest(req)
	assert.True(t, matched, "existing filter must still work")

	req = &urlfilter.DNSRequest{Hostname: "blocked-2.example", DNSType: dns.TypeA}
	_, matched = strg.FilterRequest(req)
	assert.True(t, matched, "added filter must work")
}

func TestStorage_RemoveFilters(t *testing.T) {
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

	strg, err := rulelist.NewStorage(&rulelist.StorageConfig{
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

	reqA := &urlfilter.DNSRequest{Hostname: "blocked.example", DNSType: dns.TypeA}
	reqB := &urlfilter.DNSRequest{Hostname: "blocked-2.example", DNSType: dns.TypeA}

	_, matched := strg.FilterRequest(reqA)
	require.True(t, matched)

	_, matched = strg.FilterRequest(reqB)
	require.True(t, matched)

	err = strg.RemoveFilters(ctx, []rulelist.UID{uidB})
	require.NoError(t, err)

	_, matched = strg.FilterRequest(reqA)
	assert.True(t, matched, "kept filter must still work")

	_, matched = strg.FilterRequest(reqB)
	assert.False(t, matched, "removed filter must not work")
}

func TestStorage_SetCustomRules(t *testing.T) {
	t.Parallel()

	strg, err := rulelist.NewStorage(&rulelist.StorageConfig{
		Logger:              testLogger,
		HTTPClient:          &http.Client{Timeout: testTimeout},
		CacheDir:            t.TempDir(),
		MaxRuleListTextSize: maxRuleListTextSize,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = strg.Close() })

	req := &urlfilter.DNSRequest{Hostname: "custom.example", DNSType: dns.TypeA}

	_, matched := strg.FilterRequest(req)
	require.False(t, matched)

	require.NoError(t, strg.SetCustomRules([]string{"||custom.example^"}))

	_, matched = strg.FilterRequest(req)
	assert.True(t, matched)

	require.NoError(t, strg.SetCustomRules(nil))

	_, matched = strg.FilterRequest(req)
	assert.False(t, matched)
}
