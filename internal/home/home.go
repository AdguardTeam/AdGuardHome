// Package home contains AdGuard Home's HTTP API methods.
package home

import (
	"context"
	"fmt"
	"io/fs"
	"log"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/AdguardTeam/AdGuardHome/internal/agh"
	"github.com/AdguardTeam/AdGuardHome/internal/aghhttp"
	"github.com/AdguardTeam/AdGuardHome/internal/aghnet"
	"github.com/AdguardTeam/AdGuardHome/internal/aghos"
	"github.com/AdguardTeam/AdGuardHome/internal/aghslog"
	"github.com/AdguardTeam/AdGuardHome/internal/aghtls"
	"github.com/AdguardTeam/AdGuardHome/internal/arpdb"
	"github.com/AdguardTeam/AdGuardHome/internal/configmgr"
	"github.com/AdguardTeam/AdGuardHome/internal/dhcpd"
	"github.com/AdguardTeam/AdGuardHome/internal/dnsforward"
	"github.com/AdguardTeam/AdGuardHome/internal/filtering"
	"github.com/AdguardTeam/AdGuardHome/internal/filtering/hashprefix"
	"github.com/AdguardTeam/AdGuardHome/internal/filtering/safesearch"
	"github.com/AdguardTeam/AdGuardHome/internal/permcheck"
	"github.com/AdguardTeam/AdGuardHome/internal/querylog"
	"github.com/AdguardTeam/AdGuardHome/internal/stats"
	"github.com/AdguardTeam/AdGuardHome/internal/updater"
	"github.com/AdguardTeam/AdGuardHome/internal/version"
	"github.com/AdguardTeam/dnsproxy/upstream"
	"github.com/AdguardTeam/golibs/errors"
	"github.com/AdguardTeam/golibs/hostsfile"
	"github.com/AdguardTeam/golibs/logutil/slogutil"
	"github.com/AdguardTeam/golibs/netutil"
	"github.com/AdguardTeam/golibs/netutil/arp"
	"github.com/AdguardTeam/golibs/netutil/urlutil"
	"github.com/AdguardTeam/golibs/osutil"
	"github.com/AdguardTeam/golibs/osutil/executil"
)

// Global context
type homeContext struct {
	// Modules
	// --

	clients    clientsContainer   // per-client-settings module
	stats      stats.Interface    // statistics module
	queryLog   querylog.QueryLog  // query log module
	dnsServer  *dnsforward.Server // DNS module
	dhcpServer dhcpd.Interface    // DHCP module

	filters *filtering.DNSFilter // DNS filtering module

	controlLock sync.Mutex
}

// globalContext is a global context object.
//
// TODO(a.garipov): Refactor.
var globalContext homeContext

// Main is the entry point
func Main(clientBuildFS fs.FS) {
	ctx := context.Background()

	initCmdLineOpts()

	// The configuration file path can be overridden, but other command-line
	// options have to override config values.  Therefore, do it manually
	// instead of using package flag.
	//
	// TODO(a.garipov): The comment above is most likely false.  Replace with
	// package flag.
	//
	// TODO(a.garipov):  Remove the legacy --no-etc-hosts flag migration and
	// other legacy option handling in a future version.
	args, legacyNoEtcHosts := filterNoOpOpts(os.Args, os.Stdout, os.Stderr)
	opts := loadCmdLineOpts(args)

	// TODO(s.chzhen):  Construct logger from command-line options.
	l := slog.Default()
	workDir, err := initWorkingDir(opts)
	if err != nil {
		l.ErrorContext(ctx, "failed to init working directory", slogutil.KeyError, err)

		os.Exit(osutil.ExitCodeFailure)
	}

	confPath := initConfigFilename(ctx, l, opts, workDir)

	ls := newLogSettings(ctx, l, opts, workDir, confPath)

	// TODO(a.garipov): Use slog everywhere.
	baseLogger := newSlogLogger(ls)

	// Configure log level and output.
	err = configureLogger(ls, workDir)
	fatalOnError(ctx, baseLogger, err)

	// Print the first message after logger is configured.
	baseLogger.InfoContext(ctx, "starting adguard home", "version", version.Full())
	baseLogger.DebugContext(ctx, "filtered arguments", "before", os.Args, "after", args)
	baseLogger.DebugContext(ctx, "current working directory", "path", workDir)
	if opts.runningAsService {
		baseLogger.InfoContext(ctx, "adguard home is running as a service")
	}

	var glTokenFileRoot *os.Root
	if opts.glinetMode {
		glTokenFileRoot, err = os.OpenRoot("/tmp/")
		fatalOnError(ctx, baseLogger, err)
	}

	done := make(chan struct{})

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT)

	pidFilePath := setPIDFilePath(ctx, baseLogger, opts)
	sigHdlrLogger := baseLogger.With(slogutil.KeyPrefix, "signalhdlr")
	sigHdlrCleanup := &signalHandlerCleanup{
		logger:          sigHdlrLogger,
		glTokenFileRoot: glTokenFileRoot,
		done:            done,
		pidFilePath:     pidFilePath,
		glinetMode:      opts.glinetMode,
	}

	sigHdlr := newSignalHandler(sigHdlrLogger, signals, sigHdlrCleanup.cleanup)

	go sigHdlr.handle(ctx)

	if opts.serviceControlAction != "" {
		svcLogger := baseLogger.With(slogutil.KeyPrefix, "service")
		err = handleServiceControlAction(
			ctx,
			baseLogger,
			svcLogger,
			glTokenFileRoot,
			opts,
			clientBuildFS,
			signals,
			done,
			sigHdlr,
			workDir,
			confPath,
			pidFilePath,
			legacyNoEtcHosts,
		)
		if err != nil {
			svcLogger.ErrorContext(ctx, "action failed", slogutil.KeyError, err)
			os.Exit(osutil.ExitCodeFailure)
		}

		return
	}

	run(
		ctx,
		baseLogger,
		opts,
		clientBuildFS,
		glTokenFileRoot,
		done,
		sigHdlr,
		workDir,
		confPath,
		pidFilePath,
		legacyNoEtcHosts,
	)
}

