package filtering

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/AdguardTeam/AdGuardHome/internal/aghos"
	"github.com/AdguardTeam/AdGuardHome/internal/aghrenameio"
	"github.com/AdguardTeam/AdGuardHome/internal/filtering/rulelist"
	"github.com/AdguardTeam/golibs/container"
	"github.com/AdguardTeam/golibs/errors"
	"github.com/AdguardTeam/golibs/ioutil"
	"github.com/AdguardTeam/golibs/logutil/slogutil"
	"github.com/AdguardTeam/golibs/netutil/urlutil"
)

// filterDir is the subdirectory of a data directory to store downloaded
// filters.
const filterDir = "filters"

// FilterYAML represents a filter list in the configuration file.
//
// TODO(e.burkov):  Investigate if the field ordering is important.
type FilterYAML struct {
	Enabled bool
	// TODO(m.kazantsev):  Refactor.
	URL         string    // URL or a file path
	Name        string    `yaml:"name"`
	RulesCount  int       `yaml:"-"`
	LastUpdated time.Time `yaml:"-"`
	checksum    uint32    // checksum of the file data
	white       bool

	// UID is the unique ID of the filter.
	UID rulelist.UID `yaml:"uid"`

	Filter `yaml:",inline"`
}

// Clear filter rules
func (filter *FilterYAML) unload() {
	filter.RulesCount = 0
	filter.checksum = 0
}

// Path to the filter contents
func (filter *FilterYAML) Path(dataDir string) string {
	return filepath.Join(
		dataDir,
		filterDir,
		strconv.FormatUint(uint64(filter.ID), 10)+".txt",
	)
}

// ensureName sets provided title or default name for the filter if it doesn't
// have name already.
func (filter *FilterYAML) ensureName(title string) {
	if filter.Name != "" {
		return
	}

	if title != "" {
		filter.Name = title

		return
	}

	filter.Name = fmt.Sprintf("List %d", filter.ID)
}

// toInternal converts the filter into a rule-list filter for the new rule-list
// storage.  Local file paths must match one of safeFSPatterns.
func (filter *FilterYAML) toInternal(safeFSPatterns []string) (flt *rulelist.Filter, err error) {
	u, err := parseFilterURL(filter.URL)
	if err != nil {
		return nil, fmt.Errorf("parsing url: %w", err)
	}

	if u.Scheme == urlutil.SchemeFile {
		u.Path = filepath.Clean(u.Path)
		if !filepath.IsAbs(u.Path) {
			return nil, fmt.Errorf("path %q is not absolute", u.Path)
		} else if !pathMatchesAny(safeFSPatterns, u.Path) {
			return nil, fmt.Errorf("path %q does not match safe patterns", u.Path)
		}
	}

	return rulelist.NewFilter(&rulelist.FilterConfig{
		URL:         u,
		Name:        filter.Name,
		UID:         filter.UID,
		URLFilterID: filter.ID,
		Enabled:     filter.Enabled,
	})
}

// parseFilterURL parses the given urlStr into an [url.URL].  Absolute file
// paths are converted into file URLs.
func parseFilterURL(urlStr string) (u *url.URL, err error) {
	if filepath.IsAbs(urlStr) {
		return &url.URL{
			Scheme: urlutil.SchemeFile,
			Path:   filepath.Clean(urlStr),
		}, nil
	}

	u, err = url.Parse(urlStr)
	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			// Return only the underlying error.
			return nil, urlErr.Err
		}

		return nil, err
	}

	return u, nil
}

// toRuleListFilters converts flts into rule-list filters.  Invalid filters are
// logged and skipped.
func (d *DNSFilter) toRuleListFilters(
	ctx context.Context,
	flts []FilterYAML,
) (res []*rulelist.Filter) {
	res = make([]*rulelist.Filter, 0, len(flts))
	for _, f := range flts {
		flt, err := f.toInternal(d.safeFSPatterns)
		if err != nil {
			d.logger.WarnContext(ctx, "filter to rule-list", "id", f.ID, slogutil.KeyError, err)

			continue
		}

		res = append(res, flt)
	}

	return res
}

