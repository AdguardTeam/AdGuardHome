//go:build windows

package dhcpsvc_test

import (
	"testing"
	"time"

	"github.com/AdguardTeam/AdGuardHome/internal/dhcpsvc"
	"github.com/AdguardTeam/golibs/errors"
	"github.com/AdguardTeam/golibs/netutil"
	"github.com/AdguardTeam/golibs/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSystemNetworkDeviceManager_Open(t *testing.T) {
	t.Parallel()

	conf := &dhcpsvc.NetworkDeviceConfig{
		Clock:       testClock,
		Logger:      testLogger,
		Name:        "iface0",
		ReadTimeout: time.Second,
		Family:      netutil.AddrFamilyIPv4,
	}

	ctx := testutil.ContextWithTimeout(t, testTimeout)

	dev, err := dhcpsvc.NewSystemNetworkDeviceManager().Open(ctx, conf)
	require.ErrorIs(t, err, errors.ErrUnsupported)

	assert.Nil(t, dev)
}
