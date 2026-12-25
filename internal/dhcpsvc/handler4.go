package dhcpsvc

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"slices"

	"github.com/AdguardTeam/golibs/errors"
	"github.com/AdguardTeam/golibs/logutil/slogutil"
	"github.com/AdguardTeam/golibs/netutil"
	"github.com/AdguardTeam/golibs/validate"
	"github.com/gopacket/gopacket"
	"github.com/gopacket/gopacket/layers"
)

// serveEther4 handles the incoming ethernet packets and dispatches them to the
// appropriate handler.  It's used to run in a separate goroutine as it blocks
// until packets channel is closed.  iface and nd must not be nil.  nd must have
// at least a single address returned by its Addresses method.
//
// TODO(e.burkov):  Consider merging with [DHCPServer.serveEther6].
func (srv *DHCPServer) serveEther4(ctx context.Context, iface *dhcpInterfaceV4, nd NetworkDevice) {
	l := iface.common.logger

	defer slogutil.RecoverAndLog(ctx, l)
	defer slogutil.CloseAndLog(ctx, l, nd, slogutil.LevelError)

	// TODO(e.burkov):  Consider handling the filtering on the network device
	// itself, since it's configured with the appropriate address family.
	addrs := slices.DeleteFunc(slices.Clone(nd.Addresses()), func(a netip.Addr) (ok bool) {
		return !a.Is4()
	})

	err := validate.NotEmptySlice("addresses", addrs)
	if err != nil {
		l.ErrorContext(ctx, "no IPv4 addresses on network device", slogutil.KeyError, err)

		return
	}

	src := gopacket.NewPacketSource(nd, nd.LinkType())

	for pkt := range src.PacketsCtx(ctx) {
		var fd *frameData4
		fd, err = newFrameData4(pkt, nd, addrs, iface.common.subnet)
		if err != nil {
			l.DebugContext(ctx, "parsing frame data", slogutil.KeyError, err)

			continue
		}

		err = srv.serveV4(ctx, l, iface, pkt, fd)
		if err != nil {
			l.ErrorContext(ctx, "serving", slogutil.KeyError, err)
		}
	}
}

// serveV4 handles the ethernet packet of IPv4 type.  l and iface must not be
// nil, fd must be valid, pkt must be an IPv4 packet.
func (srv *DHCPServer) serveV4(
	ctx context.Context,
	l *slog.Logger,
	iface *dhcpInterfaceV4,
	pkt gopacket.Packet,
	fd *frameData4,
) (err error) {
	defer func() { err = errors.Annotate(err, "serving dhcpv4: %w") }()

	req, ok := pkt.Layer(layers.LayerTypeDHCPv4).(*layers.DHCPv4)
	if !ok {
		// TODO(e.burkov):  Consider adding some debug information about the
		// actual received packet.
		l.DebugContext(ctx, "skipping non-dhcpv4 packet")

		return nil
	}

	err = netutil.ValidateMAC(req.ClientHWAddr)
	if err != nil {
		l.WarnContext(ctx, "invalid client hardware address", slogutil.KeyError, err)

		return nil
	}

	// TODO(e.burkov):  Handle duplicate Xid.

	if req.Operation != layers.DHCPOpRequest {
		l.DebugContext(ctx, "skipping non-request dhcpv4 packet", "op", req.Operation)

		return nil
	}

	typ, ok := msg4Type(req)
	if !ok {
		// The "DHCP message type" option - must be included in every DHCP
		// message.
		//
		// See https://datatracker.ietf.org/doc/html/rfc2131#section-3.
		return fmt.Errorf("message type: %w", errors.ErrNoValue)
	}

	return iface.handleDHCPv4(ctx, l, typ, req, fd)
}

// handleDHCPv4 handles the DHCPv4 message of the given type.  The DHCPDISCOVER
// messages are handled by all interfaces concurrently, as those offer addresses
// for the independent networks.  The DHCPREQUEST, DHCPRELEASE, and DHCPDECLINE
// messages are handled by the appropriate interface according to the client's
// choice.  req and l must not be nil, fd must be valid, typ should be one of:
//   - [layers.DHCPMsgTypeDiscover]
//   - [layers.DHCPMsgTypeRequest]
//   - [layers.DHCPMsgTypeRelease]
//   - [layers.DHCPMsgTypeDecline]
func (iface *dhcpInterfaceV4) handleDHCPv4(
	ctx context.Context,
	l *slog.Logger,
	typ layers.DHCPMsgType,
	req *layers.DHCPv4,
	fd *frameData4,
) (err error) {
	switch typ {
	case layers.DHCPMsgTypeDiscover:
		iface.handleDiscover(ctx, l, req, fd)
	case layers.DHCPMsgTypeRequest:
		iface.handleRequest(ctx, l, req, fd)
	case layers.DHCPMsgTypeRelease:
		iface.handleRelease(ctx, l, req)
	case layers.DHCPMsgTypeDecline:
		iface.handleDecline(ctx, l, req)
	case layers.DHCPMsgTypeInform:
		// TODO(e.burkov):  Handle DHCPINFORM.
	default:
		l.DebugContext(ctx, "skipping non-client dhcpv4 message", "type", typ)

		return nil
	}

	return nil
}

