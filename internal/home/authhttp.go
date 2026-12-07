package home

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/AdguardTeam/AdGuardHome/internal/aghhttp"
	"github.com/AdguardTeam/AdGuardHome/internal/aghuser"
	"github.com/AdguardTeam/golibs/errors"
	"github.com/AdguardTeam/golibs/httphdr"
	"github.com/AdguardTeam/golibs/logutil/slogutil"
	"github.com/AdguardTeam/golibs/netutil"
	"github.com/AdguardTeam/golibs/netutil/httputil"
	"github.com/AdguardTeam/golibs/timeutil"
	"github.com/AdguardTeam/golibs/validate"
)

// cookieTTL is the time-to-live of the session cookie.
const cookieTTL = 365 * timeutil.Day

// sessionCookieName is the name of the session cookie.
const sessionCookieName = "agh_session"

// loginJSON is the JSON structure for authentication.
type loginJSON struct {
	Name     string `json:"name"`
	Password string `json:"password"`
}

// realIPFromRequest extracts the real IP address of the client from an HTTP
// request using the known HTTP headers.
//
// NOTE:  It does not take trusted proxies into account.  Check that separately.
//
// TODO(a.garipov): Currently, this is basically a copy of a similar function in
// module dnsproxy.  This should really become a part of module golibs and be
// replaced both here and there.  Or be replaced in both places by
// a well-maintained third-party module.
//
// TODO(a.garipov): Support header Forwarded from RFC 7329.
func realIPFromRequest(r *http.Request) (ip netip.Addr, err error) {
	proxyHeaders := []string{
		httphdr.CFConnectingIP,
		httphdr.TrueClientIP,
		httphdr.XRealIP,
	}

	for _, h := range proxyHeaders {
		v := r.Header.Get(h)
		ip, err = netip.ParseAddr(v)
		if err == nil {
			return ip, nil
		}
	}

	// If none of the above yielded any results, get the leftmost IP address
	// from the X-Forwarded-For header.
	s := r.Header.Get(httphdr.XForwardedFor)
	ipStr, _, _ := strings.Cut(s, ",")
	ip, err = netip.ParseAddr(ipStr)
	if err == nil {
		return ip, nil
	}

	// When everything else fails, just return the remote address as understood
	// by the stdlib.
	ipStr, err = netutil.SplitHost(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}, fmt.Errorf("getting ip from client addr: %w", err)
	}

	return netip.ParseAddr(ipStr)
}

// handleLogin is the handler for the POST /control/login HTTP API.
func (web *webAPI) handleLogin(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	req := loginJSON{}
	err := json.NewDecoder(r.Body).Decode(&req)
	if err != nil {
		aghhttp.ErrorAndLog(ctx, web.logger, r, w, http.StatusBadRequest, "json decode: %s", err)

		return
	}

	login, err := aghuser.NewLogin(req.Name)
	if err != nil {
		aghhttp.ErrorAndLog(ctx, web.logger, r, w, http.StatusBadRequest, "name: %s", err)

		return
	}

	// Consider logins used in authentication attempts relatively sensitive
	// information and don't add to the logger.
	l := web.logger

	// The real IP address of the client cannot be used here without taking
	// trusted proxies into account due to security issues:
	//
	// See https://github.com/AdguardTeam/AdGuardHome/issues/2799.
	remoteIPStr, err := netutil.SplitHost(r.RemoteAddr)
	if err != nil {
		err = fmt.Errorf("auth: getting remote address: %w", err)
		web.respondError(ctx, l, r, w, http.StatusBadRequest, err)

		return
	}

	// Assume remoteIPStr is valid here.  See [http.Request.RemoteAddr].
	if blocked := web.handleRateLimit(ctx, l, w, r, remoteIPStr); blocked {
		return
	}

	remoteIP, err := netip.ParseAddr(remoteIPStr)
	if err != nil {
		// Unlikely.
		err = fmt.Errorf("auth: parsing remote address: %w", err)
		web.respondError(ctx, l, r, w, http.StatusInternalServerError, err)

		return
	}

	l = web.addRealIP(ctx, l, r, remoteIP)

	cookie, err := newCookie(ctx, l, web.auth, login, req.Password, remoteIPStr)
	if err != nil {
		web.respondError(ctx, l, r, w, http.StatusForbidden, err)

		return
	}

	l.InfoContext(ctx, "successful login")

	http.SetCookie(w, cookie)

	aghhttp.OK(ctx, l, w)
}

