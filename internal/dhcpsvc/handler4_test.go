package dhcpsvc_test

import (
	"cmp"
	"context"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/AdguardTeam/AdGuardHome/internal/aghnet"
	"github.com/AdguardTeam/AdGuardHome/internal/dhcpsvc"
	"github.com/AdguardTeam/golibs/testutil"
	"github.com/gopacket/gopacket"
	"github.com/gopacket/gopacket/layers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TODO(e.burkov):  Add tests for wrong packets.

// testIPv4InterfacesConf is the test interfaces configuration for the DHCPv4
// part of the [DHCPServer].
var testIPv4InterfacesConf = map[string]*dhcpsvc.InterfaceConfig{
	testIfaceName: {
		IPv4: testIPv4Conf,
		IPv6: disabledIPv6Conf,
	},
}

// testXid is a common transaction ID for DHCPv4 tests.
//
// TODO(e.burkov):  Generate unique IDs when they will be actually used.
const testXid = 1

func TestDHCPServer_ServeEther4_discover(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		in       gopacket.Packet
		wantOpts layers.DHCPOptions
	}{{
		name:     "new",
		in:       newDHCPDISCOVER(t, testHWUnknown),
		wantOpts: newWantRespOpts4(t, layers.DHCPMsgTypeOffer, testHostnameUnknown4),
	}, {
		name:     "existing_static",
		in:       newDHCPDISCOVER(t, testHWStatic),
		wantOpts: newWantRespOpts4(t, layers.DHCPMsgTypeOffer, testLease4HostnameStatic),
	}, {
		name:     "existing_dynamic",
		in:       newDHCPDISCOVER(t, testHWDynamic),
		wantOpts: newWantRespOpts4(t, layers.DHCPMsgTypeOffer, testLease4HostnameDynamic),
	}, {
		name:     "existing_dynamic_near_expiry",
		in:       newDHCPDISCOVER(t, testHWRenewing),
		wantOpts: newWantRespOpts4(t, layers.DHCPMsgTypeOffer, testLease4HostnameRenewing),
	}, {
		name:     "existing_dynamic_expired",
		in:       newDHCPDISCOVER(t, testHWExpired),
		wantOpts: newWantRespOpts4(t, layers.DHCPMsgTypeOffer, testLease4HostnameExpired),
	}}

	for _, tc := range testCases {
		req := testutil.RequireTypeAssert[*layers.DHCPv4](t, tc.in.Layer(layers.LayerTypeDHCPv4))

		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			c := &dhcpsvc.Config{
				Database:   newTestDatabase(t),
				Interfaces: testIPv4InterfacesConf,
				Enabled:    true,
			}

			outCh := runAndExchange(t, testIfaceAddrV4, c, tc.in)
			assertValidResponse4(t, req, outCh, tc.wantOpts)
		})
	}
}

func TestDHCPServer_ServeEther4_discoverBadHWAddr(t *testing.T) {
	t.Parallel()

	var badPkt gopacket.Packet
	require.True(t, t.Run("new_bad_pkt", func(t *testing.T) {
		eth := newEthernetLayer(t, testHWUnknown, testIfaceHWAddr, layers.EthernetTypeIPv4)
		ip, udp := newIPv4UDPLayer(t, netip.AddrPort{}, netip.AddrPort{})

		dhcp := &layers.DHCPv4{
			Operation:    layers.DHCPOpRequest,
			HardwareType: layers.LinkTypeEthernet,
			HardwareLen:  dhcpsvc.EUI48AddrLen,
			Xid:          testXid,
			ClientHWAddr: []byte{0},
			Options: layers.DHCPOptions{
				newOptMessageType(t, layers.DHCPMsgTypeDiscover),
			},
		}

		badPkt = newTestPacket(t, layers.LinkTypeEthernet, eth, ip, udp, dhcp)
	}))

	c := &dhcpsvc.Config{
		Database:   newTestDatabase(t),
		Interfaces: testIPv4InterfacesConf,
		Enabled:    true,
	}

	outCh := runAndExchange(t, testIfaceAddrV4, c, badPkt)
	assertNoResponse(t, outCh)
}

// TODO(e.burkov):  Consider invalidating this case.
func TestDHCPServer_ServeEther4_discoverZeroHWAddr(t *testing.T) {
	t.Parallel()

	pkt := newDHCPDISCOVER(t, net.HardwareAddr{0x00, 0x00, 0x00, 0x00, 0x00, 0x00})
	req := testutil.RequireTypeAssert[*layers.DHCPv4](t, pkt.Layer(layers.LayerTypeDHCPv4))

	c := &dhcpsvc.Config{
		Database:   newTestDatabase(t),
		Interfaces: testIPv4InterfacesConf,
		Enabled:    true,
	}
	wantOpts := newWantRespOpts4(t, layers.DHCPMsgTypeOffer, testHostnameUnknown4)

	outCh := runAndExchange(t, testIfaceAddrV4, c, pkt)
	assertValidResponse4(t, req, outCh, wantOpts)
}

func TestDHCPServer_ServeEther4_discoverExpired(t *testing.T) {
	t.Parallel()

	pkt := newDHCPDISCOVER(t, testHWUnknown)
	req := testutil.RequireTypeAssert[*layers.DHCPv4](t, pkt.Layer(layers.LayerTypeDHCPv4))

	c := &dhcpsvc.Config{
		Database:   newTestDatabase(t),
		Interfaces: testIPv4InterfacesConf,
		Enabled:    true,
	}
	wantOpts := newWantRespOpts4(t, layers.DHCPMsgTypeOffer, testHostnameUnknown4)

	outCh := runAndExchange(t, testIfaceAddrV4, c, pkt)
	assertValidResponse4(t, req, outCh, wantOpts)
}

