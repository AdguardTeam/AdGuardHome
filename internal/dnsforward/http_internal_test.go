package dnsforward

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/AdguardTeam/AdGuardHome/internal/agh"
	"github.com/AdguardTeam/AdGuardHome/internal/aghhttp"
	"github.com/AdguardTeam/AdGuardHome/internal/aghnet"
	"github.com/AdguardTeam/AdGuardHome/internal/aghtest"
	"github.com/AdguardTeam/AdGuardHome/internal/filtering"
	"github.com/AdguardTeam/dnsproxy/proxy"
	"github.com/AdguardTeam/dnsproxy/upstream"
	"github.com/AdguardTeam/golibs/httphdr"
	"github.com/AdguardTeam/golibs/netutil"
	"github.com/AdguardTeam/golibs/testutil"
	"github.com/miekg/dns"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TODO(e.burkov):  Use the better approach to testdata with a separate
// directory for each test, and a separate file for each subtest.  See the
// [configmigrate] package.

// TODO(e.burkov):  Don't leave the server running after a test finishes.

// emptySysResolvers is an empty [SystemResolvers] implementation that always
// returns nil.
type emptySysResolvers struct{}

// Addrs implements the aghnet.SystemResolvers interface for emptySysResolvers.
func (emptySysResolvers) Addrs() (addrs []netip.AddrPort) {
	return nil
}

// loadTestData loads the test data from the file with the given name into
// cases.
func loadTestData(tb testing.TB, casesFileName string, cases any) {
	tb.Helper()

	var f *os.File
	f, err := os.Open(filepath.Join("testdata", casesFileName))
	require.NoError(tb, err)
	testutil.CleanupAndRequireSuccess(tb, f.Close)

	err = json.NewDecoder(f).Decode(cases)
	require.NoError(tb, err)
}

const (
	jsonExt = ".json"

	// testBlockedRespTTL is the TTL for blocked responses to use in tests.
	testBlockedRespTTL = 10
)

func TestDNSForwardHTTP_handleGetConfig(t *testing.T) {
	filterConf := &filtering.Config{
		ProtectionEnabled:     true,
		BlockingMode:          filtering.BlockingModeDefault,
		BlockedResponseTTL:    testBlockedRespTTL,
		SafeBrowsingEnabled:   true,
		SafeBrowsingCacheSize: 1000,
		SafeSearchConf:        filtering.SafeSearchConfig{Enabled: true},
		SafeSearchCacheSize:   1000,
		ParentalCacheSize:     1000,
		CacheTime:             30,
	}
	forwardConf := ServerConfig{
		UDPListenAddrs:         []*net.UDPAddr{},
		TCPListenAddrs:         []*net.TCPAddr{},
		TLSConf:                &TLSConfig{},
		UpstreamDNS:            []string{"8.8.8.8:53", "8.8.4.4:53"},
		FallbackDNS:            []string{"9.9.9.10"},
		RatelimitSubnetLenIPv4: 24,
		RatelimitSubnetLenIPv6: 56,
		UpstreamMode:           proxy.UpstreamModeLoadBalance,
		EDNSClientSubnet:       &EDNSClientSubnet{Enabled: false},
		ClientsContainer:       EmptyClientsContainer{},
		ConfModifier:           agh.EmptyConfigModifier{},
		ServePlainDNS:          true,
	}
	s := createTestServer(t, filterConf, forwardConf, testTLSManager)
	s.sysResolvers = &emptySysResolvers{}

	require.NoError(t, s.Start(testutil.ContextWithTimeout(t, testTimeout)))
	testutil.CleanupAndRequireSuccess(t, func() (err error) {
		return s.Stop(testutil.ContextWithTimeout(t, testTimeout))
	})

	defaultConf := s.conf

	w := httptest.NewRecorder()

	testCases := []struct {
		conf func() ServerConfig
		name string
	}{{
		conf: func() ServerConfig {
			return defaultConf
		},
		name: "all_right",
	}, {
		conf: func() ServerConfig {
			conf := defaultConf
			conf.UpstreamMode = proxy.UpstreamModeFastestAddr

			return conf
		},
		name: "fastest_addr",
	}, {
		conf: func() ServerConfig {
			conf := defaultConf
			conf.UpstreamMode = proxy.UpstreamModeParallel

			return conf
		},
		name: "parallel",
	}}

	var data map[string]json.RawMessage
	loadTestData(t, t.Name()+jsonExt, &data)

	for _, tc := range testCases {
		caseWant, ok := data[tc.name]
		require.True(t, ok)

		t.Run(tc.name, func(t *testing.T) {
			t.Cleanup(w.Body.Reset)

			s.conf = tc.conf()
			s.handleGetConfig(w, httptest.NewRequest(http.MethodGet, "/", nil))

			cType := w.Header().Get(httphdr.ContentType)
			assert.Equal(t, aghhttp.HdrValApplicationJSON, cType)
			assert.JSONEq(t, string(caseWant), w.Body.String())
		})
	}
}

