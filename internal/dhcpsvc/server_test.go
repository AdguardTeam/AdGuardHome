package dhcpsvc_test

import (
	"context"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/AdguardTeam/AdGuardHome/internal/dhcpsvc"
	"github.com/AdguardTeam/golibs/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNew_databaseLoadError(t *testing.T) {
	t.Parallel()

	db := &testDatabase{
		onLoad: func(_ context.Context) (leases []*dhcpsvc.Lease, err error) {
			return nil, assert.AnError
		},
	}

	srv, err := dhcpsvc.New(
		testutil.ContextWithTimeout(t, testTimeout),
		&dhcpsvc.Config{
			AddressChecker:       dhcpsvc.EmptyAddressChecker{},
			Database:             db,
			Interfaces:           testInterfaceConf,
			NetworkDeviceManager: dhcpsvc.EmptyNetworkDeviceManager{},
			Logger:               testLogger,
			LocalDomainName:      testLocalTLD,
			Enabled:              true,
		},
	)

	assert.ErrorIs(t, err, assert.AnError)
	assert.Nil(t, srv)
}

func TestDHCPServer_AddLease(t *testing.T) {
	t.Parallel()

	var (
		addrNetwork   = netip.MustParseAddr("192.0.2.0")
		addrBroadcast = netip.MustParseAddr("192.0.2.255")
	)

	testCases := []struct {
		name       string
		want       *dhcpsvc.Lease
		wantErrMsg string
	}{{
		name: "outside_range",
		want: &dhcpsvc.Lease{
			Hostname: testLease4HostnameUnknown,
			IP:       testIPv4OutOfRange,
			HWAddr:   testHWUnknown,
			IsStatic: false,
		},
		wantErrMsg: "adding lease: no interface for ip " +
			testIPv4OutOfRange.String() + ": out of range",
	}, {
		name: "static_outside_subnets",
		want: &dhcpsvc.Lease{
			Hostname: testLease4HostnameUnknown,
			IP:       testIPv4OutOfSubnets,
			HWAddr:   testHWUnknown,
			IsStatic: true,
		},
		wantErrMsg: "adding lease: no interface for ip " +
			testIPv4OutOfSubnets.String() + ": out of range",
	}, {
		name: "static_v6_outside_subnets",
		want: &dhcpsvc.Lease{
			Hostname: testLease6HostnameUnknown,
			IP:       testIPv6OutOfSubnets,
			HWAddr:   testHWUnknown,
			IsStatic: true,
		},
		wantErrMsg: "adding lease: no interface for ip " +
			testIPv6OutOfSubnets.String() + ": out of range",
	}, {
		name: "static_v6_anycast",
		want: &dhcpsvc.Lease{
			Hostname: testLease6HostnameUnknown,
			IP:       testIPv6Anycast,
			HWAddr:   testHWUnknown,
			IsStatic: true,
		},
		wantErrMsg: `adding lease: lease IP "` + testIPv6Anycast.String() +
			`" can't use a reserved interface identifier`,
	}, {
		name: "static_gateway",
		want: &dhcpsvc.Lease{
			Hostname: testLease4HostnameUnknown,
			IP:       testIPv4Conf.GatewayIP,
			HWAddr:   testHWUnknown,
			IsStatic: true,
		},
		wantErrMsg: `adding lease: lease IP "` +
			testIPv4Conf.GatewayIP.String() + `" can't be the interface gateway`,
	}, {
		name: "static_network",
		want: &dhcpsvc.Lease{
			Hostname: testLease4HostnameUnknown,
			IP:       addrNetwork,
			HWAddr:   testHWUnknown,
			IsStatic: true,
		},
		wantErrMsg: `adding lease: lease IP "` +
			addrNetwork.String() + `" can't be the network address`,
	}, {
		name: "static_broadcast",
		want: &dhcpsvc.Lease{
			Hostname: testLease4HostnameUnknown,
			IP:       addrBroadcast,
			HWAddr:   testHWUnknown,
			IsStatic: true,
		},
		wantErrMsg: `adding lease: lease IP "` +
			addrBroadcast.String() + `" can't be the broadcast address`,
	}, {
		name: "duplicate_ip",
		want: &dhcpsvc.Lease{
			Hostname: testLease4HostnameUnknown,
			IP:       testIPv4Static,
			HWAddr:   testHWUnknown,
		},
		wantErrMsg: "adding lease: lease for ip " + testIPv4Static.String() +
			" already exists",
	}, {
		name: "duplicate_hostname",
		want: &dhcpsvc.Lease{
			Hostname: testLease4HostnameStatic,
			IP:       testIPv4Unknown,
			HWAddr:   testHWUnknown,
		},
		wantErrMsg: "adding lease: lease for hostname " + testLease4HostnameStatic +
			" already exists",
	}, {
		name: "duplicate_hostname_case",
		want: &dhcpsvc.Lease{
			Hostname: strings.ToUpper(testLease4HostnameStatic),
			IP:       testIPv4Unknown,
			HWAddr:   testHWUnknown,
		},
		wantErrMsg: "adding lease: lease for hostname " +
			strings.ToUpper(testLease4HostnameStatic) + " already exists",
	}, {
		name: "duplicate_mac",
		want: &dhcpsvc.Lease{
			Hostname: testLease4HostnameUnknown,
			IP:       testIPv4Unknown,
			HWAddr:   testHWStatic,
		},
		wantErrMsg: "adding lease: lease for mac " + testHWStatic.String() +
			" already exists",
	}, {
		name: "valid",
		want: &dhcpsvc.Lease{
			Hostname: testLease4HostnameUnknown,
			IP:       testIPv4Unknown,
			HWAddr:   testHWUnknown,
		},
		wantErrMsg: "",
	}, {
		name: "valid_static_outside_range",
		want: &dhcpsvc.Lease{
			Hostname: testLease4HostnameUnknown,
			IP:       testIPv4OutOfRange,
			HWAddr:   testHWUnknown,
			IsStatic: true,
		},
		wantErrMsg: "",
	}, {
		name: "valid_v6",
		want: &dhcpsvc.Lease{
			Hostname: testLease6HostnameUnknown,
			IP:       testIPv6Unknown,
			HWAddr:   testHWUnknown,
		},
		wantErrMsg: "",
	}}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			onStore := func(ctx context.Context, leases []*dhcpsvc.Lease) (err error) {
				assert.Contains(t, leases, tc.want)

				return nil
			}

			db := newTestDatabase(t)
			if tc.wantErrMsg == "" {
				db.onStore = onStore
			}

			srv := newTestDHCPServer(t, &dhcpsvc.Config{
				Database: db,
				Enabled:  true,
			})

			ctx := testutil.ContextWithTimeout(t, testTimeout)

			err := srv.AddLease(ctx, tc.want)
			testutil.AssertErrorMsg(t, tc.wantErrMsg, err)
		})
	}
}

