package home

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/AdguardTeam/AdGuardHome/internal/agh"
	"github.com/AdguardTeam/AdGuardHome/internal/aghalg"
	"github.com/AdguardTeam/AdGuardHome/internal/aghhttp"
	"github.com/AdguardTeam/AdGuardHome/internal/aghnet"
	"github.com/AdguardTeam/AdGuardHome/internal/aghtls"
	"github.com/AdguardTeam/AdGuardHome/internal/client"
	"github.com/AdguardTeam/AdGuardHome/internal/configmgr"
	"github.com/AdguardTeam/AdGuardHome/internal/dnsforward"
	"github.com/AdguardTeam/AdGuardHome/internal/filtering"
	"github.com/AdguardTeam/AdGuardHome/internal/querylog"
	"github.com/AdguardTeam/AdGuardHome/internal/schedule"
	"github.com/AdguardTeam/AdGuardHome/internal/stats"
	"github.com/AdguardTeam/dnscrypt"
	"github.com/AdguardTeam/golibs/errors"
	"github.com/AdguardTeam/golibs/logutil/slogutil"
	"github.com/AdguardTeam/golibs/netutil"
	"github.com/AdguardTeam/golibs/netutil/urlutil"
	"github.com/c2h5oh/datasize"
	yaml "go.yaml.in/yaml/v4"
)

// Default listening ports.
const (
	defaultPortDNS   uint16 = 53
	defaultPortHTTP  uint16 = 80
	defaultPortHTTPS uint16 = 443
	defaultPortQUIC  uint16 = 853
	defaultPortTLS   uint16 = 853
)

// initDNS updates all the fields of the [globalContext] needed to initialize
// the DNS server and initializes it at last.  It also must not be called unless
// [config] and [globalContext] are initialized.  baseLogger, httpCli,
// tlsManager, confModifier, and httpReg must not be nil.
func initDNS(
	ctx context.Context,
	baseLogger *slog.Logger,
	httpCli *http.Client,
	tlsManager aghtls.Manager,
	confModifier agh.ConfigModifier,
	httpReg aghhttp.Registrar,
	workDir string,
	statsDir string,
	querylogDir string,
	hc *aghnet.HostsContainer,
) (err error) {
	anonymizer := config.anonymizer()

	fltConf, err := setupDNSFilteringConf(
		ctx,
		baseLogger,
		config.Filtering,
		httpCli,
		confModifier,
		httpReg,
		workDir,
		hc,
	)
	if err != nil {
		// Don't wrap the error, since it's informative enough as is.
		return err
	}

	statsConf := stats.Config{
		Logger:            baseLogger.With(slogutil.KeyPrefix, "stats"),
		Filename:          filepath.Join(statsDir, "stats.db"),
		Limit:             time.Duration(config.Stats.Interval),
		ConfigModifier:    confModifier,
		HTTPReg:           httpReg,
		Enabled:           config.Stats.Enabled,
		ShouldCountClient: globalContext.clients.shouldCountClient,
	}

	engine, err := aghnet.NewIgnoreEngine(config.Stats.Ignored, config.Stats.IgnoredEnabled)
	if err != nil {
		return fmt.Errorf("statistics: ignored list: %w", err)
	}

	statsConf.Ignored = engine
	globalContext.stats, err = stats.New(statsConf)
	if err != nil {
		return fmt.Errorf("init stats: %w", err)
	}

	conf := querylog.Config{
		Logger:            baseLogger.With(slogutil.KeyPrefix, "querylog"),
		Anonymizer:        anonymizer,
		ConfigModifier:    confModifier,
		HTTPReg:           httpReg,
		FindClient:        globalContext.clients.findMultiple,
		BaseDir:           querylogDir,
		AnonymizeClientIP: config.DNS.AnonymizeClientIP,
		RotationIvl:       time.Duration(config.QueryLog.Interval),
		MemSize:           config.QueryLog.MemSize,
		Enabled:           config.QueryLog.Enabled,
		FileEnabled:       config.QueryLog.FileEnabled,
	}

	engine, err = aghnet.NewIgnoreEngine(config.QueryLog.Ignored, config.QueryLog.IgnoredEnabled)
	if err != nil {
		return fmt.Errorf("querylog: ignored list: %w", err)
	}

	conf.Ignored = engine
	globalContext.queryLog, err = querylog.New(conf)
	if err != nil {
		return fmt.Errorf("init querylog: %w", err)
	}

	globalContext.filters, err = filtering.New(fltConf, nil)
	if err != nil {
		// Don't wrap the error, since it's informative enough as is.
		return err
	}

	params := dnsforward.DNSCreateParams{
		Logger:      baseLogger,
		DNSFilter:   globalContext.filters,
		Stats:       globalContext.stats,
		QueryLog:    globalContext.queryLog,
		PrivateNets: parseSubnetSet(config.DNS.PrivateNets),
		Anonymizer:  anonymizer,
		DHCPServer:  globalContext.dhcpServer,
		EtcHosts:    hc,
		LocalDomain: config.DHCP.LocalDomainName,
		TLSManager:  tlsManager,
	}

	err = initDNSServer(
		ctx,
		params,
		httpReg,
		confModifier,
	)
	if err != nil {
		return fmt.Errorf("creating dns server: %w", err)
	}

	return nil
}