// handleDiscover handles messages of type DHCPDISCOVER.  l and req must not be
// nil, req must be a DHCPDISCOVER message, fd must be valid.
//
// TODO(e.burkov):  Remove allocated leases after client have chosen one.
func (iface *dhcpInterfaceV4) handleDiscover(
	ctx context.Context,
	l *slog.Logger,
	req *layers.DHCPv4,
	fd *frameData4,
) {
	mac := req.ClientHWAddr
	mk := iface.common.indexKey(mac)
	idOpt := clientIdentifier4(req)

	// Check if there's an existing lease for this MAC address.
	iface.common.indexMu.Lock()
	defer iface.common.indexMu.Unlock()

	now := iface.common.clock.Now()

	lease, hasLease := iface.common.leases[mk]
	if hasLease {
		reqIP, hasReqIP := requestedIPv4(req)
		if hasReqIP && reqIP != lease.IP {
			l.DebugContext(ctx, "different requested ip", "requested", reqIP, "lease", lease.IP)
		}

		// Change the stored lease, since the offer isn't stored into the
		// database.  The other changes of the stored leases use clones.
		lease.setExpiry(now.Add(iface.common.leaseTTL))
		iface.respondOffer(ctx, req, fd, lease, idOpt)

		return
	}

	hostname := hostname4(req)
	err := netutil.ValidateHostname(hostname)
	if err != nil {
		l.DebugContext(ctx, "requrested hostname", slogutil.KeyError, err)
		hostname = ""
	}

	lease, err = iface.common.allocateLease(ctx, mac, mk, hostname, now)
	if err != nil {
		l.ErrorContext(ctx, "allocating a lease", slogutil.KeyError, err)

		return
	}

	// Send DHCPOFFER with new lease.
	iface.respondOffer(ctx, req, fd, lease, idOpt)
}

// handleRequest handles the DHCPv4 message of DHCPREQUEST type.  l and req must
// not be nil, req must be a DHCPREQUEST message.  fd must be valid.
//
// See https://datatracker.ietf.org/doc/html/rfc2131#section-4.3.2.
func (iface *dhcpInterfaceV4) handleRequest(
	ctx context.Context,
	l *slog.Logger,
	req *layers.DHCPv4,
	fd *frameData4,
) {
	srvID, hasSrvID := serverID4(req)
	reqIP, hasReqIP := requestedIPv4(req)

	switch {
	case hasSrvID && !srvID.IsUnspecified():
		// If the DHCPREQUEST message contains a server identifier option, the
		// message is in response to a DHCPOFFER message.  Otherwise, the
		// message is a request to verify or extend an existing lease.
		if !slices.Contains(fd.device.Addresses(), srvID) {
			l.DebugContext(ctx, "skipping selecting request", "serverid", srvID)

			return
		}

		iface.handleSelecting(ctx, l, req, fd, reqIP)
	case hasReqIP && !reqIP.IsUnspecified():
		// Requested IP address option MUST be filled in with client's notion of
		// its previously assigned address.
		if !iface.common.subnet.Contains(reqIP) {
			// If the DHCP server detects that the client is on the wrong net
			// then the server SHOULD send a DHCPNAK message to the client.
			l.DebugContext(ctx, "declining init-reboot request", "requestedip", reqIP)
			iface.respondNAK(ctx, req, fd, clientIdentifier4(req))

			return
		}

		iface.handleInitReboot(ctx, l, req, fd, reqIP)
	default:
		// Server identifier MUST NOT be filled in, requested IP address option
		// MUST NOT be filled in, 'ciaddr' MUST be filled in with client's
		// notion of its previously assigned address.
		ip, ok := netip.AddrFromSlice(req.ClientIP.To4())
		if !ok || !iface.common.subnet.Contains(ip) {
			l.DebugContext(ctx, "skipping renew request", "clientip", ip)

			return
		}

		iface.handleRenew(ctx, l, req, fd, ip)
	}
}

