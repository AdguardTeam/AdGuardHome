package dhcpsvc

import (
	"context"
	"fmt"
	"log/slog"
	"net/netip"
	"slices"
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

// clear removes all leases from idx.  It doesn't clear interfaces' leases.
func (idx *leaseIndex) clear(ctx context.Context) (err error) {
	clear(idx.byAddr)
	clear(idx.byName)

	err = idx.dbStore(ctx)
	if err != nil {
		// Don't wrap the error since it's informative enough as is.
		return err
	}

	return nil
}

// add adds l into idx and into iface.  l must be valid, iface should be
// responsible for l's IP.  It returns an error if l duplicates at least a
// single value of another lease.  Leases with empty hostnames skip the hostname
// uniqueness check and aren't indexed by it.  It doesn't store the leases into
// the database.
func (idx *leaseIndex) add(l *Lease, iface *netInterface) (err error) {
	loweredName := strings.ToLower(l.Hostname)

	if _, ok := idx.byAddr[l.IP]; ok {
		return fmt.Errorf("lease for ip %s already exists", l.IP)
	}

	if loweredName != "" {
		if _, ok := idx.byName[loweredName]; ok {
			return fmt.Errorf("lease for hostname %s already exists", l.Hostname)
		}
	}

	err = iface.addLease(l)
	if err != nil {
		// Don't wrap the error, because it's informative enough as is.
		return err
	}

	idx.byAddr[l.IP] = l
	if loweredName != "" {
		idx.byName[loweredName] = l
	}

	return nil
}

// remove removes l from idx and from iface.  l must be valid, iface should
// contain the same lease or the lease itself.  It returns an error if the lease
// not found.  Leases with empty hostnames are not indexed by name, so that
// hostname is not checked for them.
func (idx *leaseIndex) remove(ctx context.Context, l *Lease, iface *netInterface) (err error) {
	loweredName := strings.ToLower(l.Hostname)

	if _, ok := idx.byAddr[l.IP]; !ok {
		return fmt.Errorf("no lease for ip %s", l.IP)
	}

	if loweredName != "" {
		if _, ok := idx.byName[loweredName]; !ok {
			return fmt.Errorf("no lease for hostname %s", l.Hostname)
		}
	}

	err = iface.removeLease(l)
	if err != nil {
		// Don't wrap the error, because it's informative enough as is.
		return err
	}

	delete(idx.byAddr, l.IP)
	if loweredName != "" {
		delete(idx.byName, loweredName)
	}

	err = idx.dbStore(ctx)
	if err != nil {
		// Don't wrap the error since it's informative enough as is.
		return err
	}

	return nil
}

// update updates l in idx and in iface.  l must be valid, iface should be
// responsible for l's IP.  It returns an error if l duplicates at least a
// single value of another lease, except for the updated lease itself.  Leases
// with empty hostnames skip the hostname uniqueness check and aren't indexed
// by it.
func (idx *leaseIndex) update(
	ctx context.Context,
	l *Lease,
	iface *netInterface,
) (err error) {
	loweredName := strings.ToLower(l.Hostname)

	existing, ok := idx.byAddr[l.IP]
	if ok && !slices.Equal(l.HWAddr, existing.HWAddr) {
		return fmt.Errorf("lease for ip %s already exists", l.IP)
	}

	if loweredName != "" {
		existingName, hasName := idx.byName[loweredName]
		if hasName && !slices.Equal(l.HWAddr, existingName.HWAddr) {
			return fmt.Errorf("lease for hostname %s already exists", l.Hostname)
		}
	}

	prev, err := iface.updateLease(l)
	if err != nil {
		// Don't wrap the error, because it's informative enough as is.
		return err
	}

	// Remove any previous entries for the updated lease from the index.
	idx.removeByPtr(l, prev)

	// Add the updated lease to the index.
	idx.byAddr[l.IP] = l
	if loweredName != "" {
		idx.byName[loweredName] = l
	}

	return idx.dbStore(ctx)
}

// removeByPtr removes the given leases from the index by their pointers,
// ignoring the actual content of the leases.
func (idx *leaseIndex) removeByPtr(ls ...*Lease) {
	for addr, indexed := range idx.byAddr {
		if slices.Contains(ls, indexed) {
			delete(idx.byAddr, addr)
		}
	}

	for name, indexed := range idx.byName {
		if slices.Contains(ls, indexed) {
			delete(idx.byName, name)
		}
	}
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
		iface, err := ifaceForAddr(l.IP, ifaces4, ifaces6)
		if err != nil {
			logger.WarnContext(ctx, "searching lease iface", "idx", i, slogutil.KeyError, err)

			continue
		}

		err = idx.add(l.Clone(), iface)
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

// dbStore writes leases to the database file.  The [DHCPServer.leasesMu] must
// be locked.
func (idx *leaseIndex) dbStore(ctx context.Context) (err error) {
	leases := make([]*Lease, 0, len(idx.byAddr))
	for _, l := range idx.byAddr {
		leases = append(leases, l)
	}

	err = idx.database.Store(ctx, leases)
	if err != nil {
		// Don't wrap the error since it's informative enough as is.
		return err
	}

	return nil
}
