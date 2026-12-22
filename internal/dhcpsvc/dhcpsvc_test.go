package dhcpsvc_test

import (
	"cmp"
	"context"
	"net"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/AdguardTeam/AdGuardHome/internal/aghnet"
	"github.com/AdguardTeam/AdGuardHome/internal/dhcpsvc"
	"github.com/AdguardTeam/golibs/errors"
	"github.com/AdguardTeam/golibs/logutil/slogutil"
	"github.com/AdguardTeam/golibs/testutil"
	"github.com/AdguardTeam/golibs/testutil/faketime"
	"github.com/AdguardTeam/golibs/testutil/servicetest"
	"github.com/AdguardTeam/golibs/timeutil"
	"github.com/AdguardTeam/golibs/validate"
	"github.com/gopacket/gopacket"
	"github.com/gopacket/gopacket/layers"
	"github.com/stretchr/testify/require"
)

// testLocalTLD is a common local TLD for tests.
const testLocalTLD = "local"

// testIfaceName is the name of the test network interface.
const testIfaceName = "iface0"

// testAnotherIfaceName is the name of the second test network interface.
const testAnotherIfaceName = "iface1"

// testTimeout is a common timeout for tests and contexts.
const testTimeout = 10 * time.Second

// testLeaseTTL is the lease duration used in tests.
const testLeaseTTL = 24 * time.Hour

// testLogger is a common logger for tests.
var testLogger = slogutil.NewDiscardLogger()

// testCurrentTime is the fixed time returned by [testClock] to ensure
// reproducible tests.
var testCurrentTime = time.Date(2025, 1, 1, 1, 1, 1, 0, time.UTC)

// testClock is the test [timeutil.Clock] that always returns [testCurrentTime].
var testClock = &faketime.Clock{
	OnNow: func() (now time.Time) {
		return testCurrentTime
	},
}

// Lease hostnames for test cases.
//
// NOTE: Keep in sync with testdata.
const (
	// testLease4HostnameUnknown is the test hostname for an unknown DHCPv4
	// lease.
	testLease4HostnameUnknown = "unknown4"

	// testLease4HostnameStatic is the test hostname for a static DHCPv4 lease.
	testLease4HostnameStatic = "static4"

	// testLease4HostnameDynamic is the test hostname for a dynamic DHCPv4
	// lease.
	testLease4HostnameDynamic = "dynamic4"

	// testLease4HostnameExpired is the test hostname for an expired DHCPv4
	// lease.
	testLease4HostnameExpired = "expired4"

	// testLease4HostnameRenewing is the test hostname for a renewing DHCPv4
	// lease.
	testLease4HostnameRenewing = "renewing4"

	// testLease6HostnameUnknown is the test hostname for an unknown DHCPv6
	// lease.
	testLease6HostnameUnknown = "unknown6"

	// testLease6HostnameStatic is the test hostname for a static DHCPv6 lease.
	testLease6HostnameStatic = "static6"

	// testLease6HostnameDynamic is the test hostname for a dynamic DHCPv6 lease.
	testLease6HostnameDynamic = "dynamic6"

	// testLease6HostnameExpired is the test hostname for an expired DHCPv6
	// lease.
	testLease6HostnameExpired = "expired6"

	// testLease6HostnameRenewing is the test hostname for a renewing DHCPv6
	// lease.
	testLease6HostnameRenewing = "renewing6"
)

