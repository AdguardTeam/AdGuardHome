package rulelist

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"sync"

	"github.com/AdguardTeam/golibs/errors"
	"github.com/AdguardTeam/golibs/service"
	"github.com/AdguardTeam/urlfilter"
	"github.com/AdguardTeam/urlfilter/rules"
	"github.com/c2h5oh/datasize"
)

// Storage is a rule-list storage that can be refreshed and closed.
type Storage interface {
	// Refresher updates the stored data.  It must be safe for concurrent use.
	service.Refresher

	// RefreshLists refreshes the allowlist if allow is true and the blocklist
	// if block is true.  It must be safe for concurrent use.
	RefreshLists(ctx context.Context, allow, block bool) (err error)

	// Closer closes the storage.  It must be safe for concurrent use.
	//
	// TODO(d.kolyshev):  Consider changing to [service.Shutdowner].
	io.Closer

	// LoadFromCache loads the rule lists from their cache files and updates the
	// engines.  It must be safe for concurrent use.
	LoadFromCache(ctx context.Context) (err error)

	// IsLoadedFromCache returns true if all enabled rule lists were loaded from
	// their cache files by LoadFromCache.  A periodic Refresh does not update
	// this value.  It must be safe for concurrent use.
	IsLoadedFromCache(ctx context.Context) (ok bool)

	// AddFilters adds the given filters to the corresponding engines and
	// rebuilds their rule storages from the rule lists already loaded in
	// memory.  Each item in blockFilters and allowFilters must not be nil and
	// must have a unique [Filter.uid] across both slices and relative to the
	// existing filters.  It must be safe for concurrent use.
	AddFilters(ctx context.Context, blockFilters, allowFilters []*Filter) (err error)

	// RemoveFilters removes the filters with the given UIDs from the storage.
	// It must be safe for concurrent use.
	RemoveFilters(ctx context.Context, uids []UID) (err error)

	// SetCustomRules replaces the custom rules of the storage.  It must be safe
	// for concurrent use.
	SetCustomRules(rules []string) (err error)

	// FilterAllow returns the result of filtering req using the allowlist.  It
	// must be safe for concurrent use.  req must not be nil.
	FilterAllow(req *urlfilter.DNSRequest) (res *urlfilter.DNSResult, matched bool)

	// FilterRequest returns the result of filtering req using the custom rules
	// and the blocklist.  It must be safe for concurrent use.  req must not be
	// nil.
	FilterRequest(req *urlfilter.DNSRequest) (res *urlfilter.DNSResult, matched bool)
}

// EmptyStorage is a no-op implementation of the [Storage] interface.
type EmptyStorage struct{}

// type check
var _ Storage = EmptyStorage{}

// Refresh implements the [Storage] interface for EmptyStorage.  It always
// returns nil.
func (EmptyStorage) Refresh(_ context.Context) (err error) {
	return nil
}

// RefreshLists implements the [Storage] interface for EmptyStorage.  It always
// returns nil.
func (EmptyStorage) RefreshLists(_ context.Context, _, _ bool) (err error) {
	return nil
}

// Close implements the [Storage] interface for EmptyStorage.  It always returns
// nil.
func (EmptyStorage) Close() (err error) {
	return nil
}

// LoadFromCache implements the [Storage] interface for EmptyStorage.  It always
// returns nil.
func (EmptyStorage) LoadFromCache(_ context.Context) (err error) {
	return nil
}

// IsLoadedFromCache implements the [Storage] interface for EmptyStorage.  It
// always returns true.
func (EmptyStorage) IsLoadedFromCache(_ context.Context) (ok bool) {
	return true
}

// AddFilters implements the [Storage] interface for EmptyStorage.  It always
// returns nil.
func (EmptyStorage) AddFilters(_ context.Context, _, _ []*Filter) (err error) {
	return nil
}

// RemoveFilters implements the [Storage] interface for EmptyStorage.  It always
// returns nil.
func (EmptyStorage) RemoveFilters(_ context.Context, _ []UID) (err error) {
	return nil
}

// SetCustomRules implements the [Storage] interface for EmptyStorage.  It
// always returns nil.
func (EmptyStorage) SetCustomRules(_ []string) (err error) {
	return nil
}

// FilterAllow implements the [Storage] interface for EmptyStorage.  It always
// returns nil and false.
func (EmptyStorage) FilterAllow(_ *urlfilter.DNSRequest) (res *urlfilter.DNSResult, matched bool) {
	return nil, false
}

// FilterRequest implements the [Storage] interface for EmptyStorage.  It always
// returns nil and false.
func (EmptyStorage) FilterRequest(_ *urlfilter.DNSRequest) (res *urlfilter.DNSResult, matched bool) {
	return nil, false
}