func TestDHCPServer_ServeEther4_discoverReset(t *testing.T) {
	t.Parallel()

	initialLease := &dhcpsvc.Lease{
		IP:       testIPv4Conf.RangeStart,
		Expiry:   testExpiryDynamicLease,
		Hostname: testLease4HostnameDynamic,
		HWAddr:   testHWDynamic,
	}

	db := newTestDatabase(t)
	db.onLoad = func(_ context.Context) (leases []*dhcpsvc.Lease, err error) {
		return []*dhcpsvc.Lease{initialLease}, nil
	}
	db.onStore = func(_ context.Context, _ []*dhcpsvc.Lease) (err error) { return nil }

	ndMgr, inCh, outCh, _ := newTestNetworkDeviceManager(t, testIfaceAddrV4)

	srv := startTestDHCPServer(t, &dhcpsvc.Config{
		Database:             db,
		Interfaces:           testIPv4InterfacesConf,
		NetworkDeviceManager: ndMgr,
		Enabled:              true,
	})

	ctx := testutil.ContextWithTimeout(t, testTimeout)
	require.NoError(t, srv.Reset(ctx))

	pkt := newDHCPDISCOVER(t, testHWUnknown)
	req := testutil.RequireTypeAssert[*layers.DHCPv4](t, pkt.Layer(layers.LayerTypeDHCPv4))

	testutil.RequireSend(t, inCh, pkt, testTimeout)

	resp := assertValidResponse4(
		t,
		req,
		outCh,
		newWantRespOpts4(t, layers.DHCPMsgTypeOffer, testHostnameUnknown4),
	)
	require.NotNil(t, resp)

	offered, ok := netip.AddrFromSlice(resp.YourClientIP)
	require.True(t, ok)

	assert.Equal(t, initialLease.IP, offered)
}

func TestDHCPServer_ServeEther4_discoverMovedLease(t *testing.T) {
	t.Parallel()

	var (
		oldAddr = testIPv4Conf.RangeStart
		newAddr = oldAddr.Next()

		ndMgr, inCh, outCh, _ = newTestNetworkDeviceManager(t, testIfaceAddrV4)
	)

	srv := startTestDHCPServer(t, &dhcpsvc.Config{
		Interfaces:           testIPv4InterfacesConf,
		NetworkDeviceManager: ndMgr,
		Enabled:              true,
	})

	initialLease := &dhcpsvc.Lease{
		IP:       oldAddr,
		Expiry:   time.Time{},
		Hostname: "moving4",
		HWAddr:   testHWAnother,
		IsStatic: true,
	}

	require.True(t, t.Run("prepare", func(t *testing.T) {
		ctx := testutil.ContextWithTimeout(t, testTimeout)
		require.NoError(t, srv.AddLease(ctx, initialLease))

		movedLease := initialLease.Clone()
		movedLease.IP = newAddr
		require.NoError(t, srv.UpdateStaticLease(ctx, movedLease))

		assert.Equal(t, newAddr, srv.IPByHost(ctx, initialLease.Hostname))
		assert.Empty(t, srv.HostByIP(ctx, oldAddr))
	}))

	require.True(t, t.Run("old_free", func(t *testing.T) {
		ip := discoverAddr(t, inCh, outCh, testHWUnknown, testHostnameUnknown4)
		assert.Equal(t, oldAddr, ip)
	}))

	require.True(t, t.Run("new_occupied", func(t *testing.T) {
		ip := discoverAddr(t, inCh, outCh, testHWAnother, initialLease.Hostname)
		assert.Equal(t, newAddr, ip)
	}))

	require.True(t, t.Run("new_free", func(t *testing.T) {
		wantIP := newAddr.Next()
		ip := discoverAddr(t, inCh, outCh, testHWDynamic, aghnet.GenerateHostname(wantIP))
		assert.Equal(t, wantIP, ip)
	}))
}

// discoverAddr sends a properly constructed DHCPDISCOVER message with hw
// address to inCh and expects the DHCP offer in outCh.  It additionally assert
// the the offered hostname matches wantHostname.
func discoverAddr(
	tb testing.TB,
	inCh chan<- gopacket.Packet,
	outCh <-chan []byte,
	hw net.HardwareAddr,
	wantHostname string,
) (ip netip.Addr) {
	tb.Helper()

	pkt := newDHCPDISCOVER(tb, hw)
	req := testutil.RequireTypeAssert[*layers.DHCPv4](tb, pkt.Layer(layers.LayerTypeDHCPv4))

	testutil.RequireSend(tb, inCh, pkt, testTimeout)

	wantOpts := newWantRespOpts4(tb, layers.DHCPMsgTypeOffer, wantHostname)
	resp := assertValidResponse4(tb, req, outCh, wantOpts)

	ip, ok := netip.AddrFromSlice(resp.YourClientIP)
	require.True(tb, ok)

	return ip
}

