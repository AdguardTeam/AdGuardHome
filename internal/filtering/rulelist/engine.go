package rulelist

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"sync"

	"github.com/AdguardTeam/golibs/errors"
	"github.com/AdguardTeam/golibs/logutil/slogutil"
	"github.com/AdguardTeam/urlfilter"
	"github.com/AdguardTeam/urlfilter/filterlist"
	"github.com/c2h5oh/datasize"
)

// Engine is a single DNS filter based on one or more rule lists.  This
// structure contains the filtering engine combining several rule lists.
//
// TODO(a.garipov): Merge with [TextEngine] in some way?
type Engine struct {
	// logger is used to log the operation of the engine and its refreshes.
	logger *slog.Logger

	// mu protects engine, storage, and closed.
	//
	// TODO(a.garipov): See if anything else should be protected.
	mu *sync.RWMutex

	// engine is the filtering engine.
	engine *urlfilter.DNSEngine

	// storage is the filtering-rule storage.  It is saved here to close it.
	storage *filterlist.RuleStorage

	// name is the human-readable name of the engine.
	name string

	// filters is the data about rule filters in this engine.
	filters []*Filter

	// closed is true if engine has been closed.
	closed bool
}

// EngineConfig is the configuration for rule-list filtering engines created by
// combining refreshable filters.
type EngineConfig struct {
	// Logger is used to log the operation of the engine.  It must not be nil.
	Logger *slog.Logger

	// name is the human-readable name of the engine; see [EngineNameAllow] and
	// similar constants.
	Name string

	// Filters is the data about rule lists in this engine.  There must be no
	// other references to the items of this slice.  Each item must not be nil
	// and must have a unique [Filter.urlFilterID].
	Filters []*Filter
}

// NewEngine returns a new rule-list filtering engine.  The engine is not
// refreshed, so a refresh should be performed before use.  c must be valid.
func NewEngine(c *EngineConfig) (e *Engine) {
	return &Engine{
		logger:  c.Logger,
		mu:      &sync.RWMutex{},
		name:    c.Name,
		filters: c.Filters,
	}
}

// Close closes the underlying rule-list engine as well as the rule lists.
func (e *Engine) Close() (err error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if e.closed {
		return nil
	}

	e.closed = true

	if e.storage == nil {
		return nil
	}

	err = e.storage.Close()
	if err != nil {
		return fmt.Errorf("closing engine %q: %w", e.name, err)
	}

	return nil
}

// FilterRequest returns the result of filtering req using the DNS filtering
// engine.
func (e *Engine) FilterRequest(
	req *urlfilter.DNSRequest,
) (res *urlfilter.DNSResult, hasMatched bool) {
	return e.currentEngine().MatchRequest(req)
}

// currentEngine returns the current filtering engine.
func (e *Engine) currentEngine() (engine *urlfilter.DNSEngine) {
	e.mu.RLock()
	defer e.mu.RUnlock()

	return e.engine
}

// Refresh updates all rule lists in e.  ctx is used for cancellation.
// parseBuf, cli, cacheDir, and maxSize are used for updates of rule-list
// filters; see [Filter.Refresh].
//
// TODO(a.garipov): Unexport and test in an internal test or through engine
// tests.
func (e *Engine) Refresh(
	ctx context.Context,
	parseBuf []byte,
	cli *http.Client,
	cacheDir string,
	maxSize datasize.ByteSize,
) (err error) {
	defer func() { err = errors.Annotate(err, "updating engine %q: %w", e.name) }()

	var filtersToRefresh []*Filter
	for _, f := range e.filters {
		if f.enabled {
			filtersToRefresh = append(filtersToRefresh, f)
		}
	}

	if len(filtersToRefresh) == 0 {
		e.logger.InfoContext(ctx, "updating: no rule-list filters")

		return nil
	}

	engRefr := &engineRefresh{
		logger:   e.logger,
		httpCli:  cli,
		cacheDir: cacheDir,
		parseBuf: parseBuf,
		maxSize:  maxSize,
	}

	ruleLists, errs := engRefr.process(ctx, filtersToRefresh)
	if isOneTimeoutError(errs) {
		// Don't wrap the error since it's informative enough as is.
		return errs[0]
	}

	storage, err := filterlist.NewRuleStorage(ruleLists)
	if err != nil {
		errs = append(errs, fmt.Errorf("creating rule storage: %w", err))

		return errors.Join(errs...)
	}

	e.resetStorage(ctx, storage)

	return errors.Join(errs...)
}

