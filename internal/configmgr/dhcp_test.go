package configmgr_test

import (
	"net"
	"net/netip"
	"testing"

	"github.com/AdguardTeam/AdGuardHome/internal/configmgr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

// mustMAC parses s as a MAC address and panics on error.
func mustMAC(s string) (mac net.HardwareAddr) {
	mac, err := net.ParseMAC(s)
	if err != nil {
		panic(err)
	}

	return mac
}

func TestDHCPConfig_StaticLeasesYAML(t *testing.T) {
	t.Parallel()

	empty := []configmgr.StaticLease{}
	list := []configmgr.StaticLease{{
		HWAddr:   mustMAC("aa:bb:cc:dd:ee:ff"),
		IP:       netip.MustParseAddr("192.168.10.10"),
		Hostname: "printer",
	}, {
		HWAddr: mustMAC("aa:bb:cc:dd:ee:00"),
		IP:     netip.MustParseAddr("192.168.10.11"),
	}}

	testCases := []struct {
		name       string
		yaml       string
		want       *[]configmgr.StaticLease
		wantInYAML bool
	}{{
		name:       "absent",
		yaml:       "enabled: false",
		want:       nil,
		wantInYAML: false,
	}, {
		name:       "null",
		yaml:       "static_leases: null",
		want:       nil,
		wantInYAML: false,
	}, {
		name:       "empty",
		yaml:       "static_leases: []",
		want:       &empty,
		wantInYAML: true,
	}, {
		name: "list",
		yaml: "static_leases:\n" +
			"  - mac: AA:BB:CC:DD:EE:FF\n" +
			"    ip: 192.168.10.10\n" +
			"    hostname: Printer\n" +
			"  - mac: aa:bb:cc:dd:ee:00\n" +
			"    ip: 192.168.10.11\n",
		want:       &list,
		wantInYAML: true,
	}}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertStaticLeasesYAML(t, tc.yaml, tc.want, tc.wantInYAML)
		})
	}
}

// assertStaticLeasesYAML checks unmarshalling, marshalling, and round-tripping
// of static leases.
func assertStaticLeasesYAML(
	t *testing.T,
	yamlText string,
	want *[]configmgr.StaticLease,
	wantInYAML bool,
) {
	t.Helper()

	var c configmgr.DHCPConfig
	err := yaml.Unmarshal([]byte(yamlText), &c)
	require.NoError(t, err)
	assertStaticLeasesEqual(t, want, c.StaticLeases)

	out, err := yaml.Marshal(&c)
	require.NoError(t, err)

	if wantInYAML {
		assert.Contains(t, string(out), "static_leases:")
	} else {
		assert.NotContains(t, string(out), "static_leases")
	}

	var c2 configmgr.DHCPConfig
	err = yaml.Unmarshal(out, &c2)
	require.NoError(t, err)
	assertStaticLeasesEqual(t, want, c2.StaticLeases)
}

// assertStaticLeasesEqual checks the static leases pointer against want.
func assertStaticLeasesEqual(t *testing.T, want, got *[]configmgr.StaticLease) {
	t.Helper()

	if want == nil {
		assert.Nil(t, got)

		return
	}

	require.NotNil(t, got)
	assert.Equal(t, *want, *got)
}

func TestStaticLease_UnmarshalYAML_invalid(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name string
		yaml string
	}{
		{
			name: "bad_mac",
			yaml: "mac: not-a-mac\nip: 192.168.10.10\n",
		}, {
			name: "ipv6",
			yaml: "mac: aa:bb:cc:dd:ee:ff\nip: 2001:db8::1\n",
		}, {
			name: "bad_hostname",
			yaml: "mac: aa:bb:cc:dd:ee:ff\nip: 192.168.10.10\nhostname: '?'\n",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var l configmgr.StaticLease
			err := yaml.Unmarshal([]byte(tc.yaml), &l)
			assert.Error(t, err)
		})
	}
}