// TODO(e.burkov):  Assert the received addresses.
func TestDHCPServer_ServeEther4_discoverUnavailable(t *testing.T) {
	t.Parallel()

	var (
		busyAddr = testIPv4Conf.RangeStart
		wantAddr = testLease4Renewing.IP.Next()

		wantChecked = []netip.Addr{busyAddr, wantAddr}

		pt = testutil.NewPanicT(t)

		// The channels are buffered so that the serving goroutine never blocks
		// on sending while the main test goroutine is busy with its own
		// assertions.  The rest of them are drained before the test completes.
		checkedCh = make(chan netip.Addr, len(wantChecked))
		storedCh  = make(chan []*dhcpsvc.Lease, 1)
	)

	chk := &testAddressChecker{
		onIsAvailable: func(_ context.Context, ip netip.Addr) (ok bool, err error) {
			testutil.RequireSend(pt, checkedCh, ip, testTimeout)

			return ip != busyAddr, nil
		},
	}

	db := newTestDatabase(t)
	db.onStore = func(_ context.Context, leases []*dhcpsvc.Lease) (err error) {
		testutil.RequireSend(pt, storedCh, leases, testTimeout)

		return nil
	}

	ndMgr, inCh, outCh, doneCh := newTestNetworkDeviceManager(t, testIfaceAddrV4)
	startTestDHCPServer(t, &dhcpsvc.Config{
		AddressChecker:       chk,
		Database:             db,
		Interfaces:           testIPv4InterfacesConf,
		NetworkDeviceManager: ndMgr,
		Enabled:              true,
	})

	require.True(t, t.Run("unavailable_client", func(t *testing.T) {
		pkt := newDHCPDISCOVER(t, testHWUnknown)
		req := testutil.RequireTypeAssert[*layers.DHCPv4](t, pkt.Layer(layers.LayerTypeDHCPv4))

		testutil.RequireSend(t, inCh, pkt, testTimeout)

		stored, ok := testutil.RequireReceive(t, storedCh, testTimeout)
		require.True(t, ok)

		assert.Contains(t, stored, &dhcpsvc.Lease{
			IP:       busyAddr,
			Expiry:   testExpiryDynamicLease,
			Hostname: "",
			HWAddr:   dhcpsvc.BlockedHardwareAddr,
			IsStatic: false,
		})

		wantOpts := newWantRespOpts4(t, layers.DHCPMsgTypeOffer, aghnet.GenerateHostname(wantAddr))

		assertValidResponse4(t, req, outCh, wantOpts)
	}))

	require.True(t, t.Run("known_client", func(t *testing.T) {
		pkt := newDHCPDISCOVER(t, testHWDynamic)
		req := testutil.RequireTypeAssert[*layers.DHCPv4](t, pkt.Layer(layers.LayerTypeDHCPv4))

		testutil.RequireSend(t, inCh, pkt, testTimeout)

		wantOpts := newWantRespOpts4(t, layers.DHCPMsgTypeOffer, testLease4HostnameDynamic)

		assertValidResponse4(t, req, outCh, wantOpts)

		close(inCh)
		_, ok := testutil.RequireReceive(t, doneCh, testTimeout)
		require.False(t, ok)

		assert.Empty(t, storedCh)
	}))

	for _, wantIP := range wantChecked {
		checkedIP, ok := testutil.RequireReceive(t, checkedCh, testTimeout)
		require.True(t, ok)

		assert.Equal(t, wantIP, checkedIP)
	}

	assert.Empty(t, checkedCh)
}

// TODO(e.burkov):  Test static case.
func TestDHCPServer_ServeEther4_release(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		req  gopacket.Packet
		want *dhcpsvc.Lease
		name string
	}{{
		req: newDHCPRELEASE(t, testHWDynamic, testIPv4Dynamic),
		want: &dhcpsvc.Lease{
			IP:       testIPv4Dynamic,
			HWAddr:   testHWDynamic,
			Expiry:   testExpiryDynamicLease,
			Hostname: testLease4HostnameDynamic,
			IsStatic: false,
		},
		name: "success",
	}, {
		req:  newDHCPRELEASE(t, testHWUnknown, testIPv4Dynamic),
		want: nil,
		name: "not_found",
	}, {
		req:  newDHCPRELEASE(t, testHWDynamic, testIPv4Unknown),
		want: nil,
		name: "mismatch_ip",
	}, {
		req:  newDHCPRELEASE(t, testHWDynamic, testIPv4OtherSubnet),
		want: nil,
		name: "bad_subnet",
	}}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			db := newTestDatabase(t)

			onStore := func(ctx context.Context, leases []*dhcpsvc.Lease) (err error) {
				assert.NotContains(testutil.NewPanicT(t), leases, tc.want)

				return nil
			}

			if tc.want != nil {
				db.onStore = onStore
			}

			c := &dhcpsvc.Config{
				Database:   db,
				Interfaces: testIPv4InterfacesConf,
				Enabled:    true,
			}

			outCh := runAndExchange(t, testIfaceAddrV4, c, tc.req)
			assertNoResponse(t, outCh)
		})
	}
}

