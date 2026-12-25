package stats

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"

	"github.com/AdguardTeam/AdGuardHome/internal/aghnet"
	"github.com/AdguardTeam/golibs/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConvertMapToSlice(t *testing.T) {
	m := map[string]uint64{
		"first": math.MaxUint64,
		"b":     2,
		"c":     2,
		"a":     2,
		"last":  0,
	}
	want := []uint64{math.MaxUint64, 2, 2, 2, 0}
	assert.Empty(t, convertMapToSlice(nil, 10))
	for limit := range len(m) + 2 {
		got := convertMapToSlice(m, limit)
		require.Len(t, got, min(limit, len(m)))
		assert.Equal(t, len(got), cap(got))

		seen := map[string]bool{}
		for i, p := range got {
			assert.False(t, seen[p.Name])
			seen[p.Name] = true
			assert.Contains(t, m, p.Name)
			assert.Equal(t, m[p.Name], p.Count)
			assert.Equal(t, want[i], p.Count)
		}
	}
}

func TestStatsCtx_TopClientsIP_largeLimit(t *testing.T) {
	s := newTestStatsCtx(t, Config{Enabled: true})
	testutil.CleanupAndRequireSuccess(t, s.Close)
	ip := netip.MustParseAddr("192.0.2.1")
	s.Update(&Entry{Domain: TestDomain1, Client: ip.String(), Result: RNotFiltered})

	assert.Empty(t, s.TopClientsIP(0))
	assert.Equal(t, []netip.Addr{ip}, s.TopClientsIP(math.MaxUint))
}

func TestTopsCollector(t *testing.T) {
	// Use the same sorted snapshots as a one-hour statistics request.
	current := newUnit(2)
	current.domains = map[string]uint64{TestDomain1: 3, TestDomain2: 2}
	units := []*unitDB{current.serialize()}
	domains := func(u *unitDB) (pairs []countPair) { return u.Domains }

	disabled, err := aghnet.NewIgnoreEngine([]string{TestDomain1}, false)
	require.NoError(t, err)
	assert.Equal(t, []topAddrs{{TestDomain1: 3}}, topsCollector(units, 1, disabled, domains))
	assert.Equal(t, []topAddrs{}, topsCollector(units, 0, nil, domains))
	assert.Equal(t, []topAddrs{}, topsCollector(units, -1, nil, domains))

	// Exclusions must be applied before limiting the results.
	enabled, err := aghnet.NewIgnoreEngine([]string{TestDomain1}, true)
	require.NoError(t, err)
	assert.Equal(t, []topAddrs{{TestDomain2: 2}}, topsCollector(units, 1, enabled, domains))

	// A second hour can change the ranking when the same domain recurs.
	previous := newUnit(1)
	previous.domains[TestDomain2] = 4
	both := []*unitDB{previous.serialize(), units[0]}
	assert.Equal(t, []topAddrs{{TestDomain2: 6}}, topsCollector(both, 1, nil, domains))
}

// BenchmarkStatsCtx_handleStats measures a complete one-hour response.
func BenchmarkStatsCtx_handleStats(b *testing.B) {
	for _, size := range []int{100, 20_000} {
		b.Run(fmt.Sprintf("domains_%d", size), func(b *testing.B) {
			ignored, err := aghnet.NewIgnoreEngine(nil, false)
			require.NoError(b, err)
			s := newTestStatsCtx(b, Config{Enabled: true, Limit: time.Hour, Ignored: ignored})
			testutil.CleanupAndRequireSuccess(b, s.Close)

			// Include ties on both sides of the ranking cutoff.
			for i := range size {
				name := fmt.Sprintf("domain-%08d.example", i)
				count := uint64((i*71)%42 + 1)
				s.curr.domains[name] = count
				s.curr.nTotal += count
			}

			var rw *httptest.ResponseRecorder
			b.ReportAllocs()
			for b.Loop() {
				rw = httptest.NewRecorder()
				s.handleStats(rw, httptest.NewRequest(http.MethodGet, "/control/stats", nil))
			}

			// Check the result outside the timed loop.
			require.Equal(b, http.StatusOK, rw.Code)
			var got StatsResp
			require.NoError(b, json.Unmarshal(rw.Body.Bytes(), &got))
			require.Len(b, got.TopQueried, min(size, maxDomains))
			assert.Equal(b, s.curr.nTotal, got.NumDNSQueries)
		})
	}
}

func BenchmarkConvertMapToSlice(b *testing.B) {
	for _, size := range []int{32, 2000, 20_000} {
		m := make(map[string]uint64, size)
		for i := range size {
			m[fmt.Sprintf("host-%05d.example", i)] = uint64(i + 1)
		}

		b.Run(fmt.Sprintf("domains_%d", size), func(b *testing.B) {
			var got []countPair
			b.ReportAllocs()
			for b.Loop() {
				got = convertMapToSlice(m, maxDomains)
			}

			require.Len(b, got, min(size, maxDomains))
			assert.Equal(b, uint64(size), got[0].Count)
		})
	}
}
