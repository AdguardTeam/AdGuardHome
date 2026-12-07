// Package arpdb implements the Network Neighborhood Database.
package arpdb

import (
	"context"

	"github.com/AdguardTeam/golibs/netutil/arp"
	"github.com/AdguardTeam/golibs/service"
)

// Interface stores and refreshes the network neighborhood reported by ARP.
type Interface interface {
	// Refresher updates the stored data.  It must be safe for concurrent use.
	service.Refresher

	// Neighbors returns the last set of data reported by ARP.  Both the method
	// and it's result must be safe for concurrent use.
	Neighbors() (ns []*arp.Neighbor)
}

// Empty is the [Interface] implementation that does nothing.
type Empty struct{}

// type check
var _ Interface = Empty{}

// Refresh implements the [Interface] interface for EmptyARPContainer.  It does
// nothing and always returns nil error.
func (Empty) Refresh(_ context.Context) (err error) { return nil }

// Neighbors implements the [Interface] interface for EmptyARPContainer.  It
// always returns nil.
func (Empty) Neighbors() (ns []*arp.Neighbor) { return nil }
