package home

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/netip"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/AdguardTeam/AdGuardHome/internal/agh"
	"github.com/AdguardTeam/AdGuardHome/internal/aghalg"
	"github.com/AdguardTeam/AdGuardHome/internal/aghhttp"
	"github.com/AdguardTeam/AdGuardHome/internal/aghnet"
	"github.com/AdguardTeam/AdGuardHome/internal/aghtls"
	"github.com/AdguardTeam/AdGuardHome/internal/configmgr"
	"github.com/AdguardTeam/AdGuardHome/internal/updater"
	"github.com/AdguardTeam/golibs/errors"
	"github.com/AdguardTeam/golibs/logutil/slogutil"
	"github.com/AdguardTeam/golibs/netutil"
	"github.com/AdguardTeam/golibs/netutil/httputil"
	"github.com/AdguardTeam/golibs/osutil"
	"github.com/AdguardTeam/golibs/osutil/executil"
	"github.com/AdguardTeam/golibs/service"
	"github.com/NYTimes/gziphandler"
	"github.com/quic-go/quic-go/http3"
)

// TODO(a.garipov): Make configurable.
const (
	// readTimeout is the maximum duration for reading the entire request,
	// including the body.
	readTimeout = 60 * time.Second
	// readHdrTimeout is the amount of time allowed to read request headers.
	readHdrTimeout = 60 * time.Second
	// writeTimeout is the maximum duration before timing out writes of the
	// response.
	writeTimeout = 5 * time.Minute
)

// unit is a convenience alias for an empty struct.
type unit = struct{}

// webAPIConfig is a configuration structure for webAPI.
type webAPIConfig struct {
	// auth stores web user information and handles authentication.  It must not
	// be nil.
	auth *auth

	// baseLogger is used to create loggers for other entities.  It must not be
	// nil.
	baseLogger *slog.Logger

	// hostsContainer is used for DNS initialization on updates.
	hostsContainer *aghnet.HostsContainer

	// logger is a slog logger used in webAPI. It must not be nil.
	logger *slog.Logger

	// mux is the default *http.ServeMux, the same as [globalContext.mux].  It
	// must not be nil.
	mux *http.ServeMux

	// updater is used for updating AdGuard home.  It must not be nil.
	updater *updater.Updater

	// clientFS is used to initialize file server.  It must not be nil.
	clientFS fs.FS

	// cmdCons is used to run external commands.  It must not be nil.
	cmdCons executil.CommandConstructor

	// confModifier is used to update the global configuration.
	confModifier agh.ConfigModifier

	// httpReg registers HTTP handlers.  It must not be nil.
	httpReg aghhttp.Registrar

	// tlsManager contains the current configuration and state of TLS
	// encryption.  It must not be nil.
	tlsManager aghtls.Manager

	// bindAddr is the binding address with port for plain HTTP web interface.
	bindAddr netip.AddrPort

	// workDir is the base working directory.
	workDir string

	// confPath is the configuration file path.
	confPath string

	// pidFilePath is a path to a PID file.
	pidFilePath string

	// httpReadTimeout is an option to pass to http.Server for setting an
	// appropriate field.
	httpReadTimeout time.Duration

	// httpReadHeaderTimeout is an option to pass to http.Server for setting an
	// appropriate field.
	httpReadHeaderTimeout time.Duration

	// httpWriteTimeout is an option to pass to http.Server for setting an
	// appropriate field.
	httpWriteTimeout time.Duration

	// maxHeaderBytes is the limit for HTTP headers size.
	maxHeaderBytes int

	// disableUpdate, if true, tells AdGuard Home to not check for updates.
	disableUpdate bool

	// isFirstRun, if true, tells AdGuard Home to register install handlers.
	isFirstRun bool

	// runningAsService flag is set to true when options are passed from the
	// service runner.
	runningAsService bool

	// serveHTTP3, if true, tells AdGuard Home to start HTTP3 server.
	serveHTTP3 bool
}

