package stats

import (
	"fmt"
	"math"
	"net/netip"
	"testing"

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