// DefaultStorage is the default rule-list storage implementation.
type DefaultStorage struct {
	// lifecycleMu serializes the rule-list refreshes and protects parseBuf and
	// loadedFromCache.  It is not used by Close, see [DefaultStorage.stateMu].
	lifecycleMu *sync.Mutex

	// stateMu protects closed.  It is separate from lifecycleMu so that Close
	// does not wait for an in-progress refresh to finish.
	stateMu *sync.Mutex

	allow    *Engine
	block    *Engine
	custom   *TextEngine
	httpCli  *http.Client
	cacheDir string
	parseBuf []byte
	maxSize  datasize.ByteSize

	// loadedFromCache is true if all enabled rule lists were loaded from their
	// cache files by LoadFromCache.  Refresh does not change it.
	loadedFromCache bool

	// closed is true if s has been closed.
	closed bool
}

// DefaultStorageConfig is the configuration for DefaultStorage.
type DefaultStorageConfig struct {
	// Logger is used to log the operation of the storage.  It must not be nil.
	Logger *slog.Logger

	// HTTPClient is the HTTP client used to perform updates of rule lists.
	// It must not be nil.
	HTTPClient *http.Client

	// CacheDir is the path to the directory used to cache rule-list files.
	// It must be set.
	CacheDir string

	// AllowFilters are the filtering-rule lists used to exclude domain names
	// from the filtering.  Each item must not be nil and must have unique IDs
	// between AllowFilters and BlockFilters.
	AllowFilters []*Filter

	// BlockFilters are the filtering-rule lists used to block domain names.
	// Each item must not be nil and must have unique IDs between AllowFilters
	// and BlockFilters.
	BlockFilters []*Filter

	// CustomRules contains custom rules of the user.  They have priority over
	// both allow- and blacklist rules.
	CustomRules []string

	// MaxRuleListTextSize is the maximum size of a rule-list file.  It must be
	// greater than zero.
	MaxRuleListTextSize datasize.ByteSize
}

// NewDefaultStorage creates a new filtering-engine storage.  The engines are
// not refreshed, so a refresh should be performed before use.  c must not be
// nil.
func NewDefaultStorage(c *DefaultStorageConfig) (s *DefaultStorage, err error) {
	custom, err := NewTextEngine(&TextEngineConfig{
		Logger: c.Logger.With("engine", EngineNameCustom),
		Name:   EngineNameCustom,
		Rules:  c.CustomRules,
		ID:     IDCustom,
	})
	if err != nil {
		return nil, fmt.Errorf("creating custom engine: %w", err)
	}

	return &DefaultStorage{
		lifecycleMu: &sync.Mutex{},
		stateMu:     &sync.Mutex{},
		allow: NewEngine(&EngineConfig{
			Logger:  c.Logger.With("engine", EngineNameAllow),
			Name:    EngineNameAllow,
			Filters: c.AllowFilters,
		}),
		block: NewEngine(&EngineConfig{
			Logger:  c.Logger.With("engine", EngineNameBlock),
			Name:    EngineNameBlock,
			Filters: c.BlockFilters,
		}),
		custom:   custom,
		httpCli:  c.HTTPClient,
		cacheDir: c.CacheDir,
		parseBuf: make([]byte, DefaultRuleBufSize),
		maxSize:  c.MaxRuleListTextSize,
	}, nil
}

// type check
var _ Storage = (*DefaultStorage)(nil)

// enabledWithEnv returns true if the new rule-list storage is enabled via the
// environment variable.
//
// TODO(d.kolyshev):  Remove this when AGH-573 is finished.
func enabledWithEnv() (ok bool) {
	const storageEnvVar = "ADGUARD_HOME_RULELIST_STORAGE"

	ok, _ = strconv.ParseBool(os.Getenv(storageEnvVar))

	return ok
}

// NewStorage returns a new rule-list storage.  If the new storage is disabled
// by the environment feature flag, it returns an [EmptyStorage].  Otherwise, it
// returns a [DefaultStorage].  c must not be nil.
//
// TODO(d.kolyshev):  Use NewDefaultStorage once the feature flag is removed.
func NewStorage(c *DefaultStorageConfig) (s Storage, err error) {
	if !enabledWithEnv() {
		return EmptyStorage{}, nil
	}

	return NewDefaultStorage(c)
}

// Close implements the [Storage] interface for *DefaultStorage.  It returns
// [ErrClosed] if s has already been closed.
func (s *DefaultStorage) Close() (err error) {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()

	if s.closed {
		return ErrClosed
	}

	s.closed = true

	// Don't wrap the errors since they are informative enough as is.
	return errors.Join(
		s.allow.Close(),
		s.block.Close(),
		s.custom.Close(),
	)
}

// isClosed returns true if s has been closed.
func (s *DefaultStorage) isClosed() (ok bool) {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()

	return s.closed
}

// Refresh implements the [Storage] interface for *DefaultStorage.  It returns
// [ErrClosed] if s has already been closed.
func (s *DefaultStorage) Refresh(ctx context.Context) (err error) {
	return s.RefreshLists(ctx, true, true)
}

// RefreshLists implements the [Storage] interface for *DefaultStorage.  It
// returns [ErrClosed] if s has already been closed.
func (s *DefaultStorage) RefreshLists(ctx context.Context, allow, block bool) (err error) {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()

	if s.isClosed() {
		return ErrClosed
	}

	var errs []error
	if allow {
		errs = append(errs, s.allow.Refresh(ctx, s.parseBuf, s.httpCli, s.cacheDir, s.maxSize))
	}

	if block {
		errs = append(errs, s.block.Refresh(ctx, s.parseBuf, s.httpCli, s.cacheDir, s.maxSize))
	}

	// Don't wrap the errors since they are informative enough as is.
	return errors.Join(errs...)
}