// httpsServer contains the data for the HTTPS server.
type httpsServer struct {
	// logger is used for logging the operation of the server.  It must not be
	// nil.
	logger *slog.Logger

	// server is the pre-HTTP/3 HTTPS server.
	server *http.Server

	// server3 is the HTTP/3 HTTPS server.  If it is not nil,
	// [httpsServer.server] must also be non-nil.
	server3 *http3.Server

	// mu protects enabled, and shutdown.  It must not be nil.
	mu *sync.Mutex

	// reconfigured wakes the TLS server loop waiting in [waitForTLSReady]
	// whenever enabled or shutdown changes.
	reconfigured chan unit

	// shutdown is true when this httpsServer is shutting down.
	shutdown bool

	// enabled is true when this httpsServer is ready to use.
	enabled bool
}

// notifyReconfigured notifies the loop waiting in [waitForTLSReady].
func (srv *httpsServer) notifyReconfigured(ctx context.Context) {
	select {
	case srv.reconfigured <- unit{}:
	default:
		srv.logger.WarnContext(ctx, "reconfigured channel is full")
	}
}

// inShutdown reports whether the server is in shutdown process.
func (srv *httpsServer) inShutdown() (ok bool) {
	srv.mu.Lock()
	defer srv.mu.Unlock()

	return srv.shutdown
}

// waitForTLSReady blocks until the server is enabled or a shutdown signal is
// received.  Returns true when server is ready.  Must be run with one goroutine
// only.
func (srv *httpsServer) waitForTLSReady() (ok bool) {
	for {
		// Wait until necessary data is supplied or a shutdown is requested.
		<-srv.reconfigured

		srv.mu.Lock()

		switch {
		case srv.shutdown:
			srv.mu.Unlock()

			return false
		case srv.enabled:
			srv.mu.Unlock()

			return true
		default:
			srv.mu.Unlock()
		}
	}
}

// webAPI is the web UI and API server.
type webAPI struct {
	auth           *auth
	baseLogger     *slog.Logger
	hostsContainer *aghnet.HostsContainer
	logger         *slog.Logger
	mux            *http.ServeMux
	updater        *updater.Updater

	// conf is the configuration used to create this webAPI.
	//
	// TODO(a.garipov):  Move the HTTP fields somewhere else and remove
	// completely.
	conf *webAPIConfig

	// httpsServer is the server that handles HTTPS traffic.  It must not be
	// nil.
	httpsServer *httpsServer

	// TODO(a.garipov): Refactor all these servers.
	httpServer *http.Server

	// isFirstRun defines if current run is the first run.  It is an atomic bool
	// for a best-effort solution for concurrency issues during the
	// installation.  It must not be nil.
	isFirstRun *atomic.Bool

	cmdCons      executil.CommandConstructor
	confModifier agh.ConfigModifier
	httpReg      aghhttp.Registrar
	tlsManager   aghtls.Manager

	// dohSrv is the DNS-over-HTTPS server, the routes of which are served by
	// the handlers returned by [webAPI.wrapMux] in front of the authentication
	// middleware.
	//
	// TODO(d.kolyshev): Remove after DoH is served on a separate address.
	dohSrv atomic.Pointer[doHServer]

	confPath    string
	pidFilePath string
	workDir     string

	// startTime is the start time of the web API server in Unix milliseconds.
	startTime time.Time

	// defaultWebPort is the suggested default HTTP port for the install wizard.
	defaultWebPort uint16

	disableUpdate    bool
	runningAsService bool
	serveHTTP3       bool
}

// newWebAPI creates a new instance of the web UI and API server.  conf must be
// valid.
//
// TODO(a.garipov):  Return a proper error.
func newWebAPI(ctx context.Context, conf *webAPIConfig) (w *webAPI) {
	conf.logger.InfoContext(ctx, "initializing")

	w = &webAPI{
		auth:           conf.auth,
		baseLogger:     conf.baseLogger,
		hostsContainer: conf.hostsContainer,
		logger:         conf.logger,
		mux:            conf.mux,
		updater:        conf.updater,

		conf:       conf,
		isFirstRun: &atomic.Bool{},

		cmdCons:      conf.cmdCons,
		confModifier: conf.confModifier,
		httpReg:      conf.httpReg,
		tlsManager:   conf.tlsManager,

		confPath:    conf.confPath,
		pidFilePath: conf.pidFilePath,
		workDir:     conf.workDir,

		startTime: time.Now(),

		defaultWebPort: suggestedWebPort(ctx, conf.logger),

		disableUpdate:    conf.disableUpdate,
		runningAsService: conf.runningAsService,
		serveHTTP3:       conf.serveHTTP3,
	}

	w.isFirstRun.Store(conf.isFirstRun)
	w.initHandlers(ctx, conf)

	w.httpsServer = &httpsServer{
		logger:       conf.baseLogger.With(slogutil.KeyPrefix, "https_server"),
		mu:           &sync.Mutex{},
		reconfigured: make(chan unit, 1),
	}

	return w
}