// newFilteringConf constructs a new filtering configuration from the
// [configmgr.FilteringConfig].  l and fltConf must not be nil.
func newFilteringConf(
	l *slog.Logger,
	fltConf *configmgr.FilteringConfig,
) (conf *filtering.Config, err error) {
	safeSearchConf := cmp.Or(fltConf.SafeSearchConf, &configmgr.SafeSearch{})

	bm, err := configmgr.NewBlockingMode(fltConf.BlockingMode)
	if err != nil {
		return nil, fmt.Errorf("blocking mode: %w", err)
	}

	return &filtering.Config{
		Logger:                  l.With(slogutil.KeyPrefix, "filtering"),
		BlockingIPv4:            fltConf.BlockingIPv4,
		BlockingIPv6:            fltConf.BlockingIPv6,
		BlockedServices:         blockedServicesToInternal(fltConf.BlockedServices),
		ProtectionDisabledUntil: fltConf.ProtectionDisabledUntil,
		SafeSearchConf: filtering.SafeSearchConfig{
			Enabled:    safeSearchConf.Enabled,
			Bing:       safeSearchConf.Bing,
			DuckDuckGo: safeSearchConf.DuckDuckGo,
			Ecosia:     safeSearchConf.Ecosia,
			Google:     safeSearchConf.Google,
			Pixabay:    safeSearchConf.Pixabay,
			Yandex:     safeSearchConf.Yandex,
			YouTube:    safeSearchConf.YouTube,
		},
		BlockingMode:               bm,
		ParentalBlockHost:          fltConf.ParentalBlockHost,
		SafeBrowsingBlockHost:      fltConf.SafeBrowsingBlockHost,
		Rewrites:                   rewritesToInternal(fltConf.Rewrites),
		SafeFSPatterns:             slices.Clone(fltConf.SafeFSPatterns),
		MaxHTTPSize:                fltConf.MaxHTTPSize,
		ParentalCacheSize:          datasize.ByteSize(fltConf.ParentalCacheSize),
		SafeBrowsingCacheSize:      datasize.ByteSize(fltConf.SafeBrowsingCacheSize),
		SafeSearchCacheSize:        datasize.ByteSize(fltConf.SafeSearchCacheSize),
		CacheTime:                  fltConf.CacheTime,
		FiltersUpdateIntervalHours: fltConf.FiltersUpdateIntervalHours,
		BlockedResponseTTL:         fltConf.BlockedResponseTTL,
		FilteringEnabled:           fltConf.FilteringEnabled,
		ParentalEnabled:            fltConf.ParentalEnabled,
		ProtectionEnabled:          fltConf.ProtectionEnabled,
		RewritesEnabled:            fltConf.RewritesEnabled,
		SafeBrowsingEnabled:        fltConf.SafeBrowsingEnabled,
	}, nil
}

