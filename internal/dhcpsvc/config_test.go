package dhcpsvc_test

import (
	"net/netip"
	"testing"

	"github.com/AdguardTeam/AdGuardHome/internal/aghnet"
	"github.com/AdguardTeam/AdGuardHome/internal/dhcpsvc"
	"github.com/AdguardTeam/golibs/errors"
	"github.com/AdguardTeam/golibs/testutil"
	"github.com/gopacket/gopacket/layers"
)

// testConfigEnabled is a valid enabled configuration for testing purposes.
var testConfigEnabled = &dhcpsvc.Config{
	AddressChecker:       dhcpsvc.EmptyAddressChecker{},
	Interfaces:           testInterfaceConf,
	NetworkDeviceManager: dhcpsvc.EmptyNetworkDeviceManager{},
	Logger:               testLogger,
	LocalDomainName:      testLocalTLD,
	Database:             dhcpsvc.EmptyDatabase{},
	Enabled:              true,
}

// TODO(e.burkov):  Move string IP address representations into constants and
// use in the tests below.

func TestIPv4Config_Validate(t *testing.T) {
	t.Parallel()

	// TODO(e.burkov):  Move other configs into variables.

	confNoClock := *testIPv4Conf
	confNoClock.Clock = nil

	confBadLeaseDuration := *testIPv4Conf
	confBadLeaseDuration.LeaseDuration = 0

	confBadGatewayIP := *testIPv4Conf
	confBadGatewayIP.GatewayIP = netip.MustParseAddr(testRangeStartV6Str)

	confBadRangeStart := *testIPv4Conf
	confBadRangeStart.RangeStart = netip.MustParseAddr(testRangeStartV6Str)

	confBadRangeEnd := *testIPv4Conf
	confBadRangeEnd.RangeEnd = netip.MustParseAddr(testRangeStartV6Str)

	confBadSubnetMask := *testIPv4Conf
	confBadSubnetMask.SubnetMask = netip.MustParseAddr(testRangeStartV6Str)

	confBadMaskContinuity := *testIPv4Conf
	confBadMaskContinuity.SubnetMask = netip.MustParseAddr("255.0.255.0")

	confZeroMask := *testIPv4Conf
	confZeroMask.SubnetMask = netip.MustParseAddr("0.0.0.0")

	confBadOptionLen := *testIPv4Conf
	confBadOptionLen.Options = layers.DHCPOptions{{
		Type:   layers.DHCPOptHostname,
		Length: 3,
		Data:   []byte{1},
	}}

	confBadOptionCode := *testIPv4Conf
	confBadOptionCode.Options = layers.DHCPOptions{{
		Type: layers.DHCPOptPad,
	}}

	confNetworkInRange := *testIPv4Conf
	confNetworkInRange.RangeStart = netip.MustParseAddr(testNetworkV4Str)

	confBroadcastInRange := *testIPv4Conf
	confBroadcastInRange.RangeEnd = netip.MustParseAddr(testBroadcastV4Str)

	confSlash30 := *testIPv4Conf
	confSlash30.SubnetMask = netip.AddrFrom4([4]byte{255, 255, 255, 252})
	confSlash30.RangeStart = confSlash30.GatewayIP.Next()
	confSlash30.RangeEnd = aghnet.BroadcastFromPref(netip.PrefixFrom(testNetworkV4, 30))

	confSlash29 := *testIPv4Conf
	confSlash29.SubnetMask = netip.AddrFrom4([4]byte{255, 255, 255, 248})
	confSlash29.RangeStart = confSlash29.GatewayIP.Next()
	confSlash29.RangeEnd = confSlash29.RangeStart.Next().Next().Next().Next()

	testCases := []struct {
		name       string
		conf       *dhcpsvc.IPv4Config
		wantErrMsg string
	}{{
		name:       "nil",
		conf:       nil,
		wantErrMsg: "no value",
	}, {
		name:       "disabled",
		conf:       &dhcpsvc.IPv4Config{Enabled: false},
		wantErrMsg: "",
	}, {
		name:       "no_clock",
		conf:       &confNoClock,
		wantErrMsg: "Clock: no value",
	}, {
		name:       "bad_lease_duration",
		conf:       &confBadLeaseDuration,
		wantErrMsg: "LeaseDuration: not positive: 0s",
	}, {
		name: "bad_gateway_ip",
		conf: &confBadGatewayIP,
		wantErrMsg: "gateway ip: " + testRangeStartV6Str + ": must be a valid ipv4" + "\n" +
			"range start " + testRangeStartV4Str + " is not within 2001:d00::/24",
	}, {
		name:       "bad_subnet_mask",
		conf:       &confBadSubnetMask,
		wantErrMsg: "subnet mask: " + testRangeStartV6Str + ": must be a valid ipv4 cidr mask",
	}, {
		name: "bad_range_start",
		conf: &confBadRangeStart,
		wantErrMsg: "range start: " + testRangeStartV6Str + ": must be a valid ipv4" + "\n" +
			"range start " + testRangeStartV6Str + " is not within " +
			testSubnetV4Str + "\n" + "invalid ip range: " + testRangeStartV6Str +
			" and " + testRangeEndV4Str + " must be within the same address family",
	}, {
		name: "bad_range_end",
		conf: &confBadRangeEnd,
		wantErrMsg: "range end: " + testRangeStartV6Str + ": must be a valid ipv4" + "\n" +
			"range end " + testRangeStartV6Str + " is not within " + testSubnetV4Str +
			"\n" + "invalid ip range: " + testRangeStartV4Str + " and " + testRangeStartV6Str +
			" must be within the same address family",
	}, {
		name:       "bad_subnet_mask_contiguity",
		conf:       &confBadMaskContinuity,
		wantErrMsg: "subnet mask: 255.0.255.0: must be a valid ipv4 cidr mask",
	}, {
		name:       "zero_subnet_mask",
		conf:       &confZeroMask,
		wantErrMsg: "",
	}, {
		name:       "bad_option_length",
		conf:       &confBadOptionLen,
		wantErrMsg: "options: at index: 0: length: not equal to expected value: got 3, want 1",
	}, {
		name:       "bad_option_code",
		conf:       &confBadOptionCode,
		wantErrMsg: "options: at index: 0: code: out of range: must be no less than 1, got 0",
	}, {
		name: "network_in_range",
		conf: &confNetworkInRange,
		wantErrMsg: "gateway ip " + testGatewayIPv4Str + " in the ip range " +
			testNetworkV4Str + "-" + testRangeEndV4Str + "\n" +
			"network address " + testNetworkV4Str + " in the ip range " +
			testNetworkV4Str + "-" + testRangeEndV4Str,
	}, {
		name: "broadcast_in_range",
		conf: &confBroadcastInRange,
		wantErrMsg: "broadcast address " + testBroadcastV4Str + " in the ip range " +
			testRangeStartV4Str + "-" + testBroadcastV4Str,
	}, {
		name:       "slash_30_broadcast_in_range",
		conf:       &confSlash30,
		wantErrMsg: "broadcast address 192.0.2.3 in the ip range 192.0.2.2-192.0.2.3",
	}, {
		name:       "slash_29_valid",
		conf:       &confSlash29,
		wantErrMsg: "",
	}}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			testutil.AssertErrorMsg(t, tc.wantErrMsg, tc.conf.Validate())
		})
	}
}