// initHandlers registers the necessary handlers in [web.mux] depending on the
// configuration.  c must not be nil and must be valid.
func (web *webAPI) initHandlers(ctx context.Context, c *webAPIConfig) {
	clientFS := http.FileServer(http.FS(c.clientFS))

	web.mux.Handle("/", httputil.Wrap(
		clientFS,
		httputil.MiddlewareFunc(web.postInstallHandler),
		httputil.MiddlewareFunc(gziphandler.GzipHandler),
	))

	if !c.isFirstRun {
		web.registerControlHandlers()

		return
	}

	web.logger.InfoContext(
		ctx,
		"This is the first launch of AdGuard Home, redirecting everything to /install.html",
	)

	web.mux.Handle("/install.html", web.preInstallHandler(clientFS))
	web.registerInstallHandlers()
}

// tlsConfigChanged updates the TLS configuration and restarts the HTTPS server
// if necessary.
func (web *webAPI) tlsConfigChanged(ctx context.Context) {
	defer slogutil.RecoverAndExit(ctx, web.logger, osutil.ExitCodeFailure)

	web.logger.DebugContext(ctx, "applying new tls configuration")

	extTLSConf := web.tlsManager.ExtendedTLSConfig()
	tlsConf := web.tlsManager.TLSConfig()

	enabled := tlsConf != nil &&
		extTLSConf.Enabled &&
		extTLSConf.PortHTTPS != 0 &&
		len(extTLSConf.PrivateKeyData) != 0 &&
		len(extTLSConf.CertificateChainData) != 0

	// TODO(d.kolyshev):  Consider protecting server with mu.
	if web.httpsServer.server != nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, shutdownTimeout)
		shutdownSrv(ctx, web.logger, web.httpsServer.server)
		shutdownSrv3(ctx, web.logger, web.httpsServer.server3)

		cancel()
	}

	func() {
		web.httpsServer.mu.Lock()
		defer web.httpsServer.mu.Unlock()

		web.httpsServer.enabled = enabled
	}()

	web.httpsServer.notifyReconfigured(ctx)
}

// loggerKeyServer is the key used by [webAPI] to identify servers.
const loggerKeyServer = "server"

// start starts serving HTTP requests.
func (web *webAPI) start(ctx context.Context) {
	defer slogutil.RecoverAndExit(ctx, web.logger, osutil.ExitCodeFailure)

	web.logger.InfoContext(ctx, "AdGuard Home is available at the following addresses:")

	go func() {
		// Apply the initial TLS configuration.  The background context is used
		// because tlsConfigChanged wraps context with timeout on its own and shuts
		// down the server, which handles current request.
		web.tlsConfigChanged(context.Background())

		// For https, we have a separate goroutine loop.
		web.tlsServerLoop(ctx)
	}()

	// This loop is used as an ability to change listening host and/or port.
	for !web.httpsServer.inShutdown() {
		printHTTPAddresses(ctx, web.logger)
		errs := make(chan error, 2)

		logger := web.baseLogger.With(loggerKeyServer, "plain")
		hdlr := web.wrapMux(logger)

		// Enable unencrypted HTTP/2, e.g. for proxies.
		protocols := &http.Protocols{}
		protocols.SetUnencryptedHTTP2(true)
		protocols.SetHTTP1(true)

		// Create a new instance, because the Web is not usable after Shutdown.
		web.httpServer = &http.Server{
			Addr:              web.conf.bindAddr.String(),
			Handler:           hdlr,
			ReadTimeout:       web.conf.httpReadTimeout,
			ReadHeaderTimeout: web.conf.httpReadHeaderTimeout,
			WriteTimeout:      web.conf.httpWriteTimeout,
			MaxHeaderBytes:    web.conf.maxHeaderBytes,
			ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelError),
			Protocols:         protocols,
		}
		go func() {
			defer slogutil.RecoverAndLog(ctx, logger)

			logger.InfoContext(ctx, "starting plain server", "addr", web.httpServer.Addr)

			errs <- web.httpServer.ListenAndServe()
		}()

		err := <-errs
		if !errors.Is(err, http.ErrServerClosed) {
			cleanupAlways(ctx, logger, web.pidFilePath)

			panic(err)
		}

		// We use ErrServerClosed as a sign that we need to rebind on a new
		// address, so go back to the start of the loop.
	}
}