const (
	// errFilterNotExist is returned from [filterSetProperties] when there are
	// no lists with the desired URL to update.
	//
	// TODO(e.burkov):  Use wherever the same error is needed.
	errFilterNotExist errors.Error = "url doesn't exist"

	// errFilterExists is returned from [filterSetProperties] when there is
	// another filter having the same URL as the one updated.
	//
	// TODO(e.burkov):  Use wherever the same error is needed.
	errFilterExists errors.Error = "url already exists"
)

// filterSetProperties updates the filter with the given uid with the values of
// newList, updating it afterwards if needed.  Returns true if the filtering
// engine restart is required.
func (d *DNSFilter) filterSetProperties(
	ctx context.Context,
	uid rulelist.UID,
	newList FilterYAML,
	isAllowlist bool,
) (shouldRestart bool, err error) {
	d.conf.filtersMu.Lock()
	defer d.conf.filtersMu.Unlock()

	filters := d.conf.Filters
	if isAllowlist {
		filters = d.conf.WhitelistFilters
	}

	i := slices.IndexFunc(filters, func(flt FilterYAML) bool { return flt.UID == uid })
	if i == -1 {
		return false, errFilterNotExist
	}

	flt := &filters[i]
	d.logger.DebugContext(ctx, "updating filter", "name", newList.Name, "old_id", flt.ID)

	defer func(
		oldURL, oldName string,
		oldEnabled bool,
		oldUpdated time.Time,
		oldRulesCount int,
		oldChecksum uint32,
	) {
		if err != nil {
			flt.URL = oldURL
			flt.Name = oldName
			flt.Enabled = oldEnabled
			flt.LastUpdated = oldUpdated
			flt.RulesCount = oldRulesCount
			flt.checksum = oldChecksum
		}
	}(
		flt.URL,
		flt.Name,
		flt.Enabled,
		flt.LastUpdated,
		flt.RulesCount,
		flt.checksum,
	)

	flt.Name = newList.Name

	if flt.URL != newList.URL {
		if d.filterExistsLocked(newList.URL) {
			return false, errFilterExists
		}

		shouldRestart = true

		flt.URL = newList.URL
		flt.LastUpdated = time.Time{}
		flt.unload()
	}

	if flt.Enabled != newList.Enabled {
		flt.Enabled = newList.Enabled
		shouldRestart = true
	}

	if !flt.Enabled {
		// TODO(e.burkov):  The validation of the contents of the new URL is
		// currently skipped if the rule list is disabled.  This makes it
		// possible to set a bad rules source, but the validation should still
		// kick in when the filter is enabled.  Consider changing this behavior
		// to be stricter.
		flt.unload()

		return shouldRestart, err
	}

	if !shouldRestart {
		return false, nil
	}

	_, err = d.update(flt)

	return true, err
}

// findFilter returns a copy of the filter with listURL from the corresponding
// list.  ok is false if there is no such filter.
func (d *DNSFilter) findFilter(listURL string, isAllowlist bool) (flt FilterYAML, ok bool) {
	d.conf.filtersMu.RLock()
	defer d.conf.filtersMu.RUnlock()

	filters := d.conf.Filters
	if isAllowlist {
		filters = d.conf.WhitelistFilters
	}

	i := slices.IndexFunc(filters, func(f FilterYAML) bool { return f.URL == listURL })
	if i == -1 {
		return FilterYAML{}, false
	}

	return filters[i], true
}

// findFilterByUID returns a copy of the filter with uid from the corresponding
// list.  ok is false if there is no such filter.
func (d *DNSFilter) findFilterByUID(uid rulelist.UID, isAllowlist bool) (flt FilterYAML, ok bool) {
	d.conf.filtersMu.RLock()
	defer d.conf.filtersMu.RUnlock()

	filters := d.conf.Filters
	if isAllowlist {
		filters = d.conf.WhitelistFilters
	}

	i := slices.IndexFunc(filters, func(f FilterYAML) bool { return f.UID == uid })
	if i == -1 {
		return FilterYAML{}, false
	}

	return filters[i], true
}