// blockedServicesToInternal converts config to internal struct.
func blockedServicesToInternal(s *configmgr.BlockedServices) (res *filtering.BlockedServices) {
	if s == nil {
		return &filtering.BlockedServices{
			Schedule: schedule.EmptyWeekly(),
		}
	}

	return &filtering.BlockedServices{
		Schedule: cmp.Or(s.Schedule.Clone(), schedule.EmptyWeekly()),
		IDs:      slices.Clone(s.IDs),
	}
}

// rewritesToInternal converts config entries to internal structs.
func rewritesToInternal(entries []*configmgr.LegacyRewrite) (res []*filtering.LegacyRewrite) {
	res = make([]*filtering.LegacyRewrite, 0, len(entries))
	for _, rw := range entries {
		if rw == nil {
			continue
		}

		res = append(res, &filtering.LegacyRewrite{
			Domain:  rw.Domain,
			Answer:  rw.Answer,
			Enabled: rw.Enabled,
		})
	}

	return res
}

// initDNSServer initializes the [context.dnsServer].  To only use the internal
// proxy, none of the arguments are required, but params must be non-nil and
// valid.  In other cases all the arguments also must not be nil.  It also must
// not be called unless [config] and [globalContext] are
// initialized.
func initDNSServer(
	ctx context.Context,
	params dnsforward.DNSCreateParams,
	httpReg aghhttp.Registrar,
	confModifier agh.ConfigModifier,
) (err error) {
	globalContext.dnsServer, err = dnsforward.NewServer(params)
	// TODO(m.kazantsev):  Investigate if the server should be closed in case of
	// error and consider removing this defer.
	defer func() {
		if err != nil {
			closeDNSServer(ctx, params.Logger)
		}
	}()
	if err != nil {
		return fmt.Errorf("creating new dns server: %w", err)
	}

	globalContext.clients.clientChecker = globalContext.dnsServer

	dnsConf, err := newServerConfig(
		&config.DNS,
		config.Clients.Sources,
		config.HTTPConfig.DoH,
		params.TLSManager,
		config.HTTPConfig.Address,
		httpReg,
		globalContext.clients.storage,
		confModifier,
	)
	if err != nil {
		return fmt.Errorf("creating new dns server config: %w", err)
	}

	// Try to prepare the server with disabled private RDNS resolution if it
	// failed to prepare as is.  See TODO on [dnsforward.PrivateRDNSError].
	err = globalContext.dnsServer.Prepare(ctx, dnsConf)
	if _, ok := errors.AsType[*dnsforward.PrivateRDNSError](err); ok {
		l := params.Logger
		l.WarnContext(ctx, "private rdns resolution failed; disabling", slogutil.KeyError, err)

		dnsConf.UsePrivateRDNS = false
		err = globalContext.dnsServer.Prepare(ctx, dnsConf)
	}
	if err != nil {
		return fmt.Errorf("preparing dns server: %w", err)
	}

	return nil
}

// parseSubnetSet parses a slice of subnets.  If the slice is empty, it returns
// a subnet set that matches all locally served networks, see
// [netutil.IsLocallyServed].
func parseSubnetSet(nets []netutil.Prefix) (s netutil.SubnetSet) {
	switch len(nets) {
	case 0:
		// Use an optimized function-based matcher.
		return netutil.SubnetSetFunc(netutil.IsLocallyServed)
	case 1:
		return nets[0].Prefix
	default:
		return netutil.SliceSubnetSet(netutil.UnembedPrefixes(nets))
	}
}

// isRunning checks whether the DNS server is running.
func isRunning() (ok bool) {
	return globalContext.dnsServer != nil && globalContext.dnsServer.IsRunning()
}

