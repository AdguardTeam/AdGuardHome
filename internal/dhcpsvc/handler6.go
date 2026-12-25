package dhcpsvc

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/netip"
	"slices"

	"github.com/AdguardTeam/golibs/errors"
	"github.com/AdguardTeam/golibs/logutil/slogutil"
	"github.com/AdguardTeam/golibs/netutil"
	"github.com/AdguardTeam/golibs/validate"
	"github.com/gopacket/gopacket"
	"github.com/gopacket/gopacket/layers"
)

// serveEther6 handles the incoming ethernet packets and dispatches them to the
// appropriate handler.  It's used to run in a separate goroutine as it blocks
// until packets channel is closed.  iface and nd must not be nil.  nd must have
// at least a single address returned by its Addresses method.
//
// TODO(e.burkov):  Consider merging with [DHCPServer.serveEther4].
func (srv *DHCPServer) serveEther6(ctx context.Context, iface *dhcpInterfaceV6, nd NetworkDevice) {
	l := iface.common.logger

	defer slogutil.RecoverAndLog(ctx, l)
	defer slogutil.CloseAndLog(ctx, l, nd, slogutil.LevelError)

	// TODO(e.burkov):  Consider handling the filtering on the network device
	// itself, since it's configured with the appropriate address family.
	addrs := slices.DeleteFunc(slices.Clone(nd.Addresses()), func(a netip.Addr) (ok bool) {
		return !a.Is6()
	})

	err := validate.NotEmptySlice("addresses", addrs)
	if err != nil {
		l.ErrorContext(ctx, "no IPv6 addresses on network device", slogutil.KeyError, err)

		return
	}

	src := gopacket.NewPacketSource(nd, nd.LinkType())
	srvDUID := newServerDUID(nd.HardwareAddr())

	for pkt := range src.PacketsCtx(ctx) {
		var fd *frameData6
		fd, err = newFrameData6(pkt, nd, addrs, srvDUID)
		if err != nil {
			l.DebugContext(ctx, "parsing frame data", slogutil.KeyError, err)

			continue
		}

		err = srv.serveV6(ctx, l, iface, pkt, fd)
		if err != nil {
			l.ErrorContext(ctx, "serving", slogutil.KeyError, err)
		}
	}
}

// serveV6 handles the ethernet packet of IPv6 type.  l and iface must not be
// nil.  iface and fd must be valid.  pkt must be an IPv6 packet.
func (srv *DHCPServer) serveV6(
	ctx context.Context,
	l *slog.Logger,
	iface *dhcpInterfaceV6,
	pkt gopacket.Packet,
	fd *frameData6,
) (err error) {
	defer func() { err = errors.Annotate(err, "serving dhcpv6: %w") }()

	msg, ok := pkt.Layer(layers.LayerTypeDHCPv6).(*layers.DHCPv6)
	if !ok {
		l.DebugContext(ctx, "skipping non-dhcpv6 packet", "pkt", pkt)

		return nil
	}

	// TODO(e.burkov):  Handle duplicate TransactionID.

	return iface.handleDHCPv6(ctx, l, msg.MsgType, fd, msg)
}

// handleDHCPv6 handles the DHCPv6 message of the given type.  l and iface must
// not be nil, fd must be valid, req must be a DHCPv6 message.
func (iface *dhcpInterfaceV6) handleDHCPv6(
	ctx context.Context,
	l *slog.Logger,
	typ layers.DHCPv6MsgType,
	fd *frameData6,
	req *layers.DHCPv6,
) (err error) {
	switch typ {
	case layers.DHCPv6MsgTypeSolicit:
		return iface.handleSolicit(ctx, l, fd, req)
	case layers.DHCPv6MsgTypeRequest:
		return iface.handleRequest(ctx, l, fd, req)
	case layers.DHCPv6MsgTypeConfirm:
		return iface.handleConfirm(ctx, l, fd, req)
	case layers.DHCPv6MsgTypeRenew:
		return iface.handleRenew(ctx, l, fd, req)
	case layers.DHCPv6MsgTypeRebind:
		return iface.handleRebind(ctx, l, fd, req)
	case layers.DHCPv6MsgTypeInformationRequest:
		return iface.handleInfo(ctx, l, fd, req)
	case layers.DHCPv6MsgTypeRelease:
		return iface.handleRelease(ctx, l, fd, req)
	case layers.DHCPv6MsgTypeDecline:
		return iface.handleDecline(ctx, l, fd, req)
	default:
		l.DebugContext(ctx, "skipping non-client dhcpv6 message", "type", typ)

		return nil
	}
}

