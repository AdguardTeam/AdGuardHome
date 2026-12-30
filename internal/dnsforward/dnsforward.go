// Package dnsforward contains a DNS forwarding server.
package dnsforward

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/AdguardTeam/AdGuardHome/internal/aghnet"
	"github.com/AdguardTeam/AdGuardHome/internal/aghslog"
	"github.com/AdguardTeam/AdGuardHome/internal/aghtls"
	"github.com/AdguardTeam/AdGuardHome/internal/client"
	"github.com/AdguardTeam/AdGuardHome/internal/configmgr"
	"github.com/AdguardTeam/AdGuardHome/internal/filtering"
	"github.com/AdguardTeam/AdGuardHome/internal/querylog"
	"github.com/AdguardTeam/AdGuardHome/internal/rdns"
	"github.com/AdguardTeam/AdGuardHome/internal/stats"
	"github.com/AdguardTeam/dnsproxy/proxy"
	"github.com/AdguardTeam/dnsproxy/upstream"
	"github.com/AdguardTeam/golibs/errors"
	"github.com/AdguardTeam/golibs/logutil/slogutil"
	"github.com/AdguardTeam/golibs/netutil"
	"github.com/AdguardTeam/golibs/netutil/sysresolv"
	"github.com/AdguardTeam/golibs/stringutil"
	"github.com/AdguardTeam/golibs/timeutil"
	"github.com/miekg/dns"
)

// DefaultTimeout is the default upstream timeout
const DefaultTimeout = 10 * time.Second

// defaultLocalTimeout is the default timeout for resolving addresses from
// locally-served networks.  It is assumed that local resolvers should work much
// faster than ordinary upstreams.
const defaultLocalTimeout = 1 * time.Second

// defaultDNSUpstream is the default DNS upstream URL.
var defaultDNSUpstream = []string{
	"https://cloudflare-dns.com/dns-query",
}

// defaultDNSBootstrap are the default DNS servers for bootstrapping.
//
// TODO(ameshkov, a.garipov):  Consider using TLS.
var defaultDNSBootstrap = []string{
	"1.0.0.1",
	"1.1.1.1",
	"2606:4700:4700::1001",
	"2606:4700:4700::1111",
}

// Often requested by all kinds of DNS probes
var defaultBlockedHosts = []string{"version.bind", "id.server", "hostname.bind"}

var (
	// defaultUDPListenAddrs are the default UDP addresses for the server.
	defaultUDPListenAddrs = []*net.UDPAddr{{Port: 53}}

	// defaultTCPListenAddrs are the default TCP addresses for the server.
	defaultTCPListenAddrs = []*net.TCPAddr{{Port: 53}}
)

var webRegistered bool

// DHCP is an interface for accessing DHCP lease data needed in this package.
type DHCP interface {
	// HostByIP returns the hostname of the DHCP client with the given IP
	// address.  The address will be netip.Addr{} if there is no such client,
	// due to an assumption that a DHCP client must always have an IP address.
	HostByIP(ip netip.Addr) (host string)

	// IPByHost returns the IP address of the DHCP client with the given
	// hostname.  The hostname will be an empty string if there is no such
	// client, due to an assumption that a DHCP client must always have a
	// hostname, either set by the client or assigned automatically.
	IPByHost(host string) (ip netip.Addr)

	// Enabled returns true if DHCP provides information about clients.
	Enabled() (ok bool)
}

// SystemResolvers is an interface for accessing the OS-provided resolvers.
type SystemResolvers interface {
	// Addrs returns the list of system resolvers' addresses.  Callers must
	// clone the returned slice before modifying it.  Implementations of Addrs
	// must be safe for concurrent use.
	Addrs() (addrs []netip.AddrPort)
}