func TestDNSForwardHTTP_handleSetConfig(t *testing.T) {
	filterConf := &filtering.Config{
		ProtectionEnabled:     true,
		BlockingMode:          filtering.BlockingModeDefault,
		BlockedResponseTTL:    testBlockedRespTTL,
		SafeBrowsingEnabled:   true,
		SafeBrowsingCacheSize: 1000,
		SafeSearchConf:        filtering.SafeSearchConfig{Enabled: true},
		SafeSearchCacheSize:   1000,
		ParentalCacheSize:     1000,
		CacheTime:             30,
	}
	forwardConf := ServerConfig{
		UDPListenAddrs:         []*net.UDPAddr{},
		TCPListenAddrs:         []*net.TCPAddr{},
		TLSConf:                &TLSConfig{},
		UpstreamDNS:            []string{"8.8.8.8:53", "8.8.4.4:53"},
		RatelimitSubnetLenIPv4: 24,
		RatelimitSubnetLenIPv6: 56,
		UpstreamMode:           proxy.UpstreamModeLoadBalance,
		EDNSClientSubnet:       &EDNSClientSubnet{Enabled: false},
		ClientsContainer:       EmptyClientsContainer{},
		ConfModifier:           agh.EmptyConfigModifier{},
		ServePlainDNS:          true,
	}
	s := createTestServer(t, filterConf, forwardConf, testTLSManager)
	s.sysResolvers = &emptySysResolvers{}

	defaultConf := s.conf

	err := s.Start(testutil.ContextWithTimeout(t, testTimeout))
	assert.NoError(t, err)
	testutil.CleanupAndRequireSuccess(t, func() (err error) {
		return s.Stop(testutil.ContextWithTimeout(t, testTimeout))
	})

	w := httptest.NewRecorder()

	testCases := []struct {
		name    string
		wantSet string
	}{{
		name:    "upstream_dns",
		wantSet: "",
	}, {
		name:    "bootstraps",
		wantSet: "",
	}, {
		name:    "blocking_mode_good",
		wantSet: "",
	}, {
		name: "blocking_mode_bad",
		wantSet: "validating dns config: " +
			"blocking_ipv4 must be valid ipv4 on custom_ip blocking_mode",
	}, {
		name:    "ratelimit",
		wantSet: "",
	}, {
		name:    "ratelimit_subnet_len",
		wantSet: "",
	}, {
		name:    "ratelimit_whitelist_not_ip",
		wantSet: `decoding request: ParseAddr("not.ip"): unexpected character (at "not.ip")`,
	}, {
		name:    "edns_cs_enabled",
		wantSet: "",
	}, {
		name:    "edns_cs_use_custom",
		wantSet: "",
	}, {
		name:    "edns_cs_use_custom_bad_ip",
		wantSet: "decoding request: ParseAddr(\"bad.ip\"): unexpected character (at \"bad.ip\")",
	}, {
		name:    "dnssec_enabled",
		wantSet: "",
	}, {
		name:    "cache_size",
		wantSet: "",
	}, {
		name:    "cache_enabled",
		wantSet: "",
	}, {
		name:    "upstream_mode_parallel",
		wantSet: "",
	}, {
		name:    "upstream_mode_fastest_addr",
		wantSet: "",
	}, {
		name: "upstream_dns_bad",
		wantSet: `validating dns config: upstream servers: parsing error at index 0: ` +
			`cannot prepare the upstream: invalid address !!!: bad domain name "!!!": ` +
			`bad top-level domain name label "!!!": bad top-level domain name label rune '!'`,
	}, {
		name: "bootstraps_bad",
		wantSet: `validating dns config: checking bootstrap a: not a bootstrap: ParseAddr("a"): ` +
			`unable to parse IP`,
	}, {
		name:    "cache_bad_ttl",
		wantSet: `validating dns config: cache_ttl_min must be less than or equal to cache_ttl_max`,
	}, {
		name:    "upstream_mode_bad",
		wantSet: `validating dns config: upstream_mode: incorrect value "somethingelse"`,
	}, {
		name:    "local_ptr_upstreams_good",
		wantSet: "",
	}, {
		name: "local_ptr_upstreams_bad",
		wantSet: `validating dns config: private upstream servers: ` +
			`bad arpa domain name "non.arpa": not a reversed ip network`,
	}, {
		name:    "local_ptr_upstreams_null",
		wantSet: "",
	}, {
		name:    "fallbacks",
		wantSet: "",
	}, {
		name:    "blocked_response_ttl",
		wantSet: "",
	}, {
		name:    "multiple_domain_specific_upstreams",
		wantSet: "",
	}}

	var data map[string]struct {
		Req  json.RawMessage `json:"req"`
		Want json.RawMessage `json:"want"`
	}

	testData := t.Name() + jsonExt
	loadTestData(t, testData, &data)

	for _, tc := range testCases {
		// NOTE:  Do not use require.Contains, because the size of the data
		// prevents it from printing a meaningful error message.
		caseData, ok := data[tc.name]
		require.Truef(t, ok, "%q does not contain test data for test case %s", testData, tc.name)

		t.Run(tc.name, func(t *testing.T) {
			t.Cleanup(func() {
				s.dnsFilter.SetBlockingMode(
					filtering.BlockingModeDefault,
					netip.Addr{},
					netip.Addr{},
				)
				s.conf = defaultConf
				s.conf.Config.EDNSClientSubnet = &EDNSClientSubnet{}
				s.dnsFilter.SetBlockedResponseTTL(testBlockedRespTTL)
			})

			rBody := io.NopCloser(bytes.NewReader(caseData.Req))
			var r *http.Request
			r, err = http.NewRequest(http.MethodPost, "http://example.com", rBody)
			require.NoError(t, err)

			s.handleSetConfig(w, r)
			assert.Equal(t, tc.wantSet, strings.TrimSuffix(w.Body.String(), "\n"))
			w.Body.Reset()

			s.handleGetConfig(w, httptest.NewRequest(http.MethodGet, "/", nil))
			assert.JSONEq(t, string(caseData.Want), w.Body.String())
			w.Body.Reset()
		})
	}
}