func TestIPv6Config_Validate(t *testing.T) {
	t.Parallel()

	confNoClock := *testIPv6Conf
	confNoClock.Clock = nil

	confBadRangeEnd := *testIPv6Conf
	confBadRangeEnd.RangeEnd = netip.MustParseAddr("2001:db8::1")

	confBadRangeEndFamily := *testIPv6Conf
	confBadRangeEndFamily.RangeEnd = testIPv4Conf.GatewayIP

	confBadPrefix := *testIPv6Conf
	confBadPrefix.SubnetPrefix = netip.MustParsePrefix("2001:db9::/64")

	confBadPrefixFamily := *testIPv6Conf
	confBadPrefixFamily.SubnetPrefix = netip.MustParsePrefix("192.168.0.0/24")

	confBadOptionLength := *testIPv6Conf
	confBadOptionLength.Options = layers.DHCPv6Options{{
		Code:   layers.DHCPv6OptClientID,
		Length: 3,
		Data:   []byte{1},
	}}

	confZeroRangeEnd := *testIPv6Conf
	confZeroRangeEnd.RangeEnd = netip.Addr{}

	confZeroSubnetPrefix := *testIPv6Conf
	confZeroSubnetPrefix.SubnetPrefix = netip.Prefix{}

	confBadRangeStart := *testIPv6Conf
	confBadRangeStart.RangeStart = testIPv4Conf.GatewayIP

	confBadLeaseDuration := *testIPv6Conf
	confBadLeaseDuration.LeaseDuration = 0

	confRangeEndOutside := *testIPv6Conf
	confRangeEndOutside.RangeEnd = netip.MustParseAddr("2001:db8:0:1::ff")

	confAnycastInRange := *testIPv6Conf
	confAnycastInRange.RangeStart = netip.MustParseAddr("2001:db8::")

	confEthernetBlockInRange := *testIPv6Conf
	confEthernetBlockInRange.RangeStart = netip.MustParseAddr("2001:db8::200:5eff:fdff:ffff")
	confEthernetBlockInRange.RangeEnd = netip.MustParseAddr("2001:db8::200:5eff:fe00:1")

	confSubnetAnycastInRange := *testIPv6Conf
	confSubnetAnycastInRange.RangeStart = netip.MustParseAddr("2001:db8::fdff:ffff:ffff:ff00")
	confSubnetAnycastInRange.RangeEnd = netip.MustParseAddr("2001:db8::fdff:ffff:ffff:ff80")

	confCrossPrefix := *testIPv6Conf
	confCrossPrefix.SubnetPrefix = netip.MustParsePrefix("2001:db8::/63")
	confCrossPrefix.RangeStart = netip.MustParseAddr("2001:db8::ffff:ffff:ffff:fff0")
	confCrossPrefix.RangeEnd = netip.MustParseAddr("2001:db8:0:1::10")

	testCases := []struct {
		name       string
		conf       *dhcpsvc.IPv6Config
		wantErrMsg string
	}{{
		name:       "nil",
		conf:       nil,
		wantErrMsg: "no value",
	}, {
		name:       "disabled",
		conf:       &dhcpsvc.IPv6Config{Enabled: false},
		wantErrMsg: "",
	}, {
		name:       "no_clock",
		conf:       &confNoClock,
		wantErrMsg: "Clock: no value",
	}, {
		name:       "bad_range_start",
		conf:       &confBadRangeStart,
		wantErrMsg: "range start: " + testGatewayIPv4Str + ": must be a valid ipv6",
	}, {
		name:       "bad_lease_duration",
		conf:       &confBadLeaseDuration,
		wantErrMsg: "LeaseDuration: not positive: 0s",
	}, {
		name: "bad_range_end",
		conf: &confBadRangeEnd,
		wantErrMsg: "range end: 2001:db8::1: must be greater than range start " +
			testRangeStartV6Str,
	}, {
		name:       "bad_range_end_family",
		conf:       &confBadRangeEndFamily,
		wantErrMsg: "range end: " + testGatewayIPv4Str + ": must be a valid ipv6",
	}, {
		name:       "zero_range_end",
		conf:       &confZeroRangeEnd,
		wantErrMsg: "range end: invalid IP: must be a valid ipv6",
	}, {
		name:       "zero_subnet_prefix",
		conf:       &confZeroSubnetPrefix,
		wantErrMsg: "subnet prefix: invalid Prefix: must be a valid ipv6 prefix",
	}, {
		name: "bad_prefix",
		conf: &confBadPrefix,
		wantErrMsg: "range start " + testRangeStartV6Str + " is not within 2001:db9::/64\n" +
			"range end 2001:db8::ff is not within 2001:db9::/64",
	}, {
		name:       "bad_prefix_family",
		conf:       &confBadPrefixFamily,
		wantErrMsg: "subnet prefix: 192.168.0.0/24: must be a valid ipv6 prefix",
	}, {
		name:       "bad_option_length",
		conf:       &confBadOptionLength,
		wantErrMsg: "options: at index: 0: length: not equal to expected value: got 3, want 1",
	}, {
		name: "range_end_outside",
		conf: &confRangeEndOutside,
		wantErrMsg: "range end 2001:db8:0:1::ff is not within 2001:db8::/64\n" +
			"invalid ip range: range length must be within 4294967295",
	}, {
		name: "anycast_in_range",
		conf: &confAnycastInRange,
		wantErrMsg: "reserved address 2001:db8:: in the ip range " +
			"2001:db8::-2001:db8::ff",
	}, {
		name: "ethernet_block_in_range",
		conf: &confEthernetBlockInRange,
		wantErrMsg: "reserved address 2001:db8::200:5eff:fe00:0 in the ip range " +
			"2001:db8::200:5eff:fdff:ffff-2001:db8::200:5eff:fe00:1",
	}, {
		name: "subnet_anycast_in_range",
		conf: &confSubnetAnycastInRange,
		wantErrMsg: "reserved address 2001:db8::fdff:ffff:ffff:ff80 in the ip range " +
			"2001:db8::fdff:ffff:ffff:ff00-2001:db8::fdff:ffff:ffff:ff80",
	}, {
		name: "cross_prefix",
		conf: &confCrossPrefix,
		wantErrMsg: "reserved address 2001:db8:0:1:: in the ip range " +
			"2001:db8::ffff:ffff:ffff:fff0-2001:db8:0:1::10",
	}, {
		name:       "valid",
		conf:       testIPv6Conf,
		wantErrMsg: "",
	}}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			testutil.AssertErrorMsg(t, tc.wantErrMsg, tc.conf.Validate())
		})
	}
}