// setupContext initializes [globalContext] fields.  It also reads and upgrades
// config file if necessary.  baseLogger must not be nil.
func setupContext(
	ctx context.Context,
	baseLogger *slog.Logger,
	opts options,
	workDir string,
	confPath string,
	isFirstRun bool,
	legacyNoEtcHosts bool,
) {
	if isFirstRun {
		baseLogger.InfoContext(ctx, "this is the first time adguard home has been launched")
		checkNetworkPermissions(ctx, baseLogger)
	}

	confFileExists := false

	// TODO(s.chzhen):  Consider adding a key prefix.
	err := parseConfig(ctx, baseLogger, workDir, confPath, legacyNoEtcHosts)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) || !isFirstRun {
			baseLogger.ErrorContext(
				ctx,
				"failed to parse configuration file",
				slogutil.KeyError, err,
			)

			os.Exit(osutil.ExitCodeFailure)
		}

		baseLogger.InfoContext(
			ctx,
			"configuration file does not exist, because this is the first run",
		)
	} else {
		confFileExists = true
	}

	if !opts.checkConfig {
		return
	}

	if confFileExists {
		baseLogger.InfoContext(ctx, "configuration file is ok")
	}

	os.Exit(osutil.ExitCodeSuccess)
}

// logIfUnsupported logs a formatted warning if the error is one of the
// unsupported errors and returns nil.  If err is nil, logIfUnsupported returns
// nil.  Otherwise, it returns err.
func logIfUnsupported(ctx context.Context, l *slog.Logger, msg string, err error) (outErr error) {
	if errors.Is(err, errors.ErrUnsupported) {
		l.DebugContext(ctx, msg, slogutil.KeyError, err)

		return nil
	}

	return err
}

// configureOS sets the OS-related configuration.  l and conf must not be nil.
// conf must be valid.
func configureOS(ctx context.Context, l *slog.Logger, conf *configuration) (err error) {
	osConf := conf.OSConfig
	if osConf == nil {
		return nil
	}

	if osConf.Group != "" {
		err = aghos.SetGroup(osConf.Group)
		err = logIfUnsupported(ctx, l, "warning: setting group", err)
		if err != nil {
			return fmt.Errorf("setting group: %w", err)
		}

		l.InfoContext(ctx, "group set", "groupname", osConf.Group)
	}

	if osConf.User != "" {
		err = aghos.SetUser(osConf.User)
		err = logIfUnsupported(ctx, l, "warning: setting user", err)
		if err != nil {
			return fmt.Errorf("setting user: %w", err)
		}

		l.InfoContext(ctx, "user set", "username", osConf.User)
	}

	if osConf.RlimitNoFile != 0 {
		err = aghos.SetRlimit(osConf.RlimitNoFile)
		err = logIfUnsupported(ctx, l, "warning: setting rlimit", err)
		if err != nil {
			return fmt.Errorf("setting rlimit: %w", err)
		}

		l.InfoContext(ctx, "rlimit_nofile set", "rlimit_nofile", osConf.RlimitNoFile)
	}

	return nil
}

// newHostsContainer initializes the structures to keep up-to-date the hosts
// provided by the OS.  watcher is never nil.  baseLogger must not be nil.
func newHostsContainer(
	ctx context.Context,
	baseLogger *slog.Logger,
	enabled bool,
) (etcHosts *aghnet.HostsContainer, watcher aghos.FSWatcher, err error) {
	watcher = aghos.EmptyFSWatcher{}

	if !enabled {
		return nil, watcher, nil
	}

	l := baseLogger.With(slogutil.KeyPrefix, "hosts")

	watcher, err = aghos.NewOSWatcher(&aghos.OSWatcherConfig{
		Logger: baseLogger.With(slogutil.KeyPrefix, "hosts_watcher"),
	})
	if err != nil {
		l.WarnContext(
			ctx,
			"initializing filesystem watcher; not watching for changes",
			slogutil.KeyError,
			err,
		)

		watcher = aghos.EmptyFSWatcher{}
	}

	paths, err := hostsfile.DefaultHostsPaths()
	if err != nil {
		return nil, watcher, fmt.Errorf("getting default system hosts paths: %w", err)
	}

	etcHosts, err = aghnet.NewHostsContainer(
		ctx,
		l,
		osutil.RootDirFS(),
		watcher,
		paths...,
	)
	if err != nil {
		closeErr := watcher.Shutdown(ctx)
		if errors.Is(err, aghnet.ErrNoHostsPaths) {
			l.WarnContext(ctx, "initializing hosts container", slogutil.KeyError, err)

			return nil, watcher, closeErr
		}

		err = fmt.Errorf("initializing hosts container: %w", err)

		return nil, watcher, errors.WithDeferred(err, closeErr)
	}

	return etcHosts, watcher, watcher.Start(ctx)
}

// dhcpConfigToInternal converts c to the DHCP server settings.  All arguments
// must not be nil, workDir must not be empty.
func dhcpConfigToInternal(
	c *configmgr.DHCPConfig,
	baseLogger *slog.Logger,
	confModifier agh.ConfigModifier,
	httpReg aghhttp.Registrar,
	workDir string,
) (s *dhcpd.ServerConfig) {
	return &dhcpd.ServerConfig{
		Conf6:              dhcpV6ConfigToInternal(c.Conf6),
		CommandConstructor: executil.SystemCommandConstructor{},
		ConfModifier:       confModifier,
		HTTPReg:            httpReg,
		Logger:             baseLogger.With(slogutil.KeyPrefix, "dhcpd"),
		InterfaceName:      c.InterfaceName,
		LocalDomainName:    c.LocalDomainName,
		DataDir:            filepath.Join(workDir, dataDir),
		Conf4:              dhcpV4ConfigToInternal(c.Conf4),
		Enabled:            c.Enabled,
	}
}

// dhcpV4ConfigToInternal converts c to the DHCPv4 server settings.
func dhcpV4ConfigToInternal(c *configmgr.DHCPv4Config) (s dhcpd.V4ServerConf) {
	if c == nil {
		return dhcpd.V4ServerConf{}
	}

	return dhcpd.V4ServerConf{
		GatewayIP:     c.GatewayIP,
		RangeStart:    c.RangeStart,
		RangeEnd:      c.RangeEnd,
		SubnetMask:    c.SubnetMask,
		Options:       c.Options,
		LeaseDuration: c.LeaseDuration,
		ICMPTimeout:   c.ICMPTimeout,
	}
}