func TestDHCPServer_ServeEther4_requestSelecting(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		discover gopacket.Packet
		request  gopacket.Packet
		want     *dhcpsvc.Lease
		name     string
		wantOpts layers.DHCPOptions
	}{{
		discover: newDHCPDISCOVER(t, testHWUnknown),
		request: newDHCPREQUEST(t, &dhcpRequestConfig{
			options: layers.DHCPOptions{
				newOptRequestIP(t, testIPv4Conf.RangeStart),
				newOptServerID(t, testIfaceAddrV4),
				newOptHostname(t, testLease4HostnameUnknown),
			},
			clientHWAddr: testHWUnknown,
			flags:        dhcpsvc.FlagsBroadcast,
		}),
		want: &dhcpsvc.Lease{
			IP:       testIPv4Conf.RangeStart,
			HWAddr:   testHWUnknown,
			Expiry:   testExpiryDynamicLease,
			Hostname: testLease4HostnameUnknown,
			IsStatic: false,
		},
		name:     "success",
		wantOpts: newWantRespOpts4(t, layers.DHCPMsgTypeAck, testLease4HostnameUnknown),
	}, {
		discover: newDHCPDISCOVER(t, testHWStatic),
		request: newDHCPREQUEST(t, &dhcpRequestConfig{
			options: layers.DHCPOptions{
				newOptRequestIP(t, testIPv4Static),
				newOptServerID(t, testIPv4OtherSubnet),
			},
			clientHWAddr: testHWStatic,
			flags:        dhcpsvc.FlagsBroadcast,
		}),
		want:     nil,
		name:     "wrong_server_id",
		wantOpts: nil,
	}, {
		discover: newDHCPDISCOVER(t, testHWStatic),
		request: newDHCPREQUEST(t, &dhcpRequestConfig{
			options: layers.DHCPOptions{
				newOptRequestIP(t, testIPv4Conf.RangeEnd.Next()),
				newOptServerID(t, testIfaceAddrV4),
			},
			clientHWAddr: testHWStatic,
			flags:        dhcpsvc.FlagsBroadcast,
		}),
		want:     nil,
		name:     "wrong_ip",
		wantOpts: newWantNAKOpts4(t),
	}, {
		discover: newDHCPDISCOVER(t, testHWStatic),
		request: newDHCPREQUEST(t, &dhcpRequestConfig{
			options: layers.DHCPOptions{
				newOptRequestIP(t, testIPv4Static),
				newOptServerID(t, testIfaceAddrV4),
			},
			clientHWAddr: testHWStatic,
			clientIP:     testIPv4Static,
			flags:        dhcpsvc.FlagsBroadcast,
		}),
		want:     nil,
		name:     "nonzero_ciaddr",
		wantOpts: nil,
	}}

	for _, tc := range testCases {
		db := newTestDatabase(t)

		onStore := func(ctx context.Context, leases []*dhcpsvc.Lease) (err error) {
			assert.Contains(t, leases, tc.want)

			return nil
		}

		if tc.want != nil {
			db.onStore = onStore
		}

		c := &dhcpsvc.Config{
			Database:   db,
			Interfaces: testIPv4InterfacesConf,
			Enabled:    true,
		}

		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			outCh := runAndExchange(t, testIfaceAddrV4, c, tc.discover, tc.request)
			if tc.wantOpts != nil {
				assertValidResponse4(t, dhcpv4FromPacket(t, tc.request), outCh, tc.wantOpts)
			} else {
				assertNoResponse(t, outCh)
			}
		})
	}
}

func TestDHCPServer_ServeEther4_requestSelectingNoLease(t *testing.T) {
	t.Parallel()

	request := newDHCPREQUEST(t, &dhcpRequestConfig{
		options: layers.DHCPOptions{
			newOptRequestIP(t, testIPv4Conf.RangeEnd.Next()),
			newOptServerID(t, testIfaceAddrV4),
		},
		clientHWAddr: testHWUnknown,
		flags:        dhcpsvc.FlagsBroadcast,
	})

	db := newTestDatabase(t)

	c := &dhcpsvc.Config{
		Database:   db,
		Interfaces: testIPv4InterfacesConf,
		Enabled:    true,
	}

	outCh := runAndExchange(t, testIfaceAddrV4, c, request)
	assertValidResponse4(t, dhcpv4FromPacket(t, request), outCh, newWantNAKOpts4(t))
}

func TestDHCPServer_ServeEther4_requestInitReboot(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		req      gopacket.Packet
		want     *dhcpsvc.Lease
		name     string
		wantOpts layers.DHCPOptions
	}{{
		req: newDHCPREQUEST(t, &dhcpRequestConfig{
			options:      layers.DHCPOptions{newOptRequestIP(t, testIPv4Static)},
			clientHWAddr: testHWStatic,
			flags:        dhcpsvc.FlagsBroadcast,
		}),
		want:     testLease4Static,
		name:     "success",
		wantOpts: newWantRespOpts4(t, layers.DHCPMsgTypeAck, testLease4HostnameStatic),
	}, {
		req: newDHCPREQUEST(t, &dhcpRequestConfig{
			options:      layers.DHCPOptions{newOptRequestIP(t, testIPv4OtherSubnet)},
			clientHWAddr: testHWStatic,
			flags:        dhcpsvc.FlagsBroadcast,
		}),
		want:     nil,
		name:     "wrong_subnet",
		wantOpts: newWantNAKOpts4(t),
	}, {
		req: newDHCPREQUEST(t, &dhcpRequestConfig{
			options:      layers.DHCPOptions{newOptRequestIP(t, testIPv4Static)},
			clientHWAddr: testHWUnknown,
			flags:        dhcpsvc.FlagsBroadcast,
		}),
		want:     nil,
		name:     "no_lease",
		wantOpts: nil,
	}, {
		req: newDHCPREQUEST(t, &dhcpRequestConfig{
			options:      layers.DHCPOptions{newOptRequestIP(t, testIPv4Dynamic)},
			clientHWAddr: testHWStatic,
			flags:        dhcpsvc.FlagsBroadcast,
		}),
		want:     nil,
		name:     "wrong_ip",
		wantOpts: newWantNAKOpts4(t),
	}, {
		req: newDHCPREQUEST(t, &dhcpRequestConfig{
			options:      layers.DHCPOptions{newOptRequestIP(t, testIPv4Dynamic)},
			clientHWAddr: testHWStatic,
		}),
		want:     nil,
		name:     "wrong_ip_no_broadcast",
		wantOpts: newWantNAKOpts4(t),
	}, {
		req: newDHCPREQUEST(t, &dhcpRequestConfig{
			options:      layers.DHCPOptions{newOptRequestIP(t, testIPv4Expired)},
			clientHWAddr: testHWExpired,
			flags:        dhcpsvc.FlagsBroadcast,
		}),
		want: testLease4ExpiredRenewed,
		name: "expired_extends",
		wantOpts: layers.DHCPOptions{
			newOptMessageType(t, layers.DHCPMsgTypeAck),
			newOptServerID(t, testIfaceAddrV4),
			newOptLeaseTime(t, 0),
			newOptHostname(t, testLease4HostnameExpired),
		},
	}, {
		req: newDHCPREQUEST(t, &dhcpRequestConfig{
			options:      layers.DHCPOptions{newOptRequestIP(t, testIPv4Static)},
			clientHWAddr: testHWStatic,
			clientIP:     testIPv4Static,
			flags:        dhcpsvc.FlagsBroadcast,
		}),
		want:     nil,
		name:     "nonzero_ciaddr",
		wantOpts: nil,
	}}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			db := newTestDatabase(t)

			onStore := func(ctx context.Context, leases []*dhcpsvc.Lease) (err error) {
				assert.Contains(t, leases, tc.want)

				return nil
			}

			if tc.want != nil {
				db.onStore = onStore
			}

			c := &dhcpsvc.Config{
				Database:   db,
				Interfaces: testIPv4InterfacesConf,
				Enabled:    true,
			}

			outCh := runAndExchange(t, testIfaceAddrV4, c, tc.req)
			if tc.wantOpts != nil {
				assertValidResponse4(t, dhcpv4FromPacket(t, tc.req), outCh, tc.wantOpts)
			} else {
				assertNoResponse(t, outCh)
			}
		})
	}
}