// setDoHServer sets the DoH server, the routes of which are served by the
// handlers returned by [webAPI.wrapMux], including the ones created before this
// call.
func (web *webAPI) setDoHServer(srv *doHServer) {
	web.dohSrv.Store(srv)
}

// wrapMux wraps mux with common middlewares.  l must not be nil.
func (web *webAPI) wrapMux(l *slog.Logger) (h http.Handler) {
	h = httputil.Wrap(
		web.mux,
		httputil.MiddlewareFunc(limitRequestBody),
		httputil.MiddlewareFunc(noCacheHeaders),
	)

	// TODO(a.garipov):  Remove other logs like this in other code.
	logMw := httputil.NewLogMiddleware(l, slog.LevelDebug)
	h = logMw.Wrap(h)

	h = web.auth.middleware().Wrap(h)

	// TODO(d.kolyshev):  Remove after DoH is served on a separate address.
	h = web.wrapDoHRoutes(h)

	return h
}

// wrapDoHRoutes returns a handler that serves the DoH routes in front of the
// authentication middleware as soon as the DoH server is set via
// [webAPI.setDoHServer], including for the handlers created before that, and
// passes all other requests to h.  h must not be nil.
func (web *webAPI) wrapDoHRoutes(h http.Handler) (wrapped http.Handler) {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		srv := web.dohSrv.Load()

		if srv != nil && srv.tryServe(w, r) {
			return
		}

		h.ServeHTTP(w, r)
	})
}

// close gracefully shuts down the HTTP servers.
func (web *webAPI) close(ctx context.Context) {
	web.logger.InfoContext(ctx, "stopping http server")

	func() {
		web.httpsServer.mu.Lock()
		defer web.httpsServer.mu.Unlock()

		web.httpsServer.shutdown = true
	}()

	web.httpsServer.notifyReconfigured(ctx)

	var cancel context.CancelFunc
	ctx, cancel = context.WithTimeout(ctx, shutdownTimeout)
	defer cancel()

	shutdownSrv(ctx, web.logger, web.httpsServer.server)
	shutdownSrv3(ctx, web.logger, web.httpsServer.server3)
	shutdownSrv(ctx, web.logger, web.httpServer)

	if web.auth != nil {
		web.auth.close(ctx)
	}

	web.logger.InfoContext(ctx, "stopped http server")
}

// tlsServerLoop implements retry logic for http server start.
func (web *webAPI) tlsServerLoop(ctx context.Context) {
	defer slogutil.RecoverAndExit(ctx, web.logger, osutil.ExitCodeFailure)

	for {
		shouldContinue := web.serveTLS(ctx)
		if !shouldContinue {
			return
		}
	}
}

// serveTLS initializes and starts the HTTPS server.  Returns true when next
// retry is necessary.
func (web *webAPI) serveTLS(ctx context.Context) (next bool) {
	if !web.httpsServer.waitForTLSReady() {
		return false
	}

	var portHTTPS uint16
	func() {
		config.RLock()
		defer config.RUnlock()

		portHTTPS = config.TLS.PortHTTPS
	}()

	addr := netip.AddrPortFrom(web.conf.bindAddr.Addr(), portHTTPS).String()
	logger := web.baseLogger.With(loggerKeyServer, "https")

	hdlr := web.wrapMux(logger)

	web.httpsServer.server = &http.Server{
		Addr:              addr,
		Handler:           hdlr,
		TLSConfig:         web.tlsManager.TLSConfig(),
		ReadTimeout:       web.conf.httpReadTimeout,
		ReadHeaderTimeout: web.conf.httpReadHeaderTimeout,
		WriteTimeout:      web.conf.httpWriteTimeout,
		MaxHeaderBytes:    web.conf.maxHeaderBytes,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}

	extTLSConf := web.tlsManager.ExtendedTLSConfig()
	printHTTPSAddresses(ctx, web.logger, extTLSConf)

	if web.serveHTTP3 {
		go web.mustStartHTTP3(ctx, addr)
	}

	logger.InfoContext(ctx, "starting https server")
	err := web.httpsServer.server.ListenAndServeTLS("", "")
	if !errors.Is(err, http.ErrServerClosed) {
		cleanupAlways(ctx, logger, web.pidFilePath)

		panic(fmt.Errorf("https: %w", err))
	}

	return true
}