// Server is the main way to start a DNS server.
//
// Example:
//
//	s := dnsforward.Server{}
//	err := s.Start(nil) // will start a DNS server listening on default port 53, in a goroutine
//	err := s.Reconfigure(ServerConfig{UDPListenAddr: &net.UDPAddr{Port: 53535}}) // will reconfigure running DNS server to listen on UDP port 53535
//	err := s.Stop() // will stop listening on port 53535 and cancel all goroutines
//	err := s.Start(nil) // will start listening again, on port 53535, in a goroutine
//
// The zero Server is empty and ready for use.
type Server struct {
	// addrProc, if not nil, is used to process clients' IP addresses with rDNS,
	// WHOIS, etc.
	addrProc client.AddressProcessor

	// bootstrap is the resolver for upstreams' hostnames.
	bootstrap upstream.Resolver

	// dhcpServer is the DHCP server for accessing lease data.
	dhcpServer DHCP

	// etcHosts contains the current data from the system's hosts files.
	etcHosts upstream.Resolver

	// privateNets is the configured set of IP networks considered private.
	privateNets netutil.SubnetSet

	// queryLog is the query log for client's DNS requests, responses and
	// filtering results.
	queryLog querylog.QueryLog

	// stats is the statistics collector for client's DNS usage data.
	stats stats.Interface

	// sysResolvers used to fetch system resolvers to use by default for private
	// PTR resolving.
	sysResolvers SystemResolvers

	// tlsManager provides TLS configuration for the server.  It must not
	// be nil.
	tlsManager aghtls.Manager

	// access drops disallowed clients.  It is an atomic pointer to avoid
	// reacquiring serverLock during client lookups in query accounting.
	access atomic.Pointer[accessManager]

	// anonymizer masks the client's IP addresses if needed.
	anonymizer *aghnet.IPMut

	// baseLogger is used to create loggers for other entities.  It should not
	// have a prefix and must not be nil.
	baseLogger *slog.Logger

	// logger is used to log the operation of the DNS server.  It is created
	// during initialization in [NewServer].
	logger *slog.Logger

	// dnsFilter is the DNS filter for filtering client's DNS requests and
	// responses.
	dnsFilter *filtering.DNSFilter

	// dnsProxy is the DNS proxy for forwarding client's DNS requests.
	dnsProxy *proxy.Proxy

	// internalProxy resolves internal requests from the application itself.  It
	// isn't started and so no listen ports are required.
	internalProxy *proxy.Proxy

	// ipset processes DNS requests using ipset data.  It must not be nil after
	// initialization.  See [newIpsetHandler].
	ipset *ipsetHandler

	// dns64Pref is the NAT64 prefix used for DNS64 response mapping.  The major
	// part of DNS64 happens inside the [proxy] package, but there still are
	// some places where response mapping is needed (e.g. DHCP).
	dns64Pref netip.Prefix

	// localDomainSuffix is the suffix used to detect internal hosts.  It
	// must be a valid domain name plus dots on each side.
	localDomainSuffix string

	// bootResolvers are the resolvers that should be used for
	// bootstrapping along with [etcHosts].
	//
	// TODO(e.burkov):  Use [proxy.UpstreamConfig] when it will implement the
	// [upstream.Resolver] interface.
	bootResolvers []*upstream.UpstreamResolver

	// conf is the current configuration of the server.
	conf ServerConfig

	// serverLock protects Server.
	serverLock sync.RWMutex

	// protectionUpdateInProgress is used to make sure that only one goroutine
	// updating the protection configuration after a pause is running at a time.
	protectionUpdateInProgress atomic.Bool

	// isRunning is true if the DNS server is running.
	isRunning bool
}

// defaultLocalDomainSuffix is the default suffix used to detect internal hosts
// when no suffix is provided.
//
// See the documentation for Server.localDomainSuffix.
const defaultLocalDomainSuffix = "lan"

// DNSCreateParams are parameters to create a new server.
type DNSCreateParams struct {
	DNSFilter  *filtering.DNSFilter
	Stats      stats.Interface
	QueryLog   querylog.QueryLog
	DHCPServer DHCP

	// PrivateNets contains the private network subnets.  It must not be nil.
	PrivateNets netutil.SubnetSet

	Anonymizer *aghnet.IPMut

	// EtcHosts, if not nil, is used along with the bootstrap addresses to
	// initialize upstream configuration.
	EtcHosts *aghnet.HostsContainer

	// TLSManager provides a TLS configuration for the server.  It must
	// not be nil.
	TLSManager aghtls.Manager

	// Logger is used as a base logger.  It must not be nil.
	Logger *slog.Logger

	LocalDomain string
}

