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
	"github.com/c2h5oh/datasize"
)

// Storage is a rule-list storage that contains the main filtering engines,
// including the allowlist, the blocklist, and the user's custom filtering
// rules.
type Storage interface {
	// Refresher updates the stored data.  It must be safe for concurrent use.
	service.Refresher

	// Closer closes the storage.  It must be safe for concurrent use.
	io.Closer

	// LoadFromCache loads the rule lists from their cache files and updates the
	// engines.  It returns [ErrClosed] if the storage has already been closed.
	// It must be safe for concurrent use.
	LoadFromCache(ctx context.Context) (ok bool, err error)

	// FilterAllow returns the result of filtering req using the allowlist.  The
	// allowlist is treated as a whole as allowing the request, regardless of
	// whether the matched rule itself is an exception rule.  req must not be
	// nil.
	FilterAllow(req *urlfilter.DNSRequest) (res *urlfilter.DNSResult, matched bool)

	// FilterRequest returns the result of filtering req using the custom rules
	// and the blocklist.  req must not be nil.
	FilterRequest(req *urlfilter.DNSRequest) (res *urlfilter.DNSResult, matched bool)
}

// type check
var _ Storage = EmptyStorage{}

// EmptyStorage is a no-op implementation of the [Storage] interface.
type EmptyStorage struct{}

// Refresh implements the [Storage] interface for EmptyStorage.  It always
// returns nil.
func (EmptyStorage) Refresh(_ context.Context) (err error) {
	return nil
}

// Close implements the [Storage] interface for EmptyStorage.  It always returns
// nil.
func (EmptyStorage) Close() (err error) {
	return nil
}

// LoadFromCache implements the [Storage] interface for EmptyStorage.  It always
// returns true and nil.
func (EmptyStorage) LoadFromCache(_ context.Context) (ok bool, err error) {
	return true, nil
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

// DefaultStorage is the default rule-list storage.
type DefaultStorage struct {
	// lifecycleMu protects closed and prevents concurrent refresh, load from
	// cache, and close operations.
	lifecycleMu *sync.Mutex

	allow    *Engine
	block    *Engine
	custom   *TextEngine
	httpCli  *http.Client
	cacheDir string
	parseBuf []byte
	maxSize  datasize.ByteSize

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
		Name:  EngineNameCustom,
		Rules: c.CustomRules,
		ID:    IDCustom,
	})
	if err != nil {
		return nil, fmt.Errorf("creating custom engine: %w", err)
	}

	return &DefaultStorage{
		lifecycleMu: &sync.Mutex{},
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
func NewStorage(c *DefaultStorageConfig) (s Storage, err error) {
	if !enabledWithEnv() {
		return EmptyStorage{}, nil
	}

	return NewDefaultStorage(c)
}

// Close implements the [Storage] interface for *DefaultStorage.  It returns
// [ErrClosed] if s has already been closed.
func (s *DefaultStorage) Close() (err error) {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()

	if s.closed {
		return ErrClosed
	}

	s.closed = true

	// Don't wrap the errors since they are informative enough as is.
	return errors.Join(
		s.allow.Close(),
		s.block.Close(),
	)
}

// Refresh implements the [Storage] interface for *DefaultStorage.  It returns
// [ErrClosed] if s has already been closed.
//
// TODO(a.garipov): Refresh allow and block separately?
func (s *DefaultStorage) Refresh(ctx context.Context) (err error) {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()

	if s.closed {
		return ErrClosed
	}

	// Don't wrap the errors since they are informative enough as is.
	return errors.Join(
		s.allow.Refresh(ctx, s.parseBuf, s.httpCli, s.cacheDir, s.maxSize),
		s.block.Refresh(ctx, s.parseBuf, s.httpCli, s.cacheDir, s.maxSize),
	)
}

// LoadFromCache implements the [Storage] interface for *DefaultStorage.
// Returns true if at least one rule list has been loaded.
func (s *DefaultStorage) LoadFromCache(ctx context.Context) (ok bool, err error) {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()

	if s.closed {
		return false, ErrClosed
	}

	aOk, aErr := s.allow.loadFromCache(ctx, s.parseBuf, s.cacheDir)
	bOk, bErr := s.block.loadFromCache(ctx, s.parseBuf, s.cacheDir)

	// Don't wrap the errors since they are informative enough as is.
	return aOk || bOk, errors.Join(aErr, bErr)
}

// FilterAllow implements the [Storage] interface for *DefaultStorage.
func (s *DefaultStorage) FilterAllow(
	req *urlfilter.DNSRequest,
) (res *urlfilter.DNSResult, matched bool) {
	return s.allow.FilterRequest(req)
}

// FilterRequest implements the [Storage] interface for *DefaultStorage.
func (s *DefaultStorage) FilterRequest(
	req *urlfilter.DNSRequest,
) (res *urlfilter.DNSResult, matched bool) {
	customRes, customMatched := s.custom.FilterRequest(req)
	if customMatched {
		return customRes, true
	}

	blockRes, blockMatched := s.block.FilterRequest(req)

	// Custom rules have priority over the blocklist, including their DNS
	// rewrites.  Since the custom result has not matched, only its rewrites
	// matter, so prepend them to the blocklist result to apply them with a
	// higher priority.
	customRewrites := customRes.DNSRewrites()
	if len(customRewrites) == 0 {
		return blockRes, blockMatched
	}

	if blockRes == nil {
		blockRes = &urlfilter.DNSResult{}
	}

	blockRes.NetworkRules = append(customRewrites, blockRes.NetworkRules...)

	return blockRes, blockMatched
}