func TestServer_HandleSetConfig_cacheTTL(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		body     string
		wantCode int
		wantMin  uint32
		wantMax  uint32
	}{{
		name:     "min_above_current_max",
		body:     `{"cache_ttl_min":120}`,
		wantCode: http.StatusBadRequest,
		wantMin:  30,
		wantMax:  60,
	}, {
		name:     "max_below_current_min",
		body:     `{"cache_ttl_max":15}`,
		wantCode: http.StatusBadRequest,
		wantMin:  30,
		wantMax:  60,
	}, {
		name:     "invalid_ttl_with_other_changes",
		body:     `{"disable_ipv6":true,"cache_ttl_min":120}`,
		wantCode: http.StatusBadRequest,
		wantMin:  30,
		wantMax:  60,
	}, {
		name:     "equal_bounds",
		body:     `{"cache_ttl_min":60}`,
		wantCode: http.StatusOK,
		wantMin:  60,
		wantMax:  60,
	}, {
		name:     "clear_max",
		body:     `{"cache_ttl_max":0}`,
		wantCode: http.StatusOK,
		wantMin:  30,
		wantMax:  0,
	}, {
		name:     "clear_min",
		body:     `{"cache_ttl_min":0}`,
		wantCode: http.StatusOK,
		wantMin:  0,
		wantMax:  60,
	}}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			applied := false
			modifier := &aghtest.ConfigModifier{}
			modifier.OnApply = func(_ context.Context) { applied = true }

			conf := ServerConfig{
				CacheMinTTL:      30,
				CacheMaxTTL:      60,
				EDNSClientSubnet: &EDNSClientSubnet{},
				UDPListenAddrs:   []*net.UDPAddr{},
				TCPListenAddrs:   []*net.TCPAddr{},
				TLSConf:          &TLSConfig{},
				UpstreamDNS:      []string{"192.0.2.1:53"},
				UpstreamMode:     proxy.UpstreamModeLoadBalance,
				ClientsContainer: EmptyClientsContainer{},
				ConfModifier:     modifier,
				ServePlainDNS:    true,
			}
			filterConf := &filtering.Config{BlockingMode: filtering.BlockingModeDefault}
			s := createTestServer(t, filterConf, conf, testTLSManager)
			s.sysResolvers = &emptySysResolvers{}
			startDeferStop(t, s)

			w := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tc.body))
			s.handleSetConfig(w, r)

			assert.Equalf(t, tc.wantCode, w.Code, "response: %s", w.Body.String())
			assert.Equal(t, tc.wantCode == http.StatusOK, applied)
			assert.False(t, s.conf.AAAADisabled)
			assert.Equal(t, tc.wantMin, s.conf.CacheMinTTL)
			assert.Equal(t, tc.wantMax, s.conf.CacheMaxTTL)
		})
	}
}

