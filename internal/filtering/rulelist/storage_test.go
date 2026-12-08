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
		MaxRuleListTextSize: maxRuleListTextSize,
	})
	require.NoError(t, err)
	testutil.CleanupAndRequireSuccess(t, strg.Close)

	ctx := testutil.ContextWithTimeout(t, testTimeout)
	err = strg.Refresh(ctx)
	assert.NoError(t, err)
}

func TestDefaultStorage_FilterRequest_customRewrite(t *testing.T) {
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

	httpClient := &http.Client{
		Timeout: testTimeout,
	}

	t.Run("no_block", func(t *testing.T) {
		t.Parallel()

		strg, err := rulelist.NewDefaultStorage(&rulelist.DefaultStorageConfig{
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

		strg, err := rulelist.NewDefaultStorage(&rulelist.DefaultStorageConfig{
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