// dhcpV6ConfigToInternal converts c to the DHCPv6 server settings.
func dhcpV6ConfigToInternal(c *configmgr.DHCPv6Config) (s dhcpd.V6ServerConf) {
	if c == nil {
		return dhcpd.V6ServerConf{}
	}

	return dhcpd.V6ServerConf{
		RangeStart:    c.RangeStart,
		LeaseDuration: c.LeaseDuration,
		RASLAACOnly:   c.RASLAACOnly,
		RAAllowSLAAC:  c.RAAllowSLAAC,
	}
}

// initContextClients initializes Context clients and related fields.  All
// arguments except hc must not be nil.
func initContextClients(
	ctx context.Context,
	logger *slog.Logger,
	sigHdlr *signalHandler,
	confModifier agh.ConfigModifier,
	httpReg aghhttp.Registrar,
	workDir string,
	hc *aghnet.HostsContainer,
) (err error) {
	serverConf := dhcpConfigToInternal(config.DHCP, logger, confModifier, httpReg, workDir)
	globalContext.dhcpServer, err = dhcpd.Create(ctx, serverConf)
	if globalContext.dhcpServer == nil || err != nil {
		// TODO(a.garipov):  There are a lot of places in the code right now
		// which assume that the DHCP server can be nil despite this condition.
		// Inspect them and perhaps rewrite them to use Enabled() instead.
		return fmt.Errorf("initializing dhcp: %w", err)
	}

	var arpDB arpdb.Interface
	if config.Clients.Sources.ARP {
		l := logger.With(slogutil.KeyPrefix, "arpdb")
		s := arp.NewSystem(ctx, &arp.SystemConfig{
			Logger: l,
		})

		arpDB = arpdb.NewDefault(&arpdb.DefaultConfig{
			Logger: l,
			ARP:    s,
		})
	}

	return globalContext.clients.Init(
		ctx,
		logger,
		config.Clients,
		globalContext.dhcpServer,
		hc,
		arpDB,
		config.Filtering,
		sigHdlr,
		confModifier,
		httpReg,
	)
}

// setPIDFilePath writes the PID value to a file and returns its path, if the
// PID file is required.  l must not be nil.
func setPIDFilePath(ctx context.Context, l *slog.Logger, opts options) (pidFilePath string) {
	if pidFileRequired(opts) && writePIDFile(ctx, l, opts.pidFile) {
		pidFilePath = opts.pidFile
	}

	return pidFilePath
}

// pidFileRequired returns true if the PID file is required.
func pidFileRequired(opts options) (ok bool) {
	return opts.pidFile != "" &&
		!opts.performUpdate &&
		!opts.checkConfig &&
		(opts.serviceControlAction == "" ||
			opts.serviceControlAction == "run")
}

// setupBindOpts overrides the bind address from opts, if any.
func setupBindOpts(opts options) (err error) {
	bindAddr := opts.bindAddr
	if bindAddr == (netip.AddrPort{}) {
		return nil
	}

	config.HTTPConfig.Address = bindAddr
	if config.HTTPConfig.Address.Port() != 0 {
		err = validateConfigPorts(config)
		if err != nil {
			// Don't wrap the error, because it's informative enough as is.
			return err
		}
	}

	return nil
}

// safeBrowsingResolvers is a slice of static IP addresses of the safebrowsing
// bootstrap DNS resolvers.
var safeBrowsingResolvers = upstream.StaticResolver{
	netip.MustParseAddr("94.140.14.15"),
	netip.MustParseAddr("94.140.15.16"),
	netip.MustParseAddr("2a10:50c0::bad1:ff"),
	netip.MustParseAddr("2a10:50c0::bad2:ff"),
}

// setupDNSFilteringConf sets up DNS filtering configuration settings.  All
// arguments except hc must not be nil.
//
// TODO(d.kolyshev): !! Consider moving to initDNS.
func setupDNSFilteringConf(
	ctx context.Context,
	baseLogger *slog.Logger,
	conf *configmgr.FilteringConfig,
	httpCli *http.Client,
	confModifier agh.ConfigModifier,
	httpReg aghhttp.Registrar,
	workDir string,
	hc *aghnet.HostsContainer,
) (fltConf *filtering.Config, err error) {
	const (
		dnsTimeout = 3 * time.Second

		sbService                 = "safe_browsing"
		defaultSafeBrowsingServer = `https://family.adguard-dns.com/dns-query`
		sbTXTSuffix               = `sb.dns.adguard.com.`

		pcService             = "parental_control"
		defaultParentalServer = `https://family.adguard-dns.com/dns-query`
		pcTXTSuffix           = `pc.dns.adguard.com.`
	)

	fltConf, err = newFilteringConf(baseLogger, conf)
	if err != nil {
		// Don't wrap the error, because it's informative enough as is.
		return nil, err
	}

	fltConf.ApplyClientFiltering = globalContext.clients.storage.ApplyClientFiltering

	// TODO(s.chzhen):  Use empty interface.
	if hc != nil && config.DNS.HostsFileEnabled {
		fltConf.EtcHosts = hc
	}

	fltConf.ConfModifier = confModifier
	fltConf.HTTPReg = httpReg
	fltConf.DataDir = filepath.Join(workDir, dataDir)
	fltConf.Filters = slices.Clone(config.Filters)
	fltConf.WhitelistFilters = slices.Clone(config.WhitelistFilters)
	fltConf.UserRules = slices.Clone(config.UserRules)
	fltConf.HTTPClient = httpCli

	cacheTime := time.Duration(conf.CacheTime) * time.Minute

	upsOpts := &upstream.Options{
		Logger:    aghslog.NewForUpstream(baseLogger, aghslog.UpstreamTypeService),
		Timeout:   dnsTimeout,
		Bootstrap: safeBrowsingResolvers,
	}

	sbUps, err := upstream.AddressToUpstream(defaultSafeBrowsingServer, upsOpts)
	if err != nil {
		return nil, fmt.Errorf("converting safe browsing server: %w", err)
	}

	fltConf.SafeBrowsingChecker = hashprefix.New(&hashprefix.Config{
		Logger:    baseLogger.With(slogutil.KeyPrefix, sbService),
		Upstream:  sbUps,
		TXTSuffix: sbTXTSuffix,
		CacheTime: cacheTime,
		CacheSize: uint(fltConf.SafeBrowsingCacheSize),
	})

	// Protect against invalid configuration, see #6181.
	//
	// TODO(a.garipov): Validate against an empty host instead of setting it to
	// default.
	if fltConf.SafeBrowsingBlockHost == "" {
		host := defaultSafeBrowsingBlockHost
		baseLogger.WarnContext(
			ctx,
			"empty blocking host; set default",
			"service", sbService,
			"host", host,
		)

		fltConf.SafeBrowsingBlockHost = host
	}

	parUps, err := upstream.AddressToUpstream(defaultParentalServer, upsOpts)
	if err != nil {
		return nil, fmt.Errorf("converting parental server: %w", err)
	}

	fltConf.ParentalControlChecker = hashprefix.New(&hashprefix.Config{
		Logger:    baseLogger.With(slogutil.KeyPrefix, pcService),
		Upstream:  parUps,
		TXTSuffix: pcTXTSuffix,
		CacheTime: cacheTime,
		CacheSize: uint(fltConf.ParentalCacheSize),
	})

	// Protect against invalid configuration, see #6181.
	//
	// TODO(a.garipov): Validate against an empty host instead of setting it to
	// default.
	if fltConf.ParentalBlockHost == "" {
		host := defaultParentalBlockHost
		baseLogger.WarnContext(
			ctx,
			"empty blocking host; set default",
			"service", pcService,
			"host", host,
		)

		fltConf.ParentalBlockHost = host
	}

	logger := baseLogger.With(slogutil.KeyPrefix, safesearch.LogPrefix)
	fltConf.SafeSearch, err = safesearch.NewDefault(ctx, &safesearch.DefaultConfig{
		Logger:         logger,
		ServicesConfig: &fltConf.SafeSearchConf,
		CacheSize:      uint(fltConf.SafeSearchCacheSize),
		CacheTTL:       cacheTime,
	})
	if err != nil {
		return nil, fmt.Errorf("initializing safesearch: %w", err)
	}

	return fltConf, nil
}

