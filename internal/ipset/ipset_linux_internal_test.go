//go:build linux

package ipset

import (
	"context"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AdguardTeam/golibs/container"
	"github.com/AdguardTeam/golibs/errors"
	"github.com/AdguardTeam/golibs/logutil/slogutil"
	"github.com/AdguardTeam/golibs/testutil"
	"github.com/digineo/go-ipset/v2"
	"github.com/mdlayher/netlink"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/ti-mo/netfilter"
)

// testTimeout is a common timeout for tests and contexts.
const testTimeout = 1 * time.Second

// fakeConn is a fake ipsetConn for tests.
type fakeConn struct {
	ipv4Header  *ipset.HeaderPolicy
	ipv4Entries *[]*ipset.Entry
	ipv6Header  *ipset.HeaderPolicy
	ipv6Entries *[]*ipset.Entry
	sets        []props
}

// type check
var _ ipsetConn = (*fakeConn)(nil)

// Add implements the [ipsetConn] interface for *fakeConn.
func (c *fakeConn) Add(name string, entries ...*ipset.Entry) (err error) {
	if strings.Contains(name, "ipv4") {
		*c.ipv4Entries = append(*c.ipv4Entries, entries...)

		return nil
	} else if strings.Contains(name, "ipv6") {
		*c.ipv6Entries = append(*c.ipv6Entries, entries...)

		return nil
	}

	return errors.Error("test: ipset not found")
}

// Close implements the [ipsetConn] interface for *fakeConn.
func (c *fakeConn) Close() (err error) {
	return nil
}

// Header implements the [ipsetConn] interface for *fakeConn.
func (c *fakeConn) Header(_ string) (_ *ipset.HeaderPolicy, _ error) {
	return nil, nil
}

// listAll implements the [ipsetConn] interface for *fakeConn.
func (c *fakeConn) listAll() (sets []props, err error) {
	return c.sets, nil
}

// blockedConn holds a simulated netlink write until the test releases it or
// the deadline expires.
type blockedConn struct {
	started chan struct{}
	release <-chan struct{}
	fakeConn
}

func (c *blockedConn) Add(_ string, _ ...*ipset.Entry) (err error) {
	close(c.started)
	<-c.release

	return nil
}

func TestManager_Add_unrelatedAnswers(t *testing.T) {
	ctx, release := context.WithCancel(testutil.ContextWithTimeout(t, testTimeout))
	defer release()

	conn := &blockedConn{started: make(chan struct{}), release: ctx.Done()}
	m := &manager{
		mu:       &sync.Mutex{},
		logger:   slogutil.NewDiscardLogger(),
		ipv4Conn: conn,
		addedIPs: container.NewMapSet[ipInIpsetEntry](),
		domainToIpsets: map[string][]props{
			"example.org": {{name: "ipv4set", family: netfilter.ProtoIPv4}},
		},
	}

	ip4s := []net.IP{{192, 0, 2, 1}}
	ip6s := []net.IP{net.ParseIP("2001:db8::1")}
	type result struct {
		err error
		n   int
	}
	done := make(chan result, 1)
	go func() {
		n, err := m.Add(ctx, "sub.example.org", ip4s, nil)
		done <- result{n: n, err: err}
	}()

	select {
	case <-conn.started:
	case <-ctx.Done():
		t.Fatal("timed out waiting for a matching write")
	}

	// All of these must finish while the IPv4 write is still blocked.
	n, err := m.Add(ctx, "example.net", ip4s, nil)
	require.NoError(t, err)
	assert.Zero(t, n)
	n, err = m.Add(ctx, "example.org", nil, nil)
	require.NoError(t, err)
	assert.Zero(t, n)
	n, err = m.Add(ctx, "example.org", nil, ip6s)
	require.NoError(t, err)
	assert.Zero(t, n)
	require.NoError(t, ctx.Err(), "a no-op waited for the blocked writer")

	release()
	select {
	case got := <-done:
		require.NoError(t, got.err)
		assert.Equal(t, 1, got.n)
	case <-time.After(testTimeout):
		t.Fatal("timed out waiting for the released writer")
	}
}