func TestConfig_Validate(t *testing.T) {
	t.Parallel()

	confEmptyName := *testConfigEnabled
	confEmptyName.Interfaces = map[string]*dhcpsvc.InterfaceConfig{
		"": {
			IPv4: testIPv4Conf,
			IPv6: disabledIPv6Conf,
		},
	}

	confBothNil := *testConfigEnabled
	confBothNil.Interfaces = map[string]*dhcpsvc.InterfaceConfig{
		testIfaceName: {IPv4: nil, IPv6: nil},
	}

	confBadDB := *testConfigEnabled
	confBadDB.Database = nil

	confNoInterfaces := *testConfigEnabled
	confNoInterfaces.Interfaces = nil

	confNoNetMgr := *testConfigEnabled
	confNoNetMgr.NetworkDeviceManager = nil

	confNoLogger := *testConfigEnabled
	confNoLogger.Logger = nil

	confNoAddrChkr := *testConfigEnabled
	confNoAddrChkr.AddressChecker = nil

	testCases := []struct {
		name       string
		conf       *dhcpsvc.Config
		wantErrMsg string
	}{{
		name:       "disabled",
		conf:       &dhcpsvc.Config{Enabled: false},
		wantErrMsg: "",
	}, {
		name:       "nil",
		conf:       nil,
		wantErrMsg: errors.ErrNoValue.Error(),
	}, {
		name:       "valid",
		conf:       testConfigEnabled,
		wantErrMsg: "",
	}, {
		name: "nil_interface_configs",
		conf: &confBothNil,
		wantErrMsg: `conf.Interfaces: "iface0": ipv4: no value` + "\n" +
			`ipv6: no value` + "\n" + `conf.Interfaces: no enabled interfaces`,
	}, {
		name: "empty_name",
		conf: &confEmptyName,
		wantErrMsg: `conf.Interfaces: "": empty value` + "\n" +
			`conf.Interfaces: no enabled interfaces`,
	}, {
		name:       "bad_db",
		conf:       &confBadDB,
		wantErrMsg: "conf.Database: no value",
	}, {
		name:       "no_interfaces",
		conf:       &confNoInterfaces,
		wantErrMsg: "conf.Interfaces: empty value",
	}, {
		name:       "no_network_manager",
		conf:       &confNoNetMgr,
		wantErrMsg: "conf.NetworkDeviceManager: no value",
	}, {
		name:       "no_logger",
		conf:       &confNoLogger,
		wantErrMsg: "conf.Logger: no value",
	}, {
		name:       "no_address_checker",
		conf:       &confNoAddrChkr,
		wantErrMsg: "conf.AddressChecker: no value",
	}}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			testutil.AssertErrorMsg(t, tc.wantErrMsg, tc.conf.Validate())
		})
	}
}