// updateStorageFilter updates current rule-list storage for the filter with the
// given uid, removing it and, if it is enabled, adding it back.
func (d *DNSFilter) updateStorageFilter(
	ctx context.Context,
	uid rulelist.UID,
	isAllowlist bool,
) (err error) {
	flt, ok := d.findFilterByUID(uid, isAllowlist)
	if !ok {
		return nil
	}

	strg := d.currentStorage()
	if strg == nil {
		d.logger.DebugContext(ctx, "storage is not initialized")

		return nil
	}

	var rlFlt *rulelist.Filter
	if flt.Enabled {
		rlFlt, err = flt.toInternal(d.safeFSPatterns)
		if err != nil {
			return fmt.Errorf("converting filter: %w", err)
		}
	}

	err = strg.RemoveFilters(ctx, []rulelist.UID{flt.UID})
	if err != nil {
		return fmt.Errorf("removing filter: %w", err)
	}

	if !flt.Enabled {
		return nil
	}

	return d.addRulelistFilterToStorage(ctx, strg, rlFlt, isAllowlist)
}

// addFilterToStorage adds flt to the current rule-list storage.  isAllowlist
// selects the allowlist.
func (d *DNSFilter) addFilterToStorage(
	ctx context.Context,
	flt FilterYAML,
	isAllowlist bool,
) (err error) {
	strg := d.currentStorage()
	if strg == nil {
		d.logger.DebugContext(ctx, "storage is not initialized")

		return nil
	}

	rlFlt, err := flt.toInternal(d.safeFSPatterns)
	if err != nil {
		return fmt.Errorf("converting filter: %w", err)
	}

	return d.addRulelistFilterToStorage(ctx, strg, rlFlt, isAllowlist)
}

// addRulelistFilterToStorage adds flt to the rule-list storage strg.
// isAllowlist selects the allowlist.  flt and strg must not be nil.
func (d *DNSFilter) addRulelistFilterToStorage(
	ctx context.Context,
	strg rulelist.Storage,
	flt *rulelist.Filter,
	isAllowlist bool,
) (err error) {
	if isAllowlist {
		return strg.AddFilters(ctx, nil, []*rulelist.Filter{flt})
	}

	return strg.AddFilters(ctx, []*rulelist.Filter{flt}, nil)
}

// filterExists returns true if a filter with the same url exists in d.  It's
// safe for concurrent use.
func (d *DNSFilter) filterExists(url string) (ok bool) {
	d.conf.filtersMu.RLock()
	defer d.conf.filtersMu.RUnlock()

	r := d.filterExistsLocked(url)

	return r
}

// filterExistsLocked returns true if d contains the filter with the same url.
// d.filtersMu is expected to be locked.
func (d *DNSFilter) filterExistsLocked(url string) (ok bool) {
	for _, f := range d.conf.Filters {
		if f.URL == url {
			return true
		}
	}

	for _, f := range d.conf.WhitelistFilters {
		if f.URL == url {
			return true
		}
	}

	return false
}

// filterAdd adds a new filter to d.  It returns an error if a filter with the
// same URL already exists.
func (d *DNSFilter) filterAdd(flt FilterYAML) (err error) {
	defer func() { err = errors.Annotate(err, "adding filter: %w") }()

	d.conf.filtersMu.Lock()
	defer d.conf.filtersMu.Unlock()

	// Check for duplicates.
	if d.filterExistsLocked(flt.URL) {
		return errFilterExists
	}

	if flt.UID == (rulelist.UID{}) {
		flt.UID = rulelist.NewUID()
	}

	if flt.white {
		d.conf.WhitelistFilters = append(d.conf.WhitelistFilters, flt)
	} else {
		d.conf.Filters = append(d.conf.Filters, flt)
	}

	return nil
}

