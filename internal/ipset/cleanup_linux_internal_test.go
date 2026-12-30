//go:build linux

package ipset

import (
	"testing"

	"github.com/AdguardTeam/golibs/errors"
	"github.com/AdguardTeam/golibs/logutil/slogutil"
	"github.com/mdlayher/netlink"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/ti-mo/netfilter"
	"golang.org/x/sys/unix"
)

// trackingConn counts closes independently for each address family.
type trackingConn struct {
	closeErr error
	fakeConn
	closes int
}

func (c *trackingConn) Close() (err error) {
	c.closes++

	return c.closeErr
}

func TestNewManagerWithDialer_cleanup(t *testing.T) {
	conf := &Config{
		Logger: slogutil.NewDiscardLogger(),
		Lines:  []string{"example.org/ipv4set"},
	}

	const errDial = errors.Error("test dial failure")

	for _, tc := range []struct {
		dialErr   error
		wantErr   error
		name      string
		wantClose int
	}{{
		dialErr: errDial,
		wantErr: errDial,
		name:    "ipv6_dial",
	}, {
		dialErr: unix.EPROTONOSUPPORT,
		name:    "ipv6_unsupported",
	}, {
		name:      "unknown_set",
		wantClose: 1,
	}} {
		t.Run(tc.name, func(t *testing.T) {
			v4 := &trackingConn{closeErr: errors.Error("test close failure")}
			v6 := &trackingConn{}
			dial := func(pf netfilter.ProtoFamily, _ *netlink.Config) (c ipsetConn, err error) {
				if pf == netfilter.ProtoIPv4 {
					return v4, nil
				} else if tc.dialErr != nil {
					return nil, tc.dialErr
				}

				return v6, nil
			}

			mgr, err := newManagerWithDialer(t.Context(), conf, dial)
			require.Nil(t, mgr)
			if tc.dialErr == nil {
				assert.ErrorContains(t, err, "unknown ipset")
				assert.ErrorContains(t, err, "test close failure")
			} else {
				assert.ErrorIs(t, err, tc.wantErr)
			}

			assert.Equal(t, 1, v4.closes)
			assert.Equal(t, tc.wantClose, v6.closes)
		})
	}
}