// isUpdateEnabled returns true if the update is enabled for current
// configuration.  It also logs the decision.  isCustomURL should be true if the
// updater is using a custom URL.
func isUpdateEnabled(
	ctx context.Context,
	l *slog.Logger,
	opts *options,
	isCustomURL bool,
) (ok bool) {
	if opts.disableUpdate {
		l.DebugContext(ctx, "updates are disabled by command-line option")

		return false
	}

	switch version.Channel() {
	case
		version.ChannelDevelopment,
		version.ChannelCandidate:
		if isCustomURL {
			l.DebugContext(ctx, "updates are enabled because custom url is used")
		} else {
			l.DebugContext(ctx, "updates are disabled for development and candidate builds")
		}

		return isCustomURL
	default:
		l.DebugContext(ctx, "updates are enabled")

		return true
	}
}

// webConfig is a configuration structure for webAPI.
type webConfig struct {
	// opts are used to determine if update is enabled.
	opts options

	// clientBuildFS is used for initializing client FS.  If opts.localFrontend
	// is false, then this field must not be nil.
	clientBuildFS fs.FS

	// updater is used for handling updates.  It must not be nil.
	updater *updater.Updater

	// baseLogger is used for logging init process and for logging inside web
	// api.  It must not be nil.
	baseLogger *slog.Logger

	// tlsManager contains the current configuration and state of TLS
	// encryption. It must not be nil.
	tlsManager aghtls.Manager

	// auth stores web user information and handles authentication.  It must not
	// be nil.
	auth *auth

	// mux is the default *http.ServeMux, the same as [globalContext.mux]. It
	// must not be nil.
	mux *http.ServeMux

	// hostsContainer is used for DNS initialization on updates.
	hostsContainer *aghnet.HostsContainer

	// configModifier is used to update the global configuration.
	configModifier agh.ConfigModifier

	// httpReg registers HTTP handlers. It must not be nil.
	httpReg aghhttp.Registrar

	// workDir is a base working directory.
	workDir string

	// confPath is a config path.
	confPath string

	// pidFilePath is a path to a PID file.
	pidFilePath string

	// isCustomUpdURL defines if updater should use custom url.
	isCustomUpdURL bool

	// isFirstRun defines if current run is the first run.
	isFirstRun bool
}

// newWeb initializes the web module.  conf must not be nil.
func newWeb(ctx context.Context, conf *webConfig) (web *webAPI, err error) {
	logger := conf.baseLogger.With(slogutil.KeyPrefix, "webapi")

	webPort := suggestedWebPort(ctx, logger)

	var clientFS fs.FS
	if conf.opts.localFrontend {
		logger.WarnContext(ctx, "using local frontend files")

		clientFS = os.DirFS("build/static")
	} else {
		clientFS, err = fs.Sub(conf.clientBuildFS, "build/static")
		if err != nil {
			return nil, fmt.Errorf("getting embedded client subdir: %w", err)
		}
	}

	disableUpdate := !isUpdateEnabled(ctx, conf.baseLogger, &conf.opts, conf.isCustomUpdURL)

	webConf := &webAPIConfig{
		CommandConstructor: executil.SystemCommandConstructor{},
		updater:            conf.updater,
		logger:             logger,
		baseLogger:         conf.baseLogger,
		confModifier:       conf.configModifier,
		httpReg:            conf.httpReg,
		tlsManager:         conf.tlsManager,
		auth:               conf.auth,
		mux:                conf.mux,
		hostsContainer:     conf.hostsContainer,

		clientFS: clientFS,

		BindAddr: config.HTTPConfig.Address,

		workDir:  conf.workDir,
		confPath: conf.confPath,

		ReadTimeout:       readTimeout,
		ReadHeaderTimeout: readHdrTimeout,
		WriteTimeout:      writeTimeout,

		defaultWebPort: webPort,
		pidFilePath:    conf.pidFilePath,

		firstRun:         conf.isFirstRun,
		disableUpdate:    disableUpdate,
		runningAsService: conf.opts.runningAsService,
		serveHTTP3:       config.DNS.ServeHTTP3,
	}

	web = newWebAPI(ctx, webConf)
	if web == nil {
		return nil, errors.Error("can not initialize web")
	}

	return web, nil
}

