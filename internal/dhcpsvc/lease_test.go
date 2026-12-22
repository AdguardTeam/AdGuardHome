package dhcpsvc_test

import (
	"net"
	"net/netip"
	"testing"

	"github.com/AdguardTeam/AdGuardHome/internal/dhcpsvc"
	"github.com/AdguardTeam/golibs/testutil"
)

func TestLease_Validate(t *testing.T) {
	t.Parallel()

	const testBadHostname = "invalid host"

	badHWAddr := net.HardwareAddr{1, 2, 3, 4, 5}

	leaseStaticWithExpiry := *testLease4Static
	leaseStaticWithExpiry.Expiry = testExpiryDynamicLease

	testCases := []struct {
		name       string
		lease      *dhcpsvc.Lease
		wantErrMsg string
	}{{
		name:       "nil",
		lease:      nil,
		wantErrMsg: "no value",
	}, {
		name: "bad_ip",
		lease: &dhcpsvc.Lease{
			IP:       netip.Addr{},
			Hostname: testLease4HostnameStatic,
			HWAddr:   testHWStatic,
			IsStatic: true,
		},
		wantErrMsg: "IP: invalid IP: must be valid",
	}, {
		name: "bad_mac",
		lease: &dhcpsvc.Lease{
			IP:       testIPv4Static,
			Hostname: testLease4HostnameStatic,
			HWAddr:   badHWAddr,
			IsStatic: true,
		},
		wantErrMsg: `HWAddr: bad mac address "` + badHWAddr.String() +
			`": bad mac address length 5, allowed: [6 8 20]`,
	}, {
		name: "bad_hostname",
		lease: &dhcpsvc.Lease{
			IP:       testIPv4Static,
			Hostname: testBadHostname,
			HWAddr:   testHWStatic,
			IsStatic: true,
		},
		wantErrMsg: `Hostname: bad hostname "` + testBadHostname + `": ` +
			`bad top-level domain name label "` + testBadHostname + `": ` +
			`bad top-level domain name label rune ' '`,
	}, {
		name:       "valid_static",
		lease:      &leaseStaticWithExpiry,
		wantErrMsg: "",
	}, {
		name:       "valid_dynamic",
		lease:      testLease4Dynamic,
		wantErrMsg: "",
	}, {
		name: "valid_dynamic_bad_hostname",
		lease: &dhcpsvc.Lease{
			IP:       testIPv4Dynamic,
			Expiry:   testExpiryDynamicLease,
			Hostname: testBadHostname,
			HWAddr:   testHWDynamic,
			IsStatic: false,
		},
		wantErrMsg: `Hostname: bad hostname "` + testBadHostname +
			`": bad top-level domain name label "` + testBadHostname +
			`": bad top-level domain name label rune ' '`,
	}}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			testutil.AssertErrorMsg(t, tc.wantErrMsg, tc.lease.Validate())
		})
	}
}