// loadFromCache loads rule lists of the enabled filters from cache files and
// updates the storage.  Filters that have no cache file are skipped.  It
// returns true if all enabled rule lists have been loaded or if there are no
// enabled filters.
func (e *Engine) loadFromCache(ctx context.Context, parseBuf []byte, cacheDir string) (ok bool) {
	ok = true

	ruleLists := make([]filterlist.Interface, 0, len(e.filters))
	for _, f := range e.filters {
		if !f.enabled {
			continue
		}

		loaded := e.loadFilterFromCache(ctx, f, parseBuf, cacheDir)
		if !loaded {
			ok = false

			continue
		}

		ruleLists = append(ruleLists, f.ruleList)
	}

	storage, err := filterlist.NewRuleStorage(ruleLists)
	if err != nil {
		// Should never happen, since all the filters have unique IDs.  See
		// [EngineConfig.Filters].
		panic(fmt.Errorf("creating rule storage: %w", err))
	}

	e.resetStorage(ctx, storage)

	return ok
}

// loadFilterFromCache returns true if rule-list filter's data has been loaded
// from the cache.  f must not be nil.
func (e *Engine) loadFilterFromCache(
	ctx context.Context,
	f *Filter,
	parseBuf []byte,
	cacheDir string,
) (ok bool) {
	loaded, err := f.loadFromCache(parseBuf, cacheDir)
	if err != nil {
		e.logger.WarnContext(
			ctx,
			"loading rule list from cache",
			"uid", f.uid,
			slogutil.KeyError, err,
		)

		return false
	}

	if !loaded {
		e.logger.DebugContext(ctx, "no cached rule list", "uid", f.uid)

		return false
	}

	return true
}

// addFilters adds filters to this engine and rebuilds the rule storage.
// Filters that have not been loaded are skipped.  Each item in filters must be
// valid and must have a unique [Filter.uid] within filters.  Returns an error
// if a filter with the same UID as an existing one is added.
func (e *Engine) addFilters(ctx context.Context, filters []*Filter) (err error) {
	if len(filters) == 0 {
		return nil
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	if e.closed {
		e.closeRuleLists(ctx, filters)

		return nil
	}

	for _, f := range filters {
		if slices.ContainsFunc(e.filters, func(existing *Filter) (ok bool) {
			return existing.uid == f.uid
		}) {
			e.closeRuleLists(ctx, filters)

			return fmt.Errorf("engine %q: filter with uid %s already exists", e.name, f.uid)
		}
	}

	all := slices.Concat(e.filters, filters)

	storage, err := buildStorage(all)
	if err != nil {
		e.closeRuleLists(ctx, filters)

		return fmt.Errorf("engine %q: rebuilding storage: %w", e.name, err)
	}

	e.filters = all

	// The new storage reuses the rule lists of the existing filters, so the
	// previous storage must not be closed: its rule lists are now owned by the
	// new one.
	e.storage, e.engine = storage, urlfilter.NewDNSEngine(storage)

	return nil
}

// removeFilters removes the filters with the given UIDs from e and rebuilds the
// rule storage from the remaining in-memory rule lists.  The removed rule lists
// are closed.
func (e *Engine) removeFilters(ctx context.Context, uids []UID) (err error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if e.closed {
		return nil
	}

	flts, removed := splitRemovedFilters(e.filters, uids)
	if len(removed) == 0 {
		return nil
	}

	storage, err := buildStorage(flts)
	if err != nil {
		return fmt.Errorf("engine %q: rebuilding storage: %w", e.name, err)
	}

	e.filters = flts

	// The new storage reuses the rule lists of the kept filters, so the
	// previous storage must not be closed.  Close only the removed rule lists.
	e.storage, e.engine = storage, urlfilter.NewDNSEngine(storage)

	// TODO(d.kolyshev):  A concurrent FilterRequest may still use the previous
	// engine, which references the removed rule lists, while this closes them.
	e.closeRuleLists(ctx, removed)

	return nil
}

// buildStorage returns a new rule storage built from the rule lists of the given
// filters that are enabled and loaded.
func buildStorage(filters []*Filter) (storage *filterlist.RuleStorage, err error) {
	ruleLists := make([]filterlist.Interface, 0, len(filters))
	for _, f := range filters {
		if f.enabled && f.ruleList != nil {
			ruleLists = append(ruleLists, f.ruleList)
		}
	}

	return filterlist.NewRuleStorage(ruleLists)
}

// splitRemovedFilters splits filters into kept and removed based on uids.
func splitRemovedFilters(filters []*Filter, uids []UID) (kept, removed []*Filter) {
	kept = make([]*Filter, 0, len(filters))
	for _, f := range filters {
		if slices.Contains(uids, f.uid) {
			removed = append(removed, f)

			continue
		}

		kept = append(kept, f)
	}

	return kept, removed
}

// closeRuleLists closes the rule lists of the given filters.
func (e *Engine) closeRuleLists(ctx context.Context, filters []*Filter) {
	for _, f := range filters {
		if f.ruleList == nil {
			continue
		}

		err := f.ruleList.Close()
		if err != nil {
			e.logger.WarnContext(ctx, "closing rule list", slogutil.KeyError, err)
		}
	}
}

// resetStorage sets e.storage and e.engine and closes the previous storage.
// Errors from closing the previous storage are logged.
func (e *Engine) resetStorage(ctx context.Context, storage *filterlist.RuleStorage) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if e.closed {
		err := storage.Close()
		if err != nil {
			e.logger.WarnContext(ctx, "closing discarded storage", slogutil.KeyError, err)
		}

		return
	}

	prevStorage := e.storage
	e.storage, e.engine = storage, urlfilter.NewDNSEngine(storage)

	if prevStorage == nil {
		return
	}

	// TODO(d.kolyshev):  For file-based filters, Filter.setFromFile closes the
	// old rule list, so it is closed twice here, and a filter whose refresh
	// failed keeps a reference to the closed list and cannot refresh again.
	err := prevStorage.Close()
	if err != nil {
		e.logger.WarnContext(ctx, "closing old storage", slogutil.KeyError, err)
	}
}

