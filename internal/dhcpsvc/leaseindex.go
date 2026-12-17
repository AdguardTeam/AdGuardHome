package dhcpsvc

import (
	"context"
	"fmt"
	"log/slog"
	"net/netip"
	"strings"

	"github.com/AdguardTeam/golibs/logutil/slogutil"
)

// leaseIndex is the set of leases indexed by their identifiers for quick
// lookup.
//
// TODO(e.burkov):  Use for all lease-related operations, including
// interface-specific ones.
type leaseIndex struct {
	// byAddr is a lookup shortcut for leases by their IP addresses.
	byAddr map[netip.Addr]*Lease

	// byName is a lookup shortcut for leases by their hostnames.
	//
	// TODO(e.burkov):  Use a slice of leases with the same hostname?
	byName map[string]*Lease

	// database is the leases storage.
	database Database
}

// newLeaseIndex returns a new index for [Lease]s.
func newLeaseIndex(db Database) (idx *leaseIndex) {
	return &leaseIndex{
		byAddr:   map[netip.Addr]*Lease{},
		byName:   map[string]*Lease{},
		database: db,
	}
}

// leaseByAddr returns a lease by its IP address.
func (idx *leaseIndex) leaseByAddr(addr netip.Addr) (l *Lease, ok bool) {
	l, ok = idx.byAddr[addr]

	return l, ok
}

// leaseByName returns a lease by its hostname.
func (idx *leaseIndex) leaseByName(name string) (l *Lease, ok bool) {
	// TODO(e.burkov):  Probably, use a case-insensitive comparison and store in
	// slice.  This would require a benchmark.
	l, ok = idx.byName[strings.ToLower(name)]

	return l, ok
}

// clear removes all leases from idx.  It stores the empty set of leases first
// and changes idx only if the storing succeeds.  It doesn't clear interfaces'
// leases.
func (idx *leaseIndex) clear(ctx context.Context) (err error) {
	err = idx.database.Store(ctx, []*Lease{})
	if err != nil {
		// Don't wrap the error since it's informative enough as is.
		return err
	}

	clear(idx.byAddr)
	clear(idx.byName)

	return nil
}

// add adds l into idx and into iface, and stores the result into the database.
// It stores the leases first and changes idx and iface only if the storing
// succeeds.  l must be valid, iface should be responsible for l's IP.  It
// returns an error if l duplicates at least a single value of another lease.
// Leases with empty hostnames skip the hostname uniqueness check and aren't
// indexed by it.  idx owns l after a successful call.
func (idx *leaseIndex) add(ctx context.Context, l *Lease, iface *netInterface) (err error) {
	err = idx.checkAdd(l, iface)
	if err != nil {
		// Don't wrap the error, because it's informative enough as is.
		return err
	}

	err = idx.dbStore(ctx, nil, l)
	if err != nil {
		// Don't wrap the error since it's informative enough as is.
		return err
	}

	idx.put(l, iface)

	return nil
}

// insert adds l into idx and into iface, the same as [leaseIndex.add], but
// doesn't store the leases into the database.
func (idx *leaseIndex) insert(l *Lease, iface *netInterface) (err error) {
	err = idx.checkAdd(l, iface)
	if err != nil {
		// Don't wrap the error, because it's informative enough as is.
		return err
	}

	idx.put(l, iface)

	return nil
}

// checkAdd returns an error if l can't be added into idx and into iface.  l
// must be valid.
func (idx *leaseIndex) checkAdd(l *Lease, iface *netInterface) (err error) {
	if _, ok := idx.byAddr[l.IP]; ok {
		return fmt.Errorf("lease for ip %s already exists", l.IP)
	}

	if name := strings.ToLower(l.Hostname); name != "" {
		if _, ok := idx.byName[name]; ok {
			return fmt.Errorf("lease for hostname %s already exists", l.Hostname)
		}
	}

	if _, ok := iface.leases[iface.indexKey(l.HWAddr)]; ok {
		return fmt.Errorf("lease for mac %s already exists", l.HWAddr)
	}

	return nil
}

// put adds l into idx and into iface without any checks.  l must be checked
// with [leaseIndex.checkAdd].
func (idx *leaseIndex) put(l *Lease, iface *netInterface) {
	if !l.IsBlocked() {
		iface.addAndSetLease(iface.indexKey(l.HWAddr), l)
	}
	idx.index(l)
}

// index adds l into the lookup maps of idx.  l must not be nil.
func (idx *leaseIndex) index(l *Lease) {
	idx.byAddr[l.IP] = l
	if name := strings.ToLower(l.Hostname); name != "" {
		idx.byName[name] = l
	}
}

// unindex removes l from the lookup maps of idx.  It only removes the entries
// that point to l.  l must not be nil.
func (idx *leaseIndex) unindex(l *Lease) {
	if idx.byAddr[l.IP] == l {
		delete(idx.byAddr, l.IP)
	}

	if name := strings.ToLower(l.Hostname); name != "" && idx.byName[name] == l {
		delete(idx.byName, name)
	}
}