// suggestedWebPort returns the suggested default HTTP port for the installation
// wizard, using the port provided via an environment variable.  It falls back
// to [defaultPortHTTP] on error.
func suggestedWebPort(ctx context.Context, l *slog.Logger) (p uint16) {
	const webPortEnv = "ADGUARD_HOME_DEFAULT_WEB_PORT"

	s := os.Getenv(webPortEnv)
	if s == "" {
		return defaultPortHTTP
	}

	v, err := strconv.ParseUint(s, 10, 16)
	if err == nil && v == 0 {
		err = errors.ErrOutOfRange
	}

	if err != nil {
		l.WarnContext(
			ctx,
			"invalid web port; using default",
			"env", webPortEnv,
			"val", s,
			slogutil.KeyError, err,
		)

		return defaultPortHTTP
	}

	return uint16(v)
}

// fatalOnError logs err and exits with a failure exit code if err is not nil.
// l must not be nil.
func fatalOnError(ctx context.Context, l *slog.Logger, err error) {
	if err != nil {
		l.ErrorContext(ctx, "fatal error", slogutil.KeyError, err)

		os.Exit(osutil.ExitCodeFailure)
	}
}

// run configures and starts AdGuard Home.  base and sigHdlr must not be nil.
// glTokenFileRoot must not be nil if opts.glinetMode is true.  clientBuildFS
// must not be nil if opts.localFrontend is false.
//
// TODO(e.burkov):  Make opts a pointer.
func run(
	ctx context.Context,
	baseLogger *slog.Logger,
	opts options,
	clientBuildFS fs.FS,
	glTokenFileRoot *os.Root,
	done chan struct{},
	sigHdlr *signalHandler,
	workDir string,
	confPath string,
	pidFilePath string,
	legacyNoEtcHosts bool,
) {
	aghtls.Init(ctx, baseLogger.With(slogutil.KeyPrefix, "aghtls"))

	isFirstRun := detectFirstRun(ctx, baseLogger, workDir, confPath)

	mw := &webMw{}
	mux := http.NewServeMux()
	httpReg := aghhttp.NewDefaultRegistrar(mux, mw.wrap)

	setupContext(ctx, baseLogger, opts, workDir, confPath, isFirstRun, legacyNoEtcHosts)

	hcEnabled := config.DNS.HostsFileEnabled || config.Clients.Sources.HostsFile
	hc, hcWatcher, err := newHostsContainer(ctx, baseLogger, hcEnabled)
	fatalOnError(ctx, baseLogger, err)

	sigHdlr.addHostsContainer(hc, hcWatcher)

	err = configureOS(ctx, baseLogger, config)
	fatalOnError(ctx, baseLogger, err)

	// Clients package uses filtering package's static data
	// (filtering.BlockedSvcKnown()), so we have to initialize filtering static
	// data first, but also to avoid relying on automatic Go init() function.
	filtering.InitModule(ctx, baseLogger)

	confModifier := newDefaultConfigModifier(
		config,
		baseLogger.With(slogutil.KeyPrefix, "config_modifier"),
		workDir,
		confPath,
	)

	err = initContextClients(ctx, baseLogger, sigHdlr, confModifier, httpReg, workDir, hc)
	fatalOnError(ctx, baseLogger, err)

	tlsMgr, err := newTLSManager(ctx, baseLogger, sigHdlr, confModifier)
	fatalOnError(ctx, baseLogger, err)

	err = setupBindOpts(opts)
	fatalOnError(ctx, baseLogger, err)

	httpCli := httpClient(tlsMgr)

	upd, isCustomURL := initUpdate(
		ctx,
		baseLogger,
		opts,
		hc,
		tlsMgr,
		httpCli,
		isFirstRun,
		workDir,
		confPath,
	)

	dataDirPath := filepath.Join(workDir, dataDir)
	err = os.MkdirAll(dataDirPath, aghos.DefaultPermDir)
	fatalOnError(
		ctx,
		baseLogger,
		errors.Annotate(err, "creating dns data dir at %q: %w", dataDirPath),
	)

	auth, err := initUsers(ctx, baseLogger, workDir, opts.glinetMode, glTokenFileRoot)
	fatalOnError(ctx, baseLogger, err)

	confModifier.setAuth(auth)

	conf := &webConfig{
		clientBuildFS:  clientBuildFS,
		updater:        upd,
		opts:           opts,
		baseLogger:     baseLogger,
		tlsManager:     tlsMgr,
		auth:           auth,
		mux:            mux,
		hostsContainer: hc,
		configModifier: confModifier,
		httpReg:        httpReg,
		workDir:        workDir,
		confPath:       confPath,
		pidFilePath:    pidFilePath,
		isCustomUpdURL: isCustomURL,
		isFirstRun:     isFirstRun,
	}

	web, err := newWeb(ctx, conf)
	fatalOnError(ctx, baseLogger, err)

	mw.set(web)

	sigHdlr.addWeb(web)

	statsDir, querylogDir, err := checkStatsAndQuerylogDirs(config, workDir)
	fatalOnError(ctx, baseLogger, err)

	if !isFirstRun {
		fltConf, fltErr := setupDNSFilteringConf(
			ctx,
			baseLogger,
			config.Filtering,
			httpCli,
			confModifier,
			httpReg,
			workDir,
			hc,
		)
		fatalOnError(ctx, baseLogger, fltErr)

		runDNSServer(
			ctx,
			baseLogger,
			fltConf,
			tlsMgr,
			confModifier,
			statsDir,
			querylogDir,
			httpReg,
			hc,
		)

		doHSrv := newDoHServer(&doHServerConfig{
			handler: globalContext.dnsServer,
			logger:  web.baseLogger.With(slogutil.KeyPrefix, "doh_server"),
			routes:  config.HTTPConfig.DoH.Routes,
		})
		web.setDoHServer(doHSrv)
	}

	if !opts.noPermCheck {
		checkPermissions(ctx, baseLogger, workDir, confPath, dataDirPath, statsDir, querylogDir)
	}

	web.start(ctx)

	// Wait for other goroutines to complete their job.
	<-done
}

