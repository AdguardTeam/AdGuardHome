package querylog

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"testing"

	"github.com/AdguardTeam/AdGuardHome/internal/filtering"
	"github.com/AdguardTeam/golibs/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newTestQLogLine returns a minimal query log line with the given result
// fields.
func newTestQLogLine(reason filtering.Reason, isFiltered bool) (line string) {
	res := `"IsFiltered":` + strconv.FormatBool(isFiltered)
	if reason != filtering.NotFilteredNotFound {
		res += `,"Reason":` + strconv.Itoa(int(reason))
	}

	return `{"T":"2020-11-25T18:55:56.519796+03:00","QH":"example.org","Result":{` +
		res +
		`},"Elapsed":837429}`
}

func TestSearchCriterion_QuickMatch_filteringStatus(t *testing.T) {
	t.Parallel()

	ctx := testutil.ContextWithTimeout(t, testTimeout)

	// The quick match must never reject a line that the full match accepts.
	for _, status := range filteringStatusValues.Values() {
		c := &searchCriterion{
			criterionType: ctFilteringStatus,
			value:         status,
		}

		for r := filtering.NotFilteredNotFound; r <= filtering.RewrittenRule; r++ {
			for _, isFiltered := range []bool{true, false} {
				if !c.ctFilteringStatusCase(r, isFiltered) {
					continue
				}

				line := newTestQLogLine(r, isFiltered)
				name := fmt.Sprintf("%s/%s/filtered_%t", status, r, isFiltered)
				assert.Truef(t, c.quickMatch(ctx, testLogger, line, nil), "%s", name)
			}
		}
	}

	testCases := []struct {
		name   string
		status string
		reason filtering.Reason
		want   bool
	}{{
		name:   "safebrowsing_match",
		status: filteringStatusBlockedSafebrowsing,
		reason: filtering.FilteredSafeBrowsing,
		want:   true,
	}, {
		name:   "safebrowsing_block_list",
		status: filteringStatusBlockedSafebrowsing,
		reason: filtering.FilteredBlockList,
		want:   false,
	}, {
		name:   "safebrowsing_not_found",
		status: filteringStatusBlockedSafebrowsing,
		reason: filtering.NotFilteredNotFound,
		want:   false,
	}, {
		name:   "parental_safebrowsing",
		status: filteringStatusBlockedParental,
		reason: filtering.FilteredSafeBrowsing,
		want:   false,
	}, {
		name:   "blocked_blocked_service",
		status: filteringStatusBlocked,
		reason: filtering.FilteredBlockedService,
		want:   true,
	}, {
		name:   "whitelisted_block_list",
		status: filteringStatusWhitelisted,
		reason: filtering.FilteredBlockList,
		want:   false,
	}, {
		name:   "rewritten_rule",
		status: filteringStatusRewritten,
		reason: filtering.RewrittenRule,
		want:   true,
	}, {
		name:   "processed_block_list",
		status: filteringStatusProcessed,
		reason: filtering.FilteredBlockList,
		want:   false,
	}, {
		name:   "all_unknown_reason",
		status: filteringStatusAll,
		reason: filtering.Reason(200),
		want:   true,
	}, {
		name:   "safebrowsing_unknown_reason",
		status: filteringStatusBlockedSafebrowsing,
		reason: filtering.Reason(200),
		want:   true,
	}}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			c := &searchCriterion{
				criterionType: ctFilteringStatus,
				value:         tc.status,
			}

			line := newTestQLogLine(tc.reason, true)
			assert.Equal(t, tc.want, c.quickMatch(ctx, testLogger, line, nil))
		})
	}
}

func TestQuerylog_HandleQueryLog_responseStatusSearchCriterion(t *testing.T) {
	const testDomainSafeBrowsing = "malware.org"

	testCases := []struct {
		name      string
		status    string
		wantHosts []string
	}{{
		name:   "all",
		status: filteringStatusAll,
		wantHosts: []string{
			testDomainSafeBrowsing,
			testDomainRewritten,
			testDomainBlocked,
			testDomainNotFound,
		},
	}, {
		name:      "blocked",
		status:    filteringStatusBlocked,
		wantHosts: []string{testDomainBlocked},
	}, {
		name:      "blocked_safebrowsing",
		status:    filteringStatusBlockedSafebrowsing,
		wantHosts: []string{testDomainSafeBrowsing},
	}, {
		name:      "blocked_parental",
		status:    filteringStatusBlockedParental,
		wantHosts: nil,
	}, {
		name:      "whitelisted",
		status:    filteringStatusWhitelisted,
		wantHosts: nil,
	}, {
		name:      "rewritten",
		status:    filteringStatusRewritten,
		wantHosts: []string{testDomainRewritten},
	}, {
		name:      "processed",
		status:    filteringStatusProcessed,
		wantHosts: []string{testDomainSafeBrowsing, testDomainRewritten, testDomainNotFound},
	}}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			l := newTestQueryLog(t)
			addTestEntry(
				l,
				testDomainSafeBrowsing,
				testAnswerIPv4,
				testClientIPv4,
				filtering.FilteredSafeBrowsing,
			)

			u := (&url.URL{
				Path:     "/control/querylog",
				RawQuery: url.Values{"response_status": []string{tc.status}}.Encode(),
			}).String()

			require.True(t, t.Run("memory", func(t *testing.T) {
				testSearchAPI(t, l, http.StatusOK, tc.wantHosts, "", u)
			}))

			require.True(t, t.Run("file", func(t *testing.T) {
				ctx := testutil.ContextWithTimeout(t, testTimeout)
				err := l.flushLogBuffer(ctx)
				require.NoError(t, err)

				testSearchAPI(t, l, http.StatusOK, tc.wantHosts, "", u)
			}))
		})
	}
}