func TestDHCPServer_index(t *testing.T) {
	t.Parallel()

	srv := newTestDHCPServer(t, &dhcpsvc.Config{
		Database: newTestDatabase(t),
		Enabled:  true,
	})

	t.Run("ip_idx", func(t *testing.T) {
		t.Parallel()

		ctx := testutil.ContextWithTimeout(t, testTimeout)

		assert.Equal(t, testIPv4Static, srv.IPByHost(ctx, testLease4HostnameStatic))
		assert.Equal(t, testIPv4Dynamic, srv.IPByHost(ctx, testLease4HostnameDynamic))
		assert.Equal(t, netip.Addr{}, srv.IPByHost(ctx, testLease4HostnameExpired))
		assert.Zero(t, srv.IPByHost(ctx, testLease4HostnameUnknown))
	})

	t.Run("name_idx", func(t *testing.T) {
		t.Parallel()

		ctx := testutil.ContextWithTimeout(t, testTimeout)

		assert.Equal(t, testLease4HostnameStatic, srv.HostByIP(ctx, testIPv4Static))
		assert.Equal(t, testLease4HostnameDynamic, srv.HostByIP(ctx, testIPv4Dynamic))
		assert.Equal(t, "", srv.HostByIP(ctx, testIPv4Expired))
		assert.Zero(t, srv.HostByIP(ctx, testIPv4Unknown))
		assert.Zero(t, srv.HostByIP(ctx, netip.Addr{}))
	})

	t.Run("mac_idx", func(t *testing.T) {
		t.Parallel()

		ctx := testutil.ContextWithTimeout(t, testTimeout)

		assert.Equal(t, testHWStatic, srv.MACByIP(ctx, testIPv4Static))
		assert.Equal(t, testHWDynamic, srv.MACByIP(ctx, testIPv4Dynamic))
		assert.Equal(t, net.HardwareAddr(nil), srv.MACByIP(ctx, testIPv4Expired))
		assert.Zero(t, srv.MACByIP(ctx, testIPv4Unknown))
		assert.Zero(t, srv.MACByIP(ctx, netip.Addr{}))
	})
}

