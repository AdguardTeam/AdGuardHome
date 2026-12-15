package arpdb

import (
	"context"
	"log/slog"
	"sync"

	"github.com/AdguardTeam/golibs/logutil/slogutil"
	"github.com/AdguardTeam/golibs/netutil/arp"
)

// DefaultConfig is the configuration structure for [*Default].
type DefaultConfig struct {
	// Logger is used to log arpdb operations.  It must not be nil.
	Logger *slog.Logger

	// ARP is used to retrieve the network neighbors table.  It must not be nil.
	ARP arp.Interface
}

// Default is the default [Interface] implementation that queries system ARP to
// retrieve neighbors table.
type Default struct {
	arp arp.Interface
	l   *slog.Logger

	// mu protects the neighbors slice.
	mu *sync.RWMutex

	neighbors []*arp.Neighbor
}

// NewDefault returns properly initialized *Default.  conf must not be nil.
// conf must be valid.
func NewDefault(conf *DefaultConfig) (d *Default) {
	return &Default{
		arp: conf.ARP,
		l:   conf.Logger,
		mu:  &sync.RWMutex{},
	}
}

// type check
var _ Interface = (*Default)(nil)

// Neighbors implements the [Interface] for *Default.
func (d *Default) Neighbors() (ns []*arp.Neighbor) {
	d.mu.RLock()
	defer d.mu.RUnlock()

	ns = make([]*arp.Neighbor, 0, len(d.neighbors))
	for _, n := range d.neighbors {
		ns = append(ns, n.Clone())
	}

	return ns
}

// Refresh implements the [Interface] for *Default.  It always returns nil.
func (d *Default) Refresh(ctx context.Context) (err error) {
	t, err := d.arp.Table(ctx)
	if err != nil {
		d.l.ErrorContext(ctx, "querying system arp", slogutil.KeyError, err)
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	if t == nil {
		if err == nil {
			d.neighbors = nil
		}
	} else {
		// TODO(f.setrakov): Consider merging those values.
		d.neighbors = t.Neighbors
	}

	// NOTE: Errors are considered not critical here, because [arp.Interface]
	// implementations may return a partially populated table with a non-nil
	// error.
	return nil
}
