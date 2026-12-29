package dhcpsvc

import (
	"context"
)

// Database is the interface for storing DHCP leases.
type Database interface {
	// Load loads leases from the database.  If err is not nil, leases must be
	// nil.  Leases must not be modified.
	//
	// Implementations may skip the invalid entries, instead of returning an
	// error.  Implementations should log or report the skipped entries.
	//
	// Implementations must document the sorting order, if the one is defined.
	// It must be safe for concurrent use.
	Load(ctx context.Context) (leases []*Lease, err error)

	// Store stores leases to the database.  leases must not be nil and all its
	// elements must be valid.  leases must not be modified until Store returns.
	//
	// It must be safe for concurrent use.
	Store(ctx context.Context, leases []*Lease) (err error)
}

// EmptyDatabase is a [Database] implementation that does nothing.
type EmptyDatabase struct{}

// type check
var _ Database = EmptyDatabase{}

// Load implements the [Database] interface for EmptyDatabase.  It always
// returns nil value and nil error.
func (EmptyDatabase) Load(_ context.Context) (leases []*Lease, err error) {
	return nil, nil
}

// Store implements the [Database] interface for EmptyDatabase.  It always
// returns nil.
func (EmptyDatabase) Store(_ context.Context, _ []*Lease) (err error) {
	return nil
}