// handleSolicit handles messages of type SOLICIT.  req must not be nil and must
// be a valid DHCPv6 message of type SOLICIT.  l must not be nil, fd must be
// valid.
//
// TODO(e.burkov):  Advertise all valid IA_NA options instead of only the first
// valid one.
func (iface *dhcpInterfaceV6) handleSolicit(
	ctx context.Context,
	l *slog.Logger,
	fd *frameData6,
	req *layers.DHCPv6,
) (err error) {
	cliID, err := clientIDNoServer(req.Options)
	if err != nil {
		return fmt.Errorf("dhcpv6: %s: %w", req.MsgType, err)
	}

	l.DebugContext(ctx, "handling message", "type", req.MsgType, "cli_id", cliID)

	iface.common.indexMu.Lock()
	defer iface.common.indexMu.Unlock()

	iana, ok := iface.firstIANA(ctx, req)
	if !ok {
		// A Solicit message with no valid IA_NA options asks the server to
		// assign no addresses, so there is nothing to advertise, and the
		// clients are required to ignore an Advertise message carrying no
		// addresses anyway.  Discard it.
		//
		// See RFC 9915 Sections 16 and 18.2.9.
		l.DebugContext(ctx, "no valid ia_na in solicit")

		return nil
	}

	hostname := clientFQDN6(req)
	err = netutil.ValidateHostname(hostname)
	if err != nil {
		l.DebugContext(ctx, "requested hostname", slogutil.KeyError, err)
		hostname = ""
	}

	lease := iface.allocateForSolicit(ctx, fd.ether.SrcMAC, hostname)
	msgType := layers.DHCPv6MsgTypeAdvertise

	// A Solicit with a Rapid Commit option is answered with a Reply message,
	// but only when there is a lease to commit.  Otherwise, an Advertise
	// message is sent, even if the client has requested the Rapid Commit
	// exchange.
	//
	// See RFC 9915 Sections 18.3 and 18.3.1.
	_, isRapidCommit := findOption6(req.Options, layers.DHCPv6OptRapidCommit)
	isRapidCommit = isRapidCommit && lease != nil
	if isRapidCommit {
		msgType, lease, isRapidCommit = iface.commitRapidly(ctx, l, req, lease)
	}

	resp := &layers.DHCPv6{
		MsgType:       msgType,
		TransactionID: req.TransactionID,
		Options:       iface.newSolicitRespOpts(fd, req, cliID, iana.ID, lease, isRapidCommit),
	}

	return respond6(fd, resp)
}

// commitRapidly commits the lease for a Solicit with a Rapid Commit option and
// returns the message type and the lease to advertise, as well as whether the
// Rapid Commit option should be included in the response.  l must not be nil.
// iface.common.indexMu must be locked.
func (iface *dhcpInterfaceV6) commitRapidly(
	ctx context.Context,
	l *slog.Logger,
	req *layers.DHCPv6,
	lease *Lease,
) (msgType layers.DHCPv6MsgType, committed *Lease, rapidCommit bool) {
	committed, err := iface.commit(ctx, req, lease)
	if err != nil {
		l.WarnContext(ctx, "committing rapid leases", slogutil.KeyError, err)

		return layers.DHCPv6MsgTypeAdvertise, nil, false
	}

	// The server will also send a Reply in response to a Solicit with a Rapid
	// Commit option.
	//
	// See RFC 9915 Section 18.3.
	return layers.DHCPv6MsgTypeReply, committed, true
}

