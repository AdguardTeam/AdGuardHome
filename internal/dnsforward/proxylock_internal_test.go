package dnsforward

import (
	"net"
	"testing"

	"github.com/AdguardTeam/AdGuardHome/internal/aghtest"
	"github.com/AdguardTeam/AdGuardHome/internal/filtering"
	"github.com/AdguardTeam/dnsproxy/proxy"
	"github.com/AdguardTeam/dnsproxy/upstream"
	"github.com/AdguardTeam/golibs/testutil"
	"github.com/miekg/dns"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// blockingChecker runs a callback before returning a blocked result.
type blockingChecker func()

// Check implements [filtering.Checker] for blockingChecker.
func (c blockingChecker) Check(_ string) (block bool, err error) {
	c()

	return true, nil
}

func TestServer_replacementProxy(t *testing.T) {
	t.Parallel()

	const blockHost = "page.example"

	newProxy := func(ip net.IP) (p *proxy.Proxy) {
		t.Helper()

		ips := map[string][]net.IP{blockHost + ".": {ip}}
		ups := aghtest.NewExchangingUpstream(t, nil, ips, nil)
		p, err := proxy.New(&proxy.Config{
			Logger: testLogger,
			UpstreamConfig: &proxy.UpstreamConfig{
				Upstreams: []upstream.Upstream{ups},
			},
		})
		require.NoError(t, err)

		return p
	}

	wantIP := net.IPv4(192, 0, 2, 2)
	next := newProxy(wantIP)
	s := &Server{
		logger:   testLogger,
		dnsProxy: newProxy(net.IPv4(192, 0, 2, 1)),
	}

	// Simulate a proxy change during a filter check.  Use TryLock to detect
	// an outer read lock without hanging the test on a recursive RLock.
	checker := blockingChecker(func() {
		if !s.serverLock.TryLock() {
			t.Error("filtering holds serverLock before looking up the replacement proxy")

			return
		}

		s.dnsProxy = next
		s.serverLock.Unlock()
	})

	f, err := filtering.New(&filtering.Config{
		Logger:                testLogger,
		DataDir:               t.TempDir(),
		SafeBrowsingBlockHost: blockHost,
		SafeBrowsingChecker:   checker,
	}, nil)
	require.NoError(t, err)
	t.Cleanup(f.Close)
	s.dnsFilter = f

	req := new(dns.Msg).SetQuestion("lookup.example.", dns.TypeA)
	pctx := &proxy.DNSContext{Proto: proxy.ProtoUDP, Req: req, Addr: testClientAddrPort}
	dctx := &dnsContext{
		proxyCtx: pctx,
		setts: &filtering.Settings{
			ProtectionEnabled:   true,
			SafeBrowsingEnabled: true,
		},
	}

	rc := s.processFilteringBeforeRequest(t.Context(), testLogger, dctx)
	require.Equal(t, resultCodeSuccess, rc)
	require.NotNil(t, pctx.Res)
	require.Len(t, pctx.Res.Answer, 1)

	a := testutil.RequireTypeAssert[*dns.A](t, pctx.Res.Answer[0])
	assert.Equal(t, req.Question[0].Name, a.Hdr.Name)
	assert.Equal(t, wantIP, a.A)
}
