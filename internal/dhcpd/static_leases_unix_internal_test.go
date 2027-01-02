//go:build darwin || freebsd || linux || openbsd

package dhcpd

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"testing"
	"time"

	"github.com/AdguardTeam/AdGuardHome/internal/agh"
	"github.com/AdguardTeam/AdGuardHome/internal/aghtest"
	"github.com/AdguardTeam/AdGuardHome/internal/configmgr"
	"github.com/AdguardTeam/AdGuardHome/internal/dhcpsvc"
	"github.com/AdguardTeam/golibs/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mustMAC parses s as a MAC address and panics on error.
func mustMAC(s string) (mac net.HardwareAddr) {
	mac, err := net.ParseMAC(s)
	if err != nil {
		panic(err)
	}

	return mac
}

// staticLeasesPointer returns a pointer to leases.
func staticLeasesPointer(leases []configmgr.StaticLease) (p *[]configmgr.StaticLease) {
	return &leases
}

// newStaticLeaseTestServer creates a DHCP server with the provided static
// leases for tests.
func newStaticLeaseTestServer(
	t *testing.T,
	dir string,
	enabled bool,
	conf4 V4ServerConf,
	leases *[]configmgr.StaticLease,
	modifier agh.ConfigModifier,
) (s *server) {
	t.Helper()

	ctx := testutil.ContextWithTimeout(t, testTimeout)
	s, err := Create(ctx, &ServerConfig{
		Logger:       testLogger,
		Enabled:      enabled,
		Conf4:        conf4,
		DataDir:      dir,
		ConfModifier: modifier,
		StaticLeases: leases,
	})
	require.NoError(t, err)

	return s
}

func TestCreate_StaticLeases(t *testing.T) {
	t.Parallel()

	staticMACStr := "66:66:66:66:66:66"
	staticMAC := mustMAC(staticMACStr)
	staticIP := netip.MustParseAddr("192.168.10.115")

	writeLeasesDB := func(t *testing.T, dir string) {
		t.Helper()

		expiry := time.Now().Add(time.Hour).Format(time.RFC3339)
		leases := []*dbLease{{
			Expiry:   expiry,
			IP:       netip.MustParseAddr("192.168.10.103"),
			Hostname: "dynamic-keep",
			HWAddr:   "55:55:55:55:55:55",
		}, {
			Expiry:   expiry,
			IP:       netip.MustParseAddr("192.168.10.104"),
			Hostname: "dynamic-mac",
			HWAddr:   staticMACStr,
		}, {
			Expiry:   expiry,
			IP:       staticIP,
			Hostname: "dynamic-ip",
			HWAddr:   "77:77:77:77:77:77",
		}, {
			Expiry:   expiry,
			IP:       netip.MustParseAddr("192.168.10.105"),
			Hostname: "printer",
			HWAddr:   "88:88:88:88:88:88",
		}, {
			IP:       netip.MustParseAddr("192.168.10.20"),
			Hostname: "old-static",
			HWAddr:   "11:11:11:11:11:11",
			IsStatic: true,
		}}

		err := writeDB(filepath.Join(dir, dataFilename), leases)
		require.NoError(t, err)
	}

	testCases := []struct {
		name    string
		leases  *[]configmgr.StaticLease
		enabled bool
		conf4   V4ServerConf

		// wantStat is the expected static leases; nil means unmanaged.
		wantStat *[]configmgr.StaticLease

		// wantDyn are the expected dynamic hostnames.
		wantDyn []string
	}{{
		name: "managed",
		leases: staticLeasesPointer([]configmgr.StaticLease{{
			HWAddr:   staticMAC,
			IP:       staticIP,
			Hostname: "Printer",
		}}),
		enabled: true,
		conf4:   *defaultV4ServerConf(),
		wantStat: &[]configmgr.StaticLease{{
			HWAddr:   staticMAC,
			IP:       staticIP,
			Hostname: "printer",
		}},
		wantDyn: []string{"dynamic-keep"},
	}, {
		name:     "managed_empty",
		leases:   staticLeasesPointer([]configmgr.StaticLease{}),
		enabled:  true,
		conf4:    *defaultV4ServerConf(),
		wantStat: &[]configmgr.StaticLease{},
		wantDyn: []string{
			"dynamic-ip",
			"dynamic-keep",
			"dynamic-mac",
			"printer",
		},
	}, {
		name:    "unmanaged",
		leases:  nil,
		enabled: true,
		conf4:   *defaultV4ServerConf(),
		wantDyn: []string{
			"dynamic-ip",
			"dynamic-keep",
			"dynamic-mac",
			"printer",
		},
	}, {
		name: "managed_disabled_no_conf4",
		leases: staticLeasesPointer([]configmgr.StaticLease{{
			HWAddr:   staticMAC,
			IP:       staticIP,
			Hostname: "Printer",
		}}),
		enabled: false,
		conf4:   V4ServerConf{},
		wantStat: &[]configmgr.StaticLease{{
			HWAddr:   staticMAC,
			IP:       staticIP,
			Hostname: "printer",
		}},
		wantDyn: []string{"dynamic-keep"},
	}}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			writeLeasesDB(t, dir)

			s := newStaticLeaseTestServer(
				t,
				dir,
				tc.enabled,
				tc.conf4,
				tc.leases,
				agh.EmptyConfigModifier{},
			)

			gotStatic := s.srv4.GetLeases(LeasesStatic)
			if tc.leases == nil {
				require.Len(t, gotStatic, 1)
				assert.Equal(t, "old-static", gotStatic[0].Hostname)
			} else {
				require.NotNil(t, tc.wantStat)
				require.Len(t, gotStatic, len(*tc.wantStat))
				for i, want := range *tc.wantStat {
					assert.Equal(t, want.Hostname, gotStatic[i].Hostname)
					assert.Equal(t, want.IP, gotStatic[i].IP)
					assert.Equal(t, want.HWAddr.String(), gotStatic[i].HWAddr.String())
				}
			}

			gotDynamic := s.srv4.GetLeases(LeasesDynamic)
			gotNames := make([]string, 0, len(gotDynamic))
			for _, l := range gotDynamic {
				gotNames = append(gotNames, l.Hostname)
			}

			assert.ElementsMatch(t, tc.wantDyn, gotNames)
		})
	}
}