// NewServer creates a new instance of the dnsforward.Server
// Note: this function must be called only once
//
// TODO(a.garipov): How many constructors and initializers does this thing have?
// Refactor!
func NewServer(p DNSCreateParams) (s *Server, err error) {
	var localDomainSuffix string
	if p.LocalDomain == "" {
		localDomainSuffix = defaultLocalDomainSuffix
	} else {
		err = netutil.ValidateDomainName(p.LocalDomain)
		if err != nil {
			return nil, fmt.Errorf("local domain: %w", err)
		}

		localDomainSuffix = p.LocalDomain
	}

	if p.Anonymizer == nil {
		p.Anonymizer = aghnet.NewIPMut(nil)
	}

	var etcHosts upstream.Resolver
	if p.EtcHosts != nil {
		etcHosts = upstream.NewHostsResolver(p.EtcHosts)
	}

	s = &Server{
		dnsFilter:   p.DNSFilter,
		dhcpServer:  p.DHCPServer,
		stats:       p.Stats,
		queryLog:    p.QueryLog,
		privateNets: p.PrivateNets,
		baseLogger:  p.Logger,
		logger:      p.Logger.With(slogutil.KeyPrefix, "dnsforward"),
		// TODO(e.burkov):  Use some case-insensitive string comparison.
		localDomainSuffix: strings.ToLower(localDomainSuffix),
		etcHosts:          etcHosts,
		anonymizer:        p.Anonymizer,
		conf: ServerConfig{
			ServePlainDNS: true,
		},
		tlsManager: p.TLSManager,
	}

	s.sysResolvers, err = sysresolv.NewSystemResolvers(nil, defaultPlainDNSPort)
	if err != nil {
		return nil, fmt.Errorf("initializing system resolvers: %w", err)
	}

	if runtime.GOARCH == "mips" || runtime.GOARCH == "mipsle" {
		// Use plain DNS on MIPS, encryption is too slow
		defaultDNSUpstream = defaultDNSBootstrap
	}

	return s, nil
}

// Close gracefully closes the server.  It is safe for concurrent use.
//
// TODO(e.burkov): A better approach would be making Stop method waiting for all
// its workers finished.  But it would require the upstream.Upstream to have the
// Close method to prevent from hanging while waiting for unresponsive server to
// respond.
func (s *Server) Close(ctx context.Context) {
	s.serverLock.Lock()
	defer s.serverLock.Unlock()

	// TODO(s.chzhen):  Remove it.
	s.stats = nil
	s.queryLog = nil
	s.dnsProxy = nil

	if err := s.ipset.close(); err != nil {
		s.logger.ErrorContext(ctx, "closing ipset", slogutil.KeyError, err)
	}
}

// WriteDiskConfig puts the Server's configuration to the dc.  dc must not be
// nil.
func (s *Server) WriteDiskConfig(dc *configmgr.DNSConfig) {
	s.serverLock.RLock()
	defer s.serverLock.RUnlock()

	sc := s.conf.Config

	dc.EDNSClientSubnet = &configmgr.EDNSClientSubnet{
		CustomIP:  sc.EDNSClientSubnet.CustomIP,
		Enabled:   sc.EDNSClientSubnet.Enabled,
		UseCustom: sc.EDNSClientSubnet.UseCustom,
	}

	dc.IpsetListFileName = sc.IpsetListFileName
	dc.UpstreamDNSFileName = sc.UpstreamDNSFileName
	dc.UpstreamMode = sc.UpstreamMode

	dc.RatelimitWhitelist = slices.Clone(sc.RatelimitWhitelist)
	dc.TrustedProxies = slices.Clone(sc.TrustedProxies)
	dc.AllowedClients = slices.Clone(sc.AllowedClients)
	dc.BlockedHosts = slices.Clone(sc.BlockedHosts)
	dc.BogusNXDomain = slices.Clone(sc.BogusNXDomain)
	dc.BootstrapDNS = slices.Clone(sc.BootstrapDNS)
	dc.DisallowedClients = slices.Clone(sc.DisallowedClients)
	dc.FallbackDNS = slices.Clone(sc.FallbackDNS)
	dc.IpsetList = slices.Clone(sc.IpsetList)
	dc.PrivateRDNSResolvers = slices.Clone(s.conf.LocalPTRResolvers)
	dc.UpstreamDNS = slices.Clone(sc.UpstreamDNS)

	dc.CacheOptimisticAnswerTTL = sc.CacheOptimisticAnswerTTL
	dc.CacheOptimisticMaxAge = sc.CacheOptimisticMaxAge
	dc.FastestTimeout = sc.FastestTimeout
	dc.UpstreamTimeout = timeutil.Duration(s.conf.UpstreamTimeout)

	dc.MaxGoroutines = sc.MaxGoroutines
	dc.RatelimitSubnetLenIPv4 = sc.RatelimitSubnetLenIPv4
	dc.RatelimitSubnetLenIPv6 = sc.RatelimitSubnetLenIPv6
	dc.CacheSize = sc.CacheSize
	dc.CacheMinTTL = sc.CacheMinTTL
	dc.CacheMaxTTL = sc.CacheMaxTTL
	dc.Ratelimit = sc.Ratelimit

	dc.AAAADisabled = sc.AAAADisabled
	dc.BootstrapPreferIPv6 = sc.BootstrapPreferIPv6
	dc.CacheEnabled = sc.CacheEnabled
	dc.CacheOptimistic = sc.CacheOptimistic
	dc.EnableDNSSEC = sc.EnableDNSSEC
	dc.HandleDDR = sc.HandleDDR
	dc.RefuseAny = sc.RefuseAny
	dc.UsePrivateRDNS = s.conf.UsePrivateRDNS
}