const (
	// testGatewayIPv4Str is the string representation of the gateway IPv4
	// address used in tests.
	testGatewayIPv4Str = "192.0.2.1"

	// testSubnetMaskV4Str is the string representation of the subnet mask for
	// the IPv4 interface used in tests.
	testSubnetMaskV4Str = "255.255.255.0"

	// testSubnetV4Str is the string representation of the subnet of the IPv4
	// interface used in tests.
	testSubnetV4Str = "192.0.2.0/24"

	// testNetworkV4Str is the string representation of the network address of
	// the IPv4 interface used in tests.
	testNetworkV4Str = "192.0.2.0"

	// testBroadcastV4Str is the string representation of the broadcast address
	// of the IPv4 interface used in tests.
	testBroadcastV4Str = "192.0.2.255"

	// testRangeStartV4Str is the string representation of the range start of
	// the IPv4 interface used in tests.
	testRangeStartV4Str = "192.0.2.100"

	// testRangeEndV4Str is the string representation of the range end of the
	// IPv4 interface used in tests.
	testRangeEndV4Str = "192.0.2.200"

	// testIfaceAddrV4Str is the string representation of the interface's IPv4
	// address used in tests.
	testIfaceAddrV4Str = "192.0.2.2"

	// testAnotherGatewayIPv4Str is the string representation of the second
	// gateway IPv4 address used in tests.
	testAnotherGatewayIPv4Str = "198.51.100.1"

	// testAnotherSubnetMaskV4Str is the string representation of the subnet
	// mask for the second IPv4 interface used in tests.
	testAnotherSubnetMaskV4Str = "255.255.255.0"

	// testAnotherRangeStartV4Str is the string representation of the range
	// start of the second IPv4 interface used in tests.
	testAnotherRangeStartV4Str = "198.51.100.100"

	// testAnotherRangeEndV4Str is the string representation of the range end
	// of the second IPv4 interface used in tests.
	testAnotherRangeEndV4Str = "198.51.100.200"
)

const (
	// testRangeStartV6Str is the string representation of the range start of
	// the IPv6 interface used in tests.
	testRangeStartV6Str = "2001:db8::2"

	// testRangeEndV6Str is the string representation of the range end of the
	// IPv6 interface used in tests.
	testRangeEndV6Str = "2001:db8::ff"

	// testSubnetV6Str is the string representation of the subnet prefix of the
	// IPv6 interface used in tests.
	testSubnetV6Str = "2001:db8::/64"

	// testAnotherRangeStartV6Str is the string representation of the range
	// start of the second IPv6 interface used in tests.
	testAnotherRangeStartV6Str = "2001:db9::1"

	// testAnotherRangeEndV6Str is the string representation of the range end
	// of the second IPv6 interface used in tests.
	testAnotherRangeEndV6Str = "2001:db9::ff"

	// testAnotherSubnetV6Str is the string representation of the subnet prefix
	// of the second IPv6 interface used in tests.
	testAnotherSubnetV6Str = "2001:db9::/64"

	// testIfaceAddrV6Str is the string representation of the interface's IPv6
	// address used in tests.
	testIfaceAddrV6Str = "2001:db8::1"
)

// IPv6 prefixes for tests.
var (
	// testSubnetV6 is the subnet prefix of the IPv6 interface used in tests.
	testSubnetV6 = netip.MustParsePrefix(testSubnetV6Str)

	// testAnotherSubnetV6 is the subnet prefix of the second IPv6 interface
	// used in tests.
	testAnotherSubnetV6 = netip.MustParsePrefix(testAnotherSubnetV6Str)

	// testRangeEndV6 is the range end of the IPv6 interface used in tests.
	testRangeEndV6 = netip.MustParseAddr(testRangeEndV6Str)

	// testAnotherRangeEndV6 is the range end of the second IPv6 interface used
	// in tests.
	testAnotherRangeEndV6 = netip.MustParseAddr(testAnotherRangeEndV6Str)
)

