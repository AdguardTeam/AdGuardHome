package filtering

import (
	"net/http"
	"testing"
	"testing/fstest"
	"time"

	"github.com/miekg/dns"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// checkRefreshRule checks the live filtering engine after a list refresh.
func checkRefreshRule(t *testing.T, d *DNSFilter, host string, want Reason) {
	t.Helper()

	setts := &Settings{FilteringEnabled: true, ProtectionEnabled: true}
	res, err := d.CheckHostRules(host, dns.TypeA, setts)
	require.NoError(t, err)
	assert.Equal(t, want, res.Reason, "host %s", host)
}

func TestDNSFilter_refreshFiltersIntl_partial(t *testing.T) {
	initial := fstest.MapFS{
		"block": {Data: []byte("||blocked.example^\n||excepted.example^\n")},
		"allow": {Data: []byte("||excepted.example^\n")},
	}

	for _, tc := range []struct {
		files     fstest.MapFS
		name      string
		wantBlock Reason
		wantOther Reason
	}{{
		name:      "allowlist_unavailable",
		files:     fstest.MapFS{"block": {Data: []byte("||fresh.example^\n||excepted.example^\n")}},
		wantBlock: NotFilteredNotFound,
		wantOther: NotFilteredAllowList,
	}, {
		name:      "blocklist_unavailable",
		files:     fstest.MapFS{"allow": {Data: []byte("||blocked.example^\n")}},
		wantBlock: NotFilteredAllowList,
		wantOther: FilteredBlockList,
	}} {
		t.Run(tc.name, func(t *testing.T) {
			d := newDNSFilter(t)
			t.Cleanup(d.Close)

			d.conf.FiltersUpdateIntervalHours = 24
			d.conf.Filters = []FilterYAML{{
				ID: 1, Enabled: true, URL: "https://lists.example/block",
			}}
			d.conf.WhitelistFilters = []FilterYAML{{
				ID: 2, Enabled: true, URL: "https://lists.example/allow",
			}}

			refresh := func(files fstest.MapFS, wantUpdated int, wantErr bool) {
				t.Helper()

				d.conf.HTTPClient.Transport = http.NewFileTransportFS(files)

				updated, failed, ok := d.tryRefreshFilters(true, true, false)
				require.True(t, ok)
				assert.Equal(t, wantUpdated, updated)
				assert.Equal(t, wantErr, failed)
			}

			refresh(initial, 2, false)
			checkRefreshRule(t, d, "blocked.example", FilteredBlockList)
			checkRefreshRule(t, d, "excepted.example", NotFilteredAllowList)

			// Make both lists due.  A missing file produces HTTP 404.
			d.conf.Filters[0].LastUpdated = time.Time{}
			d.conf.WhitelistFilters[0].LastUpdated = time.Time{}
			refresh(tc.files, 1, true)
			checkRefreshRule(t, d, "blocked.example", tc.wantBlock)
			checkRefreshRule(t, d, "excepted.example", tc.wantOther)
			if tc.files["block"] != nil {
				checkRefreshRule(t, d, "fresh.example", FilteredBlockList)
			}

			// The failed list returns unchanged on the next scheduled check.
			// The successful update must already be active.
			refresh(initial, 0, false)
			checkRefreshRule(t, d, "blocked.example", tc.wantBlock)
			checkRefreshRule(t, d, "excepted.example", tc.wantOther)
		})
	}
}

func TestDNSFilter_refreshFiltersIntl_forced(t *testing.T) {
	d := newDNSFilter(t)
	t.Cleanup(d.Close)

	d.conf.FiltersUpdateIntervalHours = 24
	d.conf.Filters = []FilterYAML{
		{ID: 1, Enabled: true, URL: "https://lists.example/first"},
		{ID: 2, Enabled: true, URL: "https://lists.example/second"},
	}
	d.conf.HTTPClient.Transport = http.NewFileTransportFS(fstest.MapFS{
		"first":  {Data: []byte("||first.example^\n")},
		"second": {Data: []byte("||second.example^\n")},
	})
	updated, failed := d.refreshFiltersIntl(true, false, false)
	require.Equal(t, 2, updated)
	require.False(t, failed)

	// A forced refresh of a single group still applies successful changes.
	d.conf.HTTPClient.Transport = http.NewFileTransportFS(fstest.MapFS{
		"first": {Data: []byte("||changed.example^\n")},
	})
	updated, failed = d.refreshFiltersIntl(true, false, true)
	assert.Equal(t, 1, updated)
	assert.False(t, failed)
	checkRefreshRule(t, d, "changed.example", FilteredBlockList)
	checkRefreshRule(t, d, "second.example", FilteredBlockList)

	d.conf.HTTPClient.Transport = http.NewFileTransportFS(fstest.MapFS{})
	updated, failed = d.refreshFiltersIntl(true, false, true)
	assert.Zero(t, updated)
	assert.True(t, failed)
	checkRefreshRule(t, d, "changed.example", FilteredBlockList)
	checkRefreshRule(t, d, "second.example", FilteredBlockList)
}