func TestConfigValidate_ipv4(t *testing.T) {
	t.Parallel()

	confV6Disabled := *testConfigEnabled
	confV6Disabled.Interfaces = map[string]*dhcpsvc.InterfaceConfig{
		testIfaceName: {IPv4: testIPv4Conf, IPv6: disabledIPv6Conf},
	}

	confNil := *testConfigEnabled
	confNil.Interfaces = map[string]*dhcpsvc.InterfaceConfig{
		testIfaceName: {IPv4: nil, IPv6: disabledIPv6Conf},
	}

	confOverlapping4 := *testConfigEnabled
	ifaceConfOverlap4 := *testIPv4Conf
	ifaceConfOverlap4.RangeEnd = testIPv4Conf.RangeEnd.Next()

	confOverlapping4.Interfaces = map[string]*dhcpsvc.InterfaceConfig{
		"iface0": {
			IPv4: testIPv4Conf,
			IPv6: disabledIPv6Conf,
		},
		"iface1": {
			IPv4: &ifaceConfOverlap4,
			IPv6: disabledIPv6Conf,
		},
	}

	testCases := []struct {
		name       string
		conf       *dhcpsvc.Config
		wantErrMsg string
	}{{
		name:       "only",
		conf:       &confV6Disabled,
		wantErrMsg: "",
	}, {
		name: "nil",
		conf: &confNil,
		wantErrMsg: `conf.Interfaces: "iface0": ipv4: no value` + "\n" +
			`conf.Interfaces: no enabled interfaces`,
	}, {
		name:       "overlapping",
		conf:       &confOverlapping4,
		wantErrMsg: `conf.Interfaces: "iface1": ipv4 range overlaps with "iface0"`,
	}}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			testutil.AssertErrorMsg(t, tc.wantErrMsg, tc.conf.Validate())
		})
	}
}