var (
	// testIPv4Conf is a common valid IPv4 part of the interface configuration
	// for tests.
	testIPv4Conf = &dhcpsvc.IPv4Config{
		Clock:         testClock,
		GatewayIP:     netip.MustParseAddr(testGatewayIPv4Str),
		SubnetMask:    netip.MustParseAddr(testSubnetMaskV4Str),
		RangeStart:    netip.MustParseAddr(testRangeStartV4Str),
		RangeEnd:      netip.MustParseAddr(testRangeEndV4Str),
		LeaseDuration: testLeaseTTL,
		ReadTimeout:   testTimeout / 10,
		Enabled:       true,
	}

	// testIPv6Conf is a common valid IPv6 part of the interface configuration
	// for tests.
	testIPv6Conf = &dhcpsvc.IPv6Config{
		Enabled:       true,
		Clock:         testClock,
		RangeStart:    netip.MustParseAddr(testRangeStartV6Str),
		RangeEnd:      testRangeEndV6,
		SubnetPrefix:  testSubnetV6,
		LeaseDuration: testLeaseTTL,
		ReadTimeout:   testTimeout / 10,
		RAAllowSLAAC:  true,
		RASLAACOnly:   true,
	}

	// disabledIPv4Conf is a configuration of IPv4 part of the interfaces
	// configuration that is disabled.
	disabledIPv4Conf = &dhcpsvc.IPv4Config{Enabled: false}

	// disabledIPv6Conf is a configuration of IPv6 part of the interfaces
	// configuration that is disabled.
	disabledIPv6Conf = &dhcpsvc.IPv6Config{Enabled: false}

	// testIfaceAddrV4 is a common valid IPv4 address of the test network
	// interface, compliant with [testIPv4Conf], i.e. outside of the range,
	// within the subnet, not equal to the gateway.
	testIfaceAddrV4 = netip.MustParseAddr(testIfaceAddrV4Str)

	// testNetworkV4 is the network address of the test IPv4 subnet.
	testNetworkV4 = netip.MustParseAddr(testNetworkV4Str)

	// testBroadcastV4 is the broadcast address of the test IPv4 subnet.
	testBroadcastV4 = netip.MustParseAddr(testBroadcastV4Str)

	// testSubnetV4 is the subnet prefix of the IPv4 interface used in tests.
	testSubnetV4 = netip.MustParsePrefix(testSubnetV4Str)

	// testIfaceAddrV6 is a common valid IPv6 address of the test network
	// interface, compliant with [testIPv6Conf], i.e. outside of the range,
	// within the subnet, not equal to the gateway.
	testIfaceAddrV6 = netip.MustParseAddr(testIfaceAddrV6Str)

	// testIfaceHWAddr is a common valid hardware address of the test network
	// interface.
	testIfaceHWAddr = net.HardwareAddr{0x00, 0x00, 0x5E, 0x00, 0x53, 0xFF}

	// testHWZero is the zero hardware address used in tests.
	testHWZero = net.HardwareAddr{0x00, 0x00, 0x00, 0x00, 0x00, 0x00}

	// testHWBroadcast is the broadcast hardware address used in tests.
	testHWBroadcast = net.HardwareAddr{0xff, 0xff, 0xff, 0xff, 0xff, 0xff}
)

// testInterfaceConf is a common valid set of interface configurations for
// tests.
var testInterfaceConf = map[string]*dhcpsvc.InterfaceConfig{
	testIfaceName: {
		IPv4: testIPv4Conf,
		IPv6: testIPv6Conf,
	},
	testAnotherIfaceName: {
		IPv4: &dhcpsvc.IPv4Config{
			Enabled:       true,
			Clock:         timeutil.SystemClock{},
			GatewayIP:     netip.MustParseAddr(testAnotherGatewayIPv4Str),
			SubnetMask:    netip.MustParseAddr(testAnotherSubnetMaskV4Str),
			RangeStart:    netip.MustParseAddr(testAnotherRangeStartV4Str),
			RangeEnd:      netip.MustParseAddr(testAnotherRangeEndV4Str),
			LeaseDuration: testLeaseTTL,
			ReadTimeout:   testTimeout,
		},
		IPv6: &dhcpsvc.IPv6Config{
			Enabled:       true,
			Clock:         timeutil.SystemClock{},
			RangeStart:    netip.MustParseAddr(testAnotherRangeStartV6Str),
			RangeEnd:      testAnotherRangeEndV6,
			SubnetPrefix:  testAnotherSubnetV6,
			LeaseDuration: testLeaseTTL,
			ReadTimeout:   testTimeout,
			RAAllowSLAAC:  true,
			RASLAACOnly:   true,
		},
	},
}

