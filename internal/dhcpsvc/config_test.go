package dhcpsvc_test

import (
	"net/netip"
	"testing"
	"time"

	"github.com/AdguardTeam/AdGuardHome/internal/dhcpsvc"
	"github.com/AdguardTeam/golibs/testutil"
	"github.com/gopacket/gopacket/layers"
)

// TODO(e.burkov):  Move string IP address representations into constants and
// use in the tests below.

func TestIPv4Config_Validate(t *testing.T) {
	t.Parallel()

	// TODO(e.burkov):  Move other configs into variables.

	confBadMask := *testIPv4Conf
	confBadMask.SubnetMask = netip.MustParseAddr("255.0.255.0")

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
		name: "nil_clock",
		conf: &dhcpsvc.IPv4Config{
			Enabled:       true,
			Clock:         nil,
			GatewayIP:     testIPv4Conf.GatewayIP,
			SubnetMask:    testIPv4Conf.SubnetMask,
			RangeStart:    testIPv4Conf.RangeStart,
			RangeEnd:      testIPv4Conf.RangeEnd,
			LeaseDuration: testIPv4Conf.LeaseDuration,
		},
		wantErrMsg: "clock: no value",
	}, {
		name: "bad_lease_duration",
		conf: &dhcpsvc.IPv4Config{
			Enabled:       true,
			Clock:         testIPv4Conf.Clock,
			GatewayIP:     testIPv4Conf.GatewayIP,
			SubnetMask:    testIPv4Conf.SubnetMask,
			RangeStart:    testIPv4Conf.RangeStart,
			RangeEnd:      testIPv4Conf.RangeEnd,
			LeaseDuration: 0,
		},
		wantErrMsg: "lease duration: not positive: 0s",
	}, {
		name: "bad_gateway_ip",
		conf: &dhcpsvc.IPv4Config{
			Enabled:       true,
			Clock:         testIPv4Conf.Clock,
			GatewayIP:     netip.MustParseAddr(testRangeStartV6Str),
			SubnetMask:    testIPv4Conf.SubnetMask,
			RangeStart:    testIPv4Conf.RangeStart,
			RangeEnd:      testIPv4Conf.RangeEnd,
			LeaseDuration: testIPv4Conf.LeaseDuration,
		},
		wantErrMsg: "gateway ip: " + testRangeStartV6Str + ": must be a valid ipv4" + "\n" +
			"range start " + testRangeStartV4Str + " is not within " + testRangeStartV6Str + "/24",
	}, {
		name: "bad_subnet_mask",
		conf: &dhcpsvc.IPv4Config{
			Enabled:       true,
			Clock:         testIPv4Conf.Clock,
			GatewayIP:     testIPv4Conf.GatewayIP,
			SubnetMask:    netip.MustParseAddr(testRangeStartV6Str),
			RangeStart:    testIPv4Conf.RangeStart,
			RangeEnd:      testIPv4Conf.RangeEnd,
			LeaseDuration: testIPv4Conf.LeaseDuration,
		},
		wantErrMsg: "subnet mask: " + testRangeStartV6Str + ": must be a valid ipv4 cidr mask",
	}, {
		name: "bad_range_start",
		conf: &dhcpsvc.IPv4Config{
			Enabled:       true,
			Clock:         testIPv4Conf.Clock,
			GatewayIP:     testIPv4Conf.GatewayIP,
			SubnetMask:    testIPv4Conf.SubnetMask,
			RangeStart:    netip.MustParseAddr(testRangeStartV6Str),
			RangeEnd:      testIPv4Conf.RangeEnd,
			LeaseDuration: testIPv4Conf.LeaseDuration,
		},
		wantErrMsg: "range start: " + testRangeStartV6Str + ": must be a valid ipv4" + "\n" +
			"range start " + testRangeStartV6Str + " is not within " +
			testGatewayIPv4Str + "/24" + "\n" + "invalid ip range: " + testRangeStartV6Str +
			" and " + testRangeEndV4Str + " must be within the same address family",
	}, {
		name: "bad_range_end",
		conf: &dhcpsvc.IPv4Config{
			Enabled:       true,
			Clock:         testIPv4Conf.Clock,
			GatewayIP:     testIPv4Conf.GatewayIP,
			SubnetMask:    testIPv4Conf.SubnetMask,
			RangeStart:    testIPv4Conf.RangeStart,
			RangeEnd:      netip.MustParseAddr(testRangeStartV6Str),
			LeaseDuration: testIPv4Conf.LeaseDuration,
		},
		wantErrMsg: "range end: " + testRangeStartV6Str + ": must be a valid ipv4" + "\n" +
			"range end " + testRangeStartV6Str + " is not within " + testGatewayIPv4Str + "/24" +
			"\n" + "invalid ip range: " + testRangeStartV4Str + " and " + testRangeStartV6Str +
			" must be within the same address family",
	}, {
		name:       "bad_subnet_mask_contiguity",
		conf:       &confBadMask,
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
		name: "nil_clock",
		conf: &dhcpsvc.IPv6Config{
			Enabled:       true,
			Clock:         nil,
			RangeStart:    testIPv6Conf.RangeStart,
			RangeEnd:      testIPv6Conf.RangeEnd,
			SubnetPrefix:  testIPv6Conf.SubnetPrefix,
			LeaseDuration: testIPv6Conf.LeaseDuration,
		},
		wantErrMsg: "clock: no value",
	}, {
		name: "bad_range_start",
		conf: &dhcpsvc.IPv6Config{
			Enabled:       true,
			Clock:         testIPv6Conf.Clock,
			RangeStart:    testIPv4Conf.GatewayIP,
			RangeEnd:      testIPv6Conf.RangeEnd,
			SubnetPrefix:  testIPv6Conf.SubnetPrefix,
			LeaseDuration: 1 * time.Hour,
		},
		wantErrMsg: "range start: " + testGatewayIPv4Str + ": must be a valid ipv6",
	}, {
		name: "bad_lease_duration",
		conf: &dhcpsvc.IPv6Config{
			Enabled:       true,
			Clock:         testIPv6Conf.Clock,
			RangeStart:    netip.MustParseAddr(testRangeStartV6Str),
			RangeEnd:      testIPv6Conf.RangeEnd,
			SubnetPrefix:  testIPv6Conf.SubnetPrefix,
			LeaseDuration: 0,
		},
		wantErrMsg: "lease duration: not positive: 0s",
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
		name:       "bad_prefix",
		conf:       &confBadPrefix,
		wantErrMsg: "range start " + testRangeStartV6Str + " is not within 2001:db9::/64",
	}, {
		name:       "bad_prefix_family",
		conf:       &confBadPrefixFamily,
		wantErrMsg: "subnet prefix: 192.168.0.0/24: must be a valid ipv6 prefix",
	}, {
		name:       "bad_option_length",
		conf:       &confBadOptionLength,
		wantErrMsg: "options: at index: 0: length: not equal to expected value: got 3, want 1",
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

	valid := &dhcpsvc.Config{
		AddressChecker:       dhcpsvc.EmptyAddressChecker{},
		Interfaces:           testInterfaceConf,
		NetworkDeviceManager: dhcpsvc.EmptyNetworkDeviceManager{},
		Logger:               testLogger,
		LocalDomainName:      testLocalTLD,
		Database:             dhcpsvc.EmptyDatabase{},
		Enabled:              true,
	}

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
		wantErrMsg: "no value",
	}, {
		name:       "valid",
		conf:       valid,
		wantErrMsg: "",
	}, {
		name: "bad_db_filepath",
		conf: &dhcpsvc.Config{
			AddressChecker:       valid.AddressChecker,
			Interfaces:           valid.Interfaces,
			NetworkDeviceManager: valid.NetworkDeviceManager,
			Logger:               valid.Logger,
			LocalDomainName:      valid.LocalDomainName,
			Database:             nil,
			Enabled:              valid.Enabled,
		},
		wantErrMsg: "conf.Database: no value",
	}, {
		name: "no_interfaces",
		conf: &dhcpsvc.Config{
			AddressChecker:       valid.AddressChecker,
			Interfaces:           nil,
			NetworkDeviceManager: valid.NetworkDeviceManager,
			Logger:               valid.Logger,
			LocalDomainName:      valid.LocalDomainName,
			Database:             valid.Database,
			Enabled:              valid.Enabled,
		},
		wantErrMsg: "conf.Interfaces: empty value",
	}, {
		name: "nil_network_manager",
		conf: &dhcpsvc.Config{
			AddressChecker:       valid.AddressChecker,
			Interfaces:           valid.Interfaces,
			NetworkDeviceManager: nil,
			Logger:               valid.Logger,
			LocalDomainName:      valid.LocalDomainName,
			Database:             valid.Database,
			Enabled:              valid.Enabled,
		},
		wantErrMsg: "conf.NetworkDeviceManager: no value",
	}, {
		name: "no_logger",
		conf: &dhcpsvc.Config{
			AddressChecker:       valid.AddressChecker,
			Interfaces:           valid.Interfaces,
			NetworkDeviceManager: valid.NetworkDeviceManager,
			Logger:               nil,
			LocalDomainName:      valid.LocalDomainName,
			Database:             valid.Database,
			Enabled:              valid.Enabled,
		},
		wantErrMsg: "conf.Logger: no value",
	}, {
		name: "nil_address_checker",
		conf: &dhcpsvc.Config{
			AddressChecker:       nil,
			Interfaces:           valid.Interfaces,
			NetworkDeviceManager: valid.NetworkDeviceManager,
			Logger:               valid.Logger,
			LocalDomainName:      valid.LocalDomainName,
			Database:             valid.Database,
			Enabled:              valid.Enabled,
		},
		wantErrMsg: "conf.AddressChecker: no value",
	}}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			testutil.AssertErrorMsg(t, tc.wantErrMsg, tc.conf.Validate())
		})
	}
}
