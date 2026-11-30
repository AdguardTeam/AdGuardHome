package home

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/AdguardTeam/golibs/logutil/slogutil"
)

// respondError is like [aghhttp.ErrorAndLog], but writes at the Error level and
// is optimized for reporting errors.  l, r, w, and err must not be nil.
//
// TODO(a.garipov):  Use the standard logging middlewares instead.
func (web *webAPI) respondError(
	ctx context.Context,
	l *slog.Logger,
	r *http.Request,
	w http.ResponseWriter,
	code int,
	err error,
) {
	writeWebLog(ctx, l, slog.LevelError, r, "http error", "status", code, slogutil.KeyError, err)

	http.Error(w, err.Error(), code)
}

// writeWebLog writes a message to l with additional information from r at the
// given lvl.  l, lvl, and r must not be nil.
//
// TODO(a.garipov):  Use the standard logging middlewares instead.
func writeWebLog(
	ctx context.Context,
	l *slog.Logger,
	lvl slog.Leveler,
	r *http.Request,
	msg string,
	args ...any,
) {
	l.Log(ctx, lvl.Level(), msg, append([]any{
		"host", r.Host,
		"method", r.Method,
		"raddr", r.RemoteAddr,
		"request_uri", r.RequestURI,
	}, args...)...)
}