// handleRateLimit checks userID against the ratelimiter.  If the user is
// ratelimited, it writes the corresponding response and returns true.  l, w,
// and r must not be nil.
func (web *webAPI) handleRateLimit(
	ctx context.Context,
	l *slog.Logger,
	w http.ResponseWriter,
	r *http.Request,
	userID string,
) (blocked bool) {
	rateLimiter := web.auth.rateLimiter
	if rateLimiter == nil {
		return false
	}

	left := rateLimiter.check(userID)
	if left <= 0 {
		return false
	}

	w.Header().Set(httphdr.RetryAfter, strconv.FormatUint(uint64(left.Seconds()), 10))

	err := fmt.Errorf("auth: blocked for %s", left)
	web.respondError(ctx, l, r, w, http.StatusTooManyRequests, err)

	return true
}

// addRealIP adds the real IP information to baseLogger, if it is available, and
// returns it.  baseLogger and r must not be nil.
func (web *webAPI) addRealIP(
	ctx context.Context,
	baseLogger *slog.Logger,
	r *http.Request,
	remoteIP netip.Addr,
) (l *slog.Logger) {
	l = baseLogger

	realIP, err := realIPFromRequest(r)
	if err != nil {
		writeWebLog(ctx, l, slog.LevelError, r, "getting real ip", slogutil.KeyError, err)

		return l
	}

	if !web.auth.trustedProxies.Contains(remoteIP.Unmap()) {
		writeWebLog(ctx, l, slog.LevelDebug, r, "ignoring client ip from untrusted proxy")

		return l
	}

	if realIP == remoteIP {
		return l
	}

	l = l.With("real_ip", realIP)

	writeWebLog(ctx, l, slog.LevelDebug, r, "using client ip from headers from trusted proxy")

	return l
}

// newCookie creates a new authentication cookie.  l and auth must not be nil.
func newCookie(
	ctx context.Context,
	l *slog.Logger,
	auth *auth,
	login aghuser.Login,
	pass string,
	addr string,
) (c *http.Cookie, err error) {
	rateLimiter := auth.rateLimiter

	user, err := auth.users.ByLoginPass(ctx, login, pass)
	if err != nil {
		l.DebugContext(ctx, "user unauthenticated", slogutil.KeyError, err)

		rateLimiter.inc(addr)

		return nil, errInvalidLogin
	}

	if user == nil {
		l.DebugContext(ctx, "user not found")

		rateLimiter.inc(addr)

		return nil, errInvalidLogin
	}

	sess, err := auth.sessions.New(ctx, user)
	if err != nil {
		// Increment the rate limiter to prevent a flood of bad logins from
		// overloading the storage.
		rateLimiter.inc(addr)

		return nil, fmt.Errorf("creating session: %w", err)
	}

	rateLimiter.remove(addr)

	return &http.Cookie{
		Name:     sessionCookieName,
		Value:    hex.EncodeToString(sess.Token[:]),
		Path:     "/",
		Expires:  time.Now().Add(cookieTTL),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	}, nil
}

// handleLogout is the handler for the GET /control/logout HTTP API.
func (web *webAPI) handleLogout(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	respHdr := w.Header()
	c, err := r.Cookie(sessionCookieName)
	if err != nil {
		// The only error that is returned from r.Cookie is [http.ErrNoCookie].
		// The user is already logged out.
		respHdr.Set(httphdr.Location, "/login.html")
		w.WriteHeader(http.StatusFound)

		return
	}

	t, err := sessionTokenFromHex(c.Value)
	if err != nil {
		web.logger.ErrorContext(ctx, "getting token", slogutil.KeyError, err)

		w.WriteHeader(http.StatusUnauthorized)

		return
	}

	err = web.auth.sessions.DeleteByToken(ctx, t)
	if err != nil {
		web.logger.ErrorContext(ctx, "removing session by token", slogutil.KeyError, err)
	}

	c = &http.Cookie{
		Name:    sessionCookieName,
		Value:   "",
		Path:    "/",
		Expires: time.Unix(0, 0),

		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	}

	respHdr.Set(httphdr.Location, "/login.html")
	respHdr.Set(httphdr.SetCookie, c.String())
	w.WriteHeader(http.StatusFound)
}

// registerAuthHandlers registers authentication handlers.
func (web *webAPI) registerAuthHandlers() {
	web.conf.mux.Handle(
		http.MethodPost+" "+"/control/login",
		web.postInstallHandler(http.HandlerFunc(web.handleLogin)),
	)
	web.httpReg.Register(http.MethodGet, "/control/logout", web.handleLogout)
}

