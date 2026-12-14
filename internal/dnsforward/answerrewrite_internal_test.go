package dnsforward

import (
	"context"
	"encoding/json"
	"net"
	"net/netip"
	"testing"

	"github.com/AdguardTeam/AdGuardHome/internal/filtering"
	"github.com/AdguardTeam/dnsproxy/dnsproxytest"
	"github.com/AdguardTeam/dnsproxy/proxy"
	"github.com/AdguardTeam/dnsproxy/upstream"
	"github.com/AdguardTeam/golibs/logutil/slogutil"
	"github.com/AdguardTeam/golibs/netutil"
	"github.com/AdguardTeam/golibs/testutil"
	"github.com/miekg/dns"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testPrefix returns a netutil.Prefix parsed from s.
func testPrefix(tb testing.TB, s string) (p netutil.Prefix) {
	tb.Helper()

	p.Prefix = netip.MustParsePrefix(s)

	return p
}

// testAddrs returns a slice of addresses parsed from ss.
func testAddrs(ss ...string) (addrs []netip.Addr) {
	addrs = make([]netip.Addr, len(ss))
	for i, s := range ss {
		addrs[i] = netip.MustParseAddr(s)
	}

	return addrs
}

// testUint32 returns a pointer to v.
func testUint32(v uint32) (p *uint32) {
	return &v
}

// newTestAnswerRewriteMatcher creates a matcher from conf and asserts that it
// compiled successfully.
func newTestAnswerRewriteMatcher(
	tb testing.TB,
	conf AnswerRewrites,
) (m *answerRewriteMatcher) {
	tb.Helper()

	var err error
	m, err = newAnswerRewriteMatcher(conf)
	require.NoError(tb, err)
	require.NotNil(tb, m)

	return m
}

// testA returns a new A resource record.
func testA(name, ip string, ttl uint32) (rr *dns.A) {
	return &dns.A{
		Hdr: dns.RR_Header{
			Name:   name,
			Rrtype: dns.TypeA,
			Class:  dns.ClassINET,
			Ttl:    ttl,
		},
		A: net.ParseIP(ip).To4(),
	}
}

// testAAAA returns a new AAAA resource record.
func testAAAA(name, ip string, ttl uint32) (rr *dns.AAAA) {
	return &dns.AAAA{
		Hdr: dns.RR_Header{
			Name:   name,
			Rrtype: dns.TypeAAAA,
			Class:  dns.ClassINET,
			Ttl:    ttl,
		},
		AAAA: net.ParseIP(ip),
	}
}

// testRRSIG returns a new RRSIG resource record covering rrtype for name.
func testRRSIG(name string, rrtype uint16, ttl uint32) (rr *dns.RRSIG) {
	return &dns.RRSIG{
		Hdr: dns.RR_Header{
			Name:   name,
			Rrtype: dns.TypeRRSIG,
			Class:  dns.ClassINET,
			Ttl:    ttl,
		},
		TypeCovered: rrtype,
		Algorithm:   dns.RSASHA256,
		Labels:      2,
		OrigTtl:     ttl,
		SignerName:  "example.",
	}
}

func TestNewAnswerRewriteMatcher(t *testing.T) {
	testCases := []struct {
		name    string
		wantErr string
		conf    AnswerRewrites
	}{{
		name: "disabled",
		conf: AnswerRewrites{
			Enabled: false,
			Rules: []AnswerRewriteRule{{
				From: []netutil.Prefix{testPrefix(t, "198.51.100.0/24")},
				To:   testAddrs("203.0.113.10"),
			}},
		},
		wantErr: "",
	}, {
		name: "empty",
		conf: AnswerRewrites{
			Enabled: true,
			Rules:   nil,
		},
		wantErr: "",
	}, {
		name: "from_empty",
		conf: AnswerRewrites{
			Enabled: true,
			Rules: []AnswerRewriteRule{{
				To: testAddrs("203.0.113.10"),
			}},
		},
		wantErr: "from is empty",
	}, {
		name: "to_empty",
		conf: AnswerRewrites{
			Enabled: true,
			Rules: []AnswerRewriteRule{{
				From: []netutil.Prefix{testPrefix(t, "198.51.100.0/24")},
			}},
		},
		wantErr: "to is empty",
	}, {
		name: "no_ipv4_replacement",
		conf: AnswerRewrites{
			Enabled: true,
			Rules: []AnswerRewriteRule{{
				From: []netutil.Prefix{testPrefix(t, "198.51.100.0/24")},
				To:   testAddrs("2001:db8:1::10"),
			}},
		},
		wantErr: "no IPv4 address in to",
	}, {
		name: "no_ipv6_replacement",
		conf: AnswerRewrites{
			Enabled: true,
			Rules: []AnswerRewriteRule{{
				From: []netutil.Prefix{testPrefix(t, "2001:db8::/32")},
				To:   testAddrs("203.0.113.10"),
			}},
		},
		wantErr: "no IPv6 address in to",
	}, {
		name: "ttl_too_large",
		conf: AnswerRewrites{
			Enabled: true,
			Rules: []AnswerRewriteRule{{
				From: []netutil.Prefix{testPrefix(t, "198.51.100.0/24")},
				To:   testAddrs("203.0.113.10"),
				TTL:  testUint32(1 << 31),
			}},
		},
		wantErr: "ttl",
	}}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			m, err := newAnswerRewriteMatcher(tc.conf)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				assert.Nil(t, m)

				return
			}

			require.NoError(t, err)
			if tc.name == "disabled" || tc.name == "empty" {
				assert.Nil(t, m)
			} else {
				assert.NotNil(t, m)
			}
		})
	}
}