// handleRequest handles messages of type REQUEST.  req must not be nil and must
// be a valid DHCPv6 message of type REQUEST.  l must not be nil.  fd must be
// valid.
func (iface *dhcpInterfaceV6) handleRequest(
	ctx context.Context,
	l *slog.Logger,
	fd *frameData6,
	req *layers.DHCPv6,
) (err error) {
	cliID, err := clientIDMatchingServer(req.Options, fd.duidData)
	if err != nil {
		return fmt.Errorf("dhcpv6: %s: %w", req.MsgType, err)
	}

	l.DebugContext(ctx, "handling message", "type", req.MsgType, "cli_id", cliID)

	iface.common.indexMu.Lock()
	defer iface.common.indexMu.Unlock()

	resp := &layers.DHCPv6{
		MsgType:       layers.DHCPv6MsgTypeReply,
		TransactionID: req.TransactionID,
	}

	iana, ok := iface.firstIANA(ctx, req)
	if !ok {
		// In practice, the DHCPv6 REQUEST with no IA_NA options is not useful,
		// since the standard explicitly defines the INFORMATION-REQUEST message
		// type for that purpose.  However, there are no requirements which
		// invalidate such messages, so the server must respond.
		resp.Options = iface.newRequestRespOpts(fd, req, cliID, layers.DHCPv6Option{})

		return respond6(fd, resp)
	}

	reqIP, hasReqIP := iana.requestedAddr()
	if hasReqIP && !iface.common.subnet.Contains(reqIP) {
		respIANA := newIANAWithStatus(iana.ID, layers.DHCPv6StatusCodeNotOnLink)
		resp.Options = iface.newRequestRespOpts(fd, req, cliID, respIANA)

		return respond6(fd, resp)
	}

	ianaOpt := iface.ianaForRequest(ctx, req, iana.ID, fd.ether.SrcMAC)

	resp.Options = iface.newRequestRespOpts(fd, req, cliID, ianaOpt)

	return respond6(fd, resp)
}

// handleConfirm handles messages of type CONFIRM.  req must not be nil and must
// be a valid DHCPv6 message of type CONFIRM.  l must not be nil.  fd must be
// valid.
func (iface *dhcpInterfaceV6) handleConfirm(
	ctx context.Context,
	l *slog.Logger,
	fd *frameData6,
	req *layers.DHCPv6,
) (err error) {
	cliID, err := clientIDNoServer(req.Options)
	if err != nil {
		return fmt.Errorf("dhcpv6: %s: %w", req.MsgType, err)
	}

	l.DebugContext(ctx, "handling message", "type", req.MsgType, "cli_id", cliID)

	// Collect all addresses from IA_NA options and check if they are
	// appropriate for the link to which the client is attached.
	//
	// See RFC 9915 Section 18.3.3.
	allOnLink, hasAddrs := iface.confirmAddrsOnLink(ctx, req)
	if !hasAddrs {
		// If the server is unable to perform this test (for example, the server
		// does not have information about prefixes on the link to which the
		// client is connected) or there were no addresses in any of the IAs
		// sent by the client, the server MUST NOT send a Reply to the client.
		//
		// See RFC 9915 Section 18.3.3.
		l.DebugContext(ctx, "no addresses in IA_NA options")

		return nil
	}

	status := layers.DHCPv6StatusCodeSuccess
	if !allOnLink {
		status = layers.DHCPv6StatusCodeNotOnLink
	}

	resp := &layers.DHCPv6{
		MsgType:       layers.DHCPv6MsgTypeReply,
		TransactionID: req.TransactionID,
		Options:       iface.newConfirmRespOpts(fd, req, cliID, status),
	}

	return respond6(fd, resp)
}

// handleRenew handles messages of type RENEW.  req must not be nil and must be
// a valid DHCPv6 message of type RENEW.  l must not be nil.  fd must be valid.
//
// TODO(e.burkov):  The current implementation renews only the first valid IA_NA
// option.  It does not verify that the addresses in the IA match the stored
// lease, since clients are identified by MAC address rather than DUID+IAID.
func (iface *dhcpInterfaceV6) handleRenew(
	ctx context.Context,
	l *slog.Logger,
	fd *frameData6,
	req *layers.DHCPv6,
) (err error) {
	cliID, err := clientIDMatchingServer(req.Options, fd.duidData)
	if err != nil {
		return fmt.Errorf("dhcpv6: %s: %w", req.MsgType, err)
	}

	l.DebugContext(ctx, "handling message", "type", req.MsgType, "cli_id", cliID)

	iface.common.indexMu.Lock()
	defer iface.common.indexMu.Unlock()

	resp := &layers.DHCPv6{
		MsgType:       layers.DHCPv6MsgTypeReply,
		TransactionID: req.TransactionID,
	}

	iana, ok := iface.firstIANA(ctx, req)
	if !ok {
		// With no IA_NA options and no requested addresses there's nothing to
		// renew.  Respond with no IA options similarly to how the Request
		// handler does.
		//
		// See RFC 9915 Section 18.3.4.
		resp.Options = iface.newUpdateRespOpts(fd, req, cliID, layers.DHCPv6Option{})

		return respond6(fd, resp)
	}

	respIANA := iface.ianaForUpdate(ctx, req, iana, fd.ether.SrcMAC)
	resp.Options = iface.newUpdateRespOpts(fd, req, cliID, respIANA)

	return respond6(fd, resp)
}