func ipsToTCPAddrs(ips []netip.Addr, port uint16) (tcpAddrs []*net.TCPAddr) {
	if ips == nil {
		return nil
	}

	tcpAddrs = make([]*net.TCPAddr, 0, len(ips))
	for _, ip := range ips {
		tcpAddrs = append(tcpAddrs, net.TCPAddrFromAddrPort(netip.AddrPortFrom(ip, port)))
	}

	return tcpAddrs
}

func ipsToUDPAddrs(ips []netip.Addr, port uint16) (udpAddrs []*net.UDPAddr) {
	if ips == nil {
		return nil
	}

	udpAddrs = make([]*net.UDPAddr, 0, len(ips))
	for _, ip := range ips {
		udpAddrs = append(udpAddrs, net.UDPAddrFromAddrPort(netip.AddrPortFrom(ip, port)))
	}

	return udpAddrs
}

// newServerConfig converts values from the configuration file into the internal
// DNS server configuration.  All arguments must not be nil.  dohAddr is the
// address the DoH server is served on.
func newServerConfig(
	dnsConf *configmgr.DNSConfig,
	clientSrcConf *configmgr.ClientSourcesConfig,
	dohConf *configmgr.DoHConfig,
	tlsManager aghtls.Manager,
	dohAddr netip.AddrPort,
	httpReg aghhttp.Registrar,
	clientsContainer dnsforward.ClientsContainer,
	confModifier agh.ConfigModifier,
) (newConf *dnsforward.ServerConfig, err error) {
	hosts := aghalg.CoalesceSlice(dnsConf.BindHosts, []netip.Addr{netutil.IPv4Localhost()})

	intTLSConf, err := newDNSTLSConfig(tlsManager, dohConf, dohAddr.Addr(), hosts)
	if err != nil {
		return nil, fmt.Errorf("constructing tls config: %w", err)
	}

	newConf = &dnsforward.ServerConfig{
		UDPListenAddrs:         ipsToUDPAddrs(hosts, dnsConf.Port),
		TCPListenAddrs:         ipsToTCPAddrs(hosts, dnsConf.Port),
		Config:                 dnsConfigToInternal(dnsConf, clientsContainer),
		TLSConf:                intTLSConf,
		TLSAllowUnencryptedDoH: dohConf.InsecureEnabled,
		UpstreamTimeout:        time.Duration(dnsConf.UpstreamTimeout),
		ConfModifier:           confModifier,
		HTTPReg:                httpReg,
		LocalPTRResolvers:      dnsConf.PrivateRDNSResolvers,
		UseDNS64:               dnsConf.UseDNS64,
		DNS64Prefixes:          dnsConf.DNS64Prefixes,
		UsePrivateRDNS:         dnsConf.UsePrivateRDNS,
		ServeHTTP3:             dnsConf.ServeHTTP3,
		UseHTTP3Upstreams:      dnsConf.UseHTTP3Upstreams,
		ServePlainDNS:          dnsConf.ServePlainDNS,
	}

	if dnsConf.PendingRequests != nil {
		newConf.PendingRequestsEnabled = dnsConf.PendingRequests.Enabled
	}

	var initialAddresses []netip.Addr
	// Context.stats may be nil here if initDNSServer is called from
	// [cmdlineUpdate].
	if sts := globalContext.stats; sts != nil {
		const initialClientsNum = 100
		initialAddresses = globalContext.stats.TopClientsIP(initialClientsNum)
	}

	// Do not set DialContext, PrivateSubnets, and UsePrivateRDNS, because they
	// are set by [dnsforward.Server.Prepare].
	newConf.AddrProcConf = &client.DefaultAddrProcConfig{
		Exchanger:        globalContext.dnsServer,
		AddressUpdater:   &globalContext.clients,
		InitialAddresses: initialAddresses,
		CatchPanics:      true,
		UseRDNS:          clientSrcConf.RDNS,
		UseWHOIS:         clientSrcConf.WHOIS,
	}

	return newConf, nil
}

