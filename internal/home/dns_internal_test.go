package home

import (
	"net/netip"
	"testing"

	"github.com/AdguardTeam/AdGuardHome/internal/configmgr"
	"github.com/AdguardTeam/golibs/netutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAnswerRewritesToInternal(t *testing.T) {
	ttl := uint32(30)
	conf := &configmgr.AnswerRewrites{
		Enabled: true,
		Rules: []configmgr.AnswerRewriteRule{{
			Name: "test",
			From: []netutil.Prefix{{
				Prefix: netip.MustParsePrefix("198.51.100.0/24"),
			}},
			To:  []netip.Addr{netip.MustParseAddr("203.0.113.10")},
			TTL: &ttl,
		}},
	}

	got := answerRewritesToInternal(conf)
	assert.True(t, got.Enabled)
	require.Len(t, got.Rules, 1)

	rule := got.Rules[0]
	assert.Equal(t, "test", rule.Name)
	assert.Equal(t, []netutil.Prefix{{
		Prefix: netip.MustParsePrefix("198.51.100.0/24"),
	}}, rule.From)
	assert.Equal(t, []netip.Addr{netip.MustParseAddr("203.0.113.10")}, rule.To)
	require.NotNil(t, rule.TTL)
	assert.Equal(t, ttl, *rule.TTL)

	empty := answerRewritesToInternal(nil)
	assert.False(t, empty.Enabled)
	assert.Empty(t, empty.Rules)
}

func TestAnswerRewritesToInternal_Clone(t *testing.T) {
	ttl := uint32(30)
	conf := &configmgr.AnswerRewrites{
		Rules: []configmgr.AnswerRewriteRule{{
			TTL: &ttl,
		}},
	}

	got := answerRewritesToInternal(conf)
	require.Len(t, got.Rules, 1)

	*conf.Rules[0].TTL = 60
	assert.Equal(t, uint32(30), *got.Rules[0].TTL)
}