// remove removes the lease equal to l from idx and from iface, and stores the
// result into the database.  l must be valid, iface should contain the lease.
// It returns an error if the lease is not found.  Leases with empty hostnames
// are not indexed by name, so that hostname is not checked for them.
func (idx *leaseIndex) remove(ctx context.Context, l *Lease, iface *netInterface) (err error) {
	stored, ok := idx.byAddr[l.IP]
	if !ok {
		return fmt.Errorf("no lease for ip %s", l.IP)
	}

	if name := strings.ToLower(l.Hostname); name != "" && idx.byName[name] != stored {
		return fmt.Errorf("no lease for hostname %s", l.Hostname)
	}

	if !l.IsBlocked() && iface.leases[iface.indexKey(l.HWAddr)] != stored {
		return fmt.Errorf("no lease for mac %s", l.HWAddr)
	}

	return idx.drop(ctx, stored, iface)
}

// drop removes l from idx and from iface.  It stores the leases first and
// changes idx and iface only if the storing succeeds.  l must be the lease
// stored in idx.
func (idx *leaseIndex) drop(ctx context.Context, l *Lease, iface *netInterface) (err error) {
	err = idx.dbStore(ctx, l, nil)
	if err != nil {
		// Don't wrap the error since it's informative enough as is.
		return err
	}

	iface.deleteLease(l)
	idx.unindex(l)

	return nil
}

// update replaces the lease of iface with the hardware address of l by l, both
// in idx and in iface, and stores the result into the database.  It stores the
// leases first and changes idx and iface only if the storing succeeds.  l must
// be valid, iface should be responsible for l's IP.  It returns an error if
// iface has no lease for the hardware address of l, or if l duplicates at
// least a single value of another lease.  Leases with empty hostnames skip the
// hostname uniqueness check and aren't indexed by it.  idx owns l after a
// successful call, so l must not be the lease stored in idx.
func (idx *leaseIndex) update(
	ctx context.Context,
	l *Lease,
	iface *netInterface,
) (err error) {
	// The lease of iface may be reserved, but not indexed yet.
	prev, ok := iface.leases[iface.indexKey(l.HWAddr)]
	if !ok {
		return fmt.Errorf("no lease for mac %s", l.HWAddr)
	}

	// Compare the pointers, since the indexed lease of another client may have
	// the same hardware address, if it's a lease of another address family.
	if existing, has := idx.byAddr[l.IP]; has && existing != prev {
		return fmt.Errorf("lease for ip %s already exists", l.IP)
	}

	if name := strings.ToLower(l.Hostname); name != "" {
		if existing, has := idx.byName[name]; has && existing != prev {
			return fmt.Errorf("lease for hostname %s already exists", l.Hostname)
		}
	}

	err = idx.dbStore(ctx, prev, l)
	if err != nil {
		// Don't wrap the error since it's informative enough as is.
		return err
	}

	iface.replaceLease(prev, l)
	idx.unindex(prev)
	idx.index(l)

	return nil
}

// rangeLeases calls f for each lease in idx in an unspecified order until f
// returns false.  It must not be called concurrently, f must not modify leases.
func (idx *leaseIndex) rangeLeases(f func(l *Lease) (cont bool)) {
	// Iterate over byAddr, because it contains all the indexed leases, while
	// byName may miss the ones with empty hostnames.
	for _, l := range idx.byAddr {
		if !f(l) {
			break
		}
	}
}

// dbLoad loads stored leases.  It must only be called before the service has
// been started.
func (idx *leaseIndex) dbLoad(
	ctx context.Context,
	logger *slog.Logger,
	ifaces4 dhcpInterfacesV4,
	ifaces6 dhcpInterfacesV6,
) (err error) {
	leases, err := idx.database.Load(ctx)
	if err != nil {
		return fmt.Errorf("loading leases: %w", err)
	}

	idx.indexLeases(ctx, logger, leases, ifaces4, ifaces6)

	return nil
}

// indexLeases adds leases to idx.  logger must not be nil.
func (idx *leaseIndex) indexLeases(
	ctx context.Context,
	logger *slog.Logger,
	leases []*Lease,
	ifaces4 dhcpInterfacesV4,
	ifaces6 dhcpInterfacesV6,
) {
	var v4, v6 uint
	for i, l := range leases {
		err := l.Validate()
		if err != nil {
			logger.WarnContext(ctx, "invalid lease", "idx", i, slogutil.KeyError, err, "lease", l)

			continue
		}

		iface, err := ifaceForLease(l, ifaces4, ifaces6)
		if err != nil {
			logger.WarnContext(ctx, "searching lease iface", "idx", i, slogutil.KeyError, err)

			continue
		}

		err = idx.insert(l.Clone(), iface)
		if err != nil {
			logger.WarnContext(ctx, "adding lease", "idx", i, slogutil.KeyError, err)

			continue
		}

		if l.IP.Is4() {
			v4++
		} else {
			v6++
		}
	}

	// TODO(e.burkov):  Group by interface.
	logger.InfoContext(ctx, "loaded leases", "v4", v4, "v6", v6, "total", len(leases))
}

// dbStore writes the indexed leases to the database, except for old, and adds
// upd to them.  old and upd may be nil.  It doesn't change idx.  The
// [DHCPServer.leasesMu] must be locked.
func (idx *leaseIndex) dbStore(ctx context.Context, old, upd *Lease) (err error) {
	leases := make([]*Lease, 0, len(idx.byAddr)+1)
	for _, l := range idx.byAddr {
		if l != old {
			leases = append(leases, l)
		}
	}

	if upd != nil {
		leases = append(leases, upd)
	}

	err = idx.database.Store(ctx, leases)
	if err != nil {
		// Don't wrap the error since it's informative enough as is.
		return err
	}

	return nil
}