// dnsConfigToInternal converts c to the DNS forward settings.  c must be valid,
// clientsContainer must not be nil.
func dnsConfigToInternal(
	c *configmgr.DNSConfig,
	clientsContainer dnsforward.ClientsContainer,
) (s dnsforward.Config) {
	ednsClientSubnet := &dnsforward.EDNSClientSubnet{}
	if c.EDNSClientSubnet != nil {
		ednsClientSubnet.CustomIP = c.EDNSClientSubnet.CustomIP
		ednsClientSubnet.Enabled = c.EDNSClientSubnet.Enabled
		ednsClientSubnet.UseCustom = c.EDNSClientSubnet.UseCustom
	}

	return dnsforward.Config{
		ClientsContainer:         clientsContainer,
		Ratelimit:                c.Ratelimit,
		RatelimitSubnetLenIPv4:   c.RatelimitSubnetLenIPv4,
		RatelimitSubnetLenIPv6:   c.RatelimitSubnetLenIPv6,
		RatelimitWhitelist:       c.RatelimitWhitelist,
		RefuseAny:                c.RefuseAny,
		UpstreamDNS:              c.UpstreamDNS,
		UpstreamDNSFileName:      c.UpstreamDNSFileName,
		BootstrapDNS:             c.BootstrapDNS,
		FallbackDNS:              c.FallbackDNS,
		UpstreamMode:             c.UpstreamMode,
		FastestTimeout:           c.FastestTimeout,
		AllowedClients:           c.AllowedClients,
		DisallowedClients:        c.DisallowedClients,
		BlockedHosts:             c.BlockedHosts,
		TrustedProxies:           c.TrustedProxies,
		CacheEnabled:             c.CacheEnabled,
		CacheSize:                c.CacheSize,
		CacheMinTTL:              c.CacheMinTTL,
		CacheMaxTTL:              c.CacheMaxTTL,
		CacheOptimistic:          c.CacheOptimistic,
		CacheOptimisticAnswerTTL: c.CacheOptimisticAnswerTTL,
		CacheOptimisticMaxAge:    c.CacheOptimisticMaxAge,
		BogusNXDomain:            c.BogusNXDomain,
		AAAADisabled:             c.AAAADisabled,
		EnableDNSSEC:             c.EnableDNSSEC,
		EDNSClientSubnet:         ednsClientSubnet,
		MaxGoroutines:            c.MaxGoroutines,
		HandleDDR:                c.HandleDDR,
		IpsetList:                c.IpsetList,
		IpsetListFileName:        c.IpsetListFileName,
		BootstrapPreferIPv6:      c.BootstrapPreferIPv6,
	}
}

// newDNSTLSConfig converts values from the configuration file into the internal
// TLS settings for the DNS server.  dohAddr is used to construct the DDR hints.
// tlsManager and dohConf must not be nil.
func newDNSTLSConfig(
	tlsManager aghtls.Manager,
	dohConf *configmgr.DoHConfig,
	dohAddr netip.Addr,
	addrs []netip.Addr,
) (dnsConf *dnsforward.TLSConfig, err error) {
	extTLSConf := tlsManager.ExtendedTLSConfig()

	if extTLSConf == nil || !extTLSConf.Enabled {
		return &dnsforward.TLSConfig{}, nil
	}

	// TODO(e.burkov):  Add tracking for DNSCrypt configuration file changes to
	// the [aghtls.Manager].
	dnsCryptConf, err := newDNSCryptConfig(extTLSConf, addrs)
	if err != nil {
		// Don't wrap the error, because it's informative enough as is.
		return nil, err
	}

	dnsConf = &dnsforward.TLSConfig{
		DNSCryptConf:   dnsCryptConf,
		ServerName:     extTLSConf.ServerName,
		StrictSNICheck: extTLSConf.StrictSNICheck,
	}

	if tlsManager.TLSConfig() == nil {
		return dnsConf, nil
	}

	if extTLSConf.PortHTTPS != 0 && len(dohConf.Routes) > 0 {
		// DoH requests are handled by the web server, so the DDR hints must
		// use its address.
		//
		// TODO(d.kolyshev): Use the actual DoH server address after DoH is
		// served on a separate address.
		dnsConf.HTTPSListenAddrs = []netip.AddrPort{
			netip.AddrPortFrom(dohAddr, extTLSConf.PortHTTPS),
		}
	}

	if extTLSConf.PortDNSOverTLS != 0 {
		dnsConf.TLSListenAddrs = ipsToTCPAddrs(addrs, extTLSConf.PortDNSOverTLS)
	}

	if extTLSConf.PortDNSOverQUIC != 0 {
		dnsConf.QUICListenAddrs = ipsToUDPAddrs(addrs, extTLSConf.PortDNSOverQUIC)
	}

	return dnsConf, nil
}