func TestServer_StaticLeasesSync(t *testing.T) {
	t.Parallel()

	ctx := testutil.ContextWithTimeout(t, testTimeout)
	applyCount := 0
	modifier := &aghtest.ConfigModifier{
		OnApply: func(_ context.Context) {
			applyCount++
		},
	}
	managed := []configmgr.StaticLease{{
		HWAddr:   mustMAC("11:11:11:11:11:11"),
		IP:       netip.MustParseAddr("192.168.10.10"),
		Hostname: "first",
	}, {
		HWAddr:   mustMAC("22:22:22:22:22:22"),
		IP:       netip.MustParseAddr("192.168.10.11"),
		Hostname: "second",
	}}

	s := newStaticLeaseTestServer(
		t,
		t.TempDir(),
		true,
		*defaultV4ServerConf(),
		&managed,
		modifier,
	)

	assert.Equal(t, []configmgr.StaticLease{
		managed[0],
		managed[1],
	}, *s.conf.StaticLeases)

	w := handleLease(t, &leaseStatic{
		HWAddr:   "33:33:33:33:33:33",
		IP:       netip.MustParseAddr("192.168.10.12"),
		Hostname: "third",
	}, s.handleDHCPAddStaticLease)
	assert.Equal(t, http.StatusOK, w.Code)

	assert.Equal(t, []configmgr.StaticLease{{
		HWAddr:   mustMAC("11:11:11:11:11:11"),
		IP:       netip.MustParseAddr("192.168.10.10"),
		Hostname: "first",
	}, {
		HWAddr:   mustMAC("22:22:22:22:22:22"),
		IP:       netip.MustParseAddr("192.168.10.11"),
		Hostname: "second",
	}, {
		HWAddr:   mustMAC("33:33:33:33:33:33"),
		IP:       netip.MustParseAddr("192.168.10.12"),
		Hostname: "third",
	}}, *s.conf.StaticLeases)
	assert.Equal(t, 1, applyCount)

	w = handleLease(t, &leaseStatic{
		HWAddr:   "22:22:22:22:22:22",
		IP:       netip.MustParseAddr("192.168.10.21"),
		Hostname: "second-updated",
	}, s.handleDHCPUpdateStaticLease)
	assert.Equal(t, http.StatusOK, w.Code)

	assert.Equal(t, []configmgr.StaticLease{{
		HWAddr:   mustMAC("11:11:11:11:11:11"),
		IP:       netip.MustParseAddr("192.168.10.10"),
		Hostname: "first",
	}, {
		HWAddr:   mustMAC("22:22:22:22:22:22"),
		IP:       netip.MustParseAddr("192.168.10.21"),
		Hostname: "second-updated",
	}, {
		HWAddr:   mustMAC("33:33:33:33:33:33"),
		IP:       netip.MustParseAddr("192.168.10.12"),
		Hostname: "third",
	}}, *s.conf.StaticLeases)
	assert.Equal(t, 2, applyCount)

	w = handleLease(t, &leaseStatic{
		HWAddr:   "33:33:33:33:33:33",
		IP:       netip.MustParseAddr("192.168.10.12"),
		Hostname: "third",
	}, s.handleDHCPRemoveStaticLease)
	assert.Equal(t, http.StatusOK, w.Code)

	assert.Equal(t, []configmgr.StaticLease{{
		HWAddr:   mustMAC("11:11:11:11:11:11"),
		IP:       netip.MustParseAddr("192.168.10.10"),
		Hostname: "first",
	}, {
		HWAddr:   mustMAC("22:22:22:22:22:22"),
		IP:       netip.MustParseAddr("192.168.10.21"),
		Hostname: "second-updated",
	}}, *s.conf.StaticLeases)
	assert.Equal(t, 3, applyCount)

	w = httptest.NewRecorder()
	r, err := http.NewRequest(http.MethodPost, "", nil)
	require.NoError(t, err)
	r = r.WithContext(ctx)

	s.handleResetLeases(w, r)
	assert.Equal(t, http.StatusOK, w.Code)

	require.NotNil(t, s.conf.StaticLeases)
	assert.Empty(t, *s.conf.StaticLeases)
	assert.Equal(t, 4, applyCount)

	// Unmanaged mode must not rewrite the configuration.
	unmanagedApplyCount := 0
	unmanagedModifier := &aghtest.ConfigModifier{
		OnApply: func(_ context.Context) {
			unmanagedApplyCount++
		},
	}
	unmanaged := newStaticLeaseTestServer(
		t,
		t.TempDir(),
		true,
		*defaultV4ServerConf(),
		nil,
		unmanagedModifier,
	)

	w = handleLease(t, &leaseStatic{
		HWAddr:   "44:44:44:44:44:44",
		IP:       netip.MustParseAddr("192.168.10.13"),
		Hostname: "unmanaged",
	}, unmanaged.handleDHCPAddStaticLease)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Nil(t, unmanaged.conf.StaticLeases)
	assert.Zero(t, unmanagedApplyCount)
}