func TestDHCPServer_indexBlocked(t *testing.T) {
	t.Parallel()

	blocked := &dhcpsvc.Lease{
		IP:       testIPv4Dynamic,
		Expiry:   testExpiryDynamicLease,
		Hostname: "",
		HWAddr:   dhcpsvc.BlockedHardwareAddr,
		IsStatic: false,
	}

	db := newTestDatabase(t)
	db.onLoad = func(_ context.Context) (leases []*dhcpsvc.Lease, err error) {
		return []*dhcpsvc.Lease{blocked}, nil
	}

	srv := newTestDHCPServer(t, &dhcpsvc.Config{
		Database:   db,
		Interfaces: testIPv4InterfacesConf,
		Enabled:    true,
	})

	ctx := testutil.ContextWithTimeout(t, testTimeout)

	assert.Nil(t, srv.MACByIP(ctx, blocked.IP))
	assert.Empty(t, srv.HostByIP(ctx, blocked.IP))
}

func TestDHCPServer_UpdateStaticLease(t *testing.T) {
	t.Parallel()

	var (
		addrNetwork   = netip.MustParseAddr("192.0.2.0")
		addrBroadcast = netip.MustParseAddr("192.0.2.255")
	)

	testCases := []struct {
		name       string
		lease      *dhcpsvc.Lease
		wantErrMsg string
	}{{
		name: "outside_range",
		lease: &dhcpsvc.Lease{
			IP:       testIPv4OutOfRange,
			Expiry:   time.Time{},
			Hostname: testLease4HostnameStatic,
			HWAddr:   testHWStatic,
			IsStatic: false,
		},
		wantErrMsg: "updating static lease: no interface for ip " +
			testIPv4OutOfRange.String() + ": out of range",
	}, {
		name: "outside_subnets",
		lease: &dhcpsvc.Lease{
			IP:       testIPv4OutOfSubnets,
			Expiry:   time.Time{},
			Hostname: testLease4HostnameStatic,
			HWAddr:   testHWStatic,
			IsStatic: true,
		},
		wantErrMsg: "updating static lease: no interface for ip " +
			testIPv4OutOfSubnets.String() + ": out of range",
	}, {
		name: "v6_anycast",
		lease: &dhcpsvc.Lease{
			IP:       testIPv6Anycast,
			Expiry:   time.Time{},
			Hostname: testLease6HostnameStatic,
			HWAddr:   testHWStatic,
			IsStatic: true,
		},
		wantErrMsg: `updating static lease: lease IP "` + testIPv6Anycast.String() +
			`" can't use a reserved interface identifier`,
	}, {
		name: "gateway",
		lease: &dhcpsvc.Lease{
			IP:       testIPv4Conf.GatewayIP,
			Expiry:   time.Time{},
			Hostname: testLease4HostnameStatic,
			HWAddr:   testHWStatic,
			IsStatic: true,
		},
		wantErrMsg: "updating static lease: lease IP \"" +
			testIPv4Conf.GatewayIP.String() + "\" can't be the interface gateway",
	}, {
		name: "network",
		lease: &dhcpsvc.Lease{
			IP:       addrNetwork,
			Expiry:   time.Time{},
			Hostname: testLease4HostnameStatic,
			HWAddr:   testHWStatic,
			IsStatic: true,
		},
		wantErrMsg: "updating static lease: lease IP \"" +
			addrNetwork.String() + "\" can't be the network address",
	}, {
		name: "broadcast",
		lease: &dhcpsvc.Lease{
			IP:       addrBroadcast,
			Expiry:   time.Time{},
			Hostname: testLease4HostnameStatic,
			HWAddr:   testHWStatic,
			IsStatic: true,
		},
		wantErrMsg: "updating static lease: lease IP \"" +
			addrBroadcast.String() + "\" can't be the broadcast address",
	}, {
		name: "not_found",
		lease: &dhcpsvc.Lease{
			IP:       testIPv4Unknown,
			Expiry:   time.Time{},
			Hostname: testLease4HostnameUnknown,
			HWAddr:   testHWUnknown,
			IsStatic: true,
		},
		wantErrMsg: "updating static lease: no lease for mac " + testHWUnknown.String(),
	}, {
		name: "duplicate_ip",
		lease: &dhcpsvc.Lease{
			IP:       testIPv4Dynamic,
			Expiry:   time.Time{},
			Hostname: testLease4HostnameStatic,
			HWAddr:   testHWStatic,
			IsStatic: true,
		},
		wantErrMsg: "updating static lease: lease for ip " + testIPv4Dynamic.String() +
			" already exists",
	}, {
		name: "duplicate_hostname",
		lease: &dhcpsvc.Lease{
			IP:       testIPv4Unknown,
			Expiry:   time.Time{},
			Hostname: testLease4HostnameDynamic,
			HWAddr:   testHWStatic,
			IsStatic: true,
		},
		wantErrMsg: "updating static lease: lease for hostname " + testLease4HostnameDynamic +
			" already exists",
	}, {
		name: "duplicate_hostname_case",
		lease: &dhcpsvc.Lease{
			IP:       testIPv4Unknown,
			Expiry:   time.Time{},
			Hostname: strings.ToUpper(testLease4HostnameDynamic),
			HWAddr:   testHWStatic,
			IsStatic: true,
		},
		wantErrMsg: "updating static lease: lease for hostname " +
			strings.ToUpper(testLease4HostnameDynamic) + " already exists",
	}, {
		// The hostname belongs to the IPv6 lease of the same client, which
		// is another lease.
		name: "duplicate_hostname_other_family",
		lease: &dhcpsvc.Lease{
			IP:       testIPv4Static,
			Expiry:   time.Time{},
			Hostname: testLease6HostnameStatic,
			HWAddr:   testHWStatic,
			IsStatic: true,
		},
		wantErrMsg: "updating static lease: lease for hostname " + testLease6HostnameStatic +
			" already exists",
	}, {
		name: "valid",
		lease: &dhcpsvc.Lease{
			IP:       testIPv4Unknown,
			Expiry:   time.Time{},
			Hostname: testLease4HostnameStatic,
			HWAddr:   testHWStatic,
			IsStatic: true,
		},
		wantErrMsg: "",
	}, {
		name: "valid_outside_range",
		lease: &dhcpsvc.Lease{
			IP:       testIPv4OutOfRange,
			Expiry:   time.Time{},
			Hostname: testLease4HostnameStatic,
			HWAddr:   testHWStatic,
			IsStatic: true,
		},
		wantErrMsg: "",
	}, {
		name: "valid_v6",
		lease: &dhcpsvc.Lease{
			IP:       testIPv6Unknown,
			Expiry:   time.Time{},
			Hostname: testLease6HostnameUnknown,
			HWAddr:   testHWStatic,
			IsStatic: true,
		},
		wantErrMsg: "",
	}}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			onStore := func(ctx context.Context, leases []*dhcpsvc.Lease) (err error) {
				assert.Contains(t, leases, tc.lease)

				return nil
			}

			db := newTestDatabase(t)
			if tc.wantErrMsg == "" {
				db.onStore = onStore
			}

			srv := newTestDHCPServer(t, &dhcpsvc.Config{
				Database: db,
				Enabled:  true,
			})

			ctx := testutil.ContextWithTimeout(t, testTimeout)
			testutil.AssertErrorMsg(t, tc.wantErrMsg, srv.UpdateStaticLease(ctx, tc.lease))
		})
	}
}