func TestDHCPConfig_ValidateStaticLeases(t *testing.T) {
	t.Parallel()

	validConf4 := &configmgr.DHCPv4Config{
		GatewayIP:  netip.MustParseAddr("192.168.10.1"),
		SubnetMask: netip.MustParseAddr("255.255.255.0"),
		RangeStart: netip.MustParseAddr("192.168.10.100"),
		RangeEnd:   netip.MustParseAddr("192.168.10.200"),
	}

	newConf := func(enabled bool, leases []configmgr.StaticLease) *configmgr.DHCPConfig {
		return &configmgr.DHCPConfig{
			Enabled:      enabled,
			Conf4:        validConf4,
			StaticLeases: &leases,
		}
	}

	testCases := []struct {
		name       string
		wantErrSub string
		conf       *configmgr.DHCPConfig
	}{{
		name: "valid_enabled",
		conf: newConf(true, []configmgr.StaticLease{{
			HWAddr:   mustMAC("aa:bb:cc:dd:ee:ff"),
			IP:       netip.MustParseAddr("192.168.10.10"),
			Hostname: "printer",
		}, {
			HWAddr: mustMAC("aa:bb:cc:dd:ee:00"),
			IP:     netip.MustParseAddr("192.168.10.11"),
		}}),
	}, {
		name: "valid_disabled",
		conf: newConf(false, []configmgr.StaticLease{{
			HWAddr:   mustMAC("aa:bb:cc:dd:ee:ff"),
			IP:       netip.MustParseAddr("192.168.10.10"),
			Hostname: "printer",
		}}),
	}, {
		name:       "bad_mac",
		wantErrSub: "mac",
		conf: newConf(false, []configmgr.StaticLease{{
			HWAddr: net.HardwareAddr{0x01, 0x02},
			IP:     netip.MustParseAddr("192.168.10.10"),
		}}),
	}, {
		name:       "ipv6",
		wantErrSub: "ip",
		conf: newConf(false, []configmgr.StaticLease{{
			HWAddr: mustMAC("aa:bb:cc:dd:ee:ff"),
			IP:     netip.MustParseAddr("2001:db8::1"),
		}}),
	}, {
		name:       "duplicate_mac",
		wantErrSub: "duplicate",
		conf: newConf(false, []configmgr.StaticLease{{
			HWAddr: mustMAC("aa:bb:cc:dd:ee:ff"),
			IP:     netip.MustParseAddr("192.168.10.10"),
		}, {
			HWAddr: mustMAC("AA:BB:CC:DD:EE:FF"),
			IP:     netip.MustParseAddr("192.168.10.11"),
		}}),
	}, {
		name:       "duplicate_ip",
		wantErrSub: "duplicate",
		conf: newConf(false, []configmgr.StaticLease{{
			HWAddr: mustMAC("aa:bb:cc:dd:ee:ff"),
			IP:     netip.MustParseAddr("192.168.10.10"),
		}, {
			HWAddr: mustMAC("aa:bb:cc:dd:ee:00"),
			IP:     netip.MustParseAddr("192.168.10.10"),
		}}),
	}, {
		name:       "duplicate_hostname",
		wantErrSub: "duplicate",
		conf: newConf(false, []configmgr.StaticLease{{
			HWAddr:   mustMAC("aa:bb:cc:dd:ee:ff"),
			IP:       netip.MustParseAddr("192.168.10.10"),
			Hostname: "Printer",
		}, {
			HWAddr:   mustMAC("aa:bb:cc:dd:ee:00"),
			IP:       netip.MustParseAddr("192.168.10.11"),
			Hostname: "printer",
		}}),
	}, {
		name:       "bad_hostname",
		wantErrSub: "hostname",
		conf: newConf(false, []configmgr.StaticLease{{
			HWAddr:   mustMAC("aa:bb:cc:dd:ee:ff"),
			IP:       netip.MustParseAddr("192.168.10.10"),
			Hostname: "?",
		}}),
	}, {
		name: "disabled_outside_subnet",
		conf: newConf(false, []configmgr.StaticLease{{
			HWAddr: mustMAC("aa:bb:cc:dd:ee:ff"),
			IP:     netip.MustParseAddr("192.168.20.10"),
		}}),
	}, {
		name:       "outside_subnet",
		wantErrSub: "subnet",
		conf: newConf(true, []configmgr.StaticLease{{
			HWAddr: mustMAC("aa:bb:cc:dd:ee:ff"),
			IP:     netip.MustParseAddr("192.168.20.10"),
		}}),
	}, {
		name:       "gateway_ip",
		wantErrSub: "gateway",
		conf: newConf(true, []configmgr.StaticLease{{
			HWAddr: mustMAC("aa:bb:cc:dd:ee:ff"),
			IP:     netip.MustParseAddr("192.168.10.1"),
		}}),
	}}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			err := tc.conf.Validate()
			if tc.wantErrSub == "" {
				require.NoError(t, err)

				return
			}

			require.Error(t, err)
			assert.ErrorContains(t, err, tc.wantErrSub)
		})
	}
}