// recordingConn records write attempts and can fail the first one.
type recordingConn struct {
	err   error
	calls []string
	fakeConn
}

func (c *recordingConn) Add(name string, _ ...*ipset.Entry) (err error) {
	c.calls = append(c.calls, name)
	err, c.err = c.err, nil

	return err
}

func TestManager_Add_cache(t *testing.T) {
	const errWrite = errors.Error("test write failure")

	c := &recordingConn{err: errWrite}
	c.sets = []props{
		{name: "permanent", family: netfilter.ProtoIPv4, isPersistent: true},
		{name: "timed", family: netfilter.ProtoIPv4},
	}
	conf := &Config{
		Logger: slogutil.NewDiscardLogger(),
		Lines:  []string{"example.org/permanent,timed"},
	}
	dial := func(_ netfilter.ProtoFamily, _ *netlink.Config) (conn ipsetConn, err error) {
		return c, nil
	}
	ctx := t.Context()
	m, err := newManagerWithDialer(ctx, conf, dial)
	require.NoError(t, err)
	testutil.CleanupAndRequireSuccess(t, m.Close)

	ip4s := []net.IP{{192, 0, 2, 1}}
	n, err := m.Add(ctx, "example.org", ip4s, nil)
	require.ErrorIs(t, err, errWrite)
	assert.Zero(t, n)

	// Retry both sets, then refresh only the entry that can expire.
	n, err = m.Add(ctx, "example.org", ip4s, nil)
	require.NoError(t, err)
	assert.Equal(t, 2, n)
	n, err = m.Add(ctx, "example.org", ip4s, nil)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	assert.Equal(t, []string{"permanent", "permanent", "timed", "timed"}, c.calls)
}

func BenchmarkManager_Add_timed(b *testing.B) {
	var entries []*ipset.Entry
	c := &fakeConn{
		ipv4Entries: &entries,
		sets:        []props{{name: "ipv4set", family: netfilter.ProtoIPv4}},
	}
	conf := &Config{
		Logger: slogutil.NewDiscardLogger(),
		Lines:  []string{"example.org/ipv4set"},
	}
	dial := func(_ netfilter.ProtoFamily, _ *netlink.Config) (conn ipsetConn, err error) {
		return c, nil
	}
	ctx := b.Context()
	m, err := newManagerWithDialer(ctx, conf, dial)
	require.NoError(b, err)
	testutil.CleanupAndRequireSuccess(b, m.Close)

	ip4s := []net.IP{{192, 0, 2, 1}, {192, 0, 2, 2}, {192, 0, 2, 3}, {192, 0, 2, 4}}
	b.ReportAllocs()
	for b.Loop() {
		entries = entries[:0]
		n, addErr := m.Add(ctx, "example.org", ip4s, nil)
		if addErr != nil || n != len(ip4s) {
			b.Fatalf("unexpected result: %d, %v", n, addErr)
		}
	}
}

func BenchmarkManager_Add_unrelatedAnswers(b *testing.B) {
	m := &manager{
		mu:     &sync.Mutex{},
		logger: slogutil.NewDiscardLogger(),
		domainToIpsets: map[string][]props{
			"example.org": {{name: "ipv4set", family: netfilter.ProtoIPv4}},
		},
	}
	ip4s := []net.IP{{192, 0, 2, 1}}
	ip6s := []net.IP{net.ParseIP("2001:db8::1")}
	ctx := b.Context()
	for _, tc := range []struct {
		name   string
		host   string
		v4, v6 []net.IP
	}{
		{"unmatched", "www.example.net", ip4s, nil},
		{"no_addresses", "example.org", nil, nil},
		{"other_family", "example.org", nil, ip6s},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			b.RunParallel(func(pb *testing.PB) {
				for pb.Next() {
					n, err := m.Add(ctx, tc.host, tc.v4, tc.v6)
					if err != nil || n != 0 {
						b.Errorf("unexpected result: %d, %v", n, err)

						return
					}
				}
			})
		})
	}
}

