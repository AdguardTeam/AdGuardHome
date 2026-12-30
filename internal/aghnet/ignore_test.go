package aghnet_test

import (
	"testing"

	"github.com/AdguardTeam/AdGuardHome/internal/aghnet"
	"github.com/stretchr/testify/require"
)

func TestIgnoreEngine_Has(t *testing.T) {
	hostnames := []string{
		"*.example.com",
		"example.com",
		"|.^",
	}

	engine, err := aghnet.NewIgnoreEngine(hostnames, true)
	require.NotNil(t, engine)
	require.NoError(t, err)

	testCases := []struct {
		name   string
		host   string
		ignore bool
	}{{
		name:   "basic",
		host:   "example.com",
		ignore: true,
	}, {
		name:   "root",
		host:   ".",
		ignore: true,
	}, {
		name:   "wildcard",
		host:   "www.example.com",
		ignore: true,
	}, {
		name:   "not_ignored",
		host:   "something.com",
		ignore: false,
	}}

	for _, tc := range testCases {
		require.Equal(t, tc.ignore, engine.Has(tc.host))
	}
}

func TestIgnoreEngine_inactive(t *testing.T) {
	empty, err := aghnet.NewIgnoreEngine([]string{}, true)
	require.NoError(t, err)
	require.True(t, empty.IsEnabled())
	require.Equal(t, []string{}, empty.Values())
	require.False(t, empty.Has("example.org"))

	rules := []string{"example.org"}
	disabled, err := aghnet.NewIgnoreEngine(rules, false)
	require.NoError(t, err)
	require.False(t, disabled.IsEnabled())
	require.Equal(t, rules, disabled.Values())
	require.False(t, disabled.Has("example.org"))

	enabled, err := aghnet.NewIgnoreEngine(disabled.Values(), true)
	require.NoError(t, err)
	require.True(t, enabled.Has("example.org"))
}
