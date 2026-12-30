package home

import (
	"net/netip"
	"testing"

	"github.com/AdguardTeam/AdGuardHome/internal/agh"
	"github.com/AdguardTeam/AdGuardHome/internal/aghhttp"
	"github.com/AdguardTeam/AdGuardHome/internal/client"
	"github.com/AdguardTeam/AdGuardHome/internal/configmgr"
	"github.com/AdguardTeam/golibs/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newClientsContainer is a helper that creates a new clients container for
// tests.
func newClientsContainer(tb testing.TB) (c *clientsContainer) {
	tb.Helper()

	c = &clientsContainer{}

	ctx := testutil.ContextWithTimeout(tb, testTimeout)
	err := c.Init(
		ctx,
		testLogger,
		&configmgr.ClientsConfig{
			Sources: &configmgr.ClientSourcesConfig{},
		},
		client.EmptyDHCP{},
		nil,
		nil,
		&configmgr.FilteringConfig{},
		newSignalHandler(testLogger, nil, nil),
		agh.EmptyConfigModifier{},
		aghhttp.EmptyRegistrar{},
	)

	require.NoError(tb, err)

	return c
}

func TestClientsContainer_FindMultiple(t *testing.T) {
	t.Parallel()

	clients := newClientsContainer(t)
	clients.clientChecker = &testBlockedClientChecker{
		onIsBlockedClient: func(_ netip.Addr, _ string) (blocked bool, rule string) {
			return false, ""
		},
	}

	ctx := testutil.ContextWithTimeout(t, testTimeout)

	const (
		clientID    = "phoneamber"
		runtimeIP   = "192.168.0.10"
		unknownIP   = "192.168.0.99"
		runtimeHost = "runtime-host"
	)

	persistentClient := newPersistentClientWithIDs(t, "persistent", []string{clientID})
	err := clients.storage.Add(ctx, persistentClient)
	require.NoError(t, err)

	clients.UpdateAddress(ctx, netip.MustParseAddr(runtimeIP), runtimeHost, nil)

	testCases := []struct {
		name           string
		ids            []string
		wantName       string
		wantPersistent bool
	}{{
		name:           "persistent_before_runtime",
		ids:            []string{clientID, runtimeIP},
		wantName:       "persistent",
		wantPersistent: true,
	}, {
		name:           "runtime",
		ids:            []string{runtimeIP},
		wantName:       runtimeHost,
		wantPersistent: false,
	}, {
		name:           "artificial",
		ids:            []string{unknownIP},
		wantName:       "",
		wantPersistent: false,
	}}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, findErr := clients.findMultiple(tc.ids)
			require.NoError(t, findErr)
			require.NotNil(t, got)

			assert.Equal(t, tc.wantName, got.Name)
			assert.Equal(t, tc.wantPersistent, got.Persistent)
		})
	}
}
