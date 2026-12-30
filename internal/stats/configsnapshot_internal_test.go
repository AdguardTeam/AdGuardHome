package stats

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AdguardTeam/golibs/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStatsCtx_handleStats_concurrentConfig(t *testing.T) {
	s := newTestStatsCtx(t, Config{Enabled: true, Limit: 2 * time.Hour})
	testutil.CleanupAndRequireSuccess(t, s.Close)
	for _, result := range []Result{RNotFiltered, RFiltered} {
		s.Update(&Entry{Domain: TestDomain1, Client: "192.0.2.1", Result: result})
	}

	// Only the one-hour configuration excludes example.com.  A response
	// must always use the same configuration for both domain lists and
	// the interval, even if a PUT runs while statistics are loaded.
	const (
		oneHour  = `{"enabled":true,"interval":3600000,"ignored":["example.com"]}`
		twoHours = `{"enabled":true,"interval":7200000,"ignored":[]}`
	)

	var wg sync.WaitGroup
	wg.Go(func() {
		const path = "/control/stats/config/update"
		for i := range 32 {
			body := []string{oneHour, twoHours}[i%2]
			r := httptest.NewRequest(http.MethodPut, path, strings.NewReader(body))
			rw := httptest.NewRecorder()
			s.handlePutStatsConfig(rw, r)
			assert.Equal(t, http.StatusOK, rw.Code)
		}
	})
	defer wg.Wait()

	for range 32 {
		rw := httptest.NewRecorder()
		s.handleStats(rw, httptest.NewRequest(http.MethodGet, "/control/stats", nil))
		require.Equal(t, http.StatusOK, rw.Code)

		var resp StatsResp
		require.NoError(t, json.Unmarshal(rw.Body.Bytes(), &resp))
		switch len(resp.DNSQueries) {
		case 1:
			assert.Empty(t, resp.TopQueried)
			assert.Empty(t, resp.TopBlocked)
		case 2:
			want := []topAddrs{{TestDomain1: 1}}
			assert.Equal(t, want, resp.TopQueried)
			assert.Equal(t, want, resp.TopBlocked)
		default:
			t.Errorf("unexpected hourly counts: %v", resp.DNSQueries)
		}
	}
}
