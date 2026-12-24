// Package aghtest contains utilities for testing.
package aghtest

import (
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/AdguardTeam/AdGuardHome/internal/aghos"
	"github.com/AdguardTeam/dnsproxy/proxy"
	"github.com/AdguardTeam/golibs/netutil"
	"github.com/AdguardTeam/golibs/testutil"
	"github.com/miekg/dns"
	"github.com/stretchr/testify/require"
)

const (
	// ReqHost is the common request host for filtering tests.
	ReqHost = "www.host.example"

	// ReqFQDN is the common request FQDN for filtering tests.
	ReqFQDN = ReqHost + "."
)

// HostToIPs is a helper that generates one IPv4 and one IPv6 address from host.
func HostToIPs(host string) (ipv4, ipv6 netip.Addr) {
	hash := sha256.Sum256([]byte(host))

	return netip.AddrFrom4([4]byte(hash[:4])), netip.AddrFrom16([16]byte(hash[4:20]))
}

// StartHTTPServer is a helper that starts the HTTP server, which is configured
// to handle HTTP requests with the given handler.  It then returns the client
// and server URL.
func StartHTTPServer(tb testing.TB, handler http.Handler) (c *http.Client, u *url.URL) {
	tb.Helper()

	srv := httptest.NewServer(handler)
	tb.Cleanup(srv.Close)

	u, err := url.Parse(srv.URL)
	require.NoError(tb, err)

	return srv.Client(), u
}

// testTimeout is a timeout for tests.
//
// TODO(e.burkov):  Move into agdctest.
const testTimeout = 1 * time.Second

// StartLocalhostUpstream is a test helper that starts a DNS server on
// localhost.
func StartLocalhostUpstream(tb testing.TB, h dns.Handler) (addr *url.URL) {
	tb.Helper()

	// Do not close startCh to prevent sending to a closed channel on the
	// timeout path.
	startCh := make(chan netip.AddrPort, 1)

	errCh := make(chan error)

	srv := &dns.Server{
		Addr:         netutil.IPv4LocalhostZeroPortString,
		Net:          string(proxy.ProtoTCP),
		Handler:      h,
		ReadTimeout:  testTimeout,
		WriteTimeout: testTimeout,
	}
	srv.NotifyStartedFunc = func() {
		addrPort := srv.Listener.Addr()
		startCh <- netutil.NetAddrToAddrPort(addrPort)
	}

	go func() { errCh <- srv.ListenAndServe() }()

	select {
	case addrPort := <-startCh:
		addr = &url.URL{
			Scheme: string(proxy.ProtoTCP),
			Host:   addrPort.String(),
		}

		testutil.CleanupAndRequireSuccess(tb, func() (err error) { return <-errCh })
		testutil.CleanupAndRequireSuccess(tb, srv.Shutdown)
	case err := <-errCh:
		require.NoError(tb, err)
	case <-time.After(testTimeout):
		require.FailNow(tb, "timeout exceeded")
	}

	return addr
}

// WriteFile is a helper that writes data to a file with default permissions.
// Note, that it doesn't remove the file after test finishes.
//
// TODO(e.burkov):  Consider moving to golibs.
func WriteFile(tb testing.TB, filename, data string) {
	tb.Helper()

	err := os.WriteFile(filename, []byte(data), aghos.DefaultPermFile)
	require.NoError(tb, err)
}