// handleSelecting handles messages of type DHCPREQUEST in SELECTING state.  req
// must be a DHCPREQUEST message, reqIP must be a valid IPv4 address.  l and fd
// must not be nil.
func (iface *dhcpInterfaceV4) handleSelecting(
	ctx context.Context,
	l *slog.Logger,
	req *layers.DHCPv4,
	fd *frameData4,
	reqIP netip.Addr,
) {
	ciaddr, ok := netip.AddrFromSlice(req.ClientIP)
	if ok && !ciaddr.IsUnspecified() {
		l.DebugContext(ctx, "non-zero ciaddr in selecting request", "ciaddr", ciaddr)

		return
	}

	mac := req.ClientHWAddr
	mk := iface.common.indexKey(mac)
	idOpt := clientIdentifier4(req)

	iface.common.indexMu.Lock()
	defer iface.common.indexMu.Unlock()

	lease, hasLease := iface.common.leases[mk]
	if !hasLease {
		l.DebugContext(ctx, "no reserved lease", "clienthwaddr", mac)
		iface.respondNAK(ctx, req, fd, idOpt)

		return
	}

	if lease.IP != reqIP {
		l.DebugContext(ctx, "selecting request mismatched", "requested", reqIP, "lease", lease.IP)
		iface.respondNAK(ctx, req, fd, idOpt)

		return
	}

	lease = lease.Clone()
	lease.Hostname = cmp.Or(hostname4(req), lease.Hostname)

	iface.updateAndRespond(ctx, l, fd, req, idOpt, lease)
}

// handleInitReboot handles messages of type DHCPREQUEST in INIT-REBOOT state.
// l must not be nil.  req must be a DHCPREQUEST message, reqIP must be a valid
// IPv4 address, fd must be valid.
func (iface *dhcpInterfaceV4) handleInitReboot(
	ctx context.Context,
	l *slog.Logger,
	req *layers.DHCPv4,
	fd *frameData4,
	reqIP netip.Addr,
) {
	// ciaddr must be zero.  The client is seeking to verify a previously
	// allocated, cached configuration.
	ciaddr, _ := netip.AddrFromSlice(req.ClientIP)
	if ciaddr.IsValid() && !ciaddr.IsUnspecified() {
		l.DebugContext(ctx, "unexpected ciaddr in init-reboot request", "ciaddr", ciaddr)

		return
	}

	// Check if the lease exists and matches.
	mac := req.ClientHWAddr
	mk := iface.common.indexKey(mac)
	idOpt := clientIdentifier4(req)

	iface.common.indexMu.Lock()
	defer iface.common.indexMu.Unlock()

	lease, hasLease := iface.common.leases[mk]
	if !hasLease {
		// If the DHCP server has no record of this client, then it MUST remain
		// silent, and MAY output a warning to the network administrator.
		//
		// See https://datatracker.ietf.org/doc/html/rfc2131#section-4.3.2.
		l.InfoContext(ctx, "no existing lease", "mac", mac)

		return
	}

	if lease.IP != reqIP {
		l.WarnContext(ctx, "init-reboot request mismatched", "requested", reqIP, "lease", lease.IP)
		iface.respondNAK(ctx, req, fd, idOpt)

		return
	}

	lease = lease.Clone()
	lease.Hostname = cmp.Or(hostname4(req), lease.Hostname)

	// If the client has not requested a specific lease in the DHCPDISCOVER
	// message and the client already has an assigned network address, the
	// server returns the lease expiration time previously assigned to that
	// address.
	//
	// See https://datatracker.ietf.org/doc/html/rfc2131#section-4.3.1.

	iface.updateAndRespond(ctx, l, fd, req, idOpt, lease)
}

// handleRenew handles messages of type DHCPREQUEST in RENEWING or REBINDING
// state.  l must not be nil.  req must be a DHCPREQUEST message, ip should be a
// previously leased address, fd must be valid.
func (iface *dhcpInterfaceV4) handleRenew(
	ctx context.Context,
	l *slog.Logger,
	req *layers.DHCPv4,
	fd *frameData4,
	ip netip.Addr,
) {
	// Check if the lease exists and matches.
	mac := req.ClientHWAddr
	mk := iface.common.indexKey(mac)
	idOpt := clientIdentifier4(req)

	iface.common.indexMu.Lock()
	defer iface.common.indexMu.Unlock()

	lease, hasLease := iface.common.leases[mk]
	if !hasLease {
		// If the DHCP server has no record of this client, then it MUST remain
		// silent, and MAY output a warning to the network administrator.
		l.InfoContext(ctx, "no existing lease", "mac", mac)

		return
	}

	if lease.IP != ip {
		l.DebugContext(ctx, "renew request mismatched", "ciaddr", ip, "lease", lease.IP)
		iface.respondNAK(ctx, req, fd, idOpt)

		return
	}

	lease = lease.Clone()
	lease.Hostname = cmp.Or(hostname4(req), lease.Hostname)

	// Update the lease's expiry so that the client extending the lease will not
	// get an already-expired one.
	//
	// See https://datatracker.ietf.org/doc/html/rfc2131#section-4.3.2.
	lease.setExpiry(iface.common.clock.Now().Add(iface.common.leaseTTL))

	iface.updateAndRespond(ctx, l, fd, req, idOpt, lease)
}