func TestAnswerRewriteMatcher_rewriteA(t *testing.T) {
	m := newTestAnswerRewriteMatcher(t, AnswerRewrites{
		Enabled: true,
		Rules: []AnswerRewriteRule{{
			Name: "broad",
			From: []netutil.Prefix{testPrefix(t, "198.51.100.0/24")},
			To:   testAddrs("203.0.113.10"),
			TTL:  testUint32(30),
		}, {
			Name: "specific",
			From: []netutil.Prefix{testPrefix(t, "198.51.100.128/25")},
			To:   testAddrs("203.0.113.20"),
		}},
	})

	msg := &dns.Msg{
		Answer: []dns.RR{
			testA("broad.example.", "198.51.100.1", 300),
			testA("specific.example.", "198.51.100.200", 300),
			testA("unmatched.example.", "192.0.2.1", 300),
		},
	}

	n := m.rewrite(msg)
	assert.Equal(t, 2, n)

	broad := msg.Answer[0].(*dns.A)
	assert.Equal(t, net.ParseIP("203.0.113.10").To4(), broad.A)
	assert.Equal(t, uint32(30), broad.Hdr.Ttl)

	specific := msg.Answer[1].(*dns.A)
	assert.Equal(t, net.ParseIP("203.0.113.20").To4(), specific.A)
	assert.Equal(t, uint32(300), specific.Hdr.Ttl)

	unmatched := msg.Answer[2].(*dns.A)
	assert.Equal(t, net.ParseIP("192.0.2.1").To4(), unmatched.A)
}

func TestAnswerRewriteMatcher_rewriteAAAA(t *testing.T) {
	m := newTestAnswerRewriteMatcher(t, AnswerRewrites{
		Enabled: true,
		Rules: []AnswerRewriteRule{{
			From: []netutil.Prefix{testPrefix(t, "2001:db8::/32")},
			To:   testAddrs("2001:db8:1::10"),
			TTL:  testUint32(60),
		}},
	})

	msg := &dns.Msg{
		Answer: []dns.RR{
			testAAAA("example.", "2001:db8::1", 300),
			testAAAA("other.example.", "2001:db9::1", 300),
		},
	}

	n := m.rewrite(msg)
	assert.Equal(t, 1, n)

	rewritten := msg.Answer[0].(*dns.AAAA)
	assert.Equal(t, net.ParseIP("2001:db8:1::10"), rewritten.AAAA)
	assert.Equal(t, uint32(60), rewritten.Hdr.Ttl)

	unmatched := msg.Answer[1].(*dns.AAAA)
	assert.Equal(t, net.ParseIP("2001:db9::1"), unmatched.AAAA)
	assert.Equal(t, uint32(300), unmatched.Hdr.Ttl)
}