// AddrProcConfig returns the current address processing configuration.  Only
// fields c.UsePrivateRDNS, c.UseRDNS, and c.UseWHOIS are filled.
func (s *Server) AddrProcConfig() (c *client.DefaultAddrProcConfig) {
	s.serverLock.RLock()
	defer s.serverLock.RUnlock()

	return &client.DefaultAddrProcConfig{
		UsePrivateRDNS: s.conf.UsePrivateRDNS,
		UseRDNS:        s.conf.AddrProcConf.UseRDNS,
		UseWHOIS:       s.conf.AddrProcConf.UseWHOIS,
	}
}

// Resolve gets IP addresses by host name from an upstream server.  No
// request/response filtering is performed.  Query log and Stats are not
// updated.  This method may be called before [Server.Start].
func (s *Server) Resolve(ctx context.Context, net, host string) (addr []netip.Addr, err error) {
	s.serverLock.RLock()
	defer s.serverLock.RUnlock()

	return s.internalProxy.LookupNetIP(ctx, net, host)
}

const (
	// ErrRDNSNoData is returned by [RDNSExchanger.Exchange] when the answer
	// section of response is either NODATA or has no PTR records.
	ErrRDNSNoData errors.Error = "no ptr data in response"

	// ErrRDNSFailed is returned by [RDNSExchanger.Exchange] if the received
	// response is not a NOERROR or NXDOMAIN.
	ErrRDNSFailed errors.Error = "failed to resolve ptr"
)

// type check
var _ rdns.Exchanger = (*Server)(nil)

// Exchange implements the [rdns.Exchanger] interface for *Server.
func (s *Server) Exchange(
	ctx context.Context,
	ip netip.Addr,
) (host string, ttl time.Duration, err error) {
	s.serverLock.RLock()
	defer s.serverLock.RUnlock()

	// TODO(e.burkov):  Migrate to [netip.Addr] already.
	arpa, err := netutil.IPToReversedAddr(ip.AsSlice())
	if err != nil {
		return "", 0, fmt.Errorf("reversing ip: %w", err)
	}

	arpa = dns.Fqdn(arpa)
	req := &dns.Msg{
		Id:               dns.Id(),
		RecursionDesired: true,
		Compress:         true,
		Question: []dns.Question{{
			Name:   arpa,
			Qtype:  dns.TypePTR,
			Qclass: dns.ClassINET,
		}},
	}

	dctx := &proxy.DNSContext{
		Proto:           proxy.ProtoUDP,
		Req:             req,
		IsPrivateClient: true,
	}

	var errMsg string
	if s.privateNets.Contains(ip) {
		if !s.conf.UsePrivateRDNS {
			return "", 0, nil
		}

		errMsg = "resolving a private address: %w"
		dctx.RequestedPrivateRDNS = netip.PrefixFrom(ip, ip.BitLen())
	} else {
		errMsg = "resolving an address: %w"
	}
	if err = s.internalProxy.Resolve(ctx, dctx); err != nil {
		return "", 0, fmt.Errorf(errMsg, err)
	}

	return hostFromPTR(ctx, s.logger, dctx.Res)
}

// hostFromPTR returns domain name from the PTR response or error.  l must not
// be nil.
func hostFromPTR(
	ctx context.Context,
	l *slog.Logger,
	resp *dns.Msg,
) (host string, ttl time.Duration, err error) {
	// Distinguish between NODATA response and a failed request.
	if resp.Rcode != dns.RcodeSuccess && resp.Rcode != dns.RcodeNameError {
		return "", 0, fmt.Errorf(
			"received %s response: %w",
			dns.RcodeToString[resp.Rcode],
			ErrRDNSFailed,
		)
	}

	var ttlSec uint32

	l.DebugContext(ctx, "resolving ptr", "num_answers", len(resp.Answer))

	for _, ans := range resp.Answer {
		ptr, ok := ans.(*dns.PTR)
		if !ok {
			continue
		}

		// Respect zero TTL records since some DNS servers use it to
		// locally-resolved addresses.
		//
		// See https://github.com/AdguardTeam/AdGuardHome/issues/6046.
		if ptr.Hdr.Ttl >= ttlSec {
			host = ptr.Ptr
			ttlSec = ptr.Hdr.Ttl
		}
	}

	if host != "" {
		// NOTE:  Don't use [aghnet.NormalizeDomain] to retain original letter
		// case.
		host = strings.TrimSuffix(host, ".")
		ttl = time.Duration(ttlSec) * time.Second

		return host, ttl, nil
	}

	return "", 0, ErrRDNSNoData
}