// loadFilters loads filters from the disk.
func (d *DNSFilter) loadFilters(ctx context.Context, flts []FilterYAML) {
	for i := range flts {
		flt := &flts[i]

		if flt.ID == 0 {
			newID := d.idGen.next()
			d.logger.WarnContext(ctx, "filter has no id", "idx", i, "new_id", newID)

			flt.ID = newID
		}

		if flt.UID == (rulelist.UID{}) {
			newUID := rulelist.NewUID()
			d.logger.WarnContext(ctx, "filter has no uid", "idx", i, "new_uid", newUID)

			flt.UID = newUID
		}

		if !flt.Enabled {
			// No need to load a filter that is not enabled.
			continue
		}

		err := d.load(ctx, flt)
		if err != nil {
			d.logger.ErrorContext(ctx, "loading filter", "id", flt.ID, slogutil.KeyError, err)
		}
	}
}

func deduplicateFilters(filters []FilterYAML) (deduplicated []FilterYAML) {
	urls := container.NewMapSet[string]()
	lastIdx := 0

	for _, filter := range filters {
		if !urls.Has(filter.URL) {
			urls.Add(filter.URL)
			filters[lastIdx] = filter
			lastIdx++
		}
	}

	return filters[:lastIdx]
}

// tryRefreshFilters is like [refreshFilters], but backs down if the update is
// already going on.
//
// TODO(e.burkov):  Get rid of the concurrency pattern which requires the
// [sync.Mutex.TryLock].
func (d *DNSFilter) tryRefreshFilters(block, allow, force bool) (updated int, isNetworkErr, ok bool) {
	if ok = d.refreshLock.TryLock(); !ok {
		return 0, false, false
	}
	defer d.refreshLock.Unlock()

	updated, isNetworkErr = d.refreshFiltersIntl(block, allow, force)

	return updated, isNetworkErr, ok
}

// listsToUpdate returns the slice of filter lists that could be updated.
func (d *DNSFilter) listsToUpdate(filters *[]FilterYAML, force bool) (toUpd []FilterYAML) {
	now := time.Now()

	d.conf.filtersMu.RLock()
	defer d.conf.filtersMu.RUnlock()

	for i := range *filters {
		flt := &(*filters)[i] // otherwise we will be operating on a copy

		if !flt.Enabled {
			continue
		}

		if !force {
			exp := flt.LastUpdated.Add(time.Duration(d.conf.FiltersUpdateIntervalHours) * time.Hour)
			if now.Before(exp) {
				continue
			}
		}

		toUpd = append(toUpd, FilterYAML{
			ID:       flt.ID,
			URL:      flt.URL,
			Name:     flt.Name,
			checksum: flt.checksum,
		})
	}

	return toUpd
}

// refreshFiltersArray updates the filters array and returns the number of
// filters that have been refreshed.  updateFlags is true if filter data has
// changed.
func (d *DNSFilter) refreshFiltersArray(
	ctx context.Context,
	filters *[]FilterYAML,
	force bool,
) (updateCount int, updateFilters []FilterYAML, updateFlags []bool, isNetErr bool) {
	updateFilters = d.listsToUpdate(filters, force)
	if len(updateFilters) == 0 {
		return 0, nil, nil, false
	}

	failNum, updateFlags := d.updateFilterList(ctx, updateFilters)
	if failNum == len(updateFilters) {
		return 0, nil, nil, true
	}

	d.conf.filtersMu.Lock()
	defer d.conf.filtersMu.Unlock()

	updateCount = d.syncUpdatedFilters(ctx, filters, updateFilters, updateFlags)

	return updateCount, updateFilters, updateFlags, false
}

// updateFilterList updates each filter in updateFilters and returns the number
// of failures and the updateFlags slice aligned with updateFilters indicating
// whether each filter's data changed.
func (d *DNSFilter) updateFilterList(
	ctx context.Context,
	updateFilters []FilterYAML,
) (failNum int, updateFlags []bool) {
	for i := range updateFilters {
		uf := &updateFilters[i]
		updated, err := d.update(uf)
		updateFlags = append(updateFlags, updated)
		if err != nil {
			failNum++
			d.logger.ErrorContext(ctx, "updating filter", "id", uf.ID, slogutil.KeyError, err)
		}
	}

	return failNum, updateFlags
}