// handleRebind handles messages of type REBIND.  req must not be nil and must
// be a valid DHCPv6 message of type REBIND.  l must not be nil.  fd must be
// valid.
//
// TODO(e.burkov):  Rebind all valid IA_NA options instead of only the first
// valid one.  It does not verify that the addresses in the IA match the stored
// lease, since clients are identified by MAC address rather than DUID+IAID.
func (iface *dhcpInterfaceV6) handleRebind(
	ctx context.Context,
	l *slog.Logger,
	fd *frameData6,
	req *layers.DHCPv6,
) (err error) {
	cliID, err := clientIDNoServer(req.Options)
	if err != nil {
		return fmt.Errorf("dhcpv6: %s: %w", req.MsgType, err)
	}

	l.DebugContext(ctx, "handling message", "type", req.MsgType, "cli_id", cliID)

	iface.common.indexMu.Lock()
	defer iface.common.indexMu.Unlock()

	resp := &layers.DHCPv6{
		MsgType:       layers.DHCPv6MsgTypeReply,
		TransactionID: req.TransactionID,
	}

	iana, ok := iface.firstIANA(ctx, req)
	if !ok {
		// With no IA_NA options and no requested addresses there's nothing to
		// rebind.  Respond with no IA options similarly to how the Renew
		// handler does.
		//
		// See RFC 9915 Section 18.3.5.
		resp.Options = iface.newUpdateRespOpts(fd, req, cliID, layers.DHCPv6Option{})

		return respond6(fd, resp)
	}

	respIANA := iface.ianaForUpdate(ctx, req, iana, fd.ether.SrcMAC)
	resp.Options = iface.newUpdateRespOpts(fd, req, cliID, respIANA)

	return respond6(fd, resp)
}

// handleInfo handles messages of type INFORMATION-REQUEST.  req must not be nil
// and must be a valid DHCPv6 message of type INFORMATION-REQUEST.  l must not
// be nil.  fd must be valid.
//
// TODO(e.burkov):  Handle relay-forwarded INFORMATION-REQUEST messages.
func (iface *dhcpInterfaceV6) handleInfo(
	ctx context.Context,
	l *slog.Logger,
	fd *frameData6,
	req *layers.DHCPv6,
) (err error) {
	srvID, ok := findOption6(req.Options, layers.DHCPv6OptServerID)
	if ok && !bytes.Equal(srvID, fd.duidData) {
		return fmt.Errorf(
			"dhcpv6: server id: got %v, want %v: %w",
			srvID,
			fd.duidData,
			errors.ErrNotEqual,
		)
	}

	_, ok = findOption6(req.Options, layers.DHCPv6OptIANA)
	if ok {
		return fmt.Errorf("dhcpv6: %s: ia option: %w", req.MsgType, errors.ErrUnexpectedValue)
	}

	_, ok = findOption6(req.Options, layers.DHCPv6OptIATA)
	if ok {
		return fmt.Errorf("dhcpv6: %s: ia option: %w", req.MsgType, errors.ErrUnexpectedValue)
	}

	l.DebugContext(ctx, "handling message", "type", req.MsgType)

	resp := &layers.DHCPv6{
		MsgType:       layers.DHCPv6MsgTypeReply,
		TransactionID: req.TransactionID,
		Options:       iface.newInfoRespOpts(fd, req),
	}

	return respond6(fd, resp)
}

