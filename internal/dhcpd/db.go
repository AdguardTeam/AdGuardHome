// On-disk database for lease table

package dhcpd

import (
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/AdguardTeam/AdGuardHome/internal/aghos"
	"github.com/AdguardTeam/AdGuardHome/internal/dhcpsvc"
	"github.com/AdguardTeam/golibs/errors"
	"github.com/AdguardTeam/golibs/log"
	"github.com/google/renameio/v2/maybe"
)

const (
	// dataFilename contains saved leases.
	dataFilename = "leases.json"

	// dataVersion is the current version of the stored DHCP leases structure.
	dataVersion = 1
)

// dataLeases is the structure of the stored DHCP leases.
type dataLeases struct {
	// Version is the current version of the structure.
	Version int `json:"version"`

	// Leases is the list containing stored DHCP leases.
	Leases []*dbLease `json:"leases"`
}

// dbLease is the structure of stored lease.
type dbLease struct {
	Expiry   string     `json:"expires"`
	IP       netip.Addr `json:"ip"`
	Hostname string     `json:"hostname"`
	HWAddr   string     `json:"mac"`
	IsStatic bool       `json:"static"`
}

// fromLease converts *dhcpsvc.Lease to *dbLease.
func fromLease(l *dhcpsvc.Lease) (dl *dbLease) {
	var expiryStr string
	if !l.IsStatic {
		// The front-end is waiting for RFC 3999 format of the time value.  It
		// also shouldn't got an Expiry field for static leases.
		//
		// See https://github.com/AdguardTeam/AdGuardHome/issues/2692.
		expiryStr = l.Expiry.Format(time.RFC3339)
	}

	return &dbLease{
		Expiry:   expiryStr,
		Hostname: l.Hostname,
		HWAddr:   l.HWAddr.String(),
		IP:       l.IP,
		IsStatic: l.IsStatic,
	}
}

// toLease converts *dbLease to *dhcpsvc.Lease.
func (dl *dbLease) toLease() (l *dhcpsvc.Lease, err error) {
	mac, err := net.ParseMAC(dl.HWAddr)
	if err != nil {
		return nil, fmt.Errorf("parsing hardware address: %w", err)
	}

	expiry := time.Time{}
	if !dl.IsStatic {
		expiry, err = time.Parse(time.RFC3339, dl.Expiry)
		if err != nil {
			return nil, fmt.Errorf("parsing expiry time: %w", err)
		}
	}

	return &dhcpsvc.Lease{
		Expiry:   expiry,
		IP:       dl.IP,
		Hostname: dl.Hostname,
		HWAddr:   mac,
		IsStatic: dl.IsStatic,
	}, nil
}

// dbLoad loads stored leases.
func (s *server) dbLoad() (err error) {
	dl, err := readLeasesDB(s.conf.dbFilePath)
	if err != nil {
		return err
	}

	leases4, leases6 := leasesFromDB(dl.Leases)
	err = s.resetLoadedLeases(leases4, leases6)
	if err != nil {
		return err
	}

	log.Info(
		"dhcp: loaded leases v4:%d  v6:%d  total-read:%d from DB",
		len(leases4),
		len(leases6),
		len(dl.Leases),
	)

	applied, err := s.applyConfigStaticLeases()
	if err != nil {
		return fmt.Errorf("applying config static leases: %w", err)
	}

	if applied {
		err = s.dbStore()
		if err != nil {
			return fmt.Errorf("storing leases: %w", err)
		}
	}

	return nil
}

// readLeasesDB reads the stored lease database at path.  A missing file is
// treated as an empty database.
func readLeasesDB(path string) (dl *dataLeases, err error) {
	dl = &dataLeases{}

	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return dl, nil
		}

		return nil, fmt.Errorf("reading db: %w", err)
	}

	err = json.Unmarshal(data, dl)
	if err != nil {
		return nil, fmt.Errorf("decoding db: %w", err)
	}

	return dl, nil
}

// leasesFromDB converts the stored leases into DHCPv4 and DHCPv6 leases.
func leasesFromDB(leases []*dbLease) (leases4, leases6 []*dhcpsvc.Lease) {
	leases4 = []*dhcpsvc.Lease{}
	leases6 = []*dhcpsvc.Lease{}

	for _, l := range leases {
		lease, err := l.toLease()
		if err != nil {
			log.Info("dhcp: invalid lease: %s", err)

			continue
		}

		if lease.IP.Is4() {
			leases4 = append(leases4, lease)
		} else {
			leases6 = append(leases6, lease)
		}
	}

	return leases4, leases6
}

// resetLoadedLeases loads leases into the DHCP servers.
func (s *server) resetLoadedLeases(leases4, leases6 []*dhcpsvc.Lease) (err error) {
	err = s.srv4.ResetLeases(leases4)
	if err != nil {
		return fmt.Errorf("resetting dhcpv4 leases: %w", err)
	}

	if s.srv6 == nil {
		return nil
	}

	err = s.srv6.ResetLeases(leases6)
	if err != nil {
		return fmt.Errorf("resetting dhcpv6 leases: %w", err)
	}

	return nil
}

// dbStore stores DHCP leases.
func (s *server) dbStore() (err error) {
	// Use an empty slice here as opposed to nil so that it doesn't write
	// "null" into the database file if leases are empty.
	leases := []*dbLease{}

	for _, l := range s.srv4.getLeasesRef() {
		// Non-static leases with zero [dhcpsvc.Lease.Expiry] are the
		// uncommitted leases allocated during DHCPDISCOVER, and they must not
		// be persisted.
		//
		// See https://github.com/AdguardTeam/AdGuardHome/issues/8572.
		if !l.IsStatic && l.Expiry.IsZero() {
			continue
		}

		leases = append(leases, fromLease(l))
	}

	if s.srv6 != nil {
		for _, l := range s.srv6.getLeasesRef() {
			if !l.IsStatic && l.Expiry.IsZero() {
				continue
			}

			leases = append(leases, fromLease(l))
		}
	}

	return writeDB(s.conf.dbFilePath, leases)
}

// writeDB writes leases to file at path.
func writeDB(path string, leases []*dbLease) (err error) {
	defer func() { err = errors.Annotate(err, "writing db: %w") }()

	slices.SortFunc(leases, func(a, b *dbLease) (res int) {
		return strings.Compare(a.Hostname, b.Hostname)
	})

	dl := &dataLeases{
		Version: dataVersion,
		Leases:  leases,
	}

	buf, err := json.Marshal(dl)
	if err != nil {
		// Don't wrap the error since it's informative enough as is.
		return err
	}

	err = maybe.WriteFile(path, buf, aghos.DefaultPermFile)
	if err != nil {
		// Don't wrap the error since it's informative enough as is.
		return err
	}

	log.Info("dhcp: stored %d leases in %q", len(leases), path)

	return nil
}
