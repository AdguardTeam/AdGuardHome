package dnsforward

import (
	"net"
	"net/netip"
	"testing"

	"github.com/AdguardTeam/AdGuardHome/internal/aghtest"
	"github.com/AdguardTeam/AdGuardHome/internal/filtering"
	"github.com/AdguardTeam/dnsproxy/proxy"
	"github.com/AdguardTeam/golibs/netutil"
	"github.com/AdguardTeam/golibs/testutil"
	"github.com/miekg/dns"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newResponseFilterServer returns a server for checking response records.
func newResponseFilterServer(tb testing.TB, blockRules string) (s *Server) {
	tb.Helper()

	filters := []filtering.Filter{{
		ID: 0, Data: []byte(blockRules),
	}}

	f, err := filtering.New(&filtering.Config{
		Logger:       testLogger,
		BlockingMode: filtering.BlockingModeDefault,
	}, filters)
	require.NoError(tb, err)
	tb.Cleanup(f.Close)

	f.SetEnabled(true)

	s, err = NewServer(DNSCreateParams{
		DHCPServer:  &testDHCP{},
		DNSFilter:   f,
		PrivateNets: netutil.SubnetSetFunc(netutil.IsLocallyServed),
		Logger:      testLogger,
		TLSManager:  testTLSManager,
	})
	require.NoError(tb, err)

	return s
}

func TestServer_checkHostRules(t *testing.T) {
	s := newResponseFilterServer(t, "||ads.example^\n@@||allowed.ads.example^\n")
	setts := &filtering.Settings{FilteringEnabled: true, ProtectionEnabled: true}

	for _, host := range []string{"plain.example", "allowed.ads.example"} {
		res, err := s.checkHostRules(host, dns.TypeCNAME, setts)
		require.NoError(t, err)
		assert.Nil(t, res, host)
	}

	res, err := s.checkHostRules("ads.example", dns.TypeCNAME, setts)
	require.NoError(t, err)
	require.NotNil(t, res)
	assert.True(t, res.IsFiltered)
	assert.Equal(t, filtering.FilteredBlockList, res.Reason)
}

func TestServer_filterDNSResponse(t *testing.T) {
	const (
		passedIPv4Str  = "1.1.1.1"
		blockedIPv4Str = "1.2.3.4"
		blockedIPv6Str = "1234::cdef"
		alias          = "allowed.ads.example."
		blockRules     = blockedIPv4Str + "\n" + blockedIPv6Str + "\n" +
			"||ads.example^\n@@||allowed.ads.example^\n"
	)

	var (
		passedIPv4  net.IP = netip.MustParseAddr(passedIPv4Str).AsSlice()
		blockedIPv4 net.IP = netip.MustParseAddr(blockedIPv4Str).AsSlice()
		blockedIPv6 net.IP = netip.MustParseAddr(blockedIPv6Str).AsSlice()
	)

	s := newResponseFilterServer(t, blockRules)
	cname := &dns.CNAME{
		Hdr:    dns.RR_Header{Name: aghtest.ReqFQDN, Rrtype: dns.TypeCNAME, Class: dns.ClassINET},
		Target: alias,
	}
	aliasHdr := dns.RR_Header{Name: alias, Rrtype: dns.TypeA, Class: dns.ClassINET}

	testCases := []struct {
		req      *dns.Msg
		name     string
		wantRule string
		respAns  []dns.RR
	}{{
		name:     "pass",
		req:      createTestMessageWithType(aghtest.ReqFQDN, dns.TypeA),
		wantRule: "",
		respAns: []dns.RR{&dns.A{
			Hdr: dns.RR_Header{
				Name:   aghtest.ReqFQDN,
				Rrtype: dns.TypeA,
				Class:  dns.ClassINET,
			},
			A: passedIPv4,
		}},
	}, {
		name:     "allowlisted_cname_then_pass",
		req:      createTestMessage(aghtest.ReqFQDN),
		wantRule: "",
		respAns: []dns.RR{
			cname,
			&dns.A{Hdr: aliasHdr, A: passedIPv4},
		},
	}, {
		name:     "allowlisted_cname_then_pass_then_block",
		req:      createTestMessage(aghtest.ReqFQDN),
		wantRule: blockedIPv4Str,
		respAns: []dns.RR{
			cname,
			&dns.A{Hdr: aliasHdr, A: passedIPv4},
			&dns.A{Hdr: aliasHdr, A: blockedIPv4},
		},
	}, {
		name:     "ipv4",
		req:      createTestMessageWithType(aghtest.ReqFQDN, dns.TypeA),
		wantRule: blockedIPv4Str,
		respAns: []dns.RR{&dns.A{
			Hdr: dns.RR_Header{
				Name:   aghtest.ReqFQDN,
				Rrtype: dns.TypeA,
				Class:  dns.ClassINET,
			},
			A: blockedIPv4,
		}},
	}, {
		name:     "ipv6",
		req:      createTestMessageWithType(aghtest.ReqFQDN, dns.TypeAAAA),
		wantRule: blockedIPv6Str,
		respAns: []dns.RR{&dns.AAAA{
			Hdr: dns.RR_Header{
				Name:   aghtest.ReqFQDN,
				Rrtype: dns.TypeAAAA,
				Class:  dns.ClassINET,
			},
			AAAA: blockedIPv6,
		}},
	}, {
		name:     "ipv4hint",
		req:      createTestMessageWithType(aghtest.ReqFQDN, dns.TypeHTTPS),
		wantRule: blockedIPv4Str,
		respAns: newSVCBHintsAnswer(
			aghtest.ReqFQDN,
			[]dns.SVCBKeyValue{
				&dns.SVCBIPv4Hint{Hint: []net.IP{blockedIPv4}},
				&dns.SVCBIPv6Hint{Hint: []net.IP{}},
			},
		),
	}, {
		name:     "ipv6hint",
		req:      createTestMessageWithType(aghtest.ReqFQDN, dns.TypeHTTPS),
		wantRule: blockedIPv6Str,
		respAns: newSVCBHintsAnswer(
			aghtest.ReqFQDN,
			[]dns.SVCBKeyValue{
				&dns.SVCBIPv4Hint{Hint: []net.IP{}},
				&dns.SVCBIPv6Hint{Hint: []net.IP{blockedIPv6}},
			},
		),
	}, {
		name:     "ipv4_ipv6_hints",
		req:      createTestMessageWithType(aghtest.ReqFQDN, dns.TypeHTTPS),
		wantRule: blockedIPv4Str,
		respAns: newSVCBHintsAnswer(
			aghtest.ReqFQDN,
			[]dns.SVCBKeyValue{
				&dns.SVCBIPv4Hint{Hint: []net.IP{blockedIPv4}},
				&dns.SVCBIPv6Hint{Hint: []net.IP{blockedIPv6}},
			},
		),
	}, {
		name:     "pass_then_block_hint",
		req:      createTestMessageWithType(aghtest.ReqFQDN, dns.TypeHTTPS),
		wantRule: blockedIPv4Str,
		respAns: newSVCBHintsAnswer(aghtest.ReqFQDN, []dns.SVCBKeyValue{
			&dns.SVCBIPv4Hint{Hint: []net.IP{passedIPv4, blockedIPv4}},
		}),
	}, {
		name:     "pass_hints",
		req:      createTestMessageWithType(aghtest.ReqFQDN, dns.TypeHTTPS),
		wantRule: "",
		respAns: newSVCBHintsAnswer(
			aghtest.ReqFQDN,
			[]dns.SVCBKeyValue{
				&dns.SVCBIPv4Hint{Hint: []net.IP{passedIPv4}},
				&dns.SVCBIPv6Hint{Hint: []net.IP{}},
			},
		),
	}}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			resp := newResp(dns.RcodeSuccess, tc.req, tc.respAns).Copy()

			pctx := &proxy.DNSContext{
				Proto: proxy.ProtoUDP,
				Req:   tc.req,
				Res:   resp,
				Addr:  testClientAddrPort,
			}

			reqResult := &filtering.Result{}
			dctx := &dnsContext{
				proxyCtx: pctx,
				result:   reqResult,
				setts: &filtering.Settings{
					ProtectionEnabled: true,
					FilteringEnabled:  true,
				},
			}

			ctx := testutil.ContextWithTimeout(t, testTimeout)
			fltErr := s.filterDNSResponse(ctx, testLogger, dctx)
			require.NoError(t, fltErr)
			assert.Equal(t, tc.respAns, resp.Answer)
			assert.Equal(t, &filtering.Result{}, reqResult)

			res := dctx.result
			if tc.wantRule == "" {
				assert.Same(t, reqResult, res)
				assert.Nil(t, dctx.origResp)
				assert.Same(t, resp, pctx.Res)

				return
			}

			wantResult := &filtering.Result{
				IsFiltered: true,
				Reason:     filtering.FilteredBlockList,
				Rules: []*filtering.ResultRule{{
					Text: tc.wantRule,
				}},
			}

			assert.Equal(t, wantResult, res)
			assert.Same(t, resp, dctx.origResp)
			require.NotNil(t, pctx.Res)
			assert.NotSame(t, resp, pctx.Res)
		})
	}
}