func TestAnswerRewriteMatcher_rewriteSVCB(t *testing.T) {
	m := newTestAnswerRewriteMatcher(t, AnswerRewrites{
		Enabled: true,
		Rules: []AnswerRewriteRule{{
			From: []netutil.Prefix{
				testPrefix(t, "198.51.100.0/24"),
				testPrefix(t, "2001:db8::/32"),
			},
			To:  testAddrs("203.0.113.10", "2001:db8:1::10"),
			TTL: testUint32(60),
		}},
	})

	msg := &dns.Msg{
		Answer: []dns.RR{&dns.HTTPS{
			SVCB: dns.SVCB{
				Hdr: dns.RR_Header{
					Name:   "https.example.",
					Rrtype: dns.TypeHTTPS,
					Class:  dns.ClassINET,
					Ttl:    300,
				},
				Priority: 1,
				Target:   ".",
				Value: []dns.SVCBKeyValue{
					&dns.SVCBIPv4Hint{
						Hint: []net.IP{net.ParseIP("198.51.100.1").To4()},
					},
					&dns.SVCBIPv6Hint{
						Hint: []net.IP{net.ParseIP("2001:db8::1")},
					},
				},
			},
		}},
	}

	n := m.rewrite(msg)
	assert.Equal(t, 1, n)

	https := msg.Answer[0].(*dns.HTTPS)
	assert.Equal(t, uint32(60), https.Hdr.Ttl)

	v4Hint := https.Value[0].(*dns.SVCBIPv4Hint)
	assert.Equal(t, net.ParseIP("203.0.113.10").To4(), v4Hint.Hint[0])

	v6Hint := https.Value[1].(*dns.SVCBIPv6Hint)
	assert.Equal(t, net.ParseIP("2001:db8:1::10"), v6Hint.Hint[0])
}

func TestAnswerRewriteMatcher_rewriteFirstWins(t *testing.T) {
	m := newTestAnswerRewriteMatcher(t, AnswerRewrites{
		Enabled: true,
		Rules: []AnswerRewriteRule{{
			Name: "first",
			From: []netutil.Prefix{testPrefix(t, "198.51.100.0/24")},
			To:   testAddrs("203.0.113.10"),
		}, {
			Name: "second",
			From: []netutil.Prefix{testPrefix(t, "198.51.100.0/24")},
			To:   testAddrs("203.0.113.20"),
		}},
	})

	msg := &dns.Msg{Answer: []dns.RR{testA("example.", "198.51.100.1", 300)}}

	require.Equal(t, 1, m.rewrite(msg))
	assert.Equal(t, net.ParseIP("203.0.113.10").To4(), msg.Answer[0].(*dns.A).A)
}

func TestAnswerRewriteMatcher_rewriteMultipleTo(t *testing.T) {
	m := newTestAnswerRewriteMatcher(t, AnswerRewrites{
		Enabled: true,
		Rules: []AnswerRewriteRule{{
			From: []netutil.Prefix{testPrefix(t, "198.51.100.0/24")},
			To:   testAddrs("203.0.113.10", "203.0.113.20"),
		}},
	})

	first := &dns.Msg{Answer: []dns.RR{testA("example.", "198.51.100.1", 300)}}
	second := &dns.Msg{Answer: []dns.RR{testA("example.", "198.51.100.1", 300)}}

	require.Equal(t, 1, m.rewrite(first))
	require.Equal(t, 1, m.rewrite(second))

	firstIP := first.Answer[0].(*dns.A).A
	secondIP := second.Answer[0].(*dns.A).A

	assert.Equal(t, firstIP, secondIP)
	assert.Contains(t, []net.IP{
		net.ParseIP("203.0.113.10").To4(),
		net.ParseIP("203.0.113.20").To4(),
	}, firstIP)
}

