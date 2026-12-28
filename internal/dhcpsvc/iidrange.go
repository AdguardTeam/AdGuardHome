package dhcpsvc

import (
	"encoding/binary"
	"math"
	"net/netip"
)

// TODO(e.burkov):  Add fuzzing.

// iidRange is an inclusive range of IPv6 interface identifiers.
//
// See RFC 5453 Section 1.
type iidRange struct {
	start uint64
	end   uint64
}

// reservedIIDs are the reserved IPv6 interface identifiers, sorted by the
// start.  The server must not assign the addresses that use them.
//
// See RFC 9915 Section 13.1 and
// https://www.iana.org/assignments/ipv6-interface-ids.
var reservedIIDs = []iidRange{{
	// Subnet-Router Anycast, see RFC 4291.
	start: 0x0000_0000_0000_0000,
	end:   0x0000_0000_0000_0000,
}, {
	// The interface identifiers of the IANA Ethernet Block, see RFC 4291,
	// and Proxy Mobile IPv6, see RFC 6543.
	start: 0x0200_5EFF_FE00_0000,
	end:   0x0200_5EFF_FEFF_FFFF,
}, {
	// Reserved Subnet Anycast Addresses, see RFC 2526.
	start: 0xFDFF_FFFF_FFFF_FF80,
	end:   0xFDFF_FFFF_FFFF_FFFF,
}}

// iidFromAddr returns the higher 64 bits of addr, which contain the network
// prefix, and the lower 64 bits of addr, which are the interface identifier.
// addr must be a valid IPv6 address.
func iidFromAddr(addr netip.Addr) (hi, iid uint64) {
	b := addr.As16()

	return binary.BigEndian.Uint64(b[:8]), binary.BigEndian.Uint64(b[8:])
}

// joinIPv6 returns the IPv6 address from hi and iid, see [iidFromAddr].
func joinIPv6(hi, iid uint64) (addr netip.Addr) {
	var b [16]byte
	binary.BigEndian.PutUint64(b[:8], hi)
	binary.BigEndian.PutUint64(b[8:], iid)

	return netip.AddrFrom16(b)
}

// firstReservedAddr returns the first address from start to end inclusive that
// uses a reserved IPv6 interface identifier.  start and end must be valid IPv6
// addresses, start must be less than end, and the range must not be greater
// than [maxRangeLen].
//
// TODO(e.burkov):  Enhance this validation when the [maxRangeLen] constraint
// changes.
func firstReservedAddr(start, end netip.Addr) (addr netip.Addr, ok bool) {
	startHi, startIID := iidFromAddr(start)
	endHi, endIID := iidFromAddr(end)

	nextPrefix := startHi != endHi
	if nextPrefix {
		endIID = math.MaxUint64
	}

	for _, r := range reservedIIDs {
		iid := max(r.start, startIID)
		if iid <= min(r.end, endIID) {
			return joinIPv6(startHi, iid), true
		}
	}

	if nextPrefix {
		// The first address of the next prefix uses the Subnet-Router Anycast
		// interface identifier.
		return joinIPv6(endHi, 0), true
	}

	return netip.Addr{}, false
}