func TestConfigValidate_ipv6(t *testing.T) {
	t.Parallel()

	confV6Only := *testConfigEnabled
	confV6Only.Interfaces = map[string]*dhcpsvc.InterfaceConfig{
		testIfaceName: {
			IPv4: disabledIPv4Conf,
			IPv6: testIPv6Conf,
		},
	}

	confNilV6 := *testConfigEnabled
	confNilV6.Interfaces = map[string]*dhcpsvc.InterfaceConfig{
		testIfaceName: {
			IPv4: disabledIPv4Conf,
			IPv6: nil,
		},
	}

	ifaceConfOverlap6 := *testIPv6Conf
	ifaceConfOverlap6.RangeStart = netip.MustParseAddr("2001:db8::80")

	confOverlapping6 := *testConfigEnabled
	confOverlapping6.Interfaces = map[string]*dhcpsvc.InterfaceConfig{
		"iface0": {
			IPv4: disabledIPv4Conf,
			IPv6: testIPv6Conf,
		},
		"iface1": {
			IPv4: disabledIPv4Conf,
			IPv6: &ifaceConfOverlap6,
		},
	}

	testCases := []struct {
		name       string
		conf       *dhcpsvc.Config
		wantErrMsg string
	}{{
		name:       "only",
		conf:       &confV6Only,
		wantErrMsg: "",
	}, {
		name: "nil",
		conf: &confNilV6,
		wantErrMsg: `conf.Interfaces: "iface0": ipv6: no value` + "\n" +
			`conf.Interfaces: no enabled interfaces`,
	}, {
		name:       "overlapping",
		conf:       &confOverlapping6,
		wantErrMsg: `conf.Interfaces: "iface1": ipv6 range overlaps with "iface0"`,
	}}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			testutil.AssertErrorMsg(t, tc.wantErrMsg, tc.conf.Validate())
		})
	}
}