func TestDHCPServer_UpdateStaticLease_rename(t *testing.T) {
	t.Parallel()

	db := newTestDatabase(t)
	db.onStore = func(_ context.Context, _ []*dhcpsvc.Lease) (err error) { return nil }

	srv := newTestDHCPServer(t, &dhcpsvc.Config{
		Database: db,
		Enabled:  true,
	})

	const (
		nameFirst  = "rename1"
		nameSecond = "rename2"
	)

	require.True(t, t.Run("rename_first", func(t *testing.T) {
		ctx := testutil.ContextWithTimeout(t, testTimeout)

		l := testLease4Static.Clone()
		l.Hostname = nameFirst
		require.NoError(t, srv.UpdateStaticLease(ctx, l))

		assert.Zero(t, srv.IPByHost(ctx, testLease4HostnameStatic))
		assert.Equal(t, l.IP, srv.IPByHost(ctx, nameFirst))
	}))

	require.True(t, t.Run("rename_second", func(t *testing.T) {
		ctx := testutil.ContextWithTimeout(t, testTimeout)

		l := testLease4Static.Clone()
		l.Hostname = nameSecond
		require.NoError(t, srv.UpdateStaticLease(ctx, l))

		assert.Zero(t, srv.IPByHost(ctx, nameFirst))
		assert.Equal(t, l.IP, srv.IPByHost(ctx, nameSecond))
	}))
}