// mustStartHTTP3 initializes and starts HTTP3 server.
func (web *webAPI) mustStartHTTP3(ctx context.Context, address string) {
	defer slogutil.RecoverAndExit(ctx, web.logger, osutil.ExitCodeFailure)

	logger := web.baseLogger.With(loggerKeyServer, "http3")
	hdlr := web.wrapMux(logger)

	web.httpsServer.server3 = &http3.Server{
		// TODO(a.garipov): See if there is a way to use the error log as
		// well as timeouts here.
		Addr:           address,
		TLSConfig:      web.tlsManager.TLSConfig(),
		Handler:        hdlr,
		MaxHeaderBytes: web.conf.maxHeaderBytes,
	}

	web.logger.DebugContext(ctx, "starting http/3 server")
	err := web.httpsServer.server3.ListenAndServe()
	if !errors.Is(err, http.ErrServerClosed) {
		cleanupAlways(ctx, logger, web.pidFilePath)

		panic(fmt.Errorf("http3: %w", err))
	}
}

// startPprof launches the debug and profiling server on the provided port.
// baseLogger must not be nil.
func startPprof(baseLogger *slog.Logger, port uint16) {
	addr := netip.AddrPortFrom(netutil.IPv4Localhost(), port)

	runtime.SetBlockProfileRate(1)
	runtime.SetMutexProfileFraction(1)

	mux := http.NewServeMux()
	httputil.RoutePprof(mux)

	ctx := context.Background()
	logger := baseLogger.With(slogutil.KeyPrefix, "pprof")

	go func() {
		defer slogutil.RecoverAndLog(ctx, logger)

		logger.InfoContext(ctx, "listening", "addr", addr)
		err := http.ListenAndServe(addr.String(), mux)
		if !errors.Is(err, http.ErrServerClosed) {
			logger.ErrorContext(ctx, "shutting down", slogutil.KeyError, err)
		}
	}()
}

// handleTLSStatus is the handler for the GET /control/tls/status HTTP API.
func (web *webAPI) handleTLSStatus(w http.ResponseWriter, r *http.Request) {
	tlsConf := web.tlsManager.ExtendedTLSConfig()

	data := &tlsConfig{
		tlsConfigSettings: *confToTLSSettings(tlsConf),
		ServePlainDNS:     aghalg.BoolToNullBool(tlsConf.ServePlainDNS),
		tlsConfigStatus:   tlsConfigStatusFromConf(&tlsConf.Status),
	}

	marshalTLS(r.Context(), web.logger, w, r, data)
}

// handleTLSValidate is the handler for the POST /control/tls/validate HTTP API.
func (web *webAPI) handleTLSValidate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	setts, err := unmarshalTLS(r)
	if err != nil {
		// errFmt does not follow error message guidelines because it is sent
		// directly to the frontend.
		const errFmt = "Failed to unmarshal TLS config: %s"

		aghhttp.ErrorAndLog(ctx, web.logger, r, w, http.StatusBadRequest, errFmt, err)

		return
	}

	extTLSConf := web.tlsManager.ExtendedTLSConfig()
	setPrivateFields(setts, extTLSConf)

	if err = web.validateTLSSettings(setts); err != nil {
		web.logger.InfoContext(ctx, "validating tls settings", slogutil.KeyError, err)

		aghhttp.ErrorAndLog(ctx, web.logger, r, w, http.StatusBadRequest, "%s", err)

		return
	}

	// Skip the error check, since we are only interested in the value of
	// status.WarningValidation.
	status := &aghtls.TLSConfigStatus{}
	_ = aghtls.LoadTLSConfig(
		ctx,
		web.logger,
		web.tlsManager,
		confFromTLSSettings(&setts.tlsConfigSettings, extTLSConf),
		status,
	)
	resp := &tlsConfig{
		tlsConfigSettingsExt: *setts,
		tlsConfigStatus:      tlsConfigStatusFromConf(status),
	}

	marshalTLS(ctx, web.logger, w, r, resp)
}

