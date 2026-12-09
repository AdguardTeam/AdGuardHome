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

// DefaultStorage is the default rule-list storage.  Refresh operations are
// serialized by lifecycleMu.  Close doesn't take it, so closing the storage
// while an update is in progress is safe: the engines discard the result of
// the update once they are closed.
type DefaultStorage struct {
	// lifecycleMu serializes the rule-list refreshes and protects parseBuf.  It
	// is not used by Close, see [DefaultStorage.stateMu].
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
//
// TODO(a.garipov): Refresh allow and block separately?
func (s *DefaultStorage) Refresh(ctx context.Context) (err error) {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()

	if s.isClosed() {
		return ErrClosed
	}

	// Don't wrap the errors since they are informative enough as is.
	return errors.Join(
		s.allow.Refresh(ctx, s.parseBuf, s.httpCli, s.cacheDir, s.maxSize),
		s.block.Refresh(ctx, s.parseBuf, s.httpCli, s.cacheDir, s.maxSize),
	)
}