// Start starts the DNS server.  It must only be called after [Server.Prepare].
func (s *Server) Start(ctx context.Context) error {
	s.serverLock.Lock()
	defer s.serverLock.Unlock()

	return s.startLocked(ctx)
}

// startLocked starts the DNS server without locking.  s.serverLock is expected
// to be locked.
func (s *Server) startLocked(ctx context.Context) error {
	err := s.dnsProxy.Start(ctx)
	if err == nil {
		s.isRunning = true
	}

	return err
}

// Prepare initializes parameters of s using data from conf.  It can be called
// from outside of the package and without acquired s.serverLock only while the
// initialization. conf must be non-nil and valid.
func (s *Server) Prepare(ctx context.Context, conf *ServerConfig) (err error) {
	s.conf = *conf

	// dnsFilter can be nil during application update.
	if s.dnsFilter != nil {
		mode, bIPv4, bIPv6 := s.dnsFilter.BlockingMode()
		err = validateBlockingMode(mode, bIPv4, bIPv6)
		if err != nil {
			return fmt.Errorf("checking blocking mode: %w", err)
		}
	}

	s.initDefaultSettings()

	err = s.prepareInternalDNS(ctx)
	if err != nil {
		// Don't wrap the error, because it's informative enough as is.
		return err
	}

	proxyConfig, err := s.newProxyConfig(ctx)
	if err != nil {
		return fmt.Errorf("preparing proxy: %w", err)
	}

	s.setupDNS64()

	a, err := newAccessManager(
		s.conf.AllowedClients,
		s.conf.DisallowedClients,
		s.conf.BlockedHosts,
	)
	if err != nil {
		return fmt.Errorf("preparing access: %w", err)
	}

	s.access.Store(a)

	proxyConfig.Fallbacks, err = s.setupFallbackDNS()
	if err != nil {
		return fmt.Errorf("setting up fallback dns servers: %w", err)
	}

	dnsProxy, err := proxy.New(proxyConfig)
	if err != nil {
		return fmt.Errorf("creating proxy: %w", err)
	}

	s.dnsProxy = dnsProxy

	s.setupAddrProc()

	s.registerHandlers()

	return nil
}

// prepareUpstreamSettings sets upstream DNS server settings.
func (s *Server) prepareUpstreamSettings(ctx context.Context, boot upstream.Resolver) (err error) {
	// Load upstreams either from the file, or from the settings
	upstreams, isFile, err := s.conf.loadUpstreams(ctx, s.logger)
	if err != nil {
		return fmt.Errorf("loading upstreams: %w", err)
	}

	uc, err := newUpstreamConfig(ctx, s.logger, upstreams, defaultDNSUpstream, &upstream.Options{
		Logger:       aghslog.NewForUpstream(s.baseLogger, aghslog.UpstreamTypeMain),
		Bootstrap:    boot,
		Timeout:      s.conf.UpstreamTimeout,
		HTTPVersions: aghnet.UpstreamHTTPVersions(s.conf.UseHTTP3Upstreams),
		PreferIPv6:   s.conf.BootstrapPreferIPv6,
		// Use a customized set of RootCAs, because Go's default mechanism of
		// loading TLS roots does not always work properly on some routers so
		// we're loading roots manually and pass it here.
		//
		// See [aghtls.SystemRootCAs].
		//
		// TODO(a.garipov): Investigate if that's true.
		RootCAs:      s.tlsManager.RootCAs(),
		CipherSuites: s.conf.TLSCiphers,
	})
	if err != nil {
		if isFile {
			// Don't return the original error as it may contain sensitive
			// information.
			err = errBadUpstreamFile
		}

		return fmt.Errorf("preparing upstream config: %w", err)
	}

	s.conf.UpstreamConfig = uc
	s.conf.ClientsContainer.UpdateCommonUpstreamConfig(&client.CommonUpstreamConfig{
		Bootstrap:               boot,
		UpstreamTimeout:         s.conf.UpstreamTimeout,
		BootstrapPreferIPv6:     s.conf.BootstrapPreferIPv6,
		EDNSClientSubnetEnabled: s.conf.EDNSClientSubnet.Enabled,
		UseHTTP3Upstreams:       s.conf.UseHTTP3Upstreams,
	})

	return nil
}