// isPublicResource returns true if p is a path to a public resource.
func isPublicResource(p string) (ok bool) {
	isAsset, err := path.Match("/assets/*", p)
	if err != nil {
		// The only error that is returned from path.Match is
		// [path.ErrBadPattern].  This is a programmer error.
		panic(fmt.Errorf("bad asset pattern: %w", err))
	}

	isLogin, err := path.Match("/login.*", p)
	if err != nil {
		// Same as above.
		panic(fmt.Errorf("bad login pattern: %w", err))
	}

	isForgotPassword, err := path.Match("/forgot_password.*", p)
	if err != nil {
		// Same as above.
		panic(fmt.Errorf("bad forgot password pattern: %w", err))
	}

	paths := []string{
		"/control/login",
		"/apple/doh.mobileconfig",
		"/apple/dot.mobileconfig",
		"/control/install/get_addresses",
		"/control/install/check_config",
		"/control/install/configure",
		"/install.html",
	}

	return isAsset || isLogin || isForgotPassword || slices.Contains(paths, p)
}

const (
	// errInvalidLogin is returned when there is an invalid login attempt.
	errInvalidLogin errors.Error = "invalid username or password"
)

// authMiddlewareDefaultConfig is the configuration structure for the default
// authentication middleware.
type authMiddlewareDefaultConfig struct {
	// logger is used for logging the operation of the middleware.  It must not
	// be nil.
	//
	// TODO(e.burkov):  Require a logger in request's context instead.
	logger *slog.Logger

	// rateLimiter manages the rate limiting for login attempts.
	rateLimiter loginRateLimiter

	// trustedProxies is a set of subnets considered as trusted.
	//
	// TODO(s.chzhen):  Use it not only to pass it to the middleware but also to
	// log the work of the rate limiter.
	trustedProxies netutil.SubnetSet

	// sessions contains web user sessions.  It must not be nil.
	sessions aghuser.SessionStorage

	// users contains web user information.  It must not be nil.
	users aghuser.DB
}

// authMiddlewareDefault is the default authentication middleware.  It searches
// for a web client using an authentication cookie or basic auth credentials and
// passes it with the context.
type authMiddlewareDefault struct {
	logger         *slog.Logger
	rateLimiter    loginRateLimiter
	trustedProxies netutil.SubnetSet
	sessions       aghuser.SessionStorage
	users          aghuser.DB
}

// newAuthMiddlewareDefault returns the new properly initialized
// *authMiddlewareDefault.
func newAuthMiddlewareDefault(c *authMiddlewareDefaultConfig) (mw *authMiddlewareDefault) {
	return &authMiddlewareDefault{
		logger:         c.logger,
		rateLimiter:    c.rateLimiter,
		trustedProxies: c.trustedProxies,
		sessions:       c.sessions,
		users:          c.users,
	}
}

// type check
var _ httputil.Middleware = (*authMiddlewareDefault)(nil)

// Wrap implements the [httputil.Middleware] interface for
// *authMiddlewareDefault.
func (mw *authMiddlewareDefault) Wrap(h http.Handler) (wrapped http.Handler) {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()

		if !mw.needsAuthentication(ctx) {
			h.ServeHTTP(w, r)

			return
		}

		path := r.URL.Path
		if mw.handleAuthenticatedUser(ctx, w, r, h, path) {
			return
		}

		if mw.handlePublicAccess(w, r, h, path) {
			return
		}

		w.WriteHeader(http.StatusUnauthorized)
	})
}

// handleAuthenticatedUser tries to get user from request and processes request
// if user was successfully authenticated.  Returns true if request was handled.
func (mw *authMiddlewareDefault) handleAuthenticatedUser(
	ctx context.Context,
	w http.ResponseWriter,
	r *http.Request,
	h http.Handler,
	path string,
) (ok bool) {
	u, err := mw.userFromRequest(ctx, r)
	if err != nil {
		// TODO(a.garipov):  Consider not logging errors from this method at
		// error level to not spam logs.
		mw.logger.ErrorContext(ctx, "retrieving user from request", slogutil.KeyError, err)
	}

	if u == nil {
		mw.logger.DebugContext(ctx, "no user found in request")

		return false
	}

	if path == "/login.html" || path == "/forgot_password.html" {
		http.Redirect(w, r, "/", http.StatusFound)

		return true
	}

	h.ServeHTTP(w, r.WithContext(withWebUser(ctx, u)))

	return true
}