// syncUpdatedFilters syncs updated filters back to the original filters slice
// and returns the updateCount.  filters must not be nil.  updateFlags must
// align with updateFilters.  d.conf.filtersMu must be locked.
func (d *DNSFilter) syncUpdatedFilters(
	ctx context.Context,
	filters *[]FilterYAML,
	updateFilters []FilterYAML,
	updateFlags []bool,
) (updateCount int) {
	for i := range updateFilters {
		uf := &updateFilters[i]
		updated := updateFlags[i]

		for k := range *filters {
			f := &(*filters)[k]
			if f.ID != uf.ID || f.URL != uf.URL {
				continue
			}

			f.LastUpdated = uf.LastUpdated
			if !updated {
				continue
			}

			d.logger.InfoContext(
				ctx,
				"updated filter",
				"id", f.ID,
				"rules_count", uf.RulesCount,
				"prev_rules_count", f.RulesCount,
			)

			f.Name = uf.Name
			f.RulesCount = uf.RulesCount
			f.checksum = uf.checksum
			updateCount++
		}
	}

	return updateCount
}

// refreshFiltersIntl checks filters and updates them if necessary.  If force is
// true, it ignores the filter.LastUpdated field value.
//
// Algorithm:
//
//  1. Get the list of filters to be updated.  For each filter, run the download
//     and checksum check operation.  Store downloaded data in a temporary file
//     inside data/filters directory
//
//  2. For each filter, if filter data hasn't changed, just set new update time
//     on file.  Otherwise, rename the temporary file (<temp> -> 1.txt).  Note
//     that this method works only on Unix systems.  On Windows, don't pass
//     files to filtering, pass the whole data.
//
// refreshFiltersIntl returns the number of updated filters.  It also returns
// true if there was a network error and nothing could be updated.
//
// TODO(a.garipov, e.burkov): What the hell?
func (d *DNSFilter) refreshFiltersIntl(block, allow, force bool) (int, bool) {
	ctx := context.TODO()

	updNum := 0
	d.logger.DebugContext(ctx, "starting update")
	defer func() {
		d.logger.DebugContext(ctx, "finished update", "updated", updNum)
	}()

	var lists []FilterYAML
	var toUpd []bool
	isNetErr := false

	if block {
		updNum, lists, toUpd, isNetErr = d.refreshFiltersArray(ctx, &d.conf.Filters, force)
	}
	if allow {
		updNumAl, listsAl, toUpdAl, isNetErrAl := d.refreshFiltersArray(
			ctx,
			&d.conf.WhitelistFilters,
			force,
		)

		updNum += updNumAl
		lists = append(lists, listsAl...)
		toUpd = append(toUpd, toUpdAl...)
		isNetErr = isNetErr || isNetErrAl
	}
	if isNetErr {
		return 0, true
	}

	if updNum == 0 {
		return 0, false
	}

	d.EnableFilters(false)

	for i := range lists {
		if toUpd[i] {
			removeOldFilterFile(ctx, d.logger, lists[i].Path(d.conf.DataDir))
		}
	}

	return updNum, false
}

// removeOldFilterFile deletes the old filter file and logs any error at the
// appropriate level.  l must not be nil.
func removeOldFilterFile(ctx context.Context, l *slog.Logger, fltPath string) {
	err := os.Remove(fltPath + ".old")
	if err == nil {
		return
	}

	lvl := slog.LevelWarn
	if errors.Is(err, os.ErrNotExist) {
		lvl = slog.LevelDebug
	}

	l.Log(ctx, lvl, "removing old filter", "path", fltPath, slogutil.KeyError, err)
}