func TestServer_HandleSetConfig_upstreamFile(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	aghtest.WriteFile(t, filepath.Join(dir, "valid"), "8.8.8.8:53\n# comment\n\n1.1.1.1:53\n")
	aghtest.WriteFile(t, filepath.Join(dir, "empty"), "# comment\n\n")
	aghtest.WriteFile(t, filepath.Join(dir, "invalid"), "SECRET: value/with:colons and spaces\n")

	filterConf := &filtering.Config{
		ProtectionEnabled:     true,
		BlockingMode:          filtering.BlockingModeDefault,
		BlockedResponseTTL:    testBlockedRespTTL,
		SafeBrowsingEnabled:   true,
		SafeBrowsingCacheSize: 1000,
		SafeSearchConf:        filtering.SafeSearchConfig{Enabled: true},
		SafeSearchCacheSize:   1000,
		ParentalCacheSize:     1000,
		CacheTime:             30,
	}
	forwardConf := ServerConfig{
		UDPListenAddrs:         []*net.UDPAddr{},
		TCPListenAddrs:         []*net.TCPAddr{},
		TLSConf:                &TLSConfig{},
		UpstreamDNS:            []string{"192.0.2.1:53"},
		RatelimitSubnetLenIPv4: 24,
		RatelimitSubnetLenIPv6: 56,
		UpstreamMode:           proxy.UpstreamModeLoadBalance,
		EDNSClientSubnet:       &EDNSClientSubnet{Enabled: false},
		ClientsContainer:       EmptyClientsContainer{},
		ConfModifier:           agh.EmptyConfigModifier{},
		ServePlainDNS:          true,
	}
	s := createTestServer(t, filterConf, forwardConf, testTLSManager)
	s.sysResolvers = &emptySysResolvers{}

	ctx := testutil.ContextWithTimeout(t, testTimeout)
	require.NoError(t, s.Start(ctx))
	testutil.CleanupAndRequireSuccess(t, func() (err error) { return s.Stop(ctx) })

	defaultConf := s.conf

	testCases := []struct {
		name         string
		upstreamFile string
		wantSuccess  bool
	}{{
		name:         "valid",
		upstreamFile: filepath.Join(dir, "valid"),
		wantSuccess:  true,
	}, {
		name:         "empty",
		upstreamFile: filepath.Join(dir, "empty"),
		wantSuccess:  false,
	}, {
		name:         "missing",
		upstreamFile: filepath.Join(dir, "missing"),
		wantSuccess:  false,
	}, {
		name:         "invalid",
		upstreamFile: filepath.Join(dir, "invalid"),
		wantSuccess:  false,
	}}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			// Don't parallelize this test as it modifies the common server's
			// configuration.
			t.Cleanup(func() {
				s.conf = defaultConf
				s.conf.Config.EDNSClientSubnet = &EDNSClientSubnet{}
			})

			reqBody, reqErr := json.Marshal(map[string]string{
				"upstream_dns_file": tc.upstreamFile,
			})
			require.NoError(t, reqErr)

			r, reqErr := http.NewRequest(
				http.MethodPost,
				"http://home.example",
				bytes.NewReader(reqBody),
			)
			require.NoError(t, reqErr)

			w := httptest.NewRecorder()
			s.handleSetConfig(w, r)

			if tc.wantSuccess {
				assert.Equal(t, http.StatusOK, w.Code)
				assert.Empty(t, w.Body.String())

				return
			}

			wantBody := "validating dns config: " + errBadUpstreamFile.Error() + "\n"

			assert.Equal(t, http.StatusBadRequest, w.Code)
			assert.Equal(t, wantBody, w.Body.String())
		})
	}
}

