package dnsforward

import (
	"context"
	"fmt"
	"net"
	"sync/atomic"
	"testing"

	"github.com/AdguardTeam/AdGuardHome/internal/aghtest"
	"github.com/AdguardTeam/AdGuardHome/internal/filtering"
	"github.com/AdguardTeam/dnsproxy/proxy"
	"github.com/AdguardTeam/dnsproxy/upstream"
	"github.com/AdguardTeam/golibs/logutil/slogutil"
	"github.com/miekg/dns"
	"github.com/stretchr/testify/require"
)

// BenchmarkServer_Blocklist checks the full request path with a local upstream
// and no separate allowlists.  Warm and blocked queries must stay local.
func BenchmarkServer_Blocklist(b *testing.B) {
	rules := make([]string, 10_000)
	for i := range rules {
		rules[i] = fmt.Sprintf("||ad-%05d.example^", i)
	}

	for _, tc := range []struct {
		label   string
		name    string
		cached  bool
		blocked bool
	}{
		{"allowed_warm", "plain.example.", true, false},
		{"allowed_uncached", "plain.example.", false, false},
		{"blocked", "ad-09999.example.", true, true},
	} {
		b.Run(tc.label, func(b *testing.B) {
			s := createTestServer(b, &filtering.Config{
				FilteringEnabled:  true,
				ProtectionEnabled: true,
				UserRules:         rules,
				BlockingMode:      filtering.BlockingModeDefault,
			}, ServerConfig{
				UDPListenAddrs:   []*net.UDPAddr{{IP: net.IPv4(127, 0, 0, 1)}},
				TLSConf:          &TLSConfig{},
				UpstreamMode:     proxy.UpstreamModeLoadBalance,
				EDNSClientSubnet: &EDNSClientSubnet{},
				ClientsContainer: EmptyClientsContainer{},
				ServePlainDNS:    true,
				CacheEnabled:     tc.cached,
				CacheSize:        1024 * 1024,
			}, testTLSManager)
			b.Cleanup(s.dnsFilter.Close)
			s.dnsFilter.EnableFilters(false)

			var calls atomic.Int64
			ups := aghtest.NewUpstream()
			ups.OnExchange = func(_ context.Context, req *dns.Msg) (resp *dns.Msg, err error) {
				calls.Add(1)
				resp = new(dns.Msg).SetReply(req)
				resp.Answer = []dns.RR{&dns.A{
					Hdr: dns.RR_Header{
						Name:   req.Question[0].Name,
						Rrtype: dns.TypeA,
						Class:  dns.ClassINET,
						Ttl:    300,
					},
					A: net.IPv4(192, 0, 2, 1).To4(),
				}}

				return resp, nil
			}
			s.conf.UpstreamConfig.Upstreams = []upstream.Upstream{ups}
			startDeferStop(b, s)

			// Check the exact address while priming the cache, before timing.
			wantIP := net.IPv4(192, 0, 2, 1).To4()
			if tc.blocked {
				wantIP = net.IPv4zero.To4()
			}

			run := newBlocklistQuery(b, s, tc.name, tc.blocked)
			require.Equal(b, wantIP, run().A)
			requireBlocklistCalls(b, calls.Load(), 1, tc.blocked)

			calls.Store(0)
			b.ReportAllocs()
			for b.Loop() {
				run()
			}

			requireBlocklistCalls(b, calls.Load(), b.N, tc.cached || tc.blocked)
			b.ReportMetric(float64(calls.Load())/float64(b.N), "upstreams/op")
		})
	}
}

// newBlocklistQuery returns a single A query with its response checks.
func newBlocklistQuery(b *testing.B, s *Server, name string, blocked bool) (run func() *dns.A) {
	h := s.Wrap(s)
	ctx := slogutil.ContextWithLogger(b.Context(), testLogger)
	req := new(dns.Msg).SetQuestion(name, dns.TypeA)

	return func() *dns.A {
		dctx := &proxy.DNSContext{Proto: proxy.ProtoUDP, Req: req, Addr: testClientAddrPort}
		err := h.ServeDNS(ctx, nil, dctx)
		if err != nil || dctx.Res == nil || len(dctx.Res.Answer) != 1 {
			b.Fatalf("unexpected response %v, error %v", dctx.Res, err)
		}

		a, ok := dctx.Res.Answer[0].(*dns.A)
		if !ok || a.A.IsUnspecified() != blocked {
			b.Fatalf("unexpected answer %v", dctx.Res.Answer)
		}

		return a
	}
}

// requireBlocklistCalls checks that only non-local queries reached the upstream.
func requireBlocklistCalls(b *testing.B, calls int64, queries int, local bool) {
	b.Helper()

	if local {
		require.Zero(b, calls)
	} else {
		require.Equal(b, int64(queries), calls)
	}
}