// PrivateRDNSError is returned when the private rDNS upstreams are
// invalid but enabled.
//
// TODO(e.burkov):  Consider allowing to use incomplete private rDNS upstreams
// configuration in proxy when the private rDNS function is enabled.  In theory,
// proxy supports the case when no upstreams provided to resolve the private
// request, since it already supports this for DNS64-prefixed PTR requests.
type PrivateRDNSError struct {
	err error
}

// Error implements the [errors.Error] interface.
func (e *PrivateRDNSError) Error() (s string) {
	return e.err.Error()
}

func (e *PrivateRDNSError) Unwrap() (err error) {
	return e.err
}

// prepareLocalResolvers initializes the private RDNS upstream configuration
// according to the server's settings.  It assumes s.serverLock is locked or the
// Server not running.
func (s *Server) prepareLocalResolvers(ctx context.Context) (uc *proxy.UpstreamConfig, err error) {
	if !s.conf.UsePrivateRDNS {
		return nil, nil
	}

	var ownAddrs addrPortSet
	ownAddrs, err = s.conf.ourAddrsSet(ctx, s.logger)
	if err != nil {
		// Don't wrap the error, because it's informative enough as is.
		return nil, err
	}

	opts := &upstream.Options{
		Logger:    aghslog.NewForUpstream(s.baseLogger, aghslog.UpstreamTypeLocal),
		Bootstrap: s.bootstrap,
		Timeout:   defaultLocalTimeout,
		// TODO(e.burkov): Should we verify server's certificates?
		PreferIPv6: s.conf.BootstrapPreferIPv6,
	}

	addrs := s.conf.LocalPTRResolvers
	uc, err = newPrivateConfig(ctx, s.logger, addrs, ownAddrs, s.sysResolvers, s.privateNets, opts)
	if err != nil {
		return nil, fmt.Errorf("preparing resolvers: %w", err)
	}

	return uc, nil
}

// prepareInternalDNS initializes the internal state of s before initializing
// the primary DNS proxy instance.  It assumes s.serverLock is locked or the
// Server not running.
func (s *Server) prepareInternalDNS(ctx context.Context) (err error) {
	ipsetList, err := s.prepareIpsetListSettings(ctx)
	if err != nil {
		return fmt.Errorf("preparing ipset settings: %w", err)
	}

	ipsetLogger := s.baseLogger.With(slogutil.KeyPrefix, "ipset")
	s.ipset, err = newIpsetHandler(ctx, ipsetLogger, ipsetList)
	if err != nil {
		// Don't wrap the error, because it's informative enough as is.
		return err
	}

	bootOpts := &upstream.Options{
		Logger:       aghslog.NewForUpstream(s.baseLogger, aghslog.UpstreamTypeBootstrap),
		Timeout:      DefaultTimeout,
		HTTPVersions: aghnet.UpstreamHTTPVersions(s.conf.UseHTTP3Upstreams),
	}

	s.bootstrap, s.bootResolvers, err = newBootstrap(s.conf.BootstrapDNS, s.etcHosts, bootOpts)
	if err != nil {
		// Don't wrap the error, because it's informative enough as is.
		return err
	}

	err = s.prepareUpstreamSettings(ctx, s.bootstrap)
	if err != nil {
		// Don't wrap the error, because it's informative enough as is.
		return err
	}

	s.conf.PrivateRDNSUpstreamConfig, err = s.prepareLocalResolvers(ctx)
	if err != nil {
		return err
	}

	err = s.prepareInternalProxy()
	if err != nil {
		return fmt.Errorf("preparing internal proxy: %w", err)
	}

	return nil
}

// setupFallbackDNS initializes the fallback DNS servers.
func (s *Server) setupFallbackDNS() (uc *proxy.UpstreamConfig, err error) {
	fallbacks := s.conf.FallbackDNS
	fallbacks = stringutil.FilterOut(fallbacks, aghnet.IsCommentOrEmpty)
	if len(fallbacks) == 0 {
		return nil, nil
	}

	uc, err = proxy.ParseUpstreamsConfig(fallbacks, &upstream.Options{
		Logger: aghslog.NewForUpstream(s.baseLogger, aghslog.UpstreamTypeFallback),
		// TODO(s.chzhen):  Investigate if other options are needed.
		Timeout:    s.conf.UpstreamTimeout,
		PreferIPv6: s.conf.BootstrapPreferIPv6,
		// TODO(e.burkov):  Use bootstrap.
	})
	if err != nil {
		// Do not wrap the error because it's informative enough as is.
		return nil, err
	}

	return uc, nil
}