func TestServer_StaticLeasesReset(t *testing.T) {
	t.Parallel()

	ctx := testutil.ContextWithTimeout(t, testTimeout)
	applyCount := 0
	modifier := &aghtest.ConfigModifier{
		OnApply: func(_ context.Context) {
			applyCount++
		},
	}
	managed := []configmgr.StaticLease{{
		HWAddr:   mustMAC("11:11:11:11:11:11"),
		IP:       netip.MustParseAddr("192.168.10.10"),
		Hostname: "first",
	}}

	s := newStaticLeaseTestServer(
		t,
		t.TempDir(),
		true,
		*defaultV4ServerConf(),
		&managed,
		modifier,
	)

	w := httptest.NewRecorder()
	r, err := http.NewRequest(http.MethodPost, "", nil)
	require.NoError(t, err)

	s.handleReset(w, r.WithContext(ctx))
	assert.Equal(t, http.StatusOK, w.Code)

	require.NotNil(t, s.conf.StaticLeases)
	assert.Empty(t, *s.conf.StaticLeases)
	assert.Equal(t, 1, applyCount)
}

func TestServer_handleDHCPSetConfig_StaticLeasesValidation(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name string
		ip   netip.Addr
	}{{
		name: "outside_subnet",
		ip:   netip.MustParseAddr("192.168.20.10"),
	}, {
		name: "gateway",
		ip:   netip.MustParseAddr("192.168.10.1"),
	}}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			leases := []configmgr.StaticLease{{
				HWAddr:   mustMAC("66:66:66:66:66:66"),
				IP:       tc.ip,
				Hostname: "printer",
			}}
			s := newStaticLeaseTestServer(
				t,
				t.TempDir(),
				false,
				*defaultV4ServerConf(),
				&leases,
				&aghtest.ConfigModifier{},
			)

			resp := defaultResponse()
			resp.Enabled = true

			body, err := json.Marshal(resp)
			require.NoError(t, err)

			r := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body))
			w := httptest.NewRecorder()

			s.handleDHCPSetConfig(w, r)
			assert.Equal(t, http.StatusBadRequest, w.Code)
			assert.False(t, s.conf.Enabled)

			got := s.srv4.GetLeases(LeasesStatic)
			require.Len(t, got, 1)
			assert.Equal(t, "printer", got[0].Hostname)
		})
	}
}

func TestV4Server_ReplaceStaticLeasesAtomic(t *testing.T) {
	t.Parallel()

	srv, ok := defaultSrv(t).(*v4Server)
	require.True(t, ok)

	old := &dhcpsvc.Lease{
		HWAddr:   []byte{0x11, 0x11, 0x11, 0x11, 0x11, 0x11},
		IP:       netip.MustParseAddr("192.168.10.30"),
		Hostname: "old",
		IsStatic: true,
	}
	err := srv.AddStaticLease(old)
	require.NoError(t, err)

	desired := []*dhcpsvc.Lease{{
		HWAddr:   []byte{0x22, 0x22, 0x22, 0x22, 0x22, 0x22},
		IP:       netip.MustParseAddr("192.168.10.31"),
		Hostname: "dup",
		IsStatic: true,
	}, {
		HWAddr:   []byte{0x33, 0x33, 0x33, 0x33, 0x33, 0x33},
		IP:       netip.MustParseAddr("192.168.10.32"),
		Hostname: "dup",
		IsStatic: true,
	}}

	err = srv.ReplaceStaticLeases(desired)
	require.Error(t, err)

	got := srv.GetLeases(LeasesStatic)
	require.Len(t, got, 1)
	assert.Equal(t, "old", got[0].Hostname)
	assert.Equal(t, netip.MustParseAddr("192.168.10.30"), got[0].IP)
}