// isOneTimeoutError returns true if the sole error in errs is either
// [context.Canceled] or [context.DeadlineExceeded].
func isOneTimeoutError(errs []error) (ok bool) {
	if len(errs) != 1 {
		return false
	}

	err := errs[0]

	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// engineRefresh represents a single ongoing engine refresh.
type engineRefresh struct {
	logger   *slog.Logger
	httpCli  *http.Client
	cacheDir string
	parseBuf []byte
	maxSize  datasize.ByteSize
}

// process runs updates of all given rule-list filters.  All errors are logged
// as they appear, since the update can take a significant amount of time.
// errs contains all errors that happened during the update, unless the context
// is canceled or its deadline is reached, in which case errs will only contain
// a single timeout error.
//
// TODO(a.garipov): Think of a better way to communicate the timeout condition?
func (r *engineRefresh) process(
	ctx context.Context,
	filters []*Filter,
) (ruleLists []filterlist.Interface, errs []error) {
	ruleLists = make([]filterlist.Interface, 0, len(filters))
	for i, f := range filters {
		select {
		case <-ctx.Done():
			return nil, []error{fmt.Errorf("timeout after updating %d filters: %w", i, ctx.Err())}
		default:
			// Go on.
		}

		err := r.processFilter(ctx, f)
		if err == nil {
			ruleLists = append(ruleLists, f.ruleList)

			continue
		}

		errs = append(errs, err)

		// Also log immediately, since the update can take a lot of time.
		r.logger.ErrorContext(
			ctx,
			"updating rule list",
			"uid", f.uid,
			"url", f.url.Redacted(),
			slogutil.KeyError, err,
		)
	}

	return ruleLists, errs
}

// processFilter runs an update of a single rule-list filter.
func (r *engineRefresh) processFilter(ctx context.Context, f *Filter) (err error) {
	prevChecksum := f.checksum
	parseRes, err := f.Refresh(ctx, r.parseBuf, r.httpCli, r.cacheDir, r.maxSize)
	if err != nil {
		return fmt.Errorf("updating %s: %w", f.uid, err)
	}

	if prevChecksum == parseRes.Checksum {
		r.logger.InfoContext(ctx, "no change in filter", "uid", f.uid)

		return nil
	}

	r.logger.InfoContext(
		ctx,
		"filter updated",
		"uid", f.uid,
		"bytes", parseRes.BytesWritten,
		"rules", parseRes.RulesCount,
	)

	return nil
}
