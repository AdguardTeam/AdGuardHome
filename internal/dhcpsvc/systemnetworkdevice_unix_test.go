//go:build darwin || freebsd || linux || openbsd

package dhcpsvc_test

import (
	"testing"
	"time"

	"github.com/AdguardTeam/AdGuardHome/internal/dhcpsvc"
	"github.com/AdguardTeam/golibs/netutil"
	"github.com/AdguardTeam/golibs/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSystemNetworkDeviceManager_Open(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name      string
		ifaceName string
	}{{
		name:      "empty_name",
		ifaceName: "",
	}, {
		name:      "nonexistent",
		ifaceName: "adguard-nonexistent-iface",
	}}

	mgr := dhcpsvc.NewSystemNetworkDeviceManager()

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			conf := &dhcpsvc.NetworkDeviceConfig{
				Clock:       testClock,
				Logger:      testLogger,
				Name:        tc.ifaceName,
				ReadTimeout: time.Second,
				Family:      netutil.AddrFamilyIPv4,
			}

			ctx := testutil.ContextWithTimeout(t, testTimeout)

			dev, err := mgr.Open(ctx, conf)
			require.Error(t, err)
			assert.Nil(t, dev)
		})
	}
}