// runDNSServer initializes and starts DNS and DHCP servers if this is not the
// first run.  l, fltConf, tlsMgr, confModifier, and httpReg must not be nil.
func runDNSServer(
	ctx context.Context,
	l *slog.Logger,
	fltConf *filtering.Config,
	tlsMgr aghtls.Manager,
	confModifier *defaultConfigModifier,
	statsDir string,
	querylogDir string,
	httpReg *aghhttp.DefaultRegistrar,
	hc *aghnet.HostsContainer,
) {
	err := initDNS(ctx, l, fltConf, tlsMgr, confModifier, httpReg, statsDir, querylogDir, hc)
	fatalOnError(ctx, l, err)

	go func() {
		startErr := startDNSServer(ctx)
		if startErr != nil {
			closeDNSServer(ctx, l)
			fatalOnError(ctx, l, startErr)
		}
	}()

	if globalContext.dhcpServer != nil {
		err = globalContext.dhcpServer.Start(ctx)
		if err != nil {
			l.ErrorContext(ctx, "starting dhcp server", slogutil.KeyError, err)
		}
	}
}

// newTLSManager initializes TLS manager.  baseLogger, sigHdlr, and confModifier
// must not be nil.
func newTLSManager(
	ctx context.Context,
	baseLogger *slog.Logger,
	sigHdlr *signalHandler,
	confModifier *defaultConfigModifier,
) (tlsMgr aghtls.Manager, err error) {
	tlsMgrLogger := baseLogger.With(slogutil.KeyPrefix, "tls_manager")

	var watcher aghos.FSWatcher
	watcher, err = aghos.NewOSWatcher(&aghos.OSWatcherConfig{
		Logger: tlsMgrLogger.With(slogutil.KeyPrefix, "cert_watcher"),
	})
	if err != nil {
		tlsMgrLogger.ErrorContext(ctx, "initializing watcher", slogutil.KeyError, err)
		watcher = aghos.EmptyFSWatcher{}
	}

	tlsMgr, err = aghtls.NewDefaultManager(ctx, &aghtls.DefaultManagerConfig{
		ExtendedTLSConfig: config.TLS.ToInternal(),
		ServePlainDNS:     config.DNS.ServePlainDNS,
		Logger:            baseLogger.With(slogutil.KeyPrefix, "aghtls_manager"),
		Watcher:           watcher,
	})
	if err != nil {
		tlsMgrLogger.ErrorContext(ctx, "initializing", slogutil.KeyError, err)
		confModifier.Apply(ctx)
	}

	err = tlsMgr.Start(ctx)
	if err != nil {
		confModifier.Apply(ctx)

		return nil, fmt.Errorf("starting tls manager: %w", err)
	}

	sigHdlr.addTLSManager(tlsMgr)
	confModifier.setTLSManager(tlsMgr)

	return tlsMgr, nil
}

// initUpdate configures and runs update of this application.  logger, tlsMgr,
// and httpCli must not be nil.
func initUpdate(
	ctx context.Context,
	baseLogger *slog.Logger,
	opts options,
	hc *aghnet.HostsContainer,
	tlsMgr aghtls.Manager,
	httpCli *http.Client,
	isFirstRun bool,
	workDir string,
	confPath string,
) (upd *updater.Updater, isCustomURL bool) {
	execPath, err := os.Executable()
	fatalOnError(ctx, baseLogger, errors.Annotate(err, "getting executable path: %w"))

	updLogger := baseLogger.With(slogutil.KeyPrefix, "updater")
	upd, isCustomURL = newUpdater(
		ctx,
		updLogger,
		httpCli,
		workDir,
		confPath,
		execPath,
		config.UnsafeUseCustomUpdateIndexURL,
	)

	// TODO(e.burkov): This could be made earlier, probably as the option's
	// effect.
	cmdlineUpdate(ctx, baseLogger, opts, hc, upd, tlsMgr, isFirstRun)

	if !isFirstRun {
		// Save the updated config.
		err = config.write(ctx, baseLogger, nil, nil, workDir, confPath)
		fatalOnError(ctx, baseLogger, err)

		if config.HTTPConfig.Pprof.Enabled {
			startPprof(baseLogger, config.HTTPConfig.Pprof.Port)
		}
	}

	return upd, isCustomURL
}

// newUpdater creates a new AdGuard Home updater.  l and httpCli must not be
// nil.  workDir, confPath, and execPath must not be empty.  isCustomURL is
// true if the user has specified a custom version announcement URL.
func newUpdater(
	ctx context.Context,
	l *slog.Logger,
	httpCli *http.Client,
	workDir string,
	confPath string,
	execPath string,
	unsafeUseCustomUpdateIndexURL bool,
) (upd *updater.Updater, isCustomURL bool) {
	// envName is the name of the environment variable that can be used to
	// override the default version check URL.
	const envName = "ADGUARD_HOME_TEST_UPDATE_VERSION_URL"

	customURLStr := os.Getenv(envName)

	var versionURL *url.URL
	switch {
	case version.Channel() == version.ChannelRelease:
		// Only enable custom version URL for development builds.
		l.DebugContext(ctx, "custom version url is disabled for release builds")
	case !unsafeUseCustomUpdateIndexURL:
		l.DebugContext(ctx, "custom version url is disabled in config")
	default:
		versionURL, _ = url.Parse(customURLStr)
	}

	err := urlutil.ValidateHTTPURL(versionURL)
	if isCustomURL = err == nil; !isCustomURL {
		l.DebugContext(ctx, "parsing custom version url", slogutil.KeyError, err)

		versionURL = updater.DefaultVersionURL()
	}

	l.DebugContext(ctx, "creating updater", "config_path", confPath)

	return updater.NewUpdater(&updater.Config{
		Client:             httpCli,
		Logger:             l,
		CommandConstructor: executil.SystemCommandConstructor{},
		Version:            version.Version(),
		Channel:            version.Channel(),
		GOARCH:             runtime.GOARCH,
		GOOS:               runtime.GOOS,
		GOARM:              version.GOARM(),
		GOMIPS:             version.GOMIPS(),
		WorkDir:            workDir,
		ConfName:           confPath,
		ExecPath:           execPath,
		VersionCheckURL:    versionURL,
	}), isCustomURL
}

// checkPermissions checks and migrates permissions of the files and directories
// used by AdGuard Home, if needed.
func checkPermissions(
	ctx context.Context,
	baseLogger *slog.Logger,
	workDir string,
	confPath string,
	dataDirPath string,
	statsDir string,
	querylogDir string,
) {
	l := baseLogger.With(slogutil.KeyPrefix, "permcheck")

	if permcheck.NeedsMigration(ctx, l, workDir, confPath) {
		permcheck.Migrate(ctx, l, workDir, dataDirPath, statsDir, querylogDir, confPath)
	}

	permcheck.Check(ctx, l, workDir, dataDirPath, statsDir, querylogDir, confPath)
}