// handlePublicAccess handles request if user is trying to access public or root
// pages.
func (mw *authMiddlewareDefault) handlePublicAccess(
	w http.ResponseWriter,
	r *http.Request,
	h http.Handler,
	path string,
) (ok bool) {
	if isPublicResource(path) {
		h.ServeHTTP(w, r)

		return true
	}

	if path == "/" || path == "/index.html" {
		http.Redirect(w, r, "login.html", http.StatusFound)

		return true
	}

	return false
}

// needsAuthentication returns true if there are stored web users and requests
// should be authenticated first.
func (mw *authMiddlewareDefault) needsAuthentication(ctx context.Context) (ok bool) {
	users, err := mw.users.All(ctx)
	if err != nil {
		// Should not happen.
		panic(err)
	}

	return len(users) != 0
}

// userFromRequest tries to retrieve a user based on the request.  r must not be
// nil.
func (mw *authMiddlewareDefault) userFromRequest(
	ctx context.Context,
	r *http.Request,
) (u *aghuser.User, err error) {
	defer func() { err = errors.Annotate(err, "getting user from request: %w") }()

	cookie, err := r.Cookie(sessionCookieName)
	if err == nil {
		return mw.userFromCookie(ctx, cookie.Value)
	}

	return mw.userFromRequestBasicAuth(ctx, r)
}

// userFromCookie tries to retrieve a user based on the provided cookie value.
func (mw *authMiddlewareDefault) userFromCookie(
	ctx context.Context,
	val string,
) (u *aghuser.User, err error) {
	t, err := sessionTokenFromHex(val)
	if err != nil {
		// Don't wrap the error because it's informative enough as is.
		return nil, err
	}

	s, err := mw.sessions.FindByToken(ctx, t)
	if err != nil {
		return nil, fmt.Errorf("searching session by token: %w", err)
	}

	if s == nil {
		return nil, nil
	}

	// TODO(a.garipov):  Replace with [aghuser.Storage.ByUUID].
	u, err = mw.users.ByLogin(ctx, s.UserLogin)
	if err != nil {
		return nil, fmt.Errorf("searching user by login %q: %w", s.UserLogin, err)
	}

	return u, nil
}

// sessionTokenFromHex converts a hexadecimal string into a session token.
func sessionTokenFromHex(val string) (token aghuser.SessionToken, err error) {
	sess, err := hex.DecodeString(val)
	if err != nil {
		return token, fmt.Errorf("decoding value: %w", err)
	}

	tokLen := aghuser.SessionTokenLength
	err = validate.Equal("token length", tokLen, len(sess))
	if err != nil {
		// Don't wrap the error because it's informative enough as is.
		return token, err
	}

	return aghuser.SessionToken(sess), nil
}

// userFromRequestBasicAuth searches for a user using Basic Auth credentials.
// If there is no basic auth, it returns nil with no error.  r must not be nil.
func (mw *authMiddlewareDefault) userFromRequestBasicAuth(
	ctx context.Context,
	r *http.Request,
) (user *aghuser.User, err error) {
	loginStr, pass, ok := r.BasicAuth()
	if !ok {
		return nil, nil
	}

	login, err := aghuser.NewLogin(loginStr)
	if err != nil {
		return nil, fmt.Errorf("basic auth login: %w", err)
	}

	// Consider logins used in authentication attempts relatively sensitive
	// information and don't add to the logger.

	// TODO(a.garipov):  Deduplicate with another authentication methods.

	var remoteIP string
	// The real IP address of the client [realIP] cannot be used here without
	// taking trusted proxies into account due to security issues:
	//
	// See https://github.com/AdguardTeam/AdGuardHome/issues/2799.
	if remoteIP, err = netutil.SplitHost(r.RemoteAddr); err != nil {
		return nil, fmt.Errorf("getting remote address: %w", err)
	}

	rateLimiter := mw.rateLimiter
	if left := rateLimiter.check(remoteIP); left > 0 {
		return nil, fmt.Errorf("login attempt blocked for %s", left)
	}

	defer func() {
		if err != nil {
			rateLimiter.inc(remoteIP)
		} else {
			rateLimiter.remove(remoteIP)
		}
	}()

	user, err = mw.users.ByLoginPass(ctx, login, pass)
	if err != nil {
		const msg = "basic auth: user unauthenticated"
		writeWebLog(ctx, mw.logger, slog.LevelDebug, r, msg, slogutil.KeyError, err)

		return nil, errInvalidLogin
	} else if user == nil {
		writeWebLog(ctx, mw.logger, slog.LevelDebug, r, "basic auth: user not found")

		return nil, errInvalidLogin
	}

	return user, nil
}