// validateTLSSettings returns error if the setts are not valid.  setts must not
// be nil.
func (web *webAPI) validateTLSSettings(setts *tlsConfigSettingsExt) (err error) {
	if !setts.Enabled {
		if setts.ServePlainDNS == aghalg.NBFalse {
			// TODO(a.garipov): Support full disabling of all DNS.
			return errors.Error("plain DNS is required in case encryption protocols are disabled")
		}

		return nil
	}

	var (
		tlsConf      *configmgr.TLSConfig
		webAPIAddr   netip.Addr
		webAPIPort   uint16
		plainDNSPort uint16
	)

	func() {
		config.Lock()
		defer config.Unlock()

		tlsConf = configmgr.NewTLSConfig(web.tlsManager.ExtendedTLSConfig())
		webAPIAddr = config.HTTPConfig.Address.Addr()
		webAPIPort = config.HTTPConfig.Address.Port()
		plainDNSPort = config.DNS.Port
	}()

	err = validatePorts(
		tcpPort(webAPIPort),
		tcpPort(setts.PortHTTPS),
		tcpPort(setts.PortDNSOverTLS),
		tcpPort(setts.PortDNSCrypt),
		udpPort(plainDNSPort),
		udpPort(setts.PortDNSOverQUIC),
		web.serveHTTP3,
	)
	if err != nil {
		// Don't wrap the error because it's informative enough as is.
		return err
	}

	// Don't wrap the error because it's informative enough as is.
	return checkPortAvailability(tlsConf, setts.tlsConfigSettings, webAPIAddr, web.serveHTTP3)
}

// bindingCheck represents a single network protocol binding check.
type bindingCheck struct {
	network  string
	proto    string
	currPort uint16
	newPort  uint16
}

// checkPortAvailability checks ports, which are available for use.  It checks
// the current configuration and, if needed, attempts to bind to the port.  The
// function returns human-readable error messages for the frontend.  This is
// best-effort check to prevent an "address already in use" error.  The checked
// ports are:
//
//   - [configmgr.TLSConfig.PortHTTPS] and [tlsConfigSettings.PortHTTPS] (TCP)
//   - [configmgr.TLSConfig.PortHTTPS] and [tlsConfigSettings.PortHTTPS] (UDP,
//     if HTTP/3 is enabled)
//   - [configmgr.TLSConfig.PortDNSOverTLS] and
//     [tlsConfigSettings.PortDNSOverTLS]
//   - [configmgr.TLSConfig.PortDNSOverQUIC] and
//     [tlsConfigSettings.PortDNSOverQUIC]
//
// currConf must not be nil.
//
// TODO(m.kazantsev):  Base the port check on the ports actually held by the
// DoH, DoT, and DoQ servers instead of comparing the current and the new
// settings.
func checkPortAvailability(
	currConf *configmgr.TLSConfig,
	newConf tlsConfigSettings,
	addr netip.Addr,
	useHTTP3 bool,
) (err error) {
	if !newConf.Enabled {
		return nil
	}

	needBindingCheck := []bindingCheck{{
		network:  "tcp",
		proto:    "HTTPS",
		currPort: currConf.PortHTTPS,
		newPort:  newConf.PortHTTPS,
	}, {
		network:  "tcp",
		proto:    "DNS-over-TLS",
		currPort: currConf.PortDNSOverTLS,
		newPort:  newConf.PortDNSOverTLS,
	}, {
		network:  "udp",
		proto:    "DNS-over-QUIC",
		currPort: currConf.PortDNSOverQUIC,
		newPort:  newConf.PortDNSOverQUIC,
	}}

	if useHTTP3 {
		needBindingCheck = append(needBindingCheck, bindingCheck{
			network:  "udp",
			proto:    "HTTPS",
			currPort: currConf.PortHTTPS,
			newPort:  newConf.PortHTTPS,
		})
	}

	enabledChanged := newConf.Enabled != currConf.Enabled

	var errs []error
	for _, v := range needBindingCheck {
		port := v.newPort

		if v.currPort == port && !enabledChanged {
			continue
		}

		addrPort := netip.AddrPortFrom(addr, port)
		err = aghnet.CheckPort(v.network, addrPort)
		if err != nil {
			errs = append(errs, fmt.Errorf("port %d for %s is not available", port, v.proto))
		}
	}

	return errors.Join(errs...)
}