// Hardware addresses for test cases.
//
// NOTE: Keep in sync with testdata.
var (
	// testHWUnknown is the test MAC address for an unknown client.
	testHWUnknown = net.HardwareAddr{0x00, 0x00, 0x5E, 0x00, 0x53, 0x01}

	// testHWStatic is the test MAC address for a known static lease.
	testHWStatic = net.HardwareAddr{0x00, 0x00, 0x5E, 0x00, 0x53, 0x02}

	// testHWDynamic is the test MAC address for a known dynamic lease.
	testHWDynamic = net.HardwareAddr{0x00, 0x00, 0x5E, 0x00, 0x53, 0x03}

	// testHWExpired is the test MAC address for a known expired lease.
	testHWExpired = net.HardwareAddr{0x00, 0x00, 0x5E, 0x00, 0x53, 0x04}

	// testHWAnother is the test MAC address for a lease with another IP.
	testHWAnother = net.HardwareAddr{0x00, 0x00, 0x5E, 0x00, 0x53, 0x05}

	// testHWRenewing is the test MAC address for a client holding a valid
	// dynamic lease that expires earlier than a full lease TTL.
	testHWRenewing = net.HardwareAddr{0x00, 0x00, 0x5E, 0x00, 0x53, 0x06}
)

// IPv4 addresses for tests.
//
// NOTE: Keep in sync with testdata.
var (
	// testIPv4Unknown is the test IP address for an unknown client.
	testIPv4Unknown = netip.MustParseAddr("192.0.2.142")

	// testIPv4Static is the test IP address for a known static lease.
	testIPv4Static = netip.MustParseAddr("192.0.2.101")

	// testIPv4Dynamic is the test IP address for a known dynamic lease.
	testIPv4Dynamic = netip.MustParseAddr("192.0.2.102")

	// testIPv4Expired is the test IP address for a known expired lease.
	testIPv4Expired = netip.MustParseAddr("192.0.2.103")

	// testIPv4Renewing is the test IP address for a lease that is about to be
	// renewed.
	testIPv4Renewing = netip.MustParseAddr("192.0.2.104")

	// testIPv4OtherSubnet is the test IP address for a client on another
	// subnet.
	testIPv4OtherSubnet = netip.MustParseAddr(testAnotherGatewayIPv4Str)

	// testIPv4RelayAgent is the test IP address of the relay agent.
	testIPv4RelayAgent = netip.MustParseAddr("10.0.0.1")

	// testIPv4OutOfRange is the test IP address outside the configured range
	// for [testIPv4Conf].
	testIPv4OutOfRange = testIPv4Conf.RangeEnd.Next()

	// testIPv4OutOfSubnets is the test IP address outside the subnets of all
	// the interfaces in [testInterfaceConf].
	testIPv4OutOfSubnets = netip.MustParseAddr("203.0.113.1")
)

// IPv6 addresses for tests.
//
// NOTE: Keep in sync with testdata.
var (
	// testIPv6Unknown is the test IP address for an unknown client.
	testIPv6Unknown = netip.MustParseAddr("2001:db8::64")

	// testIPv6Dynamic is the test IP address for a known dynamic lease.
	testIPv6Dynamic = netip.MustParseAddr("2001:db8::66")

	// testIPv6Expired is the test IP address for a known expired lease.
	testIPv6Expired = netip.MustParseAddr("2001:db8::67")

	// testIPv6Static is the test IP address for a known static lease.
	testIPv6Static = netip.MustParseAddr("2001:db8::65")

	// testIPv6Renewing is the test IP address for a lease that is about to be
	// renewed.
	testIPv6Renewing = netip.MustParseAddr("2001:db8::68")

	// testIPv6OtherSubnet is the test IP address for a client on another
	// subnet.
	testIPv6OtherSubnet = netip.MustParseAddr(testAnotherRangeStartV6Str)

	// testIPv6OutOfSubnets is the test IP address outside the subnets of all
	// the interfaces in [testInterfaceConf].
	testIPv6OutOfSubnets = netip.MustParseAddr("2001:dba::1")

	// testIPv6Anycast is the Subnet-Router Anycast address of the subnet of
	// [testIPv6Conf].
	testIPv6Anycast = netip.MustParseAddr("2001:db8::")
)