func TestDHCPServer_ServeEther4_requestRenewSuccess(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		req      gopacket.Packet
		want     *dhcpsvc.Lease
		name     string
		wantOpts layers.DHCPOptions
	}{{
		req: newDHCPREQUEST(t, &dhcpRequestConfig{
			clientHWAddr: testHWDynamic,
			clientIP:     testIPv4Dynamic,
			flags:        dhcpsvc.FlagsBroadcast,
		}),
		want:     testLease4Dynamic,
		name:     "success",
		wantOpts: newWantRespOpts4(t, layers.DHCPMsgTypeAck, testLease4HostnameDynamic),
	}, {
		req: newDHCPREQUEST(t, &dhcpRequestConfig{
			clientHWAddr: testHWStatic,
			clientIP:     testIPv4Static,
			flags:        dhcpsvc.FlagsBroadcast,
		}),
		want:     testLease4Static,
		name:     "static",
		wantOpts: newWantRespOpts4(t, layers.DHCPMsgTypeAck, testLease4HostnameStatic),
	}, {
		req: newDHCPREQUEST(t, &dhcpRequestConfig{
			clientHWAddr: testHWRenewing,
			clientIP:     testIPv4Renewing,
			flags:        dhcpsvc.FlagsBroadcast,
		}),
		want:     testLease4Renewed,
		name:     "near_expiry",
		wantOpts: newWantRespOpts4(t, layers.DHCPMsgTypeAck, testLease4HostnameRenewing),
	}, {
		req: newDHCPREQUEST(t, &dhcpRequestConfig{
			clientHWAddr: testHWDynamic,
			clientIP:     testIPv4Dynamic,
			relayAgentIP: testIPv4RelayAgent,
		}),
		want:     testLease4Dynamic,
		name:     "relay_agent",
		wantOpts: newWantRespOpts4(t, layers.DHCPMsgTypeAck, testLease4HostnameDynamic),
	}, {
		req: newDHCPREQUEST(t, &dhcpRequestConfig{
			clientHWAddr: testHWDynamic,
			clientIP:     testIPv4Dynamic,
		}),
		want:     testLease4Dynamic,
		name:     "ciaddr_unicast",
		wantOpts: newWantRespOpts4(t, layers.DHCPMsgTypeAck, testLease4HostnameDynamic),
	}}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			db := newTestDatabase(t)

			onStore := func(ctx context.Context, leases []*dhcpsvc.Lease) (err error) {
				assert.Contains(t, leases, tc.want)

				return nil
			}

			if tc.want != nil {
				db.onStore = onStore
			}

			c := &dhcpsvc.Config{
				Database:   db,
				Interfaces: testIPv4InterfacesConf,
				Enabled:    true,
			}

			outCh := runAndExchange(t, testIfaceAddrV4, c, tc.req)
			assertValidResponse4(t, dhcpv4FromPacket(t, tc.req), outCh, tc.wantOpts)
		})
	}
}

func TestDHCPServer_ServeEther4_requestRenewFail(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		req      gopacket.Packet
		wantOpts layers.DHCPOptions
	}{{
		name: "wrong_subnet",
		req: newDHCPREQUEST(t, &dhcpRequestConfig{
			clientHWAddr: testHWStatic,
			clientIP:     testIPv4OtherSubnet,
			flags:        dhcpsvc.FlagsBroadcast,
		}),
		wantOpts: nil,
	}, {
		name: "no_lease",
		req: newDHCPREQUEST(t, &dhcpRequestConfig{
			clientHWAddr: testHWUnknown,
			clientIP:     testIPv4Static,
			flags:        dhcpsvc.FlagsBroadcast,
		}),
		wantOpts: nil,
	}, {
		name: "wrong_ip",
		req: newDHCPREQUEST(t, &dhcpRequestConfig{
			clientHWAddr: testHWStatic,
			clientIP:     testIPv4Dynamic,
			flags:        dhcpsvc.FlagsBroadcast,
		}),
		wantOpts: newWantNAKOpts4(t),
	}}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			c := &dhcpsvc.Config{
				Database:   newTestDatabase(t),
				Interfaces: testIPv4InterfacesConf,
				Enabled:    true,
			}

			outCh := runAndExchange(t, testIfaceAddrV4, c, tc.req)
			if tc.wantOpts != nil {
				assertValidResponse4(t, dhcpv4FromPacket(t, tc.req), outCh, tc.wantOpts)
			} else {
				assertNoResponse(t, outCh)
			}
		})
	}
}

