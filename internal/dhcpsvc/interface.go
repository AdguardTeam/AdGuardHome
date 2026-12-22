package dhcpsvc

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/AdguardTeam/AdGuardHome/internal/aghnet"
	"github.com/AdguardTeam/golibs/errors"
	"github.com/AdguardTeam/golibs/netutil"
	"github.com/AdguardTeam/golibs/timeutil"
)

// macKey is the key for the lease maps.  It contains the hardware address as
// a byte array of 6, 8, or 20 bytes and the address family of the network
// interface.  Use [newIndexKey] to create it.
//
// TODO(e.burkov):  Move to aghnet or even to netutil.  See AGDNS-4777.
//
// TODO(e.burkov):  Identify IPv4 clients by the hardware address and the client
// identifier option.  Identify IPv6 clients with DUID.
//
// TODO(e.burkov):  Consider naming variables of this type mk.
type macKey struct {
	// hwAddr is the hardware address as a byte array of 6, 8, or 20 bytes.
	hwAddr any

	// family is the address family of the network interface.  Each network
	// interface has its own lease map, so the family doesn't separate the
	// leases at the moment.  It prevents the collisions of IPv4 and IPv6 keys
	// if the leases of both families are kept in one map.
	family netutil.AddrFamily
}

// newIndexKey returns the key for the lease maps from mac and fam.  mac must be
// a valid hardware address of length 6, 8, or 20 bytes, see
// [netutil.ValidateMAC].  fam must be either [netutil.AddrFamilyIPv4] or
// [netutil.AddrFamilyIPv6].
func newIndexKey(mac net.HardwareAddr, fam netutil.AddrFamily) (key macKey) {
	switch len(mac) {
	case 6:
		key.hwAddr = [6]byte(mac)
	case 8:
		key.hwAddr = [8]byte(mac)
	case 20:
		key.hwAddr = [20]byte(mac)
	default:
		panic(fmt.Errorf("invalid mac address %#v", mac))
	}

	key.family = fam

	return key
}

// netInterface is a common part of any interface within the DHCP server.
type netInterface struct {
	// logger logs the events related to the network interface.
	//
	// TODO(e.burkov):  Consider removing it and using the value from context.
	logger *slog.Logger

	// addressChecker checks if an address is available for leasing.
	addressChecker AddressChecker

	// clock is used to get the current time, which is necessary for lease
	// expiration checks.
	clock timeutil.Clock

	// subnet is the network subnet of the interface.  It must be masked.
	subnet netip.Prefix

	// indexMu protects the index, leases, and leasedOffsets.
	indexMu *sync.RWMutex

	// leasedOffsets contains offsets from conf.ipRange.start that have been
	// leased.
	leasedOffsets *bitSet

	// index stores the DHCP leases for quick lookups.
	index *leaseIndex

	// leases is the set of DHCP leases assigned to this interface.
	leases map[macKey]*Lease

	// addrSpace is the IP address space allocated for leasing.
	addrSpace ipRange

	// name is the name of the network interface.
	name string

	// leaseTTL is the default Time-To-Live value for leases.
	leaseTTL time.Duration

	// family is the address family of the interface.  It must be either
	// [netutil.AddrFamilyIPv4] or [netutil.AddrFamilyIPv6].
	family netutil.AddrFamily

	// readTimeout is the maximum duration to wait for incoming packets on the
	// network device.
	readTimeout time.Duration
}

// reset clears the leases and the occupied offsets of iface for reuse.
func (iface *netInterface) reset() {
	clear(iface.leases)
	iface.leasedOffsets = newBitSet()
}

// indexKey returns the key for the lease maps of iface from mac.  mac must be a
// valid hardware address, see [netutil.ValidateMAC].
func (iface *netInterface) indexKey(mac net.HardwareAddr) (key macKey) {
	return newIndexKey(mac, iface.family)
}