// setupAddrProc initializes the address processor.  It assumes s.serverLock is
// locked or the Server not running.
func (s *Server) setupAddrProc() {
	// TODO(a.garipov): This is a crutch for tests; remove.
	if s.conf.AddrProcConf == nil {
		s.conf.AddrProcConf = &client.DefaultAddrProcConfig{}
	}
	if s.conf.AddrProcConf.AddressUpdater == nil {
		s.addrProc = client.EmptyAddrProc{}
	} else {
		c := s.conf.AddrProcConf
		c.BaseLogger = s.baseLogger
		c.DialContext = s.DialContext
		c.PrivateSubnets = s.privateNets
		c.UsePrivateRDNS = s.conf.UsePrivateRDNS
		s.addrProc = client.NewDefaultAddrProc(s.conf.AddrProcConf)

		// Clear the initial addresses to not resolve them again.
		//
		// TODO(a.garipov): Consider ways of removing this once more client
		// logic is moved to package client.
		c.InitialAddresses = nil
	}
}

// validateBlockingMode returns an error if the blocking mode data aren't valid.
func validateBlockingMode(
	mode filtering.BlockingMode,
	blockingIPv4, blockingIPv6 netip.Addr,
) (err error) {
	switch mode {
	case
		filtering.BlockingModeDefault,
		filtering.BlockingModeNXDOMAIN,
		filtering.BlockingModeREFUSED,
		filtering.BlockingModeNullIP:
		return nil
	case filtering.BlockingModeCustomIP:
		if !blockingIPv4.Is4() {
			return fmt.Errorf("blocking_ipv4 must be valid ipv4 on custom_ip blocking_mode")
		} else if !blockingIPv6.Is6() {
			return fmt.Errorf("blocking_ipv6 must be valid ipv6 on custom_ip blocking_mode")
		}

		return nil
	default:
		return fmt.Errorf("bad blocking mode %q", mode)
	}
}

// prepareInternalProxy initializes the DNS proxy that is used for internal DNS
// queries, such as public clients PTR resolving and updater hostname resolving.
func (s *Server) prepareInternalProxy() (err error) {
	srvConf := s.conf
	conf := &proxy.Config{
		Logger:                    s.baseLogger.With(slogutil.KeyPrefix, aghslog.PrefixDNSProxy),
		CacheEnabled:              true,
		CacheSizeBytes:            4096,
		PrivateRDNSUpstreamConfig: srvConf.PrivateRDNSUpstreamConfig,
		UpstreamConfig:            srvConf.UpstreamConfig,
		MaxGoroutines:             srvConf.MaxGoroutines,
		UseDNS64:                  srvConf.UseDNS64,
		DNS64Prefs:                srvConf.DNS64Prefixes,
		UsePrivateRDNS:            srvConf.UsePrivateRDNS,
		PrivateSubnets:            s.privateNets,
		MessageConstructor:        s,
		UpstreamMode:              srvConf.UpstreamMode,
		FastestPingTimeout:        time.Duration(srvConf.FastestTimeout),
	}

	s.internalProxy, err = proxy.New(conf)

	return err
}

// Stop stops the DNS server.
func (s *Server) Stop(ctx context.Context) error {
	s.serverLock.Lock()
	defer s.serverLock.Unlock()

	s.stopLocked(ctx)

	return nil
}

// stopLocked stops the DNS server without locking.  s.serverLock is expected to
// be locked.
func (s *Server) stopLocked(ctx context.Context) {
	// TODO(e.burkov, a.garipov):  Return critical errors, not just log them.
	// This will require filtering all the non-critical errors in
	// [upstream.Upstream] implementations.

	if s.dnsProxy != nil {
		err := s.dnsProxy.Shutdown(ctx)
		if err != nil {
			s.logger.ErrorContext(ctx, "closing primary resolvers", slogutil.KeyError, err)
		}
	}

	for _, b := range s.bootResolvers {
		logCloserErr(ctx, b, "closing bootstrap", s.logger.With("address", b.Address()))
	}

	s.isRunning = false
}

// logCloserErr logs the error returned by c, if any.  l and c must not be nil.
func logCloserErr(ctx context.Context, c io.Closer, msg string, l *slog.Logger) {
	if c == nil {
		return
	}

	err := c.Close()
	if err != nil {
		l.ErrorContext(ctx, msg, slogutil.KeyError, err)
	}
}