// Time-related variables for test cases.
//
// NOTE: Keep in sync with testdata.
var (
	// testExpiryDynamicLease is the test expiry time for a dynamic lease, not
	// yet expired according to [testClock].
	testExpiryDynamicLease = testCurrentTime.Add(testLeaseTTL)

	// testExpiryRenewingLease is the test expiry time for a valid dynamic
	// lease that expires earlier than a full lease TTL from now, i.e. one
	// whose remaining lease time is less than [testLeaseTTL].
	testExpiryRenewingLease = testCurrentTime.Add(time.Hour)

	// testExpiryExpiredLease is the test expiry time for an expired lease
	// according to [testClock].
	testExpiryExpiredLease = testCurrentTime.Add(-time.Hour)
)

// Hostnames generated for unknown clients, taking the first address from the
// corresponding test range.
var (
	// testHostnameUnknown4 is the hostname generated for an unknown DHCPv4
	// client, taking the first IPv4 address from the test range.
	testHostnameUnknown4 = aghnet.GenerateHostname(testIPv4Conf.RangeStart)

	// testHostnameUnknown6 is the hostname generated for an unknown DHCPv6
	// client, taking the first IPv6 address from the test range.
	testHostnameUnknown6 = aghnet.GenerateHostname(testIPv6Conf.RangeStart)
)

