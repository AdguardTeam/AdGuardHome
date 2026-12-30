package dnsforward

import (
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/AdguardTeam/dnsproxy/upstream"
	"github.com/AdguardTeam/golibs/container"
	"github.com/AdguardTeam/golibs/netutil"
	"github.com/AdguardTeam/golibs/testutil"
	"github.com/miekg/dns"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// staticResolvers provides fixed system resolvers for tests.
type staticResolvers []netip.AddrPort

// Addrs implements the [SystemResolvers] interface for staticResolvers.
func (rs staticResolvers) Addrs() (addrs []netip.AddrPort) { return rs }

func TestNewPrivateConfig(t *testing.T) {
	t.Parallel()

	const (
		own      = "127.0.0.1:53"
		system   = "127.0.0.1:5353"
		explicit = "192.0.2.1:53"
		zone     = "[/10.in-addr.arpa/]"
		exclude  = "[/1.10.in-addr.arpa/]#"

		noDefault = "default upstreams: no value"
	)

	self := netip.MustParseAddrPort(own)
	resolvers := staticResolvers{self, netip.MustParseAddrPort(system)}

	testCases := []struct {
		name        string
		wantDefault string
		wantErr     string
		addrs       []string
		system      staticResolvers
	}{{
		name:        "empty",
		wantDefault: system,
		system:      resolvers,
	}, {
		name:        "domain_specific",
		wantDefault: system,
		addrs:       []string{zone + explicit, exclude},
		system:      resolvers,
	}, {
		name:        "exclusion_only",
		wantDefault: system,
		addrs:       []string{exclude},
		system:      resolvers,
	}, {
		name:        "explicit_default",
		wantDefault: explicit,
		addrs:       []string{explicit, exclude},
		system:      resolvers,
	}, {
		name:        "mixed_zone",
		wantDefault: system,
		addrs:       []string{zone + own, zone + explicit},
		system:      resolvers,
	}, {
		name:    "own_default",
		wantErr: noDefault,
		addrs:   []string{own, zone + explicit},
		system:  resolvers,
	}, {
		name:    "own_domain_specific",
		wantErr: noDefault,
		addrs:   []string{zone + own},
		system:  resolvers,
	}, {
		name:    "own_exact_with_wildcard",
		wantErr: noDefault,
		addrs:   []string{"[/d.f.ip6.arpa/]" + own, "[/*.d.f.ip6.arpa/]" + explicit},
		system:  resolvers,
	}, {
		name:    "no_usable_system_resolver",
		wantErr: noDefault,
		addrs:   []string{zone + explicit},
		system:  staticResolvers{self},
	}, {
		name:    "non_private",
		wantErr: `reversed subnet in "8.in-addr.arpa." is not private`,
		addrs:   []string{"[/8.in-addr.arpa/]#"},
		system:  resolvers,
	}, {
		name:    "comments_only",
		wantErr: "no upstream specified",
		addrs:   []string{"# comment"},
		system:  resolvers,
	}}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			rs := slices.Clone(tc.system)
			uc, err := newPrivateConfig(
				t.Context(),
				testLogger,
				tc.addrs,
				container.NewMapSet(self),
				rs,
				netutil.SubnetSetFunc(netutil.IsLocallyServed),
				newValidationUpstreamOptions(),
			)
			testutil.CleanupAndRequireSuccess(t, uc.Close)

			assert.Equal(t, tc.system, rs)
			if tc.wantErr != "" {
				var rdnsErr *PrivateRDNSError
				require.ErrorAs(t, err, &rdnsErr)

				assert.EqualError(t, err, tc.wantErr)

				return
			}

			require.NoError(t, err)
			require.Len(t, uc.Upstreams, 1)

			assert.Equal(t, tc.wantDefault, uc.Upstreams[0].Address())
			if slices.Contains(tc.addrs, exclude) {
				assert.Contains(t, uc.DomainReservedUpstreams, "1.10.in-addr.arpa.")
				assert.Empty(t, uc.DomainReservedUpstreams["1.10.in-addr.arpa."])
			}

			if slices.Contains(tc.addrs, zone+explicit) {
				ups := uc.DomainReservedUpstreams["10.in-addr.arpa."]
				require.Len(t, ups, 1)

				assert.Equal(t, explicit, ups[0].Address())
			}
		})
	}
}