// update refreshes filter's content and a/mtimes of it's file.
func (d *DNSFilter) update(filter *FilterYAML) (b bool, err error) {
	ctx := context.TODO()

	b, err = d.updateIntl(ctx, filter)
	filter.LastUpdated = time.Now()
	if !b {
		chErr := os.Chtimes(
			filter.Path(d.conf.DataDir),
			filter.LastUpdated,
			filter.LastUpdated,
		)
		if chErr != nil {
			d.logger.ErrorContext(ctx, "changing last modified time", slogutil.KeyError, chErr)
		}
	}

	return b, err
}

// updateIntl updates the flt rewriting it's actual file.  It returns true if
// the actual update has been performed.  flt must not be nil.
func (d *DNSFilter) updateIntl(ctx context.Context, flt *FilterYAML) (ok bool, err error) {
	d.logger.DebugContext(ctx, "downloading update for filter", "id", flt.ID)

	var res *rulelist.ParseResult

	tmpFile, err := aghrenameio.NewPendingFile(flt.Path(d.conf.DataDir), aghos.DefaultPermFile)
	if err != nil {
		// Don't wrap the error because it's informative enough as is.
		return false, err
	}
	defer func() { err = d.finalizeUpdate(ctx, tmpFile, flt, res, err, ok) }()

	if filepath.IsAbs(flt.URL) {
		// Initialise this variable to avoid any confusion.
		path := flt.URL

		res, err = d.readFromFile(tmpFile, path)
	} else {
		res, err = d.readFromHTTP(tmpFile, flt.URL)
	}

	if err != nil {
		// Don't wrap the error because it's informative enough as is.
		return false, err
	}

	return res.Checksum != flt.checksum, nil
}

// readFromHTTP reads filter data from urlStr via HTTP and parses it into the
// tmpFile file.  tmpFile must not be nil.  urlStr must be a valid URL.
func (d *DNSFilter) readFromHTTP(
	tmpFile aghrenameio.PendingFile,
	urlStr string,
) (res *rulelist.ParseResult, err error) {
	resp, err := d.conf.HTTPClient.Get(urlStr)
	if err != nil {
		// Don't wrap the error because it's informative enough as is.
		return nil, err
	}
	defer func() { err = errors.WithDeferred(err, resp.Body.Close()) }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("got status code %d, want %d", resp.StatusCode, http.StatusOK)
	}

	bufPtr := d.bufPool.Get()
	defer d.bufPool.Put(bufPtr)

	p := rulelist.NewParser()
	httpBody := ioutil.LimitReader(resp.Body, d.conf.MaxHTTPSize.Bytes())

	return p.Parse(tmpFile, httpBody, *bufPtr)
}

// readFromFile reads filter data from a file located at path and parses it into
// the tmpFile file.  tmpFile must not be nil.  path must be a valid filepath.
func (d *DNSFilter) readFromFile(
	tmpFile aghrenameio.PendingFile,
	path string,
) (res *rulelist.ParseResult, err error) {
	path = filepath.Clean(path)

	if !pathMatchesAny(d.safeFSPatterns, path) {
		return nil, fmt.Errorf("path %q does not match safe patterns", path)
	}

	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("opening file: %w", err)
	}
	defer func() { err = errors.WithDeferred(err, file.Close()) }()

	bufPtr := d.bufPool.Get()
	defer d.bufPool.Put(bufPtr)

	p := rulelist.NewParser()

	return p.Parse(tmpFile, file, *bufPtr)
}

// finalizeUpdate closes and gets rid of temporary file f with filter's content
// according to updated.  It also saves new values of flt's name, rules number
// and checksum if succeeded.
func (d *DNSFilter) finalizeUpdate(
	ctx context.Context,
	file aghrenameio.PendingFile,
	flt *FilterYAML,
	res *rulelist.ParseResult,
	returned error,
	updated bool,
) (err error) {
	id := flt.ID
	if !updated {
		if returned == nil {
			d.logger.DebugContext(ctx, "skipping filter with no changes", "id", id)
		}

		return errors.WithDeferred(returned, file.Cleanup())
	}

	d.logger.InfoContext(ctx, "saving contents", "id", id, "path", flt.Path(d.conf.DataDir))

	err = file.CloseReplace()
	if err != nil {
		return fmt.Errorf("finalizing update: %w", err)
	}

	rulesCount := res.RulesCount
	d.logger.InfoContext(
		ctx,
		"filter updated",
		"id", id,
		"bytes_written", res.BytesWritten,
		"rules_count", rulesCount,
	)

	flt.ensureName(res.Title)
	flt.checksum = res.Checksum
	flt.RulesCount = rulesCount

	return nil
}

