package dnsforward

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/AdguardTeam/AdGuardHome/internal/aghtest"
	"github.com/AdguardTeam/AdGuardHome/internal/filtering"
	"github.com/AdguardTeam/dnsproxy/proxy"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDNSForwardHTTP_AnswerRewriteConfig(t *testing.T) {
	var applied int

	filterConf := &filtering.Config{
		ProtectionEnabled:  true,
		BlockingMode:       filtering.BlockingModeDefault,
		BlockedResponseTTL: 10,
	}
	forwardConf := ServerConfig{
		UDPListenAddrs:   []*net.UDPAddr{},
		TCPListenAddrs:   []*net.TCPAddr{},
		TLSConf:          &TLSConfig{},
		UpstreamMode:     proxy.UpstreamModeLoadBalance,
		EDNSClientSubnet: &EDNSClientSubnet{Enabled: false},
		ClientsContainer: EmptyClientsContainer{},
		ConfModifier: &aghtest.ConfigModifier{
			OnApply: func(ctx context.Context) {
				applied++
			},
		},
		ServePlainDNS: true,
	}
	s := createTestServer(t, filterConf, forwardConf, testTLSManager)

	t.Run("get_default", func(t *testing.T) {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/control/answer_rewrite/config", nil)

		s.handleGetAnswerRewriteConfig(w, r)
		require.Equal(t, http.StatusOK, w.Code)

		var conf AnswerRewrites
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &conf))
		assert.False(t, conf.Enabled)
		assert.NotNil(t, conf.Rules)
		assert.Empty(t, conf.Rules)
	})

	t.Run("post", func(t *testing.T) {
		const body = `{
			"enabled": true,
			"rules": [{
				"name": "test",
				"from": ["198.51.100.0/24"],
				"to": ["203.0.113.10"],
				"ttl": 30
			}]
		}`

		w := httptest.NewRecorder()
		r := httptest.NewRequest(
			http.MethodPost,
			"/control/answer_rewrite/config",
			strings.NewReader(body),
		)

		s.handleSetAnswerRewriteConfig(w, r)
		require.Equal(t, http.StatusOK, w.Code)
		assert.Equal(t, 1, applied)
		require.NotNil(t, s.answerRewrites.Load())
		require.Len(t, s.conf.AnswerRewrites.Rules, 1)
		assert.Equal(t, "test", s.conf.AnswerRewrites.Rules[0].Name)
	})

	t.Run("get_updated", func(t *testing.T) {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/control/answer_rewrite/config", nil)

		s.handleGetAnswerRewriteConfig(w, r)
		require.Equal(t, http.StatusOK, w.Code)

		var conf AnswerRewrites
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &conf))
		require.True(t, conf.Enabled)
		require.Len(t, conf.Rules, 1)
		assert.Equal(t, "test", conf.Rules[0].Name)
		require.NotNil(t, conf.Rules[0].TTL)
		assert.Equal(t, uint32(30), *conf.Rules[0].TTL)
	})

	t.Run("post_invalid", func(t *testing.T) {
		const body = `{
			"enabled": true,
			"rules": [{
				"from": ["198.51.100.0/24"],
				"to": ["2001:db8::1"]
			}]
		}`

		w := httptest.NewRecorder()
		r := httptest.NewRequest(
			http.MethodPost,
			"/control/answer_rewrite/config",
			strings.NewReader(body),
		)

		s.handleSetAnswerRewriteConfig(w, r)
		require.Equal(t, http.StatusBadRequest, w.Code)
		assert.Equal(t, 1, applied)
		require.Len(t, s.conf.AnswerRewrites.Rules, 1)
		assert.Equal(t, "test", s.conf.AnswerRewrites.Rules[0].Name)
	})
}
