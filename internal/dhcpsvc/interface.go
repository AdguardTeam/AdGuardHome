package dhcpsvc

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/AdguardTeam/AdGuardHome/internal/aghnet"
	"github.com/AdguardTeam/golibs/errors"
	"github.com/AdguardTeam/golibs/logutil/slogutil"
	"github.com/AdguardTeam/golibs/timeutil"
)

// macKey contains hardware address as byte array of 6, 8, or 20 bytes.
//
// TODO(e.burkov):  Move to aghnet or even to netutil.  See AGDNS-4777.
//
// TODO(e.burkov):  Identify IPv4 clients by the hardware address and the client
// identifier option.  Identify IPv6 clients with DUID.
//
// TODO(e.burkov):  Consider naming variables of this type mk.
type macKey any

// macToKey converts mac into macKey, which is used as the key for the lease
// maps.  mac must be a valid hardware address of length 6, 8, or 20 bytes, see
// [netutil.ValidateMAC].
func macToKey(mac net.HardwareAddr) (key macKey) {
	switch len(mac) {
	case 6:
		return [6]byte(mac)
	case 8:
		return [8]byte(mac)
	case 20:
		return [20]byte(mac)
	default:
		panic(fmt.Errorf("invalid mac address %#v", mac))
	}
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

	// subnet is the network subnet of the interface.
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

	// readTimeout is the maximum duration to wait for incoming packets on the
	// network device.
	readTimeout time.Duration
}

// reset clears the leases and the occupied offsets of iface for reuse.
func (iface *netInterface) reset() {
	clear(iface.leases)
	iface.leasedOffsets = newBitSet()
}

// addLease inserts the given lease into iface.  It returns an error if the
// lease can't be inserted.  l must not be nil.  iface.indexMu must be locked.
func (iface *netInterface) addLease(l *Lease) (err error) {
	mk := macToKey(l.HWAddr)
	_, found := iface.leases[mk]
	if found {
		return fmt.Errorf("lease for mac %s already exists", l.HWAddr)
	}

	iface.leases[mk] = l

	// Don't set the offsets for the addresses outside of the range, as that
	// would wrongly mark the first one occupied.
	if off, ok := iface.addrSpace.offset(l.IP); ok {
		iface.leasedOffsets.set(off, true)
	}

	return nil
}

// updateLease replaces an existing lease within iface with the given one.  It
// returns an error if there is no lease with such hardware address.  l must not
// be nil.  iface.indexMu must be locked.
func (iface *netInterface) updateLease(l *Lease) (prev *Lease, err error) {
	mk := macToKey(l.HWAddr)
	prev, found := iface.leases[mk]
	if !found {
		return nil, fmt.Errorf("no lease for mac %s", l.HWAddr)
	}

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

	iface.leases[mk] = l

	return prev, nil
}

// removeLease removes an existing lease from iface.  It returns an error if
// there is no lease equal to l.  l must not be nil.  iface.indexMu must be
// locked.
func (iface *netInterface) removeLease(l *Lease) (err error) {
	mk := macToKey(l.HWAddr)
	_, found := iface.leases[mk]
	if !found {
		return fmt.Errorf("no lease for mac %s", l.HWAddr)
	}

	delete(iface.leases, mk)

	// Don't clear the offsets for the addresses outside of the range, as that
	// would wrongly mark the first one free.
	if off, ok := iface.addrSpace.offset(l.IP); ok {
		iface.leasedOffsets.set(off, false)
	}

	return nil
}

// blockLease marks l as blocked for a configured TTL, as reported by
// [Lease.IsBlocked].  It removes the lease from iface, freeing the client's
// hardware address and hostname mappings, but keeps the address occupied so
// that it's not handed out to any client before the restart.  It also stores
// the index, ensuring that the blocked lease is in it even if it hasn't been
// committed yet.  iface.indexMu must be locked, l must not be nil.
//
// TODO(e.burkov):  Unblock the addresses when their blocking expires without a
// restart.
func (iface *netInterface) blockLease(
	ctx context.Context,
	l *Lease,
	now time.Time,
) (err error) {
	// Do not use [netInterface.removeLease] here, as it clears the
	// leasedOffsets bit, while the blocked address must stay excluded from
	// allocation.
	delete(iface.leases, macToKey(l.HWAddr))

	// The lease may be committed and indexed by its hostname.  Free that
	// mapping, so that the other clients could claim it, while the address
	// itself stays blocked.
	if name := strings.ToLower(l.Hostname); name != "" && iface.index.byName[name] == l {
		delete(iface.index.byName, name)
	}

	l.HWAddr = blockedHardwareAddr
	l.Hostname = ""
	l.Expiry = now.Add(iface.leaseTTL)
	l.IsStatic = false

	// Make sure the address is marked occupied even if the lease hasn't been
	// committed yet, e.g. when it has been refused during allocation.  Blocked
	// leases also has no hostname.
	if off, ok := iface.addrSpace.offset(l.IP); ok {
		iface.leasedOffsets.set(off, true)
	}
	iface.index.byAddr[l.IP] = l

	err = iface.index.dbStore(ctx)
	if err != nil {
		return fmt.Errorf("storing index: %w", err)
	}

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

	err = iface.index.remove(ctx, lease, iface)
	if err != nil {
		// The lease may have been allocated but not yet committed.
		iface.logger.DebugContext(ctx, "deleting expired lease", slogutil.KeyError, err)

		// Remove the lease from iface by its old hardware address, so that it
		// isn't reused by its previous client as well as the new one.
		delete(iface.leases, macToKey(lease.HWAddr))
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