// replaceLease replaces prev with l within iface.  prev must be the lease of
// iface for the hardware address of l.  l and prev must not be nil and must
// have the same hardware address.  iface.indexMu must be locked.
func (iface *netInterface) replaceLease(prev, l *Lease) {
	if prev.IP != l.IP {
		// Don't adjust the offsets for the addresses outside of the range, as
		// that would wrongly mark the first one occupied or free.
		if off, ok := iface.addrSpace.offset(prev.IP); ok {
			iface.leasedOffsets.set(off, false)
		}

		if off, ok := iface.addrSpace.offset(l.IP); ok {
			iface.leasedOffsets.set(off, true)
		}
	}

	iface.leases[iface.indexKey(l.HWAddr)] = l
}

// deleteLease removes l from iface and frees its address.  It does nothing
// with the leases map if l isn't the lease of iface for its hardware address.
// l must not be nil.  iface.indexMu must be locked.
func (iface *netInterface) deleteLease(l *Lease) {
	mk := iface.indexKey(l.HWAddr)
	if iface.leases[mk] != l {
		return
	}

	delete(iface.leases, mk)

	// Don't clear the offsets for the addresses outside of the range, as that
	// would wrongly mark the first one free.
	if off, ok := iface.addrSpace.offset(l.IP); ok {
		iface.leasedOffsets.set(off, false)
	}
}

// blockLease marks the address of l as blocked for a configured TTL, as
// reported by [Lease.IsBlocked].  It stores the index with a blocked lease for
// the address of l first.  If the storing succeeds, it removes l from iface and
// from the index, freeing the client's hardware address and hostname mappings.
// The address stays occupied, so that it's not handed out to any client before
// the restart.  l may be not committed yet.  It doesn't modify l.
// iface.indexMu must be locked, l must not be nil.
//
// TODO(e.burkov):  Unblock the addresses when their blocking expires without a
// restart.
func (iface *netInterface) blockLease(
	ctx context.Context,
	l *Lease,
	now time.Time,
) (err error) {
	// Blocked leases have no hostname.
	blocked := &Lease{
		HWAddr:   blockedHardwareAddr,
		IP:       l.IP,
		Expiry:   now.Add(iface.leaseTTL),
		IsStatic: false,
	}

	// stored is nil if l hasn't been committed yet, e.g. when it has been
	// refused during allocation.
	stored := iface.index.byAddr[l.IP]

	err = iface.index.dbStore(ctx, stored, blocked)
	if err != nil {
		return fmt.Errorf("storing index: %w", err)
	}

	// Do not use [netInterface.deleteLease] here, as it clears the
	// leasedOffsets bit, while the blocked address must stay excluded from
	// allocation.
	if mk := iface.indexKey(l.HWAddr); iface.leases[mk] == l {
		delete(iface.leases, mk)
	}

	// The lease may be committed and indexed by its hostname.  Free that
	// mapping, so that the other clients could claim it, while the address
	// itself stays blocked.
	if stored != nil {
		iface.index.unindex(stored)
	}

	// Make sure the address is marked occupied even if the lease hasn't been
	// committed yet.
	if off, ok := iface.addrSpace.offset(l.IP); ok {
		iface.leasedOffsets.set(off, true)
	}
	iface.index.byAddr[l.IP] = blocked

	return nil
}

// nextIP generates a new free IP.  It returns netip.Addr{} if there are no free
// IPs in the address space.  iface.indexMu must be locked.
func (iface *netInterface) nextIP() (ip netip.Addr) {
	r := iface.addrSpace
	ip = r.find(func(next netip.Addr) (ok bool) {
		offset, ok := r.offset(next)
		if !ok {
			panic(fmt.Errorf("next: %s: %w", next, errors.ErrOutOfRange))
		}

		return !iface.leasedOffsets.isSet(offset)
	})

	return ip
}

// findExpiredLease returns the first found lease that has expired.
// iface.indexMu must be locked.
func (iface *netInterface) findExpiredLease(now time.Time) (l *Lease) {
	for _, lease := range iface.leases {
		if !lease.IsStatic && lease.Expiry.Before(now) {
			return lease
		}
	}

	return nil
}