// IsRunning returns true if the DNS server is running.
func (s *Server) IsRunning() bool {
	s.serverLock.RLock()
	defer s.serverLock.RUnlock()

	return s.isRunning
}

// srvClosedErr is returned when the method can't complete without inaccessible
// data from the closing server.
const srvClosedErr errors.Error = "server is closed"

// proxy returns a pointer to the current DNS proxy instance.  If p is nil, the
// server is closing.
//
// See https://github.com/AdguardTeam/AdGuardHome/issues/3655.
func (s *Server) proxy() (p *proxy.Proxy) {
	s.serverLock.RLock()
	defer s.serverLock.RUnlock()

	return s.dnsProxy
}

// Reconfigure applies the new configuration to the DNS server.
//
// TODO(a.garipov): This whole piece of API is weird and needs to be remade.
func (s *Server) Reconfigure(ctx context.Context, conf *ServerConfig) error {
	s.serverLock.Lock()
	defer s.serverLock.Unlock()

	s.logger.InfoContext(ctx, "starting reconfiguring server")
	defer s.logger.InfoContext(ctx, "finished reconfiguring server")

	if conf == nil {
		conf = &s.conf
	}

	// Keep references to the currently-running state.  We build the new state
	// *before* tearing the old one down, so that the expensive parts (loading
	// upstreams, bootstrapping, building the filtering proxy) run while the old
	// listeners are still bound.  This keeps clients sending queries instead of
	// getting "connection refused" during a settings change, and removes the
	// previous blind 100 ms sleep that was only a workaround for slow listener
	// fd cleanup.
	//
	// NOTE: The exclusive lock is still held for the whole operation, which
	// serializes request handling.  A full fix would build the new proxy
	// outside the lock and only swap it in under a brief critical section; that
	// is left as a follow-up since Prepare currently mutates many fields of s.
	oldProxy := s.dnsProxy
	oldBootResolvers := s.bootResolvers
	oldAddrProc := s.addrProc

	err := s.Prepare(ctx, conf)
	if err != nil {
		return fmt.Errorf("could not reconfigure the server: %w", err)
	}

	// Shut down the old proxy and free the old resources.  After Prepare,
	// s.dnsProxy, s.bootResolvers and s.addrProc point to the new state, so we
	// close the saved references explicitly.
	if oldProxy != nil {
		err = oldProxy.Shutdown(ctx)
		if err != nil {
			s.logger.ErrorContext(ctx, "closing primary resolvers", slogutil.KeyError, err)
		}
	}

	for _, b := range oldBootResolvers {
		logCloserErr(ctx, b, "closing bootstrap", s.logger.With("address", b.Address()))
	}

	if oldAddrProc != nil {
		err = oldAddrProc.Close()
		if err != nil {
			s.logger.ErrorContext(ctx, "closing address processor", slogutil.KeyError, err)
		}
	}

	s.isRunning = false

	err = s.startLocked(ctx)
	if err != nil {
		return fmt.Errorf("could not reconfigure the server: %w", err)
	}

	return nil
}

// ServeHTTP is a HTTP handler method we use to provide DNS-over-HTTPS.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !s.IsRunning() {
		http.Error(w, "DNS server is not running", http.StatusInternalServerError)

		return
	}

	if prx := s.proxy(); prx != nil {
		prx.ServeHTTP(w, r)
	}
}

// IsBlockedClient returns true if the client is blocked by the current access
// settings.
func (s *Server) IsBlockedClient(ip netip.Addr, clientID string) (blocked bool, rule string) {
	a := s.access.Load()

	blockedByIP := false
	if ip != (netip.Addr{}) {
		blockedByIP, rule = a.isBlockedIP(ip)
	}

	allowlistMode := a.allowlistMode()
	blockedByClientID := a.isBlockedClientID(clientID)

	// TODO(s.chzhen):  Pass context.
	ctx := context.TODO()

	// Allow if at least one of the checks allows in allowlist mode, but block
	// if at least one of the checks blocks in blocklist mode.
	if allowlistMode && blockedByIP && blockedByClientID {
		s.logger.DebugContext(
			ctx,
			"client is not in access allowlist",
			"ip", ip,
			"client_id", clientID,
		)

		// Return now without substituting the empty rule for the
		// clientID because the rule can't be empty here.
		return true, rule
	} else if !allowlistMode && (blockedByIP || blockedByClientID) {
		s.logger.DebugContext(
			ctx,
			"client is in access blocklist",
			"ip", ip,
			"client_id", clientID,
		)

		blocked = true
	}

	return blocked, cmp.Or(rule, clientID)
}