func TestAnswerRewriteMatcher_rewriteRRSIG(t *testing.T) {
	m := newTestAnswerRewriteMatcher(t, AnswerRewrites{
		Enabled: true,
		Rules: []AnswerRewriteRule{{
			From: []netutil.Prefix{testPrefix(t, "198.51.100.0/24")},
			To:   testAddrs("203.0.113.10"),
		}},
	})

	msg := &dns.Msg{
		Answer: []dns.RR{
			testA("example.", "198.51.100.1", 300),
			testRRSIG("example.", dns.TypeA, 300),
			testRRSIG("example.", dns.TypeAAAA, 300),
			testAAAA("example.", "2001:db8::1", 300),
		},
	}

	require.Equal(t, 1, m.rewrite(msg))
	require.Len(t, msg.Answer, 3)

	_, ok := msg.Answer[0].(*dns.A)
	assert.True(t, ok)

	sig, ok := msg.Answer[1].(*dns.RRSIG)
	require.True(t, ok)
	assert.Equal(t, uint16(dns.TypeAAAA), sig.TypeCovered)
}

func TestServer_processAnswerRewrite(t *testing.T) {
	m := newTestAnswerRewriteMatcher(t, AnswerRewrites{
		Enabled: true,
		Rules: []AnswerRewriteRule{{
			From: []netutil.Prefix{testPrefix(t, "198.51.100.0/24")},
			To:   testAddrs("203.0.113.10"),
		}},
	})

	testCases := []struct {
		name        string
		rcode       int
		origResp    *dns.Msg
		fromUpstrm  bool
		wantRewrite bool
		wantAD      bool
	}{{
		name:        "rewritten",
		rcode:       dns.RcodeSuccess,
		origResp:    nil,
		fromUpstrm:  true,
		wantRewrite: true,
		wantAD:      false,
	}, {
		name:        "not_from_upstream",
		rcode:       dns.RcodeSuccess,
		origResp:    nil,
		fromUpstrm:  false,
		wantRewrite: false,
		wantAD:      true,
	}, {
		name:        "filtered",
		rcode:       dns.RcodeSuccess,
		origResp:    &dns.Msg{},
		fromUpstrm:  true,
		wantRewrite: false,
		wantAD:      true,
	}, {
		name:        "negative",
		rcode:       dns.RcodeNameError,
		origResp:    nil,
		fromUpstrm:  true,
		wantRewrite: false,
		wantAD:      true,
	}}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			s := &Server{}
			s.answerRewrites.Store(m)

			resp := &dns.Msg{
				Rcode:             tc.rcode,
				AuthenticatedData: true,
				Answer:            []dns.RR{testA("example.", "198.51.100.1", 300)},
			}

			dctx := &dnsContext{
				proxyCtx:             &proxy.DNSContext{Res: resp},
				origResp:             tc.origResp,
				responseFromUpstream: tc.fromUpstrm,
				responseAD:           true,
			}

			ctx := testutil.ContextWithTimeout(t, testTimeout)
			rc := s.processAnswerRewrite(ctx, testLogger, dctx)
			require.Equal(t, resultCodeSuccess, rc)

			gotIP := resp.Answer[0].(*dns.A).A
			if tc.wantRewrite {
				assert.Equal(t, net.ParseIP("203.0.113.10").To4(), gotIP)
			} else {
				assert.Equal(t, net.ParseIP("198.51.100.1").To4(), gotIP)
			}

			assert.Equal(t, tc.wantAD, resp.AuthenticatedData)
			assert.Equal(t, tc.wantAD, dctx.responseAD)
		})
	}
}

func TestAnswerRewritesToConfig(t *testing.T) {
	ttl := uint32(30)
	r := AnswerRewrites{
		Enabled: true,
		Rules: []AnswerRewriteRule{{
			Name: "test",
			From: []netutil.Prefix{testPrefix(t, "198.51.100.0/24")},
			To:   testAddrs("203.0.113.10"),
			TTL:  &ttl,
		}},
	}

	c := answerRewritesToConfig(r)
	require.NotNil(t, c)
	assert.True(t, c.Enabled)
	require.Len(t, c.Rules, 1)
	assert.Equal(t, "test", c.Rules[0].Name)
	assert.Equal(t, r.Rules[0].From, c.Rules[0].From)
	assert.Equal(t, r.Rules[0].To, c.Rules[0].To)
	require.NotNil(t, c.Rules[0].TTL)
	assert.Equal(t, ttl, *c.Rules[0].TTL)

	assert.Nil(t, answerRewritesToConfig(AnswerRewrites{}))
}