var (
	// testLease4Dynamic is a common valid dynamic DHCPv4 lease for tests.
	testLease4Dynamic = &dhcpsvc.Lease{
		IP:       testIPv4Dynamic,
		HWAddr:   testHWDynamic,
		Expiry:   testExpiryDynamicLease,
		Hostname: testLease4HostnameDynamic,
		IsStatic: false,
	}

	// testLease4Static is a common valid static DHCPv4 lease for tests.
	testLease4Static = &dhcpsvc.Lease{
		IP:       testIPv4Static,
		HWAddr:   testHWStatic,
		Expiry:   time.Time{},
		Hostname: testLease4HostnameStatic,
		IsStatic: true,
	}

	// testLease4Expired is a common expired DHCPv4 lease for tests.
	testLease4Expired = &dhcpsvc.Lease{
		IP:       testIPv4Expired,
		HWAddr:   testHWExpired,
		Expiry:   testExpiryExpiredLease,
		Hostname: testLease4HostnameExpired,
		IsStatic: false,
	}

	// testLease4Renewing is a common valid dynamic DHCPv4 lease expiring
	// earlier than a full lease TTL from now, see [testExpiryRenewingLease].
	testLease4Renewing = &dhcpsvc.Lease{
		IP:       testIPv4Renewing,
		HWAddr:   testHWRenewing,
		Expiry:   testExpiryRenewingLease,
		Hostname: testLease4HostnameRenewing,
		IsStatic: false,
	}

	// testLease4Renewed is [testLease4Renewing] with its expiry extended by a
	// full [testLeaseTTL] from [testCurrentTime], as expected after a
	// successful renewal.
	testLease4Renewed = &dhcpsvc.Lease{
		IP:       testIPv4Renewing,
		HWAddr:   testHWRenewing,
		Expiry:   testExpiryDynamicLease,
		Hostname: testLease4HostnameRenewing,
		IsStatic: false,
	}

	// testLease4ExpiredRenewed is [testLease4Expired] with its expiry extended
	// by a full [testLeaseTTL] from [testCurrentTime], as expected after a
	// successful renew or init-reboot of an expired lease.
	testLease4ExpiredRenewed = &dhcpsvc.Lease{
		IP:       testIPv4Expired,
		HWAddr:   testHWExpired,
		Expiry:   testExpiryExpiredLease,
		Hostname: testLease4HostnameExpired,
		IsStatic: false,
	}

	// testLease4Unknown is a common lease for an unknown DHCPv4 client,
	// allocated from the start of the test range.
	testLease4Unknown = &dhcpsvc.Lease{
		IP:       testIPv4Conf.RangeStart,
		HWAddr:   testHWUnknown,
		Expiry:   testExpiryDynamicLease,
		Hostname: testLease4HostnameUnknown,
		IsStatic: false,
	}

	// testLease6Dynamic is a common valid dynamic DHCPv6 lease for tests.
	testLease6Dynamic = &dhcpsvc.Lease{
		IP:       testIPv6Dynamic,
		HWAddr:   testHWDynamic,
		Expiry:   testExpiryDynamicLease,
		Hostname: testLease6HostnameDynamic,
		IsStatic: false,
	}

	// testLease6Static is a common valid static DHCPv6 lease for tests.
	testLease6Static = &dhcpsvc.Lease{
		IP:       testIPv6Static,
		HWAddr:   testHWStatic,
		Expiry:   time.Time{},
		Hostname: testLease6HostnameStatic,
		IsStatic: true,
	}

	// testLease6Expired is a common expired DHCPv6 lease for tests.
	testLease6Expired = &dhcpsvc.Lease{
		IP:       testIPv6Expired,
		HWAddr:   testHWExpired,
		Expiry:   testExpiryExpiredLease,
		Hostname: testLease6HostnameExpired,
		IsStatic: false,
	}

	// testLease6Renewing is a common valid dynamic DHCPv6 lease expiring
	// earlier than full [testLeaseTTL] from [testCurrentTime].
	testLease6Renewing = &dhcpsvc.Lease{
		IP:       testIPv6Renewing,
		HWAddr:   testHWRenewing,
		Expiry:   testExpiryRenewingLease,
		Hostname: testLease6HostnameRenewing,
		IsStatic: false,
	}

	// testLease6Renewed is [testLease6Renewing] with its expiry extended by a
	// full [testLeaseTTL] from [testCurrentTime], as expected after a
	// successful renewal.
	testLease6Renewed = &dhcpsvc.Lease{
		IP:       testIPv6Renewing,
		HWAddr:   testHWRenewing,
		Expiry:   testExpiryDynamicLease,
		Hostname: testLease6HostnameRenewing,
		IsStatic: false,
	}

	// testLease6Unknown is a common lease for an unknown DHCPv6 client,
	// allocated from the start of the test range.
	testLease6Unknown = &dhcpsvc.Lease{
		IP:       testIPv6Conf.RangeStart,
		HWAddr:   testHWUnknown,
		Expiry:   testExpiryDynamicLease,
		Hostname: testHostnameUnknown6,
		IsStatic: false,
	}

	// testLeases4 is a common set of leases for tests, containing only IPv4
	// leases.
	testLeases4 = []*dhcpsvc.Lease{
		testLease4Dynamic,
		testLease4Expired,
		testLease4Renewing,
		testLease4Static,
	}

	// testLeases6 is a common set of leases for tests, containing only IPv6
	// leases.
	testLeases6 = []*dhcpsvc.Lease{
		testLease6Dynamic,
		testLease6Expired,
		testLease6Renewing,
		testLease6Static,
	}

	// testLeases is a set of leases for tests, containing both IPv4 and IPv6
	// leases.
	testLeases = slices.Concat(testLeases4, testLeases6)

	// testLeasesActive is a set of leases for tests that are neither expired
	// nor blocked according to [testClock].
	testLeasesActive = []*dhcpsvc.Lease{
		testLease4Dynamic,
		testLease4Renewing,
		testLease4Static,
		testLease6Dynamic,
		testLease6Renewing,
		testLease6Static,
	}
)

