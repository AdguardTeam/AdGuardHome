package stats

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/AdguardTeam/dnsproxy/proxy"
	"github.com/AdguardTeam/golibs/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStatsCtx_upstreamRanking(t *testing.T) {
	hour := uint32(1000)
	conf := Config{
		UnitID:  func() (id uint32) { return hour },
		Enabled: true,
		Limit:   2 * time.Hour,
	}
	s := newTestStatsCtx(t, conf)
	testutil.CleanupAndRequireSuccess(t, s.Close)
	add := func(addr string, n int, elapsed time.Duration) {
		e := &Entry{
			Client: "192.0.2.1",
			Domain: TestDomain1,
			Result: RNotFiltered,
			UpstreamStats: []*proxy.UpstreamStatistics{{
				Address:       addr,
				QueryDuration: elapsed,
			}},
		}
		for range n {
			s.Update(e)
		}
	}

	// "fast" leads by response count but ranks last by total time.
	for i := range maxUpstreams - 1 {
		add(fmt.Sprintf("other-%03d", i), 2, 2*time.Millisecond)
	}
	add("fast", 3, time.Millisecond)
	add("slow", 1, 20*time.Millisecond)
	hour++
	s.flush()

	add("fast", 1, 9*time.Millisecond)
	add("slow", 1, 4*time.Millisecond)
	conf.Filename = s.filename
	require.NoError(t, s.Close())
	reopened := newTestStatsCtx(t, conf)
	testutil.CleanupAndRequireSuccess(t, reopened.Close)

	rw := httptest.NewRecorder()
	reopened.handleStats(rw, httptest.NewRequest(http.MethodGet, "/control/stats", nil))
	require.Equal(t, http.StatusOK, rw.Code)

	var got StatsResp
	require.NoError(t, json.Unmarshal(rw.Body.Bytes(), &got))
	require.Len(t, got.TopUpstreamsResponses, maxUpstreams)
	assert.Len(t, got.TopUpstreamsAvgTime, maxUpstreams)
	assert.Equal(t, topAddrs{"fast": 4}, got.TopUpstreamsResponses[0])

	// Only the second hour retained "slow".  The four responses from
	// "fast" took 12 ms in total.
	require.GreaterOrEqual(t, len(got.TopUpstreamsAvgTime), 2)
	assert.InDelta(t, 0.004, got.TopUpstreamsAvgTime[0]["slow"], 1e-12)
	assert.InDelta(t, 0.003, got.TopUpstreamsAvgTime[1]["fast"], 1e-12)
}

func TestUnit_upstreamCutoffTies(t *testing.T) {
	u := newUnit(1)
	for i := range maxUpstreams + 1 {
		name := fmt.Sprintf("upstream-%03d", i)
		u.upstreamsResponses[name] = 1
		u.upstreamsTimeSum[name] = 1000
	}

	got := u.serialize()
	require.Len(t, got.UpstreamsResponses, maxUpstreams)
	require.Len(t, got.UpstreamsTimeSum, maxUpstreams)
	for i, cp := range got.UpstreamsResponses {
		require.Equal(t, fmt.Sprintf("upstream-%03d", i), cp.Name)
		require.Equal(t, cp.Name, got.UpstreamsTimeSum[i].Name)
	}

	_, averages := topUpstreamsPairs([]*unitDB{got})
	require.Len(t, averages, maxUpstreams)
	for i, avg := range averages {
		require.Contains(t, avg, fmt.Sprintf("upstream-%03d", i))
	}
}

func TestTopUpstreamsPairs_unpairedHistory(t *testing.T) {
	old := &unitDB{
		UpstreamsResponses: []countPair{{"fast", 3}, {"known", 2}},
		UpstreamsTimeSum:   []countPair{{"slow", 20_000}, {"known", 4_000}},
	}
	now := &unitDB{
		UpstreamsResponses: []countPair{{"slow", 1}, {"fast", 1}},
		UpstreamsTimeSum:   []countPair{{"fast", 9_000}, {"slow", 4_000}},
	}

	for _, units := range [][]*unitDB{{old, now}, {now, old}} {
		responses, avg := topUpstreamsPairs(units)
		require.Len(t, responses, 3)
		assert.Equal(t, topAddrs{"fast": 4}, responses[0])
		require.Len(t, avg, 3)
		assert.InDelta(t, 0.009, avg[0]["fast"], 1e-12)
		assert.InDelta(t, 0.004, avg[1]["slow"], 1e-12)
		assert.InDelta(t, 0.002, avg[2]["known"], 1e-12)
	}
}

func TestUnit_unpairedRestart(t *testing.T) {
	u := newUnit(1)
	u.deserialize(&unitDB{
		UpstreamsResponses: []countPair{{"fast", 3}, {"known", 2}},
		UpstreamsTimeSum:   []countPair{{"slow", 20_000}, {"known", 4_000}},
	})
	u.add(&Entry{
		Client: "192.0.2.1",
		Domain: TestDomain1,
		Result: RNotFiltered,
		UpstreamStats: []*proxy.UpstreamStatistics{
			{Address: "fast", QueryDuration: 9 * time.Millisecond},
			{Address: "slow", QueryDuration: 4 * time.Millisecond},
		},
	})

	saved := u.serialize()
	assert.Equal(t, map[string]uint64{"fast": 4, "slow": 1, "known": 2},
		convertSliceToMap(saved.UpstreamsResponses))
	assert.Equal(t, map[string]uint64{"slow": 4_000, "known": 4_000},
		convertSliceToMap(saved.UpstreamsTimeSum))
}