func TestServer_ServeDNS_AnswerRewriteCache(t *testing.T) {
	filterConf := &filtering.Config{
		ProtectionEnabled:  true,
		BlockingMode:       filtering.BlockingModeDefault,
		BlockedResponseTTL: 10,
	}
	forwardConf := ServerConfig{
		UDPListenAddrs:   []*net.UDPAddr{{}},
		TCPListenAddrs:   []*net.TCPAddr{{}},
		TLSConf:          &TLSConfig{},
		UpstreamMode:     proxy.UpstreamModeLoadBalance,
		EDNSClientSubnet: &EDNSClientSubnet{Enabled: false},
		ClientsContainer: EmptyClientsContainer{},
		ServePlainDNS:    true,
		CacheEnabled:     true,
		CacheSize:        4 * 1024 * 1024,
	}
	s := createTestServer(t, filterConf, forwardConf, testTLSManager)

	ups := &dnsproxytest.Upstream{
		OnAddress: func() (addr string) { return "upstream.example" },
		OnClose:   func() (err error) { return nil },
		OnExchange: func(_ context.Context, req *dns.Msg) (resp *dns.Msg, err error) {
			resp = new(dns.Msg).SetReply(req)
			resp.Answer = []dns.RR{testA(req.Question[0].Name, "198.51.100.1", 60)}

			return resp, nil
		},
	}
	s.conf.UpstreamConfig.Upstreams = []upstream.Upstream{ups}
	startDeferStop(t, s)

	query := func(t *testing.T) (dctx *proxy.DNSContext) {
		t.Helper()

		req := createTestMessage("cache.example.")
		dctx = &proxy.DNSContext{
			Proto: proxy.ProtoUDP,
			Req:   req,
			Addr:  testClientAddrPort,
		}

		ctx := testutil.ContextWithTimeout(t, testTimeout)
		ctx = slogutil.ContextWithLogger(ctx, testLogger)

		require.NoError(t, s.ServeDNS(ctx, nil, dctx))
		require.NotNil(t, dctx.Res)

		return dctx
	}

	first := query(t)
	require.Len(t, first.Res.Answer, 1)
	assert.Equal(t, net.ParseIP("198.51.100.1").To4(), first.Res.Answer[0].(*dns.A).A)

	conf := AnswerRewrites{
		Enabled: true,
		Rules: []AnswerRewriteRule{{
			From: []netutil.Prefix{testPrefix(t, "198.51.100.0/24")},
			To:   testAddrs("203.0.113.10"),
		}},
	}
	rw, err := newAnswerRewriteMatcher(conf)
	require.NoError(t, err)
	require.NotNil(t, rw)

	s.serverLock.Lock()
	s.conf.AnswerRewrites = conf
	s.serverLock.Unlock()
	s.answerRewrites.Store(rw)

	second := query(t)
	require.Len(t, second.Res.Answer, 1)
	assert.Equal(t, net.ParseIP("203.0.113.10").To4(), second.Res.Answer[0].(*dns.A).A)

	stats := second.QueryStatistics()
	require.NotNil(t, stats)
	main := stats.Main()
	require.Len(t, main, 1)
	assert.True(t, main[0].IsCached)
}

func TestAnswerRewriteConfigJSON(t *testing.T) {
	const data = `{
		"enabled": true,
		"rules": [{
			"name": "test",
			"from": ["198.51.100.0/24", "2001:db8::/32"],
			"to": ["203.0.113.10", "2001:db8:1::10"],
			"ttl": 30
		}]
	}`

	var conf AnswerRewrites
	require.NoError(t, json.Unmarshal([]byte(data), &conf))

	require.True(t, conf.Enabled)
	require.Len(t, conf.Rules, 1)

	rule := conf.Rules[0]
	assert.Equal(t, "test", rule.Name)
	assert.Equal(t, []netutil.Prefix{
		testPrefix(t, "198.51.100.0/24"),
		testPrefix(t, "2001:db8::/32"),
	}, rule.From)
	assert.Equal(t, testAddrs("203.0.113.10", "2001:db8:1::10"), rule.To)
	require.NotNil(t, rule.TTL)
	assert.Equal(t, uint32(30), *rule.TTL)
}