func BenchmarkServer_filterDNSResponse(b *testing.B) {
	s := newResponseFilterServer(b, "||blocked.example^\n192.0.2.99\n")

	ips := []net.IP{
		net.IPv4(192, 0, 2, 1),
		net.IPv4(192, 0, 2, 2),
		net.IPv4(192, 0, 2, 3),
		net.IPv4(192, 0, 2, 4),
	}
	var addrs []dns.RR
	for _, ip := range ips {
		addrs = append(addrs, &dns.A{
			Hdr: dns.RR_Header{Name: aghtest.ReqFQDN, Rrtype: dns.TypeA, Class: dns.ClassINET},
			A:   ip,
		})
	}

	for _, tc := range []struct {
		name string
		ans  []dns.RR
	}{{
		name: "single_a",
		ans:  addrs[:1],
	}, {
		name: "four_a",
		ans:  addrs,
	}, {
		name: "https_hints",
		ans:  newSVCBHintsAnswer(aghtest.ReqFQDN, []dns.SVCBKeyValue{&dns.SVCBIPv4Hint{Hint: ips}}),
	}} {
		b.Run(tc.name, func(b *testing.B) {
			req := createTestMessageWithType(aghtest.ReqFQDN, tc.ans[0].Header().Rrtype)
			resp := newResp(dns.RcodeSuccess, req, tc.ans)
			dctx := &dnsContext{
				proxyCtx: &proxy.DNSContext{Req: req, Res: resp},
				setts:    &filtering.Settings{FilteringEnabled: true, ProtectionEnabled: true},
			}

			ctx := b.Context()
			b.ReportAllocs()
			for b.Loop() {
				err := s.filterDNSResponse(ctx, testLogger, dctx)
				if err != nil || dctx.result != nil || dctx.proxyCtx.Res != resp {
					b.Fatalf("unexpected filtering result %v, error %v", dctx.result, err)
				}
			}
		})
	}
}

// newSVCBHintsAnswer returns a test HTTPS answer RRs with SVCB hints.
func newSVCBHintsAnswer(target string, hints []dns.SVCBKeyValue) (rrs []dns.RR) {
	return []dns.RR{&dns.HTTPS{
		Hdr: dns.RR_Header{
			Name:   target,
			Rrtype: dns.TypeHTTPS,
			Class:  dns.ClassINET,
		},
		Target: target,
		Value:  hints,
	}}
}