// LoadFromCache implements the [Storage] interface for *DefaultStorage.  It
// returns [ErrClosed] if s has already been closed.
func (s *DefaultStorage) LoadFromCache(ctx context.Context) (err error) {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()

	if s.isClosed() {
		return ErrClosed
	}

	aOk := s.allow.loadFromCache(ctx, s.parseBuf, s.cacheDir)
	bOk := s.block.loadFromCache(ctx, s.parseBuf, s.cacheDir)

	s.loadedFromCache = aOk && bOk

	return nil
}

// IsLoadedFromCache implements the [Storage] interface for *DefaultStorage.
func (s *DefaultStorage) IsLoadedFromCache(_ context.Context) (ok bool) {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()

	return s.loadedFromCache
}

// refreshFilters refreshes the enabled filters among the given ones and returns
// the refresh errors.  Filters that fail to refresh are still added to their
// engines by the caller so that the next refresh retries them.  s.lifecycleMu
// must be locked.
func (s *DefaultStorage) refreshFilters(
	ctx context.Context,
	filters []*Filter,
) (errs []error) {
	for _, f := range filters {
		if !f.enabled {
			continue
		}

		_, err := f.Refresh(ctx, s.parseBuf, s.httpCli, s.cacheDir, s.maxSize)
		if err != nil {
			errs = append(errs, fmt.Errorf("refreshing filter %s: %w", f.uid, err))
		}
	}

	return errs
}

// AddFilters implements the [Storage] interface for *DefaultStorage.  Only the
// new enabled filters are refreshed.  Filters that fail to refresh are still
// added to the engines so that the next refresh retries them.
func (s *DefaultStorage) AddFilters(
	ctx context.Context,
	blockFilters []*Filter,
	allowFilters []*Filter,
) (err error) {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()

	if s.isClosed() {
		return ErrClosed
	}

	// TODO(d.kolyshev):  Validate filters have unique identifiers within both
	// slices.

	var errs []error

	errs = append(errs, s.refreshFilters(ctx, blockFilters)...)
	errs = append(errs, s.refreshFilters(ctx, allowFilters)...)

	errs = append(errs, s.block.addFilters(ctx, blockFilters))
	errs = append(errs, s.allow.addFilters(ctx, allowFilters))

	return errors.Join(errs...)
}

// RemoveFilters implements the [Storage] interface for *DefaultStorage.  Closes
// the removed filters.
func (s *DefaultStorage) RemoveFilters(ctx context.Context, uids []UID) (err error) {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()

	if s.isClosed() {
		return ErrClosed
	}

	if len(uids) == 0 {
		return nil
	}

	return errors.Join(
		s.allow.removeFilters(ctx, uids),
		s.block.removeFilters(ctx, uids),
	)
}

// SetCustomRules implements the [Storage] interface for *DefaultStorage.  It
// returns [ErrClosed] if s has already been closed.
func (s *DefaultStorage) SetCustomRules(rules []string) (err error) {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()

	if s.isClosed() {
		return ErrClosed
	}

	return s.custom.UpdateRules(rules)
}

// FilterAllow implements the [Storage] interface for *DefaultStorage.
func (s *DefaultStorage) FilterAllow(
	req *urlfilter.DNSRequest,
) (res *urlfilter.DNSResult, matched bool) {
	if s.isClosed() {
		return nil, false
	}

	return s.allow.FilterRequest(req)
}

// FilterRequest implements the [Storage] interface for *DefaultStorage.
func (s *DefaultStorage) FilterRequest(
	req *urlfilter.DNSRequest,
) (res *urlfilter.DNSResult, matched bool) {
	if s.isClosed() {
		return nil, false
	}

	customRes, _ := s.custom.FilterRequest(req)
	blockRes, _ := s.block.FilterRequest(req)

	return mergeResults(customRes, blockRes)
}

// mergeResults merges the results of the custom-rules engine and the blocklist
// engine, replicating a single engine that contains both.
func mergeResults(custom, block *urlfilter.DNSResult) (res *urlfilter.DNSResult, matched bool) {
	res = &urlfilter.DNSResult{}

	mergeResult(res, custom)
	mergeResult(res, block)

	res.NetworkRule = rules.GetDNSBasicRule(res.NetworkRules)
	if res.NetworkRule != nil {
		return res, true
	}

	return res, len(res.HostRulesV4) > 0 || len(res.HostRulesV6) > 0
}

// mergeResult appends the matching rules and host rules of src to dst.
func mergeResult(dst, src *urlfilter.DNSResult) {
	if src == nil {
		return
	}

	dst.NetworkRules = append(dst.NetworkRules, src.NetworkRules...)
	dst.HostRulesV4 = append(dst.HostRulesV4, src.HostRulesV4...)
	dst.HostRulesV6 = append(dst.HostRulesV6, src.HostRulesV6...)
}