// validatePorts validates the uniqueness of TCP and UDP ports for AdGuard Home
// DNS protocols.
func validatePorts(
	bindPort, dohPort, dotPort, dnscryptPort tcpPort,
	dnsPort, doqPort udpPort,
	serveHTTP3 bool,
) (err error) {
	tcpPorts := aghalg.UniqChecker[tcpPort]{}
	addPorts(
		tcpPorts,
		bindPort,
		tcpPort(dohPort),
		dotPort,
		dnscryptPort,
		tcpPort(dnsPort),
	)

	err = tcpPorts.Validate()
	if err != nil {
		return fmt.Errorf("validating tcp ports: %w", err)
	}

	udpPorts := aghalg.UniqChecker[udpPort]{}
	addPorts(udpPorts, dnsPort, doqPort, udpPort(dnscryptPort))

	if serveHTTP3 {
		addPorts(udpPorts, udpPort(dohPort))
	}

	err = udpPorts.Validate()
	if err != nil {
		return fmt.Errorf("validating udp ports: %w", err)
	}

	return nil
}

// handleTLSConfigure is the handler for the POST /control/tls/configure HTTP
// API.
//
// TODO(m.kazantsev):  Improve maintainability.
func (web *webAPI) handleTLSConfigure(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	req, err := unmarshalTLS(r)
	if err != nil {
		aghhttp.ErrorAndLog(
			ctx,
			web.logger,
			r,
			w,
			http.StatusBadRequest,
			"Failed to unmarshal TLS config: %s",
			err,
		)

		return
	}

	var restartHTTPS bool
	defer func() {
		if restartHTTPS {
			web.confModifier.Apply(ctx)
		}
	}()

	extTLSConf := web.tlsManager.ExtendedTLSConfig()
	setPrivateFields(req, extTLSConf)

	err = web.validateTLSSettings(req)
	if err != nil {
		aghhttp.ErrorAndLog(ctx, web.logger, r, w, http.StatusBadRequest, "%s", err)

		return
	}

	status := &aghtls.TLSConfigStatus{}
	conf := confFromTLSSettings(&req.tlsConfigSettings, extTLSConf)
	err = aghtls.LoadTLSConfig(ctx, web.logger, web.tlsManager, conf, status)
	if err != nil {
		resp := &tlsConfig{
			tlsConfigSettingsExt: *req,
			tlsConfigStatus:      tlsConfigStatusFromConf(status),
		}

		marshalTLS(ctx, web.logger, w, r, resp)

		return
	}

	newTLSConf := conf
	newTLSConf.Status = *status

	restartHTTPS, err = web.tlsManager.SetExtendedTLSConfig(ctx, req.ServePlainDNS, newTLSConf)
	if err != nil {
		aghhttp.ErrorAndLog(ctx, web.logger, r, w, http.StatusInternalServerError, "%s", err)

		return
	}

	setServePlainDNS(req)

	err = web.reconfigureDNSServer(ctx)
	if err != nil {
		web.logger.ErrorContext(ctx, "reconfiguring dns server", slogutil.KeyError, err)

		aghhttp.ErrorAndLog(ctx, web.logger, r, w, http.StatusInternalServerError, "%s", err)

		return
	}

	resp := &tlsConfig{
		tlsConfigSettingsExt: *req,
		tlsConfigStatus:      tlsConfigStatusFromConf(status),
	}

	web.writeTLSConfigureResponse(ctx, w, r, resp)

	defer func() {
		// The background context is used because the TLSConfigChanged wraps context
		// with timeout on its own and shuts down the server, which handles current
		// request.  It is also should be done in a separate goroutine due to the
		// same reason.
		if restartHTTPS {
			go web.tlsConfigChanged(context.Background())
		}
	}()
}

// setPrivateFields sets the settings that the frontend does not send directly
// to their current values from the given curr.  This keeps the HTTP API
// responses and the port checks consistent with the actual configuration.
// setts and curr must not be nil.
func setPrivateFields(setts *tlsConfigSettingsExt, curr *aghtls.ExtendedTLSConfig) {
	if setts.PrivateKeySaved {
		setts.PrivateKey = curr.PrivateKey
	}

	setts.PortDNSCrypt = curr.PortDNSCrypt
	setts.DNSCryptConfigFile = curr.DNSCryptConfigFile
}