// newBlockedLease creates a blocked lease for ip according to [testClock].
func newBlockedLease(ip netip.Addr) (lease *dhcpsvc.Lease) {
	return &dhcpsvc.Lease{
		IP:       ip,
		Expiry:   testExpiryDynamicLease,
		Hostname: "",
		HWAddr:   dhcpsvc.BlockedHardwareAddr,
		IsStatic: false,
	}
}

// fullLayersStack4 is the complete stack of layers expected to appear in the
// DHCP response packets.
var fullLayersStack4 = []gopacket.LayerType{
	layers.LayerTypeEthernet,
	layers.LayerTypeIPv4,
	layers.LayerTypeUDP,
	layers.LayerTypeDHCPv4,
}

// fullLayersStack6 is the complete stack of layers expected to appear in the
// DHCPv6 response packets.
var fullLayersStack6 = []gopacket.LayerType{
	layers.LayerTypeEthernet,
	layers.LayerTypeIPv6,
	layers.LayerTypeUDP,
	layers.LayerTypeDHCPv6,
}

// testDatabase is a mock implementation of the [dhcpsvc.Database] interface for
// tests.
//
// TODO(e.burkov):  Consider moving to aghtest.
type testDatabase struct {
	onLoad  func(ctx context.Context) (leases []*dhcpsvc.Lease, err error)
	onStore func(ctx context.Context, leases []*dhcpsvc.Lease) (err error)
}

// type check
var _ dhcpsvc.Database = (*testDatabase)(nil)

// Load implements the [dhcpsvc.Database] interface for *testDatabase.
func (db *testDatabase) Load(ctx context.Context) (leases []*dhcpsvc.Lease, err error) {
	return db.onLoad(ctx)
}

// Store implements the [dhcpsvc.Database] interface for *testDatabase.
func (db *testDatabase) Store(ctx context.Context, leases []*dhcpsvc.Lease) (err error) {
	return db.onStore(ctx, leases)
}

// newTestDatabase creates a new *testDatabase for testing.  The Load method
// returns [testLeases], and the Store method panics.
func newTestDatabase(tb testing.TB) (db *testDatabase) {
	tb.Helper()

	return &testDatabase{
		onLoad: func(_ context.Context) (leases []*dhcpsvc.Lease, err error) {
			return testLeases, nil
		},
		onStore: func(ctx context.Context, leases []*dhcpsvc.Lease) (_ error) {
			panic(testutil.UnexpectedCall(ctx, leases))
		},
	}
}

// newTestDatabaseWithRequire creates a new *testDatabase for testing.  The
// Store method requires that the stored leases satisfy the comparison function
// f with the expected value want.  f must be [require.Contains] or
// [require.NotContains].
func newTestDatabaseWithRequire(
	tb testing.TB,
	f require.ComparisonAssertionFunc,
	want any,
) (db *testDatabase) {
	tb.Helper()

	db = newTestDatabase(tb)
	if want == nil {
		return db
	}

	pt := testutil.NewPanicT(tb)
	db.onStore = func(_ context.Context, leases []*dhcpsvc.Lease) (err error) {
		f(pt, leases, want)

		return nil
	}

	return db
}

// testAddressChecker is a [dhcpsvc.AddressChecker] stub with a customizable
// IsAvailable method for tests.
type testAddressChecker struct {
	onIsAvailable func(ctx context.Context, ip netip.Addr) (ok bool, err error)
}

// type check
var _ dhcpsvc.AddressChecker = (*testAddressChecker)(nil)

// IsAvailable implements the [dhcpsvc.AddressChecker] interface for
// *testAddressChecker.
func (c *testAddressChecker) IsAvailable(ctx context.Context, ip netip.Addr) (ok bool, err error) {
	return c.onIsAvailable(ctx, ip)
}