// allocateLease allocates a new lease for the MAC address.  hostname is
// generated according to the allocated IP address, if empty.  If there are no
// IP addresses left, both lease and err are nil.  mac must be a valid hardware
// address according to [netutil.ValidateMAC], macKey must be calculated from
// mac.  hostname must be a valid hostname according to
// [netutil.IsValidHostname] or empty.
//
// TODO(e.burkov):  Support allocating the exact requested address if it is
// available.
func (iface *netInterface) allocateLease(
	ctx context.Context,
	mac net.HardwareAddr,
	macKey macKey,
	hostname string,
	now time.Time,
) (lease *Lease, err error) {
	for {
		lease, err = iface.reserveLease(ctx, mac, hostname, now)
		if err != nil {
			return nil, err
		}

		var ok bool
		ok, err = iface.validateAllocation(ctx, lease, now)
		if err != nil {
			return nil, err
		}

		if ok {
			iface.addAndSetLease(macKey, lease)

			return lease, nil
		}
	}
}

// validateAllocation checks if the lease can be allocated.  It returns true if
// the allocation is valid and false otherwise.  lease must not be nil.
// iface.indexMu must be locked.
func (iface *netInterface) validateAllocation(
	ctx context.Context,
	lease *Lease,
	now time.Time,
) (ok bool, err error) {
	dup, ok := iface.index.byName[lease.Hostname]
	if ok {
		return false, fmt.Errorf("hostname: %w: assigned to %s", errors.ErrDuplicated, dup.IP)
	}

	// TODO(e.burkov):  Consider performing the check outside of the
	// iface.indexMu critical section:  It's a blocking network I/O that
	// stalls the other interfaces and the lease readers for its duration.
	ok, err = iface.addressChecker.IsAvailable(ctx, lease.IP)
	if err != nil {
		return false, fmt.Errorf("checking address availability: %w", err)
	}

	if ok {
		return true, nil
	}

	iface.logger.DebugContext(ctx, "address not available", "ip", lease.IP)

	// blockLease marks the address as occupied, so the next reserveLease
	// call returns another one.
	err = iface.blockLease(ctx, lease, now)
	if err != nil {
		return false, fmt.Errorf("blocking unavailable address: %w", err)
	}

	return false, nil
}

// addAndSetLease adds the lease to the interface's lease map and marks its
// offset as occupied if it falls within the address range.  lease must not be
// nil.
func (iface *netInterface) addAndSetLease(macKey macKey, lease *Lease) {
	iface.leases[macKey] = lease

	if off, inRange := iface.addrSpace.offset(lease.IP); inRange {
		iface.leasedOffsets.set(off, true)
	}
}

// reserveLease reserves a lease for a client by its MAC-address.  lease is nil
// if a new lease can't be allocated.  mac must be a valid according to
// [netutil.ValidateMAC].  hostname must be a valid hostname according to
// [netutil.IsValidHostname] or empty.  iface.indexMu mutex must be locked.
func (iface *netInterface) reserveLease(
	ctx context.Context,
	mac net.HardwareAddr,
	hostname string,
	now time.Time,
) (lease *Lease, err error) {
	// TODO(e.burkov):  Limit the number of attempts.
	nextIP := iface.nextIP()
	if nextIP != (netip.Addr{}) {
		if hostname == "" {
			hostname = aghnet.GenerateHostname(nextIP)
		}

		lease = &Lease{
			HWAddr:   slices.Clone(mac),
			IP:       nextIP,
			Expiry:   now.Add(iface.leaseTTL),
			Hostname: hostname,
		}

		return lease, nil
	}

	lease = iface.findExpiredLease(now)
	if lease == nil {
		return nil, errors.Error("no addresses available to lease")
	}

	if iface.index.byAddr[lease.IP] == lease {
		err = iface.index.drop(ctx, lease, iface)
		if err != nil {
			return nil, fmt.Errorf("deleting expired lease: %w", err)
		}
	} else {
		// The lease has been allocated but not yet committed.  Remove it from
		// iface by its old hardware address, so that it isn't reused by its
		// previous client as well as the new one.
		iface.deleteLease(lease)
	}

	lease.HWAddr = slices.Clone(mac)
	if hostname != "" {
		lease.Hostname = hostname
	} else if lease.Hostname == "" {
		lease.Hostname = aghnet.GenerateHostname(lease.IP)
	}
	lease.IsStatic = false
	lease.setExpiry(now.Add(iface.leaseTTL))

	return lease, nil
}
