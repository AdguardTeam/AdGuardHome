package configmgr_test

import (
	"net/netip"
	"testing"

	"github.com/AdguardTeam/AdGuardHome/internal/configmgr"
	"github.com/AdguardTeam/golibs/netutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	yaml "go.yaml.in/yaml/v4"
)

func TestDNSConfig_AnswerRewritesYAML(t *testing.T) {
	const data = `answer_rewrites:
  enabled: true
  rules:
    - name: test
      from:
        - 198.51.100.0/24
        - 2001:db8::/32
      to:
        - 203.0.113.10
        - 2001:db8:1::10
      ttl: 30
`

	var conf configmgr.DNSConfig
	require.NoError(t, yaml.Unmarshal([]byte(data), &conf))
	require.NotNil(t, conf.AnswerRewrites)

	rewrites := conf.AnswerRewrites
	assert.True(t, rewrites.Enabled)
	require.Len(t, rewrites.Rules, 1)

	rule := rewrites.Rules[0]
	assert.Equal(t, "test", rule.Name)
	assert.Equal(t, []netutil.Prefix{{
		Prefix: netip.MustParsePrefix("198.51.100.0/24"),
	}, {
		Prefix: netip.MustParsePrefix("2001:db8::/32"),
	}}, rule.From)
	assert.Equal(t, []netip.Addr{
		netip.MustParseAddr("203.0.113.10"),
		netip.MustParseAddr("2001:db8:1::10"),
	}, rule.To)
	require.NotNil(t, rule.TTL)
	assert.Equal(t, uint32(30), *rule.TTL)

	out, err := yaml.Marshal(&conf)
	require.NoError(t, err)
	assert.Contains(t, string(out), "answer_rewrites:")
}

func TestDNSConfig_AnswerRewritesYAMLOmitEmpty(t *testing.T) {
	out, err := yaml.Marshal(&configmgr.DNSConfig{})
	require.NoError(t, err)
	assert.NotContains(t, string(out), "answer_rewrites")
}