// handleDecline handles messages of type DHCPDECLINE.  l must not be nil.  req
// must be a DHCPDECLINE message.
func (iface *dhcpInterfaceV4) handleDecline(
	ctx context.Context,
	l *slog.Logger,
	req *layers.DHCPv4,
) {
	reqIP, hasReqIP := requestedIPv4(req)
	if !hasReqIP || !iface.common.subnet.Contains(reqIP) {
		l.DebugContext(ctx, "skipping decline message", "requested_ip", reqIP)

		return
	}

	iface.common.indexMu.Lock()
	defer iface.common.indexMu.Unlock()

	lease := iface.leaseByMacWithIP(ctx, l, req.ClientHWAddr, reqIP)
	if lease == nil {
		return
	}

	l.WarnContext(ctx, "lease reported to be unavailable", "ip", lease.IP)

	err := iface.common.blockLease(ctx, lease, iface.common.clock.Now())
	if err != nil {
		l.ErrorContext(ctx, "blocking lease", slogutil.KeyError, err)
	}

	var args []any
	if msg, ok := message4(req); ok {
		args = append(args, "message", msg)
	}

	l.DebugContext(ctx, "lease declined", args...)
}

// handleRelease handles messages of type DHCPRELEASE.  l must not be nil.  req
// must be a DHCPRELEASE message.
//
// TODO(e.burkov):  Retain the lease instead of removing it completely.
func (iface *dhcpInterfaceV4) handleRelease(
	ctx context.Context,
	l *slog.Logger,
	req *layers.DHCPv4,
) {
	ip, ok := netip.AddrFromSlice(req.ClientIP.To4())

	if !ok || !iface.common.subnet.Contains(ip) {
		l.DebugContext(ctx, "skipping release message", "clientip", ip)

		return
	}

	iface.common.indexMu.Lock()
	defer iface.common.indexMu.Unlock()

	lease := iface.leaseByMacWithIP(ctx, l, req.ClientHWAddr, ip)
	if lease == nil {
		return
	}

	err := iface.common.index.remove(ctx, lease, iface.common)
	if err != nil {
		l.ErrorContext(ctx, "removing lease", slogutil.KeyError, err)

		return
	}
}

// leaseByMacWithIP returns the lease for the given MAC address and IP address.
// It returns nil if the lease doesn't exist or if the IP address doesn't match
// the lease, logging each case.  l must not be nil, mac must be a valid MAC
// address, ip must be a valid IPv4 address.
func (iface *dhcpInterfaceV4) leaseByMacWithIP(
	ctx context.Context,
	l *slog.Logger,
	mac net.HardwareAddr,
	ip netip.Addr,
) (lease *Lease) {
	lease, ok := iface.common.leases[iface.common.indexKey(mac)]
	if !ok {
		l.WarnContext(ctx, "non-existent lease", "mac", mac)

		return nil
	}

	if lease.IP != ip {
		l.WarnContext(ctx, "ip doesn't match", "mac", mac, "expected", ip, "actual", lease.IP)

		return nil
	}

	return lease
}

// updateAndRespond updates the lease in the storage and responds with it to the
// client.  l, fd, idOpt, and lease must not be nil, req must be a valid DHCPv4
// message.
func (iface *dhcpInterfaceV4) updateAndRespond(
	ctx context.Context,
	l *slog.Logger,
	fd *frameData4,
	req *layers.DHCPv4,
	idOpt []byte,
	lease *Lease,
) {
	err := lease.Validate()
	if err != nil {
		l.DebugContext(ctx, "invalid lease", slogutil.KeyError, err)
		iface.respondNAK(ctx, req, fd, idOpt)

		return
	}

	err = iface.updateLease(ctx, lease)
	if err != nil {
		l.ErrorContext(ctx, "request failed", slogutil.KeyError, err)
		iface.respondNAK(ctx, req, fd, idOpt)

		return
	}

	iface.respondACK(ctx, req, fd, lease, idOpt)
}