// initUsers initializes authentication module and clears the [config.Users]
// field.  baseLogger must not be nil.  glTokenRoot must not be nil if isGLiNet
// is true.
func initUsers(
	ctx context.Context,
	baseLogger *slog.Logger,
	workDir string,
	isGLiNet bool,
	glTokenRoot *os.Root,
) (auth *auth, err error) {
	var rateLimiter loginRateLimiter
	if config.AuthAttempts > 0 && config.AuthBlockMin > 0 {
		blockDur := time.Duration(config.AuthBlockMin) * time.Minute
		rateLimiter = newAuthRateLimiter(blockDur, config.AuthAttempts)
	} else {
		baseLogger.WarnContext(ctx, "authratelimiter is disabled")
		rateLimiter = emptyRateLimiter{}
	}

	dataDirPath := filepath.Join(workDir, dataDir)
	auth, err = newAuth(ctx, &authConfig{
		baseLogger:      baseLogger,
		rateLimiter:     rateLimiter,
		trustedProxies:  netutil.SliceSubnetSet(netutil.UnembedPrefixes(config.DNS.TrustedProxies)),
		dbFilename:      filepath.Join(dataDirPath, sessionsDBName),
		users:           config.Users.ToInternal(),
		sessionTTL:      time.Duration(config.HTTPConfig.SessionTTL),
		isGLiNet:        isGLiNet,
		gliNetTokenRoot: glTokenRoot,
	})
	if err != nil {
		return nil, fmt.Errorf("initializing auth module: %w", err)
	}

	config.Users = nil

	return auth, nil
}

func (c *configuration) anonymizer() (ipmut *aghnet.IPMut) {
	var anonFunc aghnet.IPMutFunc
	if c.DNS.AnonymizeClientIP {
		anonFunc = querylog.AnonymizeIP
	}

	return aghnet.NewIPMut(anonFunc)
}

// permCheckHelp is printed when binding to privileged ports is not permitted.
const permCheckHelp = `Permission check failed.

AdGuard Home is not allowed to bind to privileged ports (for instance, port 53).
Please note that this is crucial for a server to be able to use privileged ports.

You have two options:
1. Run AdGuard Home with root privileges.
2. On Linux you can grant the CAP_NET_BIND_SERVICE capability:
https://github.com/AdguardTeam/AdGuardHome/wiki/Getting-Started#running-without-superuser`

// checkNetworkPermissions checks if the current user permissions are enough to
// use the required networking functionality.  l must not be nil.
func checkNetworkPermissions(ctx context.Context, l *slog.Logger) {
	l.InfoContext(ctx, "checking if adguard home has the necessary permissions")

	if ok, err := aghnet.CanBindPrivilegedPorts(ctx, l); !ok || err != nil {
		l.ErrorContext(
			ctx,
			"this is the first launch of adguard home; you must run it as administrator.",
		)

		os.Exit(osutil.ExitCodeFailure)
	}

	// We should check if AdGuard Home is able to bind to port 53
	err := aghnet.CheckPort("tcp", netip.AddrPortFrom(netutil.IPv4Localhost(), defaultPortDNS))
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			slogutil.PrintLines(ctx, l, slog.LevelError, "", permCheckHelp)

			os.Exit(osutil.ExitCodeFailure)
		}

		l.ErrorContext(
			ctx,
			"failed to bind to port 53; binding to port 53 is required for a dns server",
			slogutil.KeyError, err,
		)
	}

	l.InfoContext(ctx, "adguard home can bind to port 53")
}

// writePIDFile writes the PID of the current process to the file at fn.  l
// must not be nil.
func writePIDFile(ctx context.Context, l *slog.Logger, fn string) (ok bool) {
	data := fmt.Sprintf("%d", os.Getpid())
	err := os.WriteFile(fn, []byte(data), 0o644)
	if err != nil {
		l.ErrorContext(ctx, "writing pid file", "path", fn, slogutil.KeyError, err)

		return false
	}

	return true
}

// initConfigFilename returns the configuration file path.  If a path is
// provided via command-line argument, it is used; otherwise a default within
// workDir is returned.  l must not be nil.
func initConfigFilename(
	ctx context.Context,
	l *slog.Logger,
	opts options,
	workDir string,
) (confPath string) {
	confPath = opts.confFilename
	if confPath != "" {
		l.DebugContext(ctx, "config path overridden from cmdline", "path", confPath)

		return confPath
	}

	confPath = filepath.Join(workDir, "AdGuardHome.yaml")

	return confPath
}

// initWorkingDir returns the working directory path.  If no command-line
// argument is provided, it uses the executable's directory.
func initWorkingDir(opts options) (workDir string, err error) {
	if opts.workDir != "" {
		workDir = opts.workDir
	} else {
		var execPath string
		execPath, err = os.Executable()
		if err != nil {
			// Don't wrap the error, because it's informative enough as is.
			return "", err
		}

		workDir = filepath.Dir(execPath)
	}

	workDir, err = filepath.EvalSymlinks(workDir)
	if err != nil {
		// Don't wrap the error, because it's informative enough as is.
		return "", err
	}

	return workDir, nil
}

// cleanup stops and resets all the modules.  l must not be nil.
//
// TODO(m.kazantsev):  Consider making it a method of [signalHandler].
func cleanup(ctx context.Context, l *slog.Logger, hc *aghnet.HostsContainer) {
	l.InfoContext(ctx, "stopping adguard home")

	err := stopDNSServer(ctx, l)
	if err != nil {
		l.ErrorContext(ctx, "stopping dns server", slogutil.KeyError, err)
	}

	if globalContext.dhcpServer != nil {
		err = globalContext.dhcpServer.Stop()
		if err != nil {
			l.ErrorContext(ctx, "stopping dhcp server", slogutil.KeyError, err)
		}
	}

	if hc != nil {
		if err = hc.Close(); err != nil {
			l.ErrorContext(ctx, "closing hosts container", slogutil.KeyError, err)
		}
	}
}