func TestDHCPServer_RemoveLease(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name       string
		want       *dhcpsvc.Lease
		wantErrMsg string
	}{{
		name: "not_found_mac",
		want: &dhcpsvc.Lease{
			Hostname: testLease4HostnameStatic,
			IP:       testIPv4Static,
			HWAddr:   testHWUnknown,
		},
		wantErrMsg: "removing lease: no lease for mac " + testHWUnknown.String(),
	}, {
		name: "not_found_ip",
		want: &dhcpsvc.Lease{
			Hostname: testLease4HostnameStatic,
			IP:       testIPv4Unknown,
			HWAddr:   testHWStatic,
		},
		wantErrMsg: "removing lease: no lease for ip " + testIPv4Unknown.String(),
	}, {
		name: "not_found_host",
		want: &dhcpsvc.Lease{
			Hostname: testLease4HostnameUnknown,
			IP:       testIPv4Static,
			HWAddr:   testHWStatic,
		},
		wantErrMsg: "removing lease: no lease for hostname " + testLease4HostnameUnknown,
	}, {
		name: "valid",
		want: &dhcpsvc.Lease{
			Hostname: testLease4HostnameStatic,
			IP:       testIPv4Static,
			HWAddr:   testHWStatic,
		},
		wantErrMsg: "",
	}, {
		name: "valid_v6",
		want: &dhcpsvc.Lease{
			Hostname: testLease6HostnameStatic,
			IP:       testIPv6Static,
			HWAddr:   testHWStatic,
		},
		wantErrMsg: "",
	}}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			onStore := func(ctx context.Context, leases []*dhcpsvc.Lease) (err error) {
				assert.NotContains(t, leases, tc.want)

				return nil
			}

			db := newTestDatabase(t)
			if tc.wantErrMsg == "" {
				db.onStore = onStore
			}

			srv := newTestDHCPServer(t, &dhcpsvc.Config{
				Database: db,
				Enabled:  true,
			})

			ctx := testutil.ContextWithTimeout(t, testTimeout)

			err := srv.RemoveLease(ctx, tc.want)
			testutil.AssertErrorMsg(t, tc.wantErrMsg, err)
		})
	}
}