// setServePlainDNS updates the ServePlainDNS field of [config.DNS].
func setServePlainDNS(req *tlsConfigSettingsExt) {
	if req.ServePlainDNS == aghalg.NBNull {
		return
	}

	func() {
		config.Lock()
		defer config.Unlock()

		config.DNS.ServePlainDNS = req.ServePlainDNS == aghalg.NBTrue
	}()
}

// writeTLSConfigureResponse writes the response for the POST
// /control/tls/configure HTTP API.  All arguments must not be nil.
func (web *webAPI) writeTLSConfigureResponse(
	ctx context.Context,
	w http.ResponseWriter,
	r *http.Request,
	resp *tlsConfig,
) {
	marshalTLS(ctx, web.logger, w, r, resp)

	rc := http.NewResponseController(w)
	err := rc.Flush()
	if err != nil {
		web.logger.ErrorContext(ctx, "flushing response", slogutil.KeyError, err)
	}
}

// reconfigureDNSServer reconfigures the DNS server.
func (web *webAPI) reconfigureDNSServer(ctx context.Context) (err error) {
	newConf, err := newServerConfig(
		&config.DNS,
		config.Clients.Sources,
		&config.HTTPConfig,
		web.tlsManager,
		web.httpReg,
		globalContext.clients.storage,
		web.confModifier,
	)
	if err != nil {
		return fmt.Errorf("generating forwarding dns server config: %w", err)
	}

	err = globalContext.dnsServer.Reconfigure(ctx, newConf)
	if err != nil {
		return fmt.Errorf("starting forwarding dns server: %w", err)
	}

	return nil
}

// marshalTLS encodes sensitive fields and writes data as JSON.  All arguments
// must not be nil.  data is modified in place.
func marshalTLS(
	ctx context.Context,
	logger *slog.Logger,
	w http.ResponseWriter,
	r *http.Request,
	data *tlsConfig,
) {
	if data.CertificateChain != "" {
		encoded := base64.StdEncoding.EncodeToString([]byte(data.CertificateChain))
		data.CertificateChain = encoded
	}

	if data.PrivateKey != "" {
		data.PrivateKeySaved = true
		data.PrivateKey = ""
	}

	aghhttp.WriteJSONResponseOK(ctx, logger, w, r, *data)
}

// unmarshalTLS handles base64-encoded certificates transparently.  r must not
// be nil.
func unmarshalTLS(r *http.Request) (data *tlsConfigSettingsExt, err error) {
	data = &tlsConfigSettingsExt{}

	err = json.NewDecoder(r.Body).Decode(&data)
	if err != nil {
		return data, fmt.Errorf("failed to parse new tls config json: %w", err)
	}

	if data == nil {
		return &tlsConfigSettingsExt{}, nil
	}

	if data.tlsConfigSettings.CertificateChain != "" {
		var cert []byte
		cert, err = base64.StdEncoding.DecodeString(data.tlsConfigSettings.CertificateChain)
		if err != nil {
			return data, fmt.Errorf("failed to base64-decode certificate chain: %w", err)
		}

		data.tlsConfigSettings.CertificateChain = string(cert)
		if data.tlsConfigSettings.CertificatePath != "" {
			return data, errors.Error("certificate data and file can't be set together")
		}
	}

	if data.tlsConfigSettings.PrivateKey == "" {
		return data, nil
	}

	key, err := base64.StdEncoding.DecodeString(data.tlsConfigSettings.PrivateKey)
	if err != nil {
		return data, fmt.Errorf("failed to base64-decode private key: %w", err)
	}

	data.tlsConfigSettings.PrivateKey = string(key)
	if data.tlsConfigSettings.PrivateKeyPath != "" {
		return data, errors.Error("private key data and file can't be set together")
	}

	return data, nil
}

// type check
var _ service.Shutdowner = (*webAPI)(nil)

// Shutdown implements the [service.Shutdowner] interface.  It gracefully shuts
// down the web API server.  It always returns nil error.
func (web *webAPI) Shutdown(ctx context.Context) (err error) {
	web.close(ctx)

	return nil
}
