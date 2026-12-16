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

			h := s.Wrap(s)
			ctx := slogutil.ContextWithLogger(b.Context(), testLogger)
			req := new(dns.Msg).SetQuestion(tc.name, dns.TypeA)
			run := func() {
				dctx := &proxy.DNSContext{Proto: proxy.ProtoUDP, Req: req, Addr: testClientAddrPort}
				err := h.ServeDNS(ctx, nil, dctx)
				if err != nil || dctx.Res == nil || len(dctx.Res.Answer) != 1 {
					b.Fatalf("unexpected response %v, error %v", dctx.Res, err)
				}

				a, ok := dctx.Res.Answer[0].(*dns.A)
				if !ok || a.A.IsUnspecified() != tc.blocked {
					b.Fatalf("unexpected answer %v", dctx.Res.Answer)
				}
			}

			// Prime the cache and check the initial upstream count.
			run()
			if tc.blocked {
				require.Zero(b, calls.Load())
			} else {
				require.Equal(b, int64(1), calls.Load())
			}

			calls.Store(0)
			b.ReportAllocs()
			for b.Loop() {
				run()
			}

			if tc.cached || tc.blocked {
				require.Zero(b, calls.Load())
			} else {
				require.Equal(b, int64(b.N), calls.Load())
			}
			b.ReportMetric(float64(calls.Load())/float64(b.N), "upstreams/op")
		})
	}
}