// loads filter contents from the file in dataDir
func (d *DNSFilter) load(ctx context.Context, flt *FilterYAML) (err error) {
	fileName := flt.Path(d.conf.DataDir)

	d.logger.DebugContext(ctx, "loading filter", "id", flt.ID, "path", fileName)

	// #nosec G304 -- Assume that fileName is always within DataDir.
	file, err := os.Open(fileName)
	if errors.Is(err, os.ErrNotExist) {
		// Do nothing, file doesn't exist.
		return nil
	} else if err != nil {
		return fmt.Errorf("opening filter file: %w", err)
	}
	defer func() { err = errors.WithDeferred(err, file.Close()) }()

	st, err := file.Stat()
	if err != nil {
		return fmt.Errorf("getting filter file stat: %w", err)
	}

	d.logger.DebugContext(ctx, "filter file", "id", flt.ID, "path", fileName, "len", st.Size())

	bufPtr := d.bufPool.Get()
	defer d.bufPool.Put(bufPtr)

	p := rulelist.NewParser()
	res, err := p.Parse(io.Discard, file, *bufPtr)
	if err != nil {
		return fmt.Errorf("parsing filter file: %w", err)
	}

	flt.ensureName(res.Title)
	flt.RulesCount, flt.checksum, flt.LastUpdated = res.RulesCount, res.Checksum, st.ModTime()

	return nil
}

// EnableFilters enables filters.
func (d *DNSFilter) EnableFilters(async bool) {
	d.conf.filtersMu.RLock()
	defer d.conf.filtersMu.RUnlock()

	d.enableFiltersLocked(context.TODO(), async)
}

// enableFiltersLocked enables filters under the conf.filtersMu lock.
func (d *DNSFilter) enableFiltersLocked(ctx context.Context, async bool) {
	filters := make([]Filter, 1, len(d.conf.Filters)+len(d.conf.WhitelistFilters)+1)
	filters[0] = Filter{
		ID:   rulelist.IDCustom,
		Data: []byte(strings.Join(d.conf.UserRules, "\n")),
	}

	for _, filter := range d.conf.Filters {
		if !filter.Enabled {
			continue
		}

		filters = append(filters, Filter{
			ID:       filter.ID,
			FilePath: filter.Path(d.conf.DataDir),
		})
	}

	var allowFilters []Filter
	for _, filter := range d.conf.WhitelistFilters {
		if !filter.Enabled {
			continue
		}

		allowFilters = append(allowFilters, Filter{
			ID:       filter.ID,
			FilePath: filter.Path(d.conf.DataDir),
		})
	}

	err := d.setFilters(ctx, filters, allowFilters, async)
	if err != nil {
		d.logger.ErrorContext(ctx, "enabling filters", slogutil.KeyError, err)
	}

	d.SetEnabled(d.conf.FilteringEnabled)
}

// ApplyAdditionalFiltering enhances the provided filtering settings with
// blocked services and client-specific configurations.
func (d *DNSFilter) ApplyAdditionalFiltering(cliAddr netip.Addr, clientID string, setts *Settings) {
	setts.ClientIP = cliAddr

	d.ApplyBlockedServices(setts)
	d.applyClientFiltering(clientID, cliAddr, setts)
	if setts.BlockedServices != nil {
		// TODO(e.burkov):  Get rid of this crutch.
		setts.ServicesRules = nil
		svcs := setts.BlockedServices.IDs
		if !setts.BlockedServices.Schedule.Contains(time.Now()) {
			d.ApplyBlockedServicesList(setts, svcs)
		}
	}
}