// handleRelease handles messages of type RELEASE.  req must not be nil and must
// be a valid DHCPv6 message of type RELEASE.  l must not be nil.  fd must be
// valid.
//
// TODO(e.burkov):  Verify all IA_NA options instead of handling only the first
// one.
func (iface *dhcpInterfaceV6) handleRelease(
	ctx context.Context,
	l *slog.Logger,
	fd *frameData6,
	req *layers.DHCPv6,
) (err error) {
	cliID, err := clientIDMatchingServer(req.Options, fd.duidData)
	if err != nil {
		return fmt.Errorf("dhcpv6: %s: %w", req.MsgType, err)
	}

	l.DebugContext(ctx, "handling message", "type", req.MsgType, "cli_id", cliID)

	resp := &layers.DHCPv6{
		MsgType:       layers.DHCPv6MsgTypeReply,
		TransactionID: req.TransactionID,
	}

	iface.common.indexMu.Lock()
	defer iface.common.indexMu.Unlock()

	iaid, lease, ok := iface.leaseForIANAAddr(ctx, req, fd.ether.SrcMAC)
	if !ok {
		// There are no leases to remove, but the message is processed
		// successfully, so the Reply carries the Status Code option with the
		// value Success and no IA options.
		//
		// See RFC 9915 Section 18.3.7.
		resp.Options = iface.newSuccessRespOpts(fd, req, cliID, layers.DHCPv6Option{})

		return respond6(fd, resp)
	}

	if lease == nil {
		resp.Options = iface.newNoBindingRespOpts(fd, req, cliID, iaid)

		return respond6(fd, resp)
	}

	err = iface.common.index.remove(ctx, lease, iface.common)
	if err != nil {
		l.ErrorContext(ctx, "removing lease", slogutil.KeyError, err)

		resp.Options = iface.newNoBindingRespOpts(fd, req, cliID, iaid)
	} else {
		resp.Options = iface.newSuccessRespOpts(fd, req, cliID, IANAOption{ID: iaid}.Encode())
	}

	return respond6(fd, resp)
}

// handleDecline handles messages of type DECLINE.  req must not be nil and must
// be a valid DHCPv6 message of type DECLINE.  l must not be nil.  fd must be
// valid.
//
// TODO(e.burkov):  Verify all IA_NA options instead of handling only the first
// one.
func (iface *dhcpInterfaceV6) handleDecline(
	ctx context.Context,
	l *slog.Logger,
	fd *frameData6,
	req *layers.DHCPv6,
) (err error) {
	cliID, err := clientIDMatchingServer(req.Options, fd.duidData)
	if err != nil {
		return fmt.Errorf("dhcpv6: %s: %w", req.MsgType, err)
	}

	l.DebugContext(ctx, "handling message", "type", req.MsgType, "cli_id", cliID)

	iface.common.indexMu.Lock()
	defer iface.common.indexMu.Unlock()

	resp := &layers.DHCPv6{
		MsgType:       layers.DHCPv6MsgTypeReply,
		TransactionID: req.TransactionID,
	}

	iaid, lease, ok := iface.leaseForIANAAddr(ctx, req, fd.ether.SrcMAC)
	if !ok {
		// There are no addresses to decline, but the message is processed
		// successfully, so the Reply carries the Status Code option with the
		// value Success and no IA options.
		//
		// See RFC 9915 Section 18.3.8.
		resp.Options = iface.newSuccessRespOpts(fd, req, cliID, layers.DHCPv6Option{})

		return respond6(fd, resp)
	}

	if lease == nil {
		resp.Options = iface.newNoBindingRespOpts(fd, req, cliID, iaid)

		return respond6(fd, resp)
	}

	l.WarnContext(ctx, "lease is unavailable", "ip", lease.IP)

	err = iface.common.blockLease(ctx, lease, iface.common.clock.Now())
	if err != nil {
		l.ErrorContext(ctx, "blocking lease", slogutil.KeyError, err)

		resp.Options = iface.newNoBindingRespOpts(fd, req, cliID, iaid)
	} else {
		resp.Options = iface.newSuccessRespOpts(fd, req, cliID, IANAOption{ID: iaid}.Encode())
	}

	return respond6(fd, resp)
}
