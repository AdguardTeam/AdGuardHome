package dnsforward

import (
	"encoding/json"
	"net/http"

	"github.com/AdguardTeam/AdGuardHome/internal/aghhttp"
)

// handleGetAnswerRewriteConfig handles requests to the
// GET /control/answer_rewrite/config endpoint.
func (s *Server) handleGetAnswerRewriteConfig(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	s.serverLock.RLock()
	conf := cloneAnswerRewrites(s.conf.AnswerRewrites)
	s.serverLock.RUnlock()

	if conf.Rules == nil {
		conf.Rules = []AnswerRewriteRule{}
	}

	aghhttp.WriteJSONResponseOK(ctx, s.logger, w, r, conf)
}

// handleSetAnswerRewriteConfig handles requests to the
// POST /control/answer_rewrite/config endpoint.
func (s *Server) handleSetAnswerRewriteConfig(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	l := s.logger

	req := &AnswerRewrites{}
	err := json.NewDecoder(r.Body).Decode(req)
	if err != nil {
		aghhttp.ErrorAndLog(ctx, l, r, w, http.StatusBadRequest, "decoding request: %s", err)

		return
	}

	rw, err := newAnswerRewriteMatcher(*req)
	if err != nil {
		aghhttp.ErrorAndLog(ctx, l, r, w, http.StatusBadRequest, "%s", err)

		return
	}

	s.serverLock.Lock()
	s.conf.AnswerRewrites = *req
	s.serverLock.Unlock()

	s.answerRewrites.Store(rw)
	s.conf.ConfModifier.Apply(ctx)

	aghhttp.OK(ctx, l, w)
}