// newTestDHCPServer creates a new DHCPServer for testing.  It uses the default
// values of config in case it's nil or some of its fields aren't set.
func newTestDHCPServer(tb testing.TB, conf *dhcpsvc.Config) (srv *dhcpsvc.DHCPServer) {
	tb.Helper()

	conf = cmp.Or(conf, &dhcpsvc.Config{
		Enabled: true,
	})

	conf.NetworkDeviceManager = cmp.Or[dhcpsvc.NetworkDeviceManager](
		conf.NetworkDeviceManager,
		dhcpsvc.EmptyNetworkDeviceManager{},
	)
	conf.AddressChecker = cmp.Or[dhcpsvc.AddressChecker](
		conf.AddressChecker,
		dhcpsvc.EmptyAddressChecker{},
	)
	conf.Logger = cmp.Or(conf.Logger, testLogger)
	conf.LocalDomainName = cmp.Or(conf.LocalDomainName, testLocalTLD)
	conf.Database = cmp.Or[dhcpsvc.Database](conf.Database, dhcpsvc.EmptyDatabase{})
	if conf.Interfaces == nil {
		conf.Interfaces = testInterfaceConf
	}

	srv, err := dhcpsvc.New(testutil.ContextWithTimeout(tb, testTimeout), conf)
	require.NoError(tb, err)

	return srv
}

// startTestDHCPServer creates a new DHCPServer for testing, starts it, adding a
// cleanup function to stop the server on test completion, and returns it.
func startTestDHCPServer(tb testing.TB, conf *dhcpsvc.Config) (srv dhcpsvc.Interface) {
	tb.Helper()

	srv = newTestDHCPServer(tb, conf)
	servicetest.RequireRun(tb, srv, testTimeout)

	return srv
}

// newTestPacket creates a valid packet from ls using first as first layer
// decoder.
func newTestPacket(
	tb testing.TB,
	first gopacket.Decoder,
	ls ...gopacket.SerializableLayer,
) (pkg gopacket.Packet) {
	tb.Helper()

	buf := gopacket.NewSerializeBuffer()

	opts := gopacket.SerializeOptions{
		FixLengths:       true,
		ComputeChecksums: true,
	}
	err := gopacket.SerializeLayers(buf, opts, ls...)
	require.NoError(tb, err)

	return gopacket.NewPacket(buf.Bytes(), first, gopacket.Default)
}

// runAndExchange runs a DHCP server in a subtest and requires the run to
// succeed.  It sends the provided packets, reading and discarding responses for
// all but the last of pkts, and ensures that each one is processed.  outCh
// contains the response for the last packet if one is sent.  pkts must be
// non-empty.
func runAndExchange(
	t *testing.T,
	ifaceAddr netip.Addr,
	conf *dhcpsvc.Config,
	pkts ...gopacket.Packet,
) (outCh <-chan []byte) {
	errors.Check(validate.NotEmptySlice("pkts", pkts))

	if conf == nil {
		conf = &dhcpsvc.Config{}
	}

	actualConf := *conf

	require.True(t, t.Run("send", func(t *testing.T) {
		var inCh chan<- gopacket.Packet
		var done <-chan struct{}
		var ndMgr dhcpsvc.NetworkDeviceManager
		ndMgr, inCh, outCh, done = newTestNetworkDeviceManager(t, ifaceAddr)
		actualConf.NetworkDeviceManager = ndMgr

		startTestDHCPServer(t, &actualConf)

		testutil.RequireSend(t, inCh, pkts[0], testTimeout)
		for _, pkt := range pkts[1:] {
			_, ok := testutil.RequireReceive(t, outCh, testTimeout)
			require.True(t, ok)

			testutil.RequireSend(t, inCh, pkt, testTimeout)
		}

		close(inCh)
		_, ok := testutil.RequireReceive(t, done, testTimeout)
		require.False(t, ok)
	}))

	return outCh
}