func TestServer_HandleSetConfig_deletedUpstreamFile(t *testing.T) {
	dir := t.TempDir()

	initialFileName := filepath.Join(dir, "initial")
	aghtest.WriteFile(t, initialFileName, "192.0.2.1:53\n")

	filterConf := &filtering.Config{
		ProtectionEnabled:     true,
		BlockingMode:          filtering.BlockingModeDefault,
		BlockedResponseTTL:    testBlockedRespTTL,
		SafeBrowsingEnabled:   true,
		SafeBrowsingCacheSize: 1000,
		SafeSearchConf:        filtering.SafeSearchConfig{Enabled: true},
		SafeSearchCacheSize:   1000,
		ParentalCacheSize:     1000,
		CacheTime:             30,
	}
	forwardConf := ServerConfig{
		UDPListenAddrs:         []*net.UDPAddr{},
		TCPListenAddrs:         []*net.TCPAddr{},
		TLSConf:                &TLSConfig{},
		UpstreamDNSFileName:    initialFileName,
		RatelimitSubnetLenIPv4: 24,
		RatelimitSubnetLenIPv6: 56,
		UpstreamMode:           proxy.UpstreamModeLoadBalance,
		EDNSClientSubnet:       &EDNSClientSubnet{Enabled: false},
		ClientsContainer:       EmptyClientsContainer{},
		ConfModifier:           agh.EmptyConfigModifier{},
		ServePlainDNS:          true,
	}

	s := createTestServer(t, filterConf, forwardConf, testTLSManager)
	s.sysResolvers = &emptySysResolvers{}

	ctx := testutil.ContextWithTimeout(t, testTimeout)
	require.NoError(t, s.Start(ctx))
	testutil.CleanupAndRequireSuccess(t, func() (err error) { return s.Stop(ctx) })

	// The validation doesn't catch the removed upstream file if the server is
	// already configured with it.
	require.NoError(t, os.Remove(initialFileName))

	reqBody, reqErr := json.Marshal(map[string]string{
		"upstream_dns_file": initialFileName,
	})
	require.NoError(t, reqErr)

	r, reqErr := http.NewRequest(
		http.MethodPost,
		"http://home.example",
		bytes.NewReader(reqBody),
	)
	require.NoError(t, reqErr)

	w := httptest.NewRecorder()
	s.handleSetConfig(w, r)

	assert.Equal(t, http.StatusInternalServerError, w.Code)
	// Don't assert the error message, as it differs across platforms.
}