// newDNSCryptConfig converts values from the configuration file into the
// internal DNSCrypt settings for the DNS server.  extTLSConf must not be nil.
func newDNSCryptConfig(
	extTLSConf *aghtls.ExtendedTLSConfig,
	addrs []netip.Addr,
) (dnsCryptConf *dnsforward.DNSCryptConfig, err error) {
	if extTLSConf.PortDNSCrypt == 0 {
		return nil, nil
	}

	if extTLSConf.DNSCryptConfigFile == "" {
		return nil, fmt.Errorf("dnscrypt_config_file: %w", errors.ErrEmptyValue)
	}

	f, err := os.Open(extTLSConf.DNSCryptConfigFile)
	if err != nil {
		return nil, fmt.Errorf("opening dnscrypt config: %w", err)
	}
	defer func() { err = errors.WithDeferred(err, f.Close()) }()

	rc := &dnscrypt.ResolverConfig{}
	err = yaml.NewDecoder(f).Decode(rc)
	if err != nil {
		return nil, fmt.Errorf("decoding dnscrypt config: %w", err)
	}

	err = rc.Validate()
	if err != nil {
		return nil, fmt.Errorf("validating dnscrypt config: %w", err)
	}

	cert, err := rc.NewCert()
	if err != nil {
		return nil, fmt.Errorf("creating dnscrypt cert: %w", err)
	}

	return &dnsforward.DNSCryptConfig{
		ResolverCert:   cert,
		UDPListenAddrs: ipsToUDPAddrs(addrs, extTLSConf.PortDNSCrypt),
		TCPListenAddrs: ipsToTCPAddrs(addrs, extTLSConf.PortDNSCrypt),
		ProviderName:   rc.ProviderName,
	}, nil
}

// dnsEncryption contains different types of TLS encryption addresses.
type dnsEncryption struct {
	https string
	tls   string
	quic  string
}

// getDNSEncryption returns the TLS encryption addresses that AdGuard Home
// listens on.  extTLSConf must not be nil.
func getDNSEncryption(extTLSConf *aghtls.ExtendedTLSConfig, hasDoHRoutes bool) (de dnsEncryption) {
	if !extTLSConf.Enabled || extTLSConf.ServerName == "" {
		return dnsEncryption{}
	}

	hostname := extTLSConf.ServerName
	if extTLSConf.PortHTTPS != 0 && hasDoHRoutes {
		addr := hostname
		if p := extTLSConf.PortHTTPS; p != defaultPortHTTPS {
			addr = netutil.JoinHostPort(addr, p)
		}

		de.https = (&url.URL{
			Scheme: urlutil.SchemeHTTPS,
			Host:   addr,
			Path:   "/dns-query",
		}).String()
	}

	if p := extTLSConf.PortDNSOverTLS; p != 0 {
		de.tls = (&url.URL{
			Scheme: "tls",
			Host:   netutil.JoinHostPort(hostname, p),
		}).String()
	}

	if p := extTLSConf.PortDNSOverQUIC; p != 0 {
		de.quic = (&url.URL{
			Scheme: "quic",
			Host:   netutil.JoinHostPort(hostname, p),
		}).String()
	}

	return de
}

