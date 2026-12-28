package rulelist

import (
	"fmt"
	"log/slog"
	"strings"
	"sync"

	"github.com/AdguardTeam/golibs/logutil/slogutil"
	"github.com/AdguardTeam/urlfilter"
	"github.com/AdguardTeam/urlfilter/filterlist"
	"github.com/AdguardTeam/urlfilter/rules"
)

// TextEngine is a single DNS filter based on a list of rules in text form.
type TextEngine struct {
	// logger is used to log the operation of the engine.
	logger *slog.Logger

	// mu protects engine, storage, and closed.
	mu *sync.RWMutex

	// engine is the filtering engine.
	engine *urlfilter.DNSEngine

	// storage is the filtering-rule storage.  It is saved here to close it.
	storage *filterlist.RuleStorage

	// name is the human-readable name of the engine.
	name string

	// id is the ID to use inside the URL-filter engine.
	id rules.ListID

	// closed is true if the engine has been closed.
	closed bool
}

// TextEngineConfig is the configuration for a rule-list filtering engine
// created from a filtering rule text.
type TextEngineConfig struct {
	// Logger is used to log the operation of the engine.  It must not be nil.
	Logger *slog.Logger

	// name is the human-readable name of the engine; see [EngineNameAllow] and
	// similar constants.
	Name string

	// Rules is the text of the filtering rules for this engine.
	Rules []string

	// ID is the ID to use inside a URL-filter engine.
	ID rules.ListID
}

// NewTextEngine returns a new rule-list filtering engine that uses rules
// directly.  The engine is ready to use and should not be refreshed.
func NewTextEngine(c *TextEngineConfig) (e *TextEngine, err error) {
	text := strings.Join(c.Rules, "\n")
	storage, err := filterlist.NewRuleStorage([]filterlist.Interface{
		filterlist.NewString(&filterlist.StringConfig{
			RulesText:      text,
			ID:             c.ID,
			IgnoreCosmetic: true,
		}),
	})
	if err != nil {
		return nil, fmt.Errorf("creating rule storage: %w", err)
	}

	engine := urlfilter.NewDNSEngine(storage)

	return &TextEngine{
		logger:  c.Logger,
		mu:      &sync.RWMutex{},
		engine:  engine,
		storage: storage,
		name:    c.Name,
		id:      c.ID,
	}, nil
}

// FilterRequest returns the result of filtering req using the DNS filtering
// engine.
func (e *TextEngine) FilterRequest(
	req *urlfilter.DNSRequest,
) (res *urlfilter.DNSResult, hasMatched bool) {
	var engine *urlfilter.DNSEngine

	func() {
		e.mu.RLock()
		defer e.mu.RUnlock()

		engine = e.engine
	}()

	return engine.MatchRequest(req)
}

// UpdateRules replaces the rules of the engine with the given ones and rebuilds
// the underlying rule-list engine.  It returns [ErrClosed] if the engine has
// already been closed.  Errors from closing the old storage are logged.
//
// TODO(d.kolyshev):  Add tests.
func (e *TextEngine) UpdateRules(rules []string) (err error) {
	text := strings.Join(rules, "\n")
	storage, err := filterlist.NewRuleStorage([]filterlist.Interface{
		filterlist.NewString(&filterlist.StringConfig{
			RulesText:      text,
			ID:             e.id,
			IgnoreCosmetic: true,
		}),
	})
	if err != nil {
		return fmt.Errorf("creating rule storage: %w", err)
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	if e.closed {
		// The engine has been closed, so discard the new storage.
		_ = storage.Close()

		return ErrClosed
	}

	prevStorage := e.storage
	e.storage, e.engine = storage, urlfilter.NewDNSEngine(storage)

	err = prevStorage.Close()
	if err != nil {
		e.logger.Warn("closing old storage", slogutil.KeyError, err)
	}

	return nil
}

// Close closes the underlying rule list engine as well as the rule lists.
func (e *TextEngine) Close() (err error) {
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
		return fmt.Errorf("closing text engine %q: %w", e.name, err)
	}

	return nil
}