func TestServer_HandleSetConfig_emptyUpstreamFile(t *testing.T) {
	dir := t.TempDir()

	initialFileName := filepath.Join(dir, "initial")
	aghtest.WriteFile(t, initialFileName, "192.0.2.1:53\n192.0.2.2:53")

	filterConf := &filtering.Config{
		ProtectionEnabled:     true,
		BlockingMode:          filtering.BlockingModeDefault,
		BlockedResponseTTL:    testBlockedRespTTL,
		SafeBrowsingEnabled:   true,
		SafeBrowsingCacheSize: 1000,
		SafeSearchConf:        filtering.SafeSearchConfig{Enabled: true},
		SafeSearchCacheSize:   1000,
		ParentalCacheSize:     1000,
		CacheTime:             30,
	}
	forwardConf := ServerConfig{
		UDPListenAddrs:         []*net.UDPAddr{},
		TCPListenAddrs:         []*net.TCPAddr{},
		TLSConf:                &TLSConfig{},
		UpstreamDNSFileName:    initialFileName,
		RatelimitSubnetLenIPv4: 24,
		RatelimitSubnetLenIPv6: 56,
		UpstreamMode:           proxy.UpstreamModeLoadBalance,
		EDNSClientSubnet:       &EDNSClientSubnet{Enabled: false},
		ClientsContainer:       EmptyClientsContainer{},
		ConfModifier:           agh.EmptyConfigModifier{},
		ServePlainDNS:          true,
	}

	s := createTestServer(t, filterConf, forwardConf, testTLSManager)
	s.sysResolvers = &emptySysResolvers{}

	ctx := testutil.ContextWithTimeout(t, testTimeout)
	require.NoError(t, s.Start(ctx))
	testutil.CleanupAndRequireSuccess(t, func() (err error) { return s.Stop(ctx) })

	reqBody, reqErr := json.Marshal(map[string]string{
		"upstream_dns_file": "",
	})
	require.NoError(t, reqErr)

	r, reqErr := http.NewRequest(
		http.MethodPost,
		"http://home.example",
		bytes.NewReader(reqBody),
	)
	require.NoError(t, reqErr)

	w := httptest.NewRecorder()
	s.handleSetConfig(w, r)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Empty(t, w.Body.String())

	// Expect the default set of upstreams to be used when the upstream DNS file
	// is empty.
	assert.Len(t, s.conf.UpstreamConfig.Upstreams, len(defaultDNSUpstream))
}

// newLocalUpstreamListener creates a local upstream listener and returns its
// address.  The listener is started in a separate goroutine and stopped when
// the tb's test is finished.
func newLocalUpstreamListener(tb testing.TB, port uint16, h dns.Handler) (real netip.AddrPort) {
	tb.Helper()

	startCh := make(chan struct{})
	upsSrv := &dns.Server{
		Addr:              netip.AddrPortFrom(netutil.IPv4Localhost(), port).String(),
		Net:               "tcp",
		Handler:           h,
		NotifyStartedFunc: func() { close(startCh) },
	}

	pt := testutil.NewPanicT(tb)
	go func() {
		err := upsSrv.ListenAndServe()
		require.NoError(pt, err)
	}()

	<-startCh
	testutil.CleanupAndRequireSuccess(tb, upsSrv.Shutdown)

	return testutil.RequireTypeAssert[*net.TCPAddr](tb, upsSrv.Listener.Addr()).AddrPort()
}