func TestDHCPServer_ServeEther4_decline(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		want netip.Addr
		req  gopacket.Packet
		name string
	}{{
		want: testIPv4Dynamic,
		req:  newDHCPDECLINE(t, testHWDynamic, testIPv4Dynamic),
		name: "success",
	}, {
		want: netip.Addr{},
		req:  newDHCPDECLINE(t, testHWUnknown, testIPv4Dynamic),
		name: "not_found",
	}, {
		want: netip.Addr{},
		req:  newDHCPDECLINE(t, testHWAnother, testIPv4Unknown),
		name: "mismatch_ip",
	}, {
		want: netip.Addr{},
		req:  newDHCPDECLINE(t, testHWDynamic, testIPv4OtherSubnet),
		name: "bad_subnet",
	}, {
		want: netip.Addr{},
		req:  newDHCPDECLINE(t, testHWDynamic, netip.Addr{}),
		name: "no_requested_ip",
	}}

	for _, tc := range testCases {
		// The lease should be blocked.
		wantLease := &dhcpsvc.Lease{
			IP:       tc.want,
			Expiry:   testExpiryDynamicLease,
			Hostname: "",
			HWAddr:   dhcpsvc.BlockedHardwareAddr,
			IsStatic: false,
		}

		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			db := newTestDatabase(t)

			onStore := func(ctx context.Context, leases []*dhcpsvc.Lease) (err error) {
				assert.Contains(t, leases, wantLease)

				return nil
			}

			if tc.want != (netip.Addr{}) {
				db.onStore = onStore
			}

			c := &dhcpsvc.Config{
				Database:   db,
				Interfaces: testIPv4InterfacesConf,
				Enabled:    true,
			}

			outCh := runAndExchange(t, testIfaceAddrV4, c, tc.req)
			assertNoResponse(t, outCh)
		})
	}
}

func TestDHCPServer_ServeEther4_declineReleasesHostname(t *testing.T) {
	t.Parallel()

	storedCh := make(chan []*dhcpsvc.Lease, 4)

	db := newTestDatabase(t)
	db.onStore = func(_ context.Context, leases []*dhcpsvc.Lease) (err error) {
		storedCh <- leases

		return nil
	}

	ndMgr, inCh, _, _ := newTestNetworkDeviceManager(t, testIfaceAddrV4)
	srv := startTestDHCPServer(t, &dhcpsvc.Config{
		Database:             db,
		Interfaces:           testIPv4InterfacesConf,
		NetworkDeviceManager: ndMgr,
		Enabled:              true,
	})

	require.True(t, t.Run("block", func(t *testing.T) {
		blockedLease := &dhcpsvc.Lease{
			IP:       testIPv4Dynamic,
			Expiry:   testExpiryDynamicLease,
			Hostname: "",
			HWAddr:   dhcpsvc.BlockedHardwareAddr,
			IsStatic: false,
		}

		pkt := newDHCPDECLINE(t, testHWDynamic, testIPv4Dynamic)
		testutil.RequireSend(t, inCh, pkt, testTimeout)

		stored, ok := testutil.RequireReceive(t, storedCh, testTimeout)
		require.True(t, ok)
		assert.Contains(t, stored, blockedLease)

		ctx := testutil.ContextWithTimeout(t, testTimeout)
		assert.Zero(t, srv.IPByHost(ctx, testLease4HostnameDynamic))
	}))

	require.True(t, t.Run("add", func(t *testing.T) {
		ctx := testutil.ContextWithTimeout(t, testTimeout)

		l := &dhcpsvc.Lease{
			IP:       testIPv4Unknown,
			HWAddr:   testHWUnknown,
			Hostname: testLease4HostnameDynamic,
			IsStatic: true,
		}

		require.NoError(t, srv.AddLease(ctx, l))
	}))
}

func TestDHCPServer_ServeEther4_declineStoreError(t *testing.T) {
	t.Parallel()

	storedCh := make(chan struct{}, 1)

	db := newTestDatabase(t)
	db.onStore = func(_ context.Context, _ []*dhcpsvc.Lease) (err error) {
		storedCh <- struct{}{}

		return assert.AnError
	}

	ndMgr, inCh, outCh, _ := newTestNetworkDeviceManager(t, testIfaceAddrV4)
	srv := startTestDHCPServer(t, &dhcpsvc.Config{
		Database:             db,
		Interfaces:           testIPv4InterfacesConf,
		NetworkDeviceManager: ndMgr,
		Enabled:              true,
	})

	require.True(t, t.Run("decline", func(t *testing.T) {
		pkt := newDHCPDECLINE(t, testHWDynamic, testIPv4Dynamic)
		testutil.RequireSend(t, inCh, pkt, testTimeout)

		_, ok := testutil.RequireReceive(t, storedCh, testTimeout)
		require.True(t, ok)

		// The lease must stay unchanged, since it isn't blocked in the database.
		ctx := testutil.ContextWithTimeout(t, testTimeout)
		assert.Equal(t, testIPv4Dynamic, srv.IPByHost(ctx, testLease4HostnameDynamic))
		assert.Equal(t, testHWDynamic, srv.MACByIP(ctx, testIPv4Dynamic))
		assert.Contains(t, srv.Leases(ctx), testLease4Dynamic)
	}))

	require.True(t, t.Run("discover", func(t *testing.T) {
		// The client still has its lease, so it gets the same address.
		ip := discoverAddr(t, inCh, outCh, testHWDynamic, testLease4HostnameDynamic)
		assert.Equal(t, testIPv4Dynamic, ip)
	}))
}

// dhcpRequestConfig contains the configuration for creating a DHCPREQUEST
// packet.
type dhcpRequestConfig struct {
	// options are additional DHCP options to include in the packet, excluding
	// the message type.
	options layers.DHCPOptions

	// clientIP is the ciaddr field value.  If zero, it's set to unspecified.
	clientIP netip.Addr

	// relayAgentIP is the giaddr field value.  If zero, it's set to
	// unspecified.
	relayAgentIP netip.Addr

	// clientHWAddr is the MAC address of the client.  It must be set.
	clientHWAddr net.HardwareAddr

	// flags is the DHCP message flags field value.
	flags uint16
}

