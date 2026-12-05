package querylog

import (
	"context"
	"log/slog"
	"slices"
	"strings"

	"github.com/AdguardTeam/AdGuardHome/internal/filtering"
	"github.com/AdguardTeam/golibs/stringutil"
)

type criterionType int

const (
	// ctTerm is for searching by the domain name, the client's IP address, the
	// client's ID or the client's name.  The domain name search supports IDNAs.
	ctTerm criterionType = iota

	// ctReason is for searching by the filtering reason.
	ctReason
)

// reasonCodes is a set of all valid reason codes.
var reasonCodes = [...]string{
	filtering.NotFilteredAllowList:   "1",
	filtering.NotFilteredError:       "2",
	filtering.FilteredBlockList:      "3",
	filtering.FilteredSafeBrowsing:   "4",
	filtering.FilteredParental:       "5",
	filtering.FilteredInvalid:        "6",
	filtering.FilteredSafeSearch:     "7",
	filtering.FilteredBlockedService: "8",
	filtering.Rewritten:              "9",
	filtering.RewrittenAutoHosts:     "10",
	filtering.RewrittenRule:          "11",
}

// searchCriterion is a search criterion that is used to match a record.
type searchCriterion struct {
	// value is the target value for searching.  If
	// [searchCriterion.criterionType] is [ctTerm] or [ctFilteringStatus] value
	// must not be empty.
	value string

	// asciiVal is the ASCII representation of value for matching IDNA domain
	// names.  It is used by [ctTerm].
	asciiVal string

	// values is a list of target values for searching.  It is used by
	// [ctReason] type.
	values []string

	// criterionType is the type of search criterion.  It must be one of:
	//	- [ctTerm]
	//	- [ctFilteringStatus]
	//	- [ctReason]
	criterionType criterionType

	// strict, if true, means that the criterion must be applied to the whole
	// value rather than the part of it.  That is, equality and not containment.
	// It is used by [ctTerm].
	strict bool
}

func ctDomainOrClientCaseStrict(
	term string,
	asciiTerm string,
	clientID string,
	name string,
	host string,
	ip string,
) (ok bool) {
	return strings.EqualFold(host, term) ||
		(asciiTerm != "" && strings.EqualFold(host, asciiTerm)) ||
		strings.EqualFold(clientID, term) ||
		strings.EqualFold(ip, term) ||
		strings.EqualFold(name, term)
}

func ctDomainOrClientCaseNonStrict(
	term string,
	asciiTerm string,
	clientID string,
	name string,
	host string,
	ip string,
) (ok bool) {
	return stringutil.ContainsFold(clientID, term) ||
		stringutil.ContainsFold(host, term) ||
		(asciiTerm != "" && stringutil.ContainsFold(host, asciiTerm)) ||
		stringutil.ContainsFold(ip, term) ||
		stringutil.ContainsFold(name, term)
}

// quickMatch quickly checks if the line matches the given search criterion.
// It returns false if the like doesn't match.  This method is only here for
// optimization purposes.  logger and findClient must not be nil.
func (c *searchCriterion) quickMatch(
	ctx context.Context,
	logger *slog.Logger,
	line string,
	findClient quickMatchClientFunc,
) (ok bool) {
	switch c.criterionType {
	case ctTerm:
		host := readJSONValue(line, `"QH":"`)
		ip := readJSONValue(line, `"IP":"`)
		clientID := readJSONValue(line, `"CID":"`)

		var name string
		if cli := findClient(ctx, logger, clientID, ip); cli != nil {
			name = cli.Name
		}

		if c.strict {
			return ctDomainOrClientCaseStrict(c.value, c.asciiVal, clientID, name, host, ip)
		}

		return ctDomainOrClientCaseNonStrict(c.value, c.asciiVal, clientID, name, host, ip)
	case ctFilteringStatus:
		// TODO(a.garipov):  Remove once the old frontend is completely gone.
		return c.quickMatchFilteringStatus(line)
	case ctReason:
		reason, ok := readQLogReason(line)
		if !ok {
			return false
		}

		return slices.Contains(c.values, reason.String())
	default:
		return true
	}
}

// readQLogReason reads the filtering reason from the query log line.  ok is
// false if the reason is present but isn't a known reason code.
func readQLogReason(line string) (r filtering.Reason, ok bool) {
	reasonCode := readJSONNumericValue(line, `"Reason":`)
	if reasonCode == "" {
		// For [filtering.NotFilteredNotFound] reason can be empty.
		return filtering.NotFilteredNotFound, true
	}

	idx := slices.Index(reasonCodes[:], reasonCode)
	if idx == -1 {
		return 0, false
	}

	return filtering.Reason(idx), true
}

// match checks if the log entry matches this search criterion.  entry must not
// be nil.
func (c *searchCriterion) match(entry *logEntry) bool {
	switch c.criterionType {
	case ctTerm:
		return c.ctDomainOrClientCase(entry)
	case ctReason:
		// TODO(f.setrakov): Consider comparing [filtering.Reason] instead of
		// strings.
		return slices.Contains(c.values, entry.Result.Reason.String())
	case ctFilteringStatus:
		// TODO(a.garipov):  Remove once the old frontend is completely gone.
		return c.ctFilteringStatusCase(entry.Result.Reason, entry.Result.IsFiltered)
	}

	return false
}

func (c *searchCriterion) ctDomainOrClientCase(e *logEntry) bool {
	clientID := e.ClientID
	host := e.QHost

	var name string
	if e.client != nil {
		name = e.client.Name
	}

	ip := e.IP.String()
	if c.strict {
		return ctDomainOrClientCaseStrict(c.value, c.asciiVal, clientID, name, host, ip)
	}

	return ctDomainOrClientCaseNonStrict(c.value, c.asciiVal, clientID, name, host, ip)
}
