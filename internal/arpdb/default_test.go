package arpdb_test

import (
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/AdguardTeam/AdGuardHome/internal/arpdb"
	"github.com/AdguardTeam/golibs/logutil/slogutil"
	"github.com/AdguardTeam/golibs/netutil/arp"
	"github.com/AdguardTeam/golibs/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testTimeout is a common timeout for tests.
const testTimeout = 1 * time.Second

// testLogger is a common logger for tests.
var testLogger = slogutil.NewDiscardLogger()

func TestDefault(t *testing.T) {
	t.Parallel()

	const (
		hostname1 = "name-1.example.test"
		hostname2 = "name-2.example.test"
	)

	t.Run("common", func(t *testing.T) {
		t.Parallel()

		want := []*arp.Neighbor{{
			Name: hostname1,
			IP:   netip.MustParseAddr("192.0.2.1"),
			MAC:  net.HardwareAddr{0x00, 0x01, 0x02, 0x03, 0x04, 0x05},
		}, {
			Name: hostname2,
			IP:   netip.MustParseAddr("192.0.2.2"),
			MAC:  net.HardwareAddr{0x00, 0x01, 0x02, 0x03, 0x04, 0x06},
		}}

		d := arpdb.NewDefault(&arpdb.DefaultConfig{
			Logger: testLogger,
			ARP: arp.NewStatic(&arp.StaticConfig{
				Neighbors: want,
			}),
		})

		ctx := testutil.ContextWithTimeout(t, testTimeout)
		err := d.Refresh(ctx)
		require.NoError(t, err)

		got := d.Neighbors()
		assert.Equal(t, want, got)

		// Ensure that original table was not modified.
		got[0].Name = "foo.bar"
		assert.Equal(t, hostname1, want[0].Name)
	})

	t.Run("nil_table", func(t *testing.T) {
		t.Parallel()

		d := arpdb.NewDefault(&arpdb.DefaultConfig{
			Logger: testLogger,
			ARP: arp.NewStatic(&arp.StaticConfig{
				Neighbors: nil,
			}),
		})

		ctx := testutil.ContextWithTimeout(t, testTimeout)
		err := d.Refresh(ctx)
		require.NoError(t, err)

		got := d.Neighbors()
		assert.Empty(t, got)
	})
}