// cleanupAlways is called on application exit.  l must not be nil.
func cleanupAlways(ctx context.Context, l *slog.Logger, pidFilePath string) {
	if pidFilePath != "" {
		err := os.Remove(pidFilePath)
		if err != nil {
			l.ErrorContext(ctx, "removing pid file", slogutil.KeyError, err)
		}
	}

	l.InfoContext(ctx, "stopped")
}

func exitWithError() {
	os.Exit(64)
}

// loadCmdLineOpts reads command line arguments and initializes configuration
// from them.  If there is an error or an effect, loadCmdLineOpts processes them
// and exits.
//
// TODO(m.kazantsev):  Consider refactoring the logs so that it resembles
// AdGuard DNS CLI.
func loadCmdLineOpts(args []string) (opts options) {
	opts, eff, err := parseCmdOpts(args[0], args[1:])
	if err != nil {
		log.Printf("error: %s\n", err)
		printHelp(args[0])

		exitWithError()
	}

	if eff != nil {
		err = eff()
		if err != nil {
			log.Printf("error: %s\n", err)

			exitWithError()
		}

		os.Exit(osutil.ExitCodeSuccess)
	}

	return opts
}

// printWebAddrs prints addresses built from proto, addr, and an appropriate
// port.  At least one address is printed with the value of port.  l must not be
// nil.  Output example:
//
//	2026/04/08 14:01:43.794575 56031#1 [info] serving url=http://127.0.0.1:3000
func printWebAddrs(ctx context.Context, l *slog.Logger, proto, addr string, port uint16) {
	u := &url.URL{
		Scheme: proto,
		Host:   netutil.JoinHostPort(addr, port),
	}

	l.InfoContext(ctx, "serving", "url", u.String())
}

// printHTTPAddresses prints the IP addresses which user can use to access the
// admin interface over HTTP.  l must not be nil.
func printHTTPAddresses(ctx context.Context, l *slog.Logger) {
	port := config.HTTPConfig.Address.Port()

	printWebInterfaces(ctx, l, urlutil.SchemeHTTP, port)
}

// printHTTPSAddresses prints the IP addresses which user can use to access the
// admin interface over HTTPS.  l and extTLSConf must not be nil.
func printHTTPSAddresses(ctx context.Context, l *slog.Logger, extTLSConf *aghtls.ExtendedTLSConfig) {
	port := extTLSConf.PortHTTPS

	if extTLSConf.ServerName != "" {
		printWebAddrs(ctx, l, urlutil.SchemeHTTPS, extTLSConf.ServerName, extTLSConf.PortHTTPS)

		return
	}

	printWebInterfaces(ctx, l, urlutil.SchemeHTTPS, port)
}

// printWebInterfaces prints the web interface addresses for the given proto and
// port.  proto must be either [urlutil.SchemeHTTPS] or [urlutil.SchemeHTTP].
// l must not be nil.
func printWebInterfaces(ctx context.Context, l *slog.Logger, proto string, port uint16) {
	bindHost := config.HTTPConfig.Address.Addr()
	if !bindHost.IsUnspecified() {
		printWebAddrs(ctx, l, proto, bindHost.String(), port)

		return
	}

	ifaces, err := aghnet.GetValidNetInterfacesForWeb()
	if err != nil {
		l.ErrorContext(ctx, "web: getting iface ips", slogutil.KeyError, err)
		// That's weird, but we'll ignore it.
		//
		// TODO(e.burkov): Find out when it happens.
		printWebAddrs(ctx, l, proto, bindHost.String(), port)

		return
	}

	for _, iface := range ifaces {
		for _, addr := range iface.Addresses {
			printWebAddrs(ctx, l, proto, addr.String(), port)
		}
	}
}

// detectFirstRun returns true if this is the first run of AdGuard Home.  l must
// not be nil.
func detectFirstRun(ctx context.Context, l *slog.Logger, workDir, confPath string) (ok bool) {
	if !filepath.IsAbs(confPath) {
		confPath = filepath.Join(workDir, confPath)
	}

	_, err := os.Stat(confPath)
	if err == nil {
		return false
	} else if errors.Is(err, os.ErrNotExist) {
		return true
	}

	l.ErrorContext(ctx, "failed to detect first run; considering first run", slogutil.KeyError, err)

	return true
}

// jsonError is a generic JSON error response.
//
// TODO(a.garipov): Merge together with the implementations in [dhcpd] and other
// packages after refactoring the web handler registering.
type jsonError struct {
	// Message is the error message, an opaque string.
	Message string `json:"message"`
}

// cmdlineUpdate updates current application and exits.  l, upd, and tlsMgr must
// not be nil.
func cmdlineUpdate(
	ctx context.Context,
	l *slog.Logger,
	opts options,
	hc *aghnet.HostsContainer,
	upd *updater.Updater,
	tlsMgr aghtls.Manager,
	isFirstRun bool,
) {
	if !opts.performUpdate {
		return
	}

	// Initialize the DNS server to use the internal resolver which the updater
	// needs to be able to resolve the update source hostname.
	//
	// TODO(e.burkov):  We could probably initialize the internal resolver
	// separately.
	err := initDNSServer(
		ctx,
		dnsforward.DNSCreateParams{
			Logger:      l,
			TLSManager:  tlsMgr,
			PrivateNets: parseSubnetSet(config.DNS.PrivateNets),
			EtcHosts:    hc,
		},
		nil,
		agh.EmptyConfigModifier{},
	)
	fatalOnError(ctx, l, err)

	l.InfoContext(ctx, "performing update via cli")

	info, err := upd.VersionInfo(ctx, true)
	if err != nil {
		l.ErrorContext(ctx, "getting version info", slogutil.KeyError, err)

		os.Exit(osutil.ExitCodeFailure)
	}

	if info.NewVersion == version.Version() {
		l.InfoContext(ctx, "no updates available")

		os.Exit(osutil.ExitCodeSuccess)
	}

	err = upd.Update(ctx, isFirstRun)
	fatalOnError(ctx, l, err)

	err = restartService(ctx, l)
	if err != nil {
		l.DebugContext(ctx, "restarting service", slogutil.KeyError, err)
		l.InfoContext(ctx, "AdGuard Home was not installed as a service. "+
			"Please restart running instances of AdGuardHome manually.")
	}

	os.Exit(osutil.ExitCodeSuccess)
}