func TestServer_HandleTestUpstreamDNS(t *testing.T) {
	hdlr := dns.HandlerFunc(func(w dns.ResponseWriter, m *dns.Msg) {
		err := w.WriteMsg(new(dns.Msg).SetReply(m))
		require.NoError(testutil.NewPanicT(t), err)
	})

	ups := (&url.URL{
		Scheme: "tcp",
		Host:   newLocalUpstreamListener(t, 0, hdlr).String(),
	}).String()

	const (
		upsTimeout = 100 * time.Millisecond

		hostsFileName = "hosts"
		upstreamHost  = "custom.localhost"
	)

	hostsListener := newLocalUpstreamListener(t, 0, hdlr)
	hostsUps := (&url.URL{
		Scheme: "tcp",
		Host:   netutil.JoinHostPort(upstreamHost, hostsListener.Port()),
	}).String()

	watcher := aghtest.NewFSWatcher()
	watcher.OnEvents = func() (e <-chan struct{}) { return nil }
	watcher.OnAdd = func(_ string) (err error) { return nil }
	watcher.OnShutdown = func(_ context.Context) (err error) { return nil }

	ctx := testutil.ContextWithTimeout(t, testTimeout)
	hc, err := aghnet.NewHostsContainer(
		ctx,
		testLogger,
		fstest.MapFS{
			hostsFileName: &fstest.MapFile{
				Data: []byte(hostsListener.Addr().String() + " " + upstreamHost),
			},
		},
		watcher,
		hostsFileName,
	)
	require.NoError(t, err)

	srv := createTestServer(
		t,
		&filtering.Config{
			BlockingMode: filtering.BlockingModeDefault,
			EtcHosts:     hc,
		},
		ServerConfig{
			UDPListenAddrs:   []*net.UDPAddr{{}},
			TCPListenAddrs:   []*net.TCPAddr{{}},
			UpstreamTimeout:  upsTimeout,
			TLSConf:          &TLSConfig{},
			UpstreamMode:     proxy.UpstreamModeLoadBalance,
			EDNSClientSubnet: &EDNSClientSubnet{Enabled: false},
			ClientsContainer: EmptyClientsContainer{},
			ServePlainDNS:    true,
		},
		testTLSManager,
	)
	srv.etcHosts = upstream.NewHostsResolver(hc)
	startDeferStop(t, srv)

	testCases := []struct {
		body     map[string]any
		wantResp map[string]any
		name     string
	}{{
		body: map[string]any{
			"upstream_dns": []string{hostsUps},
		},
		wantResp: map[string]any{
			hostsUps: "OK",
		},
		name: "etc_hosts",
	}, {
		body: map[string]any{
			"upstream_dns": []string{ups, "#this.is.comment"},
		},
		wantResp: map[string]any{
			ups: "OK",
		},
		name: "comment_mix",
	}}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			var reqBody []byte
			reqBody, err = json.Marshal(tc.body)
			require.NoError(t, err)

			w := httptest.NewRecorder()

			var r *http.Request
			r, err = http.NewRequest(http.MethodPost, "", bytes.NewReader(reqBody))
			require.NoError(t, err)

			srv.handleTestUpstreamDNS(w, r)
			require.Equal(t, http.StatusOK, w.Code)

			resp := map[string]any{}
			err = json.NewDecoder(w.Body).Decode(&resp)
			require.NoError(t, err)

			assert.Equal(t, tc.wantResp, resp)
		})
	}

	t.Run("timeout", func(t *testing.T) {
		pt := testutil.NewPanicT(t)
		slowHandler := dns.HandlerFunc(func(w dns.ResponseWriter, m *dns.Msg) {
			time.Sleep(upsTimeout * 2)
			writeErr := w.WriteMsg(new(dns.Msg).SetReply(m))
			require.NoError(pt, writeErr)
		})
		sleepyUps := (&url.URL{
			Scheme: "tcp",
			Host:   newLocalUpstreamListener(t, 0, slowHandler).String(),
		}).String()

		req := map[string]any{
			"upstream_dns": []string{sleepyUps},
		}

		var reqBody []byte
		reqBody, err = json.Marshal(req)
		require.NoError(t, err)

		w := httptest.NewRecorder()

		var r *http.Request
		r, err = http.NewRequest(http.MethodPost, "", bytes.NewReader(reqBody))
		require.NoError(t, err)

		srv.handleTestUpstreamDNS(w, r)
		require.Equal(t, http.StatusOK, w.Code)

		resp := map[string]any{}
		err = json.NewDecoder(w.Body).Decode(&resp)
		require.NoError(t, err)

		require.Contains(t, resp, sleepyUps)
		sleepyRes := testutil.RequireTypeAssert[string](t, resp[sleepyUps])

		assert.True(t, strings.HasSuffix(sleepyRes, "i/o timeout"))
	})
}