func TestUpstreamConfigValidator(t *testing.T) {
	pt := testutil.NewPanicT(t)

	goodHandler := dns.HandlerFunc(func(w dns.ResponseWriter, m *dns.Msg) {
		err := w.WriteMsg(new(dns.Msg).SetReply(m))
		require.NoError(pt, err)
	})
	badHandler := dns.HandlerFunc(func(w dns.ResponseWriter, _ *dns.Msg) {
		err := w.WriteMsg(new(dns.Msg))
		require.NoError(pt, err)
	})

	goodUps := (&url.URL{
		Scheme: "tcp",
		Host:   newLocalUpstreamListener(t, 0, goodHandler).String(),
	}).String()
	badUps := (&url.URL{
		Scheme: "tcp",
		Host:   newLocalUpstreamListener(t, 0, badHandler).String(),
	}).String()

	goodAndBadUps := strings.Join([]string{goodUps, badUps}, " ")

	// upsTimeout restricts the checking process to prevent the test from
	// hanging.
	const upsTimeout = 100 * time.Millisecond

	testCases := []struct {
		want     map[string]string
		name     string
		general  []string
		fallback []string
		private  []string
	}{{
		name:    "success",
		general: []string{goodUps},
		want: map[string]string{
			goodUps: "OK",
		},
	}, {
		name:    "broken",
		general: []string{badUps},
		want: map[string]string{
			badUps: `couldn't communicate with upstream: exchanging with ` +
				badUps + ` over tcp: dns: id mismatch`,
		},
	}, {
		name:    "both",
		general: []string{goodUps, badUps, goodUps},
		want: map[string]string{
			goodUps: "OK",
			badUps: `couldn't communicate with upstream: exchanging with ` +
				badUps + ` over tcp: dns: id mismatch`,
		},
	}, {
		name:    "domain_specific_error",
		general: []string{"[/domain.example/]" + badUps},
		want: map[string]string{
			badUps: `WARNING: couldn't communicate ` +
				`with upstream: exchanging with ` + badUps + ` over tcp: ` +
				`dns: id mismatch`,
		},
	}, {
		name:     "fallback_success",
		fallback: []string{goodUps},
		want: map[string]string{
			goodUps: "OK",
		},
	}, {
		name:     "fallback_broken",
		fallback: []string{badUps},
		want: map[string]string{
			badUps: `couldn't communicate with upstream: exchanging with ` +
				badUps + ` over tcp: dns: id mismatch`,
		},
	}, {
		name:    "multiple_domain_specific_upstreams",
		general: []string{"[/domain.example/]" + goodAndBadUps},
		want: map[string]string{
			goodUps: "OK",
			badUps: `WARNING: couldn't communicate ` +
				`with upstream: exchanging with ` + badUps + ` over tcp: ` +
				`dns: id mismatch`,
		},
	}, {
		name:    "bad_specification",
		general: []string{"[/domain.example/]/]1.2.3.4"},
		want: map[string]string{
			"[/domain.example/]/]1.2.3.4": generalTextLabel + " 1: parsing error",
		},
	}, {
		name:     "all_different",
		general:  []string{"[/domain.example/]" + goodAndBadUps},
		fallback: []string{"[/domain.example/]" + goodAndBadUps},
		private:  []string{"[/domain.example/]" + goodAndBadUps},
		want: map[string]string{
			goodUps: "OK",
			badUps: `WARNING: couldn't communicate ` +
				`with upstream: exchanging with ` + badUps + ` over tcp: ` +
				`dns: id mismatch`,
		},
	}, {
		name:     "bad_specific_domains",
		general:  []string{"[/example/]/]" + goodUps},
		fallback: []string{"[/example/" + goodUps},
		private:  []string{"[/example//bad.123/]" + goodUps},
		want: map[string]string{
			"[/example/]/]" + goodUps:        generalTextLabel + " 1: parsing error",
			"[/example/" + goodUps:           fallbackTextLabel + " 1: parsing error",
			"[/example//bad.123/]" + goodUps: privateTextLabel + " 1: parsing error",
		},
	}, {
		name: "bad_proto",
		general: []string{
			"bad://1.2.3.4",
		},
		want: map[string]string{
			"bad://1.2.3.4": generalTextLabel + " 1: parsing error",
		},
	}, {
		name: "truncated_line",
		general: []string{
			"This is a very long line.  It will cause a parsing error and will be truncated here.",
		},
		want: map[string]string{
			"This is a very long line.  It will cause a parsing error and will be truncated …": "upstream_dns 1: parsing error",
		},
	}}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := testutil.ContextWithTimeout(t, testTimeout)
			opts := &upstream.Options{
				Logger:    testLogger,
				Timeout:   upsTimeout,
				Bootstrap: net.DefaultResolver,
			}

			cv := newUpstreamConfigValidator(ctx, tc.general, tc.fallback, tc.private, opts)

			cv.check(ctx, testLogger)
			cv.close()

			assert.Equal(t, tc.want, cv.status(ctx, testLogger))
		})
	}
}

func TestUpstreamConfigValidator_Check_once(t *testing.T) {
	type signal = struct{}

	reqCh := make(chan signal)
	hdlr := dns.HandlerFunc(func(w dns.ResponseWriter, m *dns.Msg) {
		pt := testutil.NewPanicT(t)
		err := w.WriteMsg(new(dns.Msg).SetReply(m))
		require.NoError(pt, err)

		testutil.RequireSend(pt, reqCh, signal{}, testTimeout)
	})

	addr := (&url.URL{
		Scheme: "tcp",
		Host:   newLocalUpstreamListener(t, 0, hdlr).String(),
	}).String()
	twoAddrs := strings.Join([]string{addr, addr}, " ")

	wantStatus := map[string]string{
		addr: "OK",
	}

	testCases := []struct {
		name string
		ups  []string
	}{{
		name: "common",
		ups:  []string{addr, addr, addr},
	}, {
		name: "domain-specific",
		ups:  []string{"[/one.example/]" + addr, "[/two.example/]" + twoAddrs},
	}, {
		name: "both",
		ups:  []string{addr, "[/one.example/]" + addr, addr, "[/two.example/]" + twoAddrs},
	}}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := testutil.ContextWithTimeout(t, testTimeout)
			cv := newUpstreamConfigValidator(ctx, tc.ups, nil, nil, &upstream.Options{
				Logger:  testLogger,
				Timeout: testTimeout,
			})

			pt := testutil.NewPanicT(t)
			go func() {
				cv.check(ctx, testLogger)
				testutil.RequireSend(pt, reqCh, signal{}, testTimeout)
			}()

			// Wait for the only request to be sent.
			testutil.RequireReceive(t, reqCh, testTimeout)

			// Wait for the check to finish.
			testutil.RequireReceive(t, reqCh, testTimeout)

			cv.close()
			require.Equal(t, wantStatus, cv.status(ctx, testLogger))
		})
	}
}