// newDHCPREQUEST creates a new DHCPREQUEST packet for testing.
func newDHCPREQUEST(tb testing.TB, conf *dhcpRequestConfig) (pkt gopacket.Packet) {
	tb.Helper()

	eth := newEthernetLayer(tb, conf.clientHWAddr, nil, layers.EthernetTypeIPv4)

	ip, udp := newIPv4UDPLayer(
		tb,
		netip.AddrPortFrom(conf.clientIP, uint16(dhcpsvc.ClientPortV4)),
		netip.AddrPort{},
	)

	opts := append(layers.DHCPOptions{
		layers.NewDHCPOption(
			layers.DHCPOptMessageType,
			[]byte{byte(layers.DHCPMsgTypeRequest)},
		),
	}, conf.options...)

	dhcp := &layers.DHCPv4{
		Operation:    layers.DHCPOpRequest,
		HardwareType: layers.LinkTypeEthernet,
		HardwareLen:  uint8(len(conf.clientHWAddr)),
		Xid:          testXid,
		Flags:        conf.flags,
		ClientIP:     cmp.Or(conf.clientIP, netip.IPv4Unspecified()).AsSlice(),
		RelayAgentIP: cmp.Or(conf.relayAgentIP, netip.IPv4Unspecified()).AsSlice(),
		ClientHWAddr: conf.clientHWAddr,
		Options:      opts,
	}

	return newTestPacket(tb, layers.LinkTypeEthernet, eth, ip, udp, dhcp)
}

// newDHCPDISCOVER creates a new DHCPDISCOVER packet for testing.
//
// TODO(e.burkov):  Add parameters.
func newDHCPDISCOVER(tb testing.TB, clientHWAddr net.HardwareAddr) (pkt gopacket.Packet) {
	tb.Helper()

	eth := newEthernetLayer(tb, clientHWAddr, testIfaceHWAddr, layers.EthernetTypeIPv4)

	ip, udp := newIPv4UDPLayer(tb, netip.AddrPort{}, netip.AddrPort{})

	dhcp := &layers.DHCPv4{
		Operation:    layers.DHCPOpRequest,
		HardwareType: layers.LinkTypeEthernet,
		HardwareLen:  dhcpsvc.EUI48AddrLen,
		Xid:          testXid,
		ClientHWAddr: clientHWAddr,
		Options: layers.DHCPOptions{
			newOptMessageType(tb, layers.DHCPMsgTypeDiscover),
		},
	}

	return newTestPacket(tb, layers.LinkTypeEthernet, eth, ip, udp, dhcp)
}

// newDHCPRELEASE creates a new DHCPRELEASE packet for testing.
func newDHCPRELEASE(
	tb testing.TB,
	clientHWAddr net.HardwareAddr,
	clientIP netip.Addr,
) (pkt gopacket.Packet) {
	tb.Helper()

	eth := newEthernetLayer(tb, clientHWAddr, testIfaceHWAddr, layers.EthernetTypeIPv4)

	ip, udp := newIPv4UDPLayer(
		tb,
		netip.AddrPortFrom(clientIP, uint16(dhcpsvc.ClientPortV4)),
		netip.AddrPortFrom(testIfaceAddrV4, uint16(dhcpsvc.ServerPortV4)),
	)

	dhcp := &layers.DHCPv4{
		Operation:    layers.DHCPOpRequest,
		HardwareType: layers.LinkTypeEthernet,
		HardwareLen:  dhcpsvc.EUI48AddrLen,
		Xid:          testXid,
		ClientHWAddr: clientHWAddr,
		ClientIP:     clientIP.AsSlice(),
		Options: layers.DHCPOptions{
			newOptMessageType(tb, layers.DHCPMsgTypeRelease),
		},
	}

	return newTestPacket(tb, layers.LinkTypeEthernet, eth, ip, udp, dhcp)
}

// newDHCPDECLINE creates a new DHCPDECLINE packet for testing.
func newDHCPDECLINE(
	tb testing.TB,
	clientHWAddr net.HardwareAddr,
	requestedIP netip.Addr,
) (pkt gopacket.Packet) {
	tb.Helper()

	eth := newEthernetLayer(tb, clientHWAddr, nil, layers.EthernetTypeIPv4)

	ip, udp := newIPv4UDPLayer(tb, netip.AddrPort{}, netip.AddrPort{})

	opts := layers.DHCPOptions{
		newOptMessageType(tb, layers.DHCPMsgTypeDecline),
	}

	if requestedIP.IsValid() {
		opts = append(opts, layers.NewDHCPOption(
			layers.DHCPOptRequestIP,
			requestedIP.AsSlice(),
		))
	}

	dhcp := &layers.DHCPv4{
		Operation:    layers.DHCPOpRequest,
		HardwareType: layers.LinkTypeEthernet,
		HardwareLen:  dhcpsvc.EUI48AddrLen,
		Xid:          testXid,
		ClientHWAddr: clientHWAddr,
		Options:      opts,
	}

	return newTestPacket(tb, layers.LinkTypeEthernet, eth, ip, udp, dhcp)
}

// newWantRespOpts4 returns the expected basic DHCPv4 response options for the
// given message type.  [testLeaseTTL] used in TTL option.  If hostname is
// non-empty, the hostname option is appended.
func newWantRespOpts4(
	tb testing.TB,
	msgType layers.DHCPMsgType,
	hostname string,
) (opts layers.DHCPOptions) {
	tb.Helper()

	opts = layers.DHCPOptions{
		newOptMessageType(tb, msgType),
		newOptServerID(tb, testIfaceAddrV4),
		newOptLeaseTime(tb, testLeaseTTL),
	}

	if hostname != "" {
		opts = append(opts, newOptHostname(tb, hostname))
	}

	return opts
}

