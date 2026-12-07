package rulelist

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/AdguardTeam/golibs/errors"
	"github.com/AdguardTeam/urlfilter"
	"github.com/c2h5oh/datasize"
)

// Storage contains the main filtering engines, including the allowlist, the
// blocklist, and the user's custom filtering rules.
//
// Storage doesn't hold a lock during the network updates of the rule lists.
// Closing the storage while an update is in progress is safe: the engines
// discard the result of the update once they are closed.
type Storage struct {
	allow    *Engine
	block    *Engine
	custom   *TextEngine
	httpCli  *http.Client
	cacheDir string
	parseBuf []byte
	maxSize  datasize.ByteSize

	// loaded is true if the rule lists have been loaded from the cache, so that
	// the initial network refresh can be skipped.  An engine with no enabled
	// filters counts as loaded.
	loaded bool
}

// StorageConfig is the configuration for the filtering-engine storage.
type StorageConfig struct {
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

// NewStorage creates a new filtering-engine storage.  The engines are not
// refreshed, so a refresh should be performed before use.
func NewStorage(c *StorageConfig) (s *Storage, err error) {
	custom, err := NewTextEngine(&TextEngineConfig{
		Name:  EngineNameCustom,
		Rules: c.CustomRules,
		ID:    IDCustom,
	})
	if err != nil {
		return nil, fmt.Errorf("creating custom engine: %w", err)
	}

	return &Storage{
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

// FilterAllow returns the result of filtering req using the allowlist.  The
// allowlist is treated as a whole as allowing the request, regardless of
// whether the matched rule itself is an exception rule.  req must not be nil.
func (s *Storage) FilterAllow(req *urlfilter.DNSRequest) (res *urlfilter.DNSResult, matched bool) {
	return s.allow.FilterRequest(req)
}

// FilterRequest returns the result of filtering req using the custom rules and
// the blocklist.  req must not be nil.
func (s *Storage) FilterRequest(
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

// Close closes the underlying rule-list engines.
func (s *Storage) Close() (err error) {
	// Don't wrap the errors since they are informative enough as is.
	return errors.Join(
		s.allow.Close(),
		s.block.Close(),
		s.custom.Close(),
	)
}

// Refresh updates all engines in s.  It is safe to call Close while the refresh
// is in progress: the result of the refresh is discarded.
//
// TODO(a.garipov): Refresh allow and block separately?
func (s *Storage) Refresh(ctx context.Context) (err error) {
	// Don't wrap the errors since they are informative enough as is.
	return errors.Join(
		s.allow.Refresh(ctx, s.parseBuf, s.httpCli, s.cacheDir, s.maxSize),
		s.block.Refresh(ctx, s.parseBuf, s.httpCli, s.cacheDir, s.maxSize),
	)
}

// LoadFromCache loads the rule lists from their cache files and updates the
// engines.
func (s *Storage) LoadFromCache(ctx context.Context) (ok bool, err error) {
	aOk, aErr := s.allow.loadFromCache(ctx, s.parseBuf, s.cacheDir)
	bOk, bErr := s.block.loadFromCache(ctx, s.parseBuf, s.cacheDir)

	s.loaded = aOk && bOk

	// Don't wrap the errors since they are informative enough as is.
	return s.loaded, errors.Join(aErr, bErr)
}

// IsLoadedFromCache returns true if the rule lists have been loaded from the
// cache files.
func (s *Storage) IsLoadedFromCache() (ok bool) {
	return s.loaded
}