func TestManager_Add(t *testing.T) {
	ipsetList := []string{
		"example.com,example.net/ipv4set",
		"example.org,example.biz/ipv6set",
	}

	var ipv4Entries []*ipset.Entry
	var ipv6Entries []*ipset.Entry

	fakeDial := func(
		pf netfilter.ProtoFamily,
		conf *netlink.Config,
	) (conn ipsetConn, err error) {
		return &fakeConn{
			ipv4Header: &ipset.HeaderPolicy{
				Family: ipset.NewUInt8Box(uint8(netfilter.ProtoIPv4)),
			},
			ipv4Entries: &ipv4Entries,
			ipv6Header: &ipset.HeaderPolicy{
				Family: ipset.NewUInt8Box(uint8(netfilter.ProtoIPv6)),
			},
			ipv6Entries: &ipv6Entries,
			sets: []props{{
				name:   "ipv4set",
				family: netfilter.ProtoIPv4,
			}, {
				name:   "ipv6set",
				family: netfilter.ProtoIPv6,
			}},
		}, nil
	}

	conf := &Config{
		Logger: slogutil.NewDiscardLogger(),
		Lines:  ipsetList,
	}
	m, err := newManagerWithDialer(testutil.ContextWithTimeout(t, testTimeout), conf, fakeDial)
	require.NoError(t, err)

	ip4 := net.IP{1, 2, 3, 4}
	ip6 := net.IP{
		0x12, 0x34, 0x00, 0x00,
		0x00, 0x00, 0x00, 0x00,
		0x00, 0x00, 0x00, 0x00,
		0x00, 0x00, 0x56, 0x78,
	}

	n, err := m.Add(testutil.ContextWithTimeout(t, testTimeout), "example.net", []net.IP{ip4}, nil)
	require.NoError(t, err)

	assert.Equal(t, 1, n)

	require.Len(t, ipv4Entries, 1)

	gotIP4 := ipv4Entries[0].IP.Value
	assert.Equal(t, ip4, gotIP4)

	n, err = m.Add(testutil.ContextWithTimeout(t, testTimeout), "example.biz", nil, []net.IP{ip6})
	require.NoError(t, err)

	assert.Equal(t, 1, n)

	require.Len(t, ipv6Entries, 1)

	gotIP6 := ipv6Entries[0].IP.Value
	assert.Equal(t, ip6, gotIP6)

	err = m.Close()
	assert.NoError(t, err)
}

func BenchmarkManager_LookupHost(b *testing.B) {
	propsLong := []props{{
		name:   "example.com",
		family: netfilter.ProtoIPv4,
	}}

	propsShort := []props{{
		name:   "example.net",
		family: netfilter.ProtoIPv4,
	}}

	m := &manager{
		domainToIpsets: map[string][]props{
			"":            propsLong,
			"example.net": propsShort,
		},
	}

	var ipsetPropsSink []props

	b.Run("long", func(b *testing.B) {
		const name = "a.very.long.domain.name.inside.the.domain.example.com"

		b.ReportAllocs()
		for b.Loop() {
			ipsetPropsSink = m.lookupHost(name)
		}

		require.Equal(b, propsLong, ipsetPropsSink)
	})

	b.Run("short", func(b *testing.B) {
		const name = "example.net"

		b.ReportAllocs()
		for b.Loop() {
			ipsetPropsSink = m.lookupHost(name)
		}

		require.Equal(b, propsShort, ipsetPropsSink)
	})

	// Most recent results:
	//
	//	goos: linux
	//	goarch: amd64
	//	pkg: github.com/AdguardTeam/AdGuardHome/internal/ipset
	//	cpu: Intel(R) Core(TM) i7-10510U CPU @ 1.80GHz
	//	BenchmarkManager_LookupHost/long-8         	 6562424	       174.8 ns/op	       0 B/op	       0 allocs/op
	//	BenchmarkManager_LookupHost/short-8        	100000000	        10.72 ns/op	       0 B/op	       0 allocs/op
}