func TestDHCPServer_RemoveLease_blocked(t *testing.T) {
	t.Parallel()

	reloadedLease := &dhcpsvc.Lease{
		IP:       testIPv4Dynamic,
		Expiry:   testExpiryDynamicLease,
		Hostname: testLease4HostnameDynamic,
		HWAddr:   dhcpsvc.BlockedHardwareAddr,
		IsStatic: false,
	}

	db2 := newTestDatabase(t)
	db2.onLoad = func(_ context.Context) (leases []*dhcpsvc.Lease, err error) {
		return []*dhcpsvc.Lease{reloadedLease}, nil
	}
	db2.onStore = func(_ context.Context, _ []*dhcpsvc.Lease) (err error) { return nil }

	srv2 := newTestDHCPServer(t, &dhcpsvc.Config{
		Database:   db2,
		Interfaces: testIPv4InterfacesConf,
		Enabled:    true,
	})

	ctx := testutil.ContextWithTimeout(t, testTimeout)

	require.NoError(t, srv2.RemoveLease(ctx, reloadedLease))
}

func TestDHCPServer_emptyHostname(t *testing.T) {
	t.Parallel()

	db := newTestDatabase(t)
	db.onStore = func(_ context.Context, _ []*dhcpsvc.Lease) (err error) { return nil }

	srv := newTestDHCPServer(t, &dhcpsvc.Config{
		Database: db,
		Enabled:  true,
	})

	ctx := testutil.ContextWithTimeout(t, testTimeout)

	l1 := &dhcpsvc.Lease{
		IP:       testIPv4Unknown,
		HWAddr:   testHWUnknown,
		IsStatic: true,
	}
	l2 := &dhcpsvc.Lease{
		IP:       testIPv4Unknown.Next(),
		HWAddr:   testHWAnother,
		IsStatic: true,
	}

	require.NoError(t, srv.AddLease(ctx, l1))
	require.NoError(t, srv.AddLease(ctx, l2))

	leases := srv.Leases(ctx)
	require.Contains(t, leases, l1)
	require.Contains(t, leases, l2)

	require.NoError(t, srv.UpdateStaticLease(ctx, l2))

	require.NoError(t, srv.RemoveLease(ctx, l1))

	leases = srv.Leases(ctx)
	assert.NotContains(t, leases, l1)
	assert.Contains(t, leases, l2)
}

func TestDHCPServer_Reset(t *testing.T) {
	t.Parallel()

	db := newTestDatabase(t)
	db.onStore = func(_ context.Context, leases []*dhcpsvc.Lease) (err error) {
		assert.Empty(t, leases)

		return nil
	}

	srv := newTestDHCPServer(t, &dhcpsvc.Config{
		Database: db,
		Enabled:  true,
	})

	ctx := testutil.ContextWithTimeout(t, testTimeout)
	require.ElementsMatch(t, srv.Leases(ctx), testLeasesActive)

	require.NoError(t, srv.Reset(ctx))

	assert.Empty(t, srv.Leases(ctx))
}

func TestServer_Leases(t *testing.T) {
	t.Parallel()

	srv := newTestDHCPServer(t, &dhcpsvc.Config{
		Database: newTestDatabase(t),
		Enabled:  true,
	})

	ctx := testutil.ContextWithTimeout(t, testTimeout)
	assert.ElementsMatch(t, testLeasesActive, srv.Leases(ctx))
}

func TestServer_Leases_expired(t *testing.T) {
	t.Parallel()

	db := newTestDatabase(t)
	db.onLoad = func(_ context.Context) (leases []*dhcpsvc.Lease, err error) {
		return []*dhcpsvc.Lease{testLease4Expired, testLease6Expired}, nil
	}

	srv := newTestDHCPServer(t, &dhcpsvc.Config{
		Database: db,
		Enabled:  true,
	})

	ctx := testutil.ContextWithTimeout(t, testTimeout)
	leases := srv.Leases(ctx)
	assert.NotNil(t, leases)
	assert.Empty(t, leases)
}
