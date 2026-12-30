package dnsforward

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/AdguardTeam/AdGuardHome/internal/aghnet"
	"github.com/AdguardTeam/dnsproxy/proxy"
	"github.com/AdguardTeam/dnsproxy/upstream"
	"github.com/AdguardTeam/golibs/netutil"
	"github.com/AdguardTeam/golibs/stringutil"
)

// newBootstrap returns a bootstrap resolver based on the configuration of s.
// boots are the upstream resolvers that should be closed after use.  r is the
// actual bootstrap resolver, which may include the system hosts.
//
// TODO(e.burkov):  This function currently returns a resolver and a slice of
// the upstream resolvers, which are essentially the same.  boots are returned
// for being able to close them afterwards, but it introduces an implicit
// contract that r could only be used before that.  Anyway, this code should
// improve when the [proxy.UpstreamConfig] will become an [upstream.Resolver]
// and be used here.
func newBootstrap(
	addrs []string,
	etcHosts upstream.Resolver,
	opts *upstream.Options,
) (r upstream.Resolver, boots []*upstream.UpstreamResolver, err error) {
	addrs = stringutil.FilterOut(addrs, aghnet.IsCommentOrEmpty)

	if len(addrs) == 0 {
		addrs = defaultDNSBootstrap
	}

	boots, err = aghnet.ParseBootstraps(addrs, opts)
	if err != nil {
		// Don't wrap the error, since it's informative enough as is.
		return nil, nil, err
	}

	var parallel upstream.ParallelResolver
	for _, b := range boots {
		parallel = append(parallel, upstream.NewCachingResolver(b))
	}

	if etcHosts != nil {
		r = upstream.ConsequentResolver{etcHosts, parallel}
	} else {
		r = parallel
	}

	return r, boots, nil
}

// newUpstreamConfig returns the upstream configuration based on upstreams.  If
// upstreams slice specifies no default upstreams, defaultUpstreams are used to
// create upstreams with no domain specifications.  opts are used when creating
// upstream configuration.  l must not be nil.
func newUpstreamConfig(
	ctx context.Context,
	l *slog.Logger,
	upstreams []string,
	defaultUpstreams []string,
	opts *upstream.Options,
) (uc *proxy.UpstreamConfig, err error) {
	uc, err = proxy.ParseUpstreamsConfig(upstreams, opts)
	if err != nil {
		return uc, fmt.Errorf("parsing upstreams: %w", err)
	}

	if len(uc.Upstreams) == 0 && len(defaultUpstreams) > 0 {
		l.WarnContext(
			ctx,
			"no default upstreams specified",
			"default_upstreams",
			defaultUpstreams,
		)

		var defaultUpstreamConfig *proxy.UpstreamConfig
		defaultUpstreamConfig, err = proxy.ParseUpstreamsConfig(defaultUpstreams, opts)
		if err != nil {
			return uc, fmt.Errorf("parsing default upstreams: %w", err)
		}

		uc.Upstreams = defaultUpstreamConfig.Upstreams
	}

	return uc, nil
}

// systemUpstreamAddrs returns the system resolvers excluding AdGuard Home's
// own listeners.  sysResolvers and unwanted must not be nil.
func systemUpstreamAddrs(sysResolvers SystemResolvers, unwanted addrPortSet) (addrs []string) {
	resolvers := sysResolvers.Addrs()
	addrs = make([]string, 0, len(resolvers))
	for _, r := range resolvers {
		if !unwanted.Has(r) {
			addrs = append(addrs, r.String())
		}
	}

	return addrs
}

// newPrivateConfig creates an upstream configuration for private reverse DNS.
// If the list is empty or all its rules are domain-specific, use the system
// resolvers as defaults.
// l, unwanted, sysResolvers, privateNets, and opts must not be nil.
func newPrivateConfig(
	ctx context.Context,
	l *slog.Logger,
	lines []string,
	unwanted addrPortSet,
	sysResolvers SystemResolvers,
	privateNets netutil.SubnetSet,
	opts *upstream.Options,
) (uc *proxy.UpstreamConfig, err error) {
	addrs := stringutil.FilterOut(lines, aghnet.IsCommentOrEmpty)
	if len(lines) == 0 {
		addrs = systemUpstreamAddrs(sysResolvers, unwanted)
	}

	l.DebugContext(ctx, "private-use upstreams", "addrs", addrs)

	uc, err = proxy.ParseUpstreamsConfig(addrs, opts)
	if err != nil {
		return uc, fmt.Errorf("preparing private upstreams: %w", err)
	}

	var emptied bool
	if len(lines) > 0 {
		emptied, err = filterOutAddrs(uc, unwanted)
		if err != nil {
			return uc, fmt.Errorf("filtering private upstreams: %w", err)
		}
	}

	// A rule pointing only to our own listeners must not become an implicit
	// request to use the system resolvers.
	if !emptied && len(uc.Upstreams) == 0 && len(uc.DomainReservedUpstreams) > 0 {
		defaults := systemUpstreamAddrs(sysResolvers, unwanted)
		var defaultConf *proxy.UpstreamConfig
		defaultConf, err = proxy.ParseUpstreamsConfig(defaults, opts)
		// Keep partially parsed upstreams for the caller to close on error.
		uc.Upstreams = defaultConf.Upstreams
		if err != nil {
			return uc, fmt.Errorf("preparing private upstreams: %w", err)
		}
	}

	// Prevalidate the config to catch the exact error before creating proxy.
	// See TODO on [PrivateRDNSError].
	err = proxy.ValidatePrivateConfig(uc, privateNets)
	if err != nil {
		return uc, &PrivateRDNSError{err: err}
	}

	return uc, nil
}