// startDNSServer starts the DNS server, clients container, filters, stats and
// the query log.
func startDNSServer(ctx context.Context) (err error) {
	config.RLock()
	defer config.RUnlock()

	if isRunning() {
		return fmt.Errorf("unable to start forwarding DNS server: Already running")
	}

	globalContext.filters.EnableFilters(false)

	err = globalContext.clients.Start(ctx)
	if err != nil {
		return fmt.Errorf("starting clients container: %w", err)
	}

	err = globalContext.dnsServer.Start(ctx)
	if err != nil {
		return fmt.Errorf("starting dns server: %w", err)
	}

	globalContext.filters.Start()
	globalContext.stats.Start()

	err = globalContext.queryLog.Start(ctx)
	if err != nil {
		return fmt.Errorf("starting query log: %w", err)
	}

	return nil
}

// stopDNSServer stops the DNS server and closes all the DNS modules.  l must
// not be nil.
func stopDNSServer(ctx context.Context, l *slog.Logger) (err error) {
	if !isRunning() {
		return nil
	}

	err = globalContext.dnsServer.Stop(ctx)
	if err != nil {
		return fmt.Errorf("stopping forwarding dns server: %w", err)
	}

	err = globalContext.clients.close(ctx)
	if err != nil {
		return fmt.Errorf("closing clients container: %w", err)
	}

	closeDNSServer(ctx, l)

	return nil
}

// closeDNSServer closes the DNS server and the modules it depends on.  l must
// not be nil.
func closeDNSServer(ctx context.Context, l *slog.Logger) {
	// DNS forward module must be closed BEFORE stats or queryLog because it depends on them
	if globalContext.dnsServer != nil {
		globalContext.dnsServer.Close(ctx)
		globalContext.dnsServer = nil
	}

	if globalContext.filters != nil {
		err := globalContext.filters.Shutdown(ctx)
		if err != nil {
			l.ErrorContext(ctx, "shutting down filtering", slogutil.KeyError, err)
		}
	}

	if globalContext.stats != nil {
		err := globalContext.stats.Close()
		if err != nil {
			l.ErrorContext(ctx, "closing stats", slogutil.KeyError, err)
		}
	}

	if globalContext.queryLog != nil {
		err := globalContext.queryLog.Shutdown(ctx)
		if err != nil {
			l.ErrorContext(ctx, "closing query log", slogutil.KeyError, err)
		}
	}

	l.DebugContext(ctx, "all dns modules are closed")
}

// checkStatsAndQuerylogDirs checks and returns directory paths to store
// statistics and query log.
func checkStatsAndQuerylogDirs(
	conf *configuration,
	workDir string,
) (statsDir, querylogDir string, err error) {
	baseDir := filepath.Join(workDir, dataDir)

	statsDir = conf.Stats.DirPath
	if statsDir == "" {
		statsDir = baseDir
	} else {
		err = checkDir(statsDir)
		if err != nil {
			return "", "", fmt.Errorf("statistics: custom directory: %w", err)
		}
	}

	querylogDir = conf.QueryLog.DirPath
	if querylogDir == "" {
		querylogDir = baseDir
	} else {
		err = checkDir(querylogDir)
		if err != nil {
			return "", "", fmt.Errorf("querylog: custom directory: %w", err)
		}
	}

	return statsDir, querylogDir, nil
}

// checkDir checks if the path is a directory.  It's used to check for
// misconfiguration at startup.
func checkDir(path string) (err error) {
	var fi os.FileInfo
	if fi, err = os.Stat(path); err != nil {
		// Don't wrap the error, since it's informative enough as is.
		return err
	}

	if !fi.IsDir() {
		return fmt.Errorf("%q is not a directory", path)
	}

	return nil
}