// newWantNAKOpts4 returns the expected DHCPv4 NAK response options.
func newWantNAKOpts4(tb testing.TB) (opts layers.DHCPOptions) {
	tb.Helper()

	return layers.DHCPOptions{
		newOptMessageType(tb, layers.DHCPMsgTypeNak),
		newOptServerID(tb, testIfaceAddrV4),
	}
}

// newIPv4UDPLayer creates IPv4 and UDP layers for testing.  Invalid src is
// replaced with an unspecified address and client DHCPv4 port, invalid dst is
// replaced with the broadcast address and server DHCPv4 port.
func newIPv4UDPLayer(tb testing.TB, src, dst netip.AddrPort) (ip *layers.IPv4, udp *layers.UDP) {
	tb.Helper()

	if !src.IsValid() {
		src = netip.AddrPortFrom(netip.IPv4Unspecified(), uint16(dhcpsvc.ClientPortV4))
	}

	if !dst.IsValid() {
		bcastAddr, ok := netip.AddrFromSlice(net.IPv4bcast)
		require.True(tb, ok)

		dst = netip.AddrPortFrom(bcastAddr, uint16(dhcpsvc.ServerPortV4))
	}

	ip = &layers.IPv4{
		Version:  4,
		TTL:      dhcpsvc.IPv4DefaultTTL,
		SrcIP:    src.Addr().AsSlice(),
		DstIP:    dst.Addr().AsSlice(),
		Protocol: layers.IPProtocolUDP,
	}
	udp = &layers.UDP{
		SrcPort: layers.UDPPort(src.Port()),
		DstPort: layers.UDPPort(dst.Port()),
	}
	require.NoError(tb, udp.SetNetworkLayerForChecksum(ip))

	return ip, udp
}

// requireEthernet requires data to contain an Ethernet layer and all layers
// from ls.  First of ls must be of type [layers.LayerTypeEthernet].
func requireEthernet(
	tb testing.TB,
	data []byte,
	ls ...gopacket.DecodingLayer,
) (types []gopacket.LayerType) {
	tb.Helper()

	parser := gopacket.NewDecodingLayerParser(layers.LayerTypeEthernet, ls...)

	err := parser.DecodeLayers(data, &types)
	require.NoError(tb, err)

	return types
}

// assertValidResponse4 asserts that recvCh eventually gets the response with
// wantOpts for request and returns the DHCPv4 layer of the response.  request,
// recvCh, and wantOpts must not be nil.
func assertValidResponse4(
	tb testing.TB,
	request *layers.DHCPv4,
	recvCh <-chan []byte,
	wantOpts layers.DHCPOptions,
) (resp *layers.DHCPv4) {
	tb.Helper()

	respData, ok := testutil.RequireReceive(tb, recvCh, testTimeout)
	require.True(tb, ok)

	ip := &layers.IPv4{}
	udp := &layers.UDP{}
	resp = &layers.DHCPv4{}
	types := requireEthernet(tb, respData, &layers.Ethernet{}, ip, udp, resp)
	require.Equal(tb, fullLayersStack4, types)

	assertValidDHCPv4(tb, request, resp, ip, udp)

	// TODO(e.burkov):  Consider comparing the whole message instead of separate
	// fields.
	assert.Equal(tb, layers.DHCPOpReply, resp.Operation, "operation")
	assert.Equal(tb, request.HardwareType, resp.HardwareType, "hardware type")
	assert.Equal(tb, request.HardwareLen, resp.HardwareLen, "hardware length")
	assert.Equal(tb, request.Xid, resp.Xid, "xid")
	assert.Equal(tb, request.ClientHWAddr, resp.ClientHWAddr, "client hardware address")
	assert.Equal(tb, wantOpts, resp.Options, "options")

	return resp
}

// assertValidDHCPv4 asserts that the response is valid for the given request
// according to RFC 2131.
func assertValidDHCPv4(tb testing.TB, req, resp *layers.DHCPv4, ip *layers.IPv4, udp *layers.UDP) {
	tb.Helper()

	switch {
	case !req.RelayAgentIP.IsUnspecified():
		assert.Equal(tb, req.RelayAgentIP.To4(), ip.DstIP)
		assert.Equal(tb, dhcpsvc.ServerPortV4, udp.DstPort)
	case !req.ClientIP.IsUnspecified():
		assert.Equal(tb, req.ClientIP.To4(), ip.DstIP)
	case req.Flags&dhcpsvc.FlagsBroadcast != 0:
		assert.Equal(tb, net.IPv4bcast.To4(), ip.DstIP)
		assert.Equal(tb, dhcpsvc.ClientPortV4, udp.DstPort)
	case !resp.YourClientIP.IsUnspecified():
		assert.Equal(tb, resp.YourClientIP.To4(), ip.DstIP)
		assert.Equal(tb, dhcpsvc.ClientPortV4, udp.DstPort)
	default:
		assert.Equal(tb, net.IPv4zero.To4(), ip.DstIP)
		assert.Equal(tb, dhcpsvc.ClientPortV4, udp.DstPort)
	}
}

// dhcpv4FromPacket extracts the DHCPv4 layer from pkt, which is required to
// contain one.
func dhcpv4FromPacket(tb testing.TB, pkt gopacket.Packet) (msg *layers.DHCPv4) {
	tb.Helper()

	return testutil.RequireTypeAssert[*layers.DHCPv4](tb, pkt.Layer(layers.LayerTypeDHCPv4))
}
