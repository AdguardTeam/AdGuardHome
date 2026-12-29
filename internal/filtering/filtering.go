// Package filtering implements a DNS request and response filter.
package filtering

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/AdguardTeam/AdGuardHome/internal/agh"
	"github.com/AdguardTeam/AdGuardHome/internal/aghhttp"
	"github.com/AdguardTeam/AdGuardHome/internal/aghos"
	"github.com/AdguardTeam/AdGuardHome/internal/configmgr"
	"github.com/AdguardTeam/AdGuardHome/internal/filtering/rulelist"
	"github.com/AdguardTeam/golibs/container"
	"github.com/AdguardTeam/golibs/errors"
	"github.com/AdguardTeam/golibs/hostsfile"
	"github.com/AdguardTeam/golibs/logutil/slogutil"
	"github.com/AdguardTeam/golibs/mathutil"
	"github.com/AdguardTeam/golibs/service"
	"github.com/AdguardTeam/golibs/syncutil"
	"github.com/AdguardTeam/golibs/timeutil"
	"github.com/AdguardTeam/urlfilter"
	"github.com/AdguardTeam/urlfilter/filterlist"
	"github.com/AdguardTeam/urlfilter/rules"
	"github.com/c2h5oh/datasize"
	"github.com/miekg/dns"
)

// ServiceEntry - blocked service array element
type ServiceEntry struct {
	Name  string
	Rules []*rules.NetworkRule
}

// Settings are custom filtering settings for a client.
//
// TODO(s.chzhen):  Move to the client package.
type Settings struct {
	ClientName string
	ClientIP   netip.Addr
	ClientTags []string

	ServicesRules []ServiceEntry

	// BlockedServices is the configuration of blocked services of a client.  It
	// is nil if the client does not have any blocked services.
	BlockedServices *BlockedServices

	ProtectionEnabled   bool
	FilteringEnabled    bool
	SafeSearchEnabled   bool
	SafeBrowsingEnabled bool
	ParentalEnabled     bool

	// ClientSafeSearch is a client configured safe search.
	ClientSafeSearch SafeSearch
}

// Resolver is the interface for net.Resolver to simplify testing.
type Resolver interface {
	LookupIP(ctx context.Context, network, host string) (ips []net.IP, err error)
}

// Config represents DNS filtering configuration.
type Config struct {
	// logger is used to log the operations of DNS filtering.  It must not be
	// nil.
	Logger *slog.Logger

	// BlockingIPv4 is the IP address to be returned for a blocked A request.
	BlockingIPv4 netip.Addr

	// BlockingIPv6 is the IP address to be returned for a blocked AAAA request.
	BlockingIPv6 netip.Addr

	// SafeBrowsingChecker is the safe browsing hash-prefix checker.
	SafeBrowsingChecker Checker

	// ParentalControlChecker is the parental control hash-prefix checker.
	ParentalControlChecker Checker

	// SafeSearch is the safe search service for search engines hosts rewrites.
	SafeSearch SafeSearch

	// ApplyClientFiltering retrieves persistent client information using the
	// ClientID or client IP address, and applies it to the filtering settings.
	// It must not be nil.
	ApplyClientFiltering func(clientID string, cliAddr netip.Addr, setts *Settings)

	// BlockedServices is the configuration of blocked services.  Per-client
	// settings can override this configuration.
	BlockedServices *BlockedServices

	// EtcHosts is a container of IP-hostname pairs taken from the operating
	// system configuration files (e.g. /etc/hosts).  If nil, no matching for
	// hostnames from hosts files is performed, e.g. in rDNS and rewrites.
	//
	// TODO(e.burkov):  Move it to dnsforward entirely.
	EtcHosts hostsfile.Storage

	// ConfModifier is used to update the global configuration.  It must not be
	// nil.
	ConfModifier agh.ConfigModifier

	// HTTPReg registers HTTP handlers.  It must not be nil.
	HTTPReg aghhttp.Registrar

	// HTTPClient is the client to use for updating the remote filters.
	HTTPClient *http.Client

	// filtersMu protects filter lists.
	filtersMu *sync.RWMutex

	// ProtectionDisabledUntil is the timestamp until when the protection is
	// disabled.
	ProtectionDisabledUntil *time.Time

	// SafeSearchConf is the safe search configuration.
	//
	// TODO(d.kolyshev):  Make it a pointer.
	SafeSearchConf SafeSearchConfig

	// DataDir is used to store filters' contents.
	DataDir string

	// BlockingMode defines the way how blocked responses are constructed.
	BlockingMode BlockingMode

	// ParentalBlockHost is the IP (or domain name) which is used to respond to
	// DNS requests blocked by parental control.
	ParentalBlockHost string

	// SafeBrowsingBlockHost is the IP (or domain name) which is used to respond
	// to DNS requests blocked by safe-browsing.
	SafeBrowsingBlockHost string

	// Rewrites is a list of legacy DNS rewrite records.
	Rewrites []*LegacyRewrite

	// Filters are the blocking filter lists.
	Filters []FilterYAML

	// WhitelistFilters are the allowing filter lists.
	WhitelistFilters []FilterYAML

	// UserRules is the global list of custom rules.
	UserRules []string

	// SafeFSPatterns are the patterns for matching which local filtering-rule
	// files can be added.
	SafeFSPatterns []string

	// MaxHTTPSize defines the maximum size of the HTTP body.  The value must
	// not be equal to zero.
	MaxHTTPSize datasize.ByteSize

	// ParentalCacheSize is the size of the parental control cache.
	ParentalCacheSize datasize.ByteSize

	// SafeBrowsingCacheSize is the size of the safe browsing cache.
	SafeBrowsingCacheSize datasize.ByteSize

	// SafeSearchCacheSize is the size of the safe search cache.
	SafeSearchCacheSize datasize.ByteSize

	// CacheTime is the TTL of a cache element, in minutes.
	//
	// TODO(a.garipov): Use timeutil.Duration
	CacheTime uint

	// enabled is used to be returned within Settings.
	//
	// It is of type uint32 to be accessed by atomic.
	//
	// TODO(e.burkov):  Use *atomic.Bool once this entire package is refactored.
	// Do not use it until then, since *newConf = *oldConf will copy an atomic
	// bool by value, which is prohibited.
	enabled uint32

	// FiltersUpdateIntervalHours is the time period to update filters
	// (in hours).
	FiltersUpdateIntervalHours uint32

	// BlockedResponseTTL is the time-to-live value for blocked responses.  If
	// 0, then default value is used (3600).
	BlockedResponseTTL uint32

	// FilteringEnabled indicates whether or not use filter lists.
	FilteringEnabled bool

	// ParentalEnabled indicates whether parental control is enabled.
	ParentalEnabled bool

	// ProtectionEnabled defines whether or not use any of filtering features.
	ProtectionEnabled bool

	// RewritesEnabled indicates whether legacy rewrites are applied.
	RewritesEnabled bool

	// SafeBrowsingEnabled indicates whether safe browsing is enabled.
	SafeBrowsingEnabled bool
}

// BlockingMode is an alias for [configmgr.BlockingMode].
type BlockingMode = configmgr.BlockingMode

// Allowed blocking modes.
const (
	BlockingModeCustomIP = configmgr.BlockingModeCustomIP
	BlockingModeDefault  = configmgr.BlockingModeDefault
	BlockingModeNullIP   = configmgr.BlockingModeNullIP
	BlockingModeNXDOMAIN = configmgr.BlockingModeNXDOMAIN
	BlockingModeREFUSED  = configmgr.BlockingModeREFUSED
)

// LookupStats store stats collected during safebrowsing or parental checks
type LookupStats struct {
	Requests   uint64 // number of HTTP requests that were sent
	CacheHits  uint64 // number of lookups that didn't need HTTP requests
	Pending    int64  // number of currently pending HTTP requests
	PendingMax int64  // maximum number of pending HTTP requests
}

// Stats store LookupStats for safebrowsing, parental and safesearch
type Stats struct {
	Safebrowsing LookupStats
	Parental     LookupStats
	Safesearch   LookupStats
}

// Parameters to pass to filters-initializer goroutine
type filtersInitializerParams struct {
	allowFilters []Filter
	blockFilters []Filter
}

type hostChecker struct {
	check func(host string, qtype uint16, setts *Settings) (res Result, err error)
	name  string
}

// Checker is used for safe browsing or parental control hash-prefix filtering.
type Checker interface {
	// Check returns true if request for the host should be blocked.
	Check(host string) (block bool, err error)
}

// DNSFilter matches hostnames and DNS requests against filtering rules.
type DNSFilter struct {
	// logger is used for logging the filtering process.
	logger *slog.Logger

	// idGen is used to generate IDs for package urlfilter.
	idGen *idGenerator

	// bufPool is a pool of buffers used for filtering-rule list parsing.
	bufPool *syncutil.Pool[[]byte]

	rulesStorage    *filterlist.RuleStorage
	filteringEngine *urlfilter.DNSEngine

	rulesStorageAllow    *filterlist.RuleStorage
	filteringEngineAllow *urlfilter.DNSEngine

	// storageMu protects storage and storageWorker.
	storageMu *sync.Mutex

	// storage is the rule-list storage built from the filters.
	//
	// TODO(d.kolyshev):  Use it for matching, remove legacy engines above.
	storage rulelist.Storage

	// storageWorker is the rule-list storage update worker, if it has been
	// started.  It is set to nil by Shutdown after being shut down, since its
	// Shutdown method must not be called more than once.
	storageWorker *service.RefreshWorker

	safeSearch SafeSearch

	// safeBrowsingChecker is the safe browsing hash-prefix checker.
	safeBrowsingChecker Checker

	// parentalControl is the parental control hash-prefix checker.
	parentalControlChecker Checker

	// applyClientFiltering retrieves persistent client information using the
	// ClientID or client IP address, and applies it to the filtering settings.
	//
	// TODO(s.chzhen):  Consider finding a better approach while taking an
	// import cycle into account.
	applyClientFiltering func(clientID string, cliAddr netip.Addr, setts *Settings)

	engineLock sync.RWMutex

	// confMu protects conf.
	confMu *sync.RWMutex

	// conf contains filtering parameters.
	conf *Config

	// done is the channel to signal to stop running filters updates loop.
	done chan struct{}

	// Channel for passing data to filters-initializer goroutine
	filtersInitializerChan chan filtersInitializerParams
	filtersInitializerLock sync.Mutex

	refreshLock *sync.Mutex

	hostCheckers []hostChecker

	safeFSPatterns []string
}

// Filter represents a filter list
type Filter struct {
	// FilePath is the path to a filtering rules list file.
	FilePath string `yaml:"-"`

	// Data is the content of the file.
	Data []byte `yaml:"-"`

	// ID is automatically assigned when filter is added.
	ID rules.ListID `yaml:"id"`
}

// SetEnabled sets the status of the *DNSFilter.
func (d *DNSFilter) SetEnabled(enabled bool) {
	atomic.StoreUint32(&d.conf.enabled, mathutil.BoolToNumber[uint32](enabled))
}

// Settings returns filtering settings.
func (d *DNSFilter) Settings() (s *Settings) {
	d.confMu.RLock()
	defer d.confMu.RUnlock()

	return &Settings{
		FilteringEnabled:    atomic.LoadUint32(&d.conf.enabled) != 0,
		SafeSearchEnabled:   d.conf.SafeSearchConf.Enabled,
		SafeBrowsingEnabled: d.conf.SafeBrowsingEnabled,
		ParentalEnabled:     d.conf.ParentalEnabled,
	}
}

// WriteDiskConfig writes filtering configuration to the given confs.  fltConf,
// filters, whitelistFilters, and userRules must not be nil.
func (d *DNSFilter) WriteDiskConfig(
	fltConf *configmgr.FilteringConfig,
	filters *[]FilterYAML,
	whitelistFilters *[]FilterYAML,
	userRules *[]string,
) {
	d.writeFilteringConfig(fltConf)
	d.writeFilterConfigs(filters, whitelistFilters, userRules)
}

// writeFilteringConfig copies filtering configuration to the given conf. conf
// must not be nil.
//
// TODO(d.kolyshev):  Protect FilteringEnabled and FiltersUpdateIntervalHours
// with filtersMu, since handleFilteringConfig modifies them under that mutex.
func (d *DNSFilter) writeFilteringConfig(conf *configmgr.FilteringConfig) {
	d.confMu.Lock()
	defer d.confMu.Unlock()

	c := d.conf

	conf.BlockingIPv4 = c.BlockingIPv4
	conf.BlockingIPv6 = c.BlockingIPv6
	conf.BlockedServices = c.BlockedServices.toConfig()
	conf.ProtectionDisabledUntil = c.ProtectionDisabledUntil

	ssConf := c.SafeSearchConf
	conf.SafeSearchConf = &configmgr.SafeSearch{
		Enabled:    ssConf.Enabled,
		Bing:       ssConf.Bing,
		DuckDuckGo: ssConf.DuckDuckGo,
		Ecosia:     ssConf.Ecosia,
		Google:     ssConf.Google,
		Pixabay:    ssConf.Pixabay,
		Yandex:     ssConf.Yandex,
		YouTube:    ssConf.YouTube,
	}

	conf.BlockingMode = string(c.BlockingMode)
	conf.ParentalBlockHost = c.ParentalBlockHost
	conf.SafeBrowsingBlockHost = c.SafeBrowsingBlockHost
	conf.Rewrites = cloneRewrites(c.Rewrites)
	conf.SafeFSPatterns = slices.Clone(c.SafeFSPatterns)
	conf.MaxHTTPSize = c.MaxHTTPSize
	conf.CacheTime = c.CacheTime
	conf.ParentalCacheSize = uint(c.ParentalCacheSize)
	conf.SafeBrowsingCacheSize = uint(c.SafeBrowsingCacheSize)
	conf.SafeSearchCacheSize = uint(c.SafeSearchCacheSize)
	conf.BlockedResponseTTL = c.BlockedResponseTTL
	conf.FiltersUpdateIntervalHours = c.FiltersUpdateIntervalHours
	conf.FilteringEnabled = c.FilteringEnabled
	conf.ParentalEnabled = c.ParentalEnabled
	conf.ProtectionEnabled = c.ProtectionEnabled
	conf.RewritesEnabled = c.RewritesEnabled
	conf.SafeBrowsingEnabled = c.SafeBrowsingEnabled
}

// writeFilterConfigs copies filters configurations to the given slices.
func (d *DNSFilter) writeFilterConfigs(filters, whitelistFilters *[]FilterYAML, userRules *[]string) {
	d.conf.filtersMu.RLock()
	defer d.conf.filtersMu.RUnlock()

	*filters = slices.Clone(d.conf.Filters)
	*whitelistFilters = slices.Clone(d.conf.WhitelistFilters)
	*userRules = slices.Clone(d.conf.UserRules)
}

// setFilters sets new filters, synchronously or asynchronously.  When filters
// are set asynchronously, the old filters continue working until the new
// filters are ready.
//
// In this case the caller must ensure that the old filter files are intact.
func (d *DNSFilter) setFilters(
	ctx context.Context,
	blockFilters []Filter,
	allowFilters []Filter,
	async bool,
) (err error) {
	if async {
		params := filtersInitializerParams{
			allowFilters: allowFilters,
			blockFilters: blockFilters,
		}

		d.filtersInitializerLock.Lock()
		defer d.filtersInitializerLock.Unlock()

		// Remove all pending tasks.
	removeLoop:
		for {
			select {
			case <-d.filtersInitializerChan:
				// Continue removing.
			default:
				break removeLoop
			}
		}

		d.filtersInitializerChan <- params

		return nil
	}

	return d.initFiltering(ctx, allowFilters, blockFilters)
}

// Close closes the object.  Use Shutdown to pass a context.
func (d *DNSFilter) Close() {
	ctx := context.TODO()

	if err := d.Shutdown(ctx); err != nil {
		d.logger.ErrorContext(ctx, "shutting down filtering", slogutil.KeyError, err)
	}
}

// type check
var _ service.Shutdowner = (*DNSFilter)(nil)

// Shutdown implements the [service.Shutdowner] interface.  It stops the
// filtering and closes the object.  The result of an in-progress periodic or
// initial storage update is discarded.
func (d *DNSFilter) Shutdown(ctx context.Context) (err error) {
	if d.done != nil {
		// Send without blocking, since the channel may already contain a token
		// from a previous Shutdown or may have no receiver after updatesLoop
		// has exited.
		select {
		case d.done <- struct{}{}:
			// Go on.
		default:
			d.logger.DebugContext(ctx, "filter updates are already stopping")
		}
	}

	func() {
		d.engineLock.Lock()
		defer d.engineLock.Unlock()

		d.reset(ctx)
	}()

	d.storageMu.Lock()
	defer d.storageMu.Unlock()

	var errs []error
	if d.storageWorker != nil {
		err = d.storageWorker.Shutdown(ctx)
		if err != nil {
			errs = append(errs, fmt.Errorf("shutting down storage worker: %w", err))
		}

		// Set to nil so that a repeated Shutdown does not call Shutdown again.
		d.storageWorker = nil
	}

	if d.storage != nil {
		err = d.storage.Close()
		if err != nil {
			errs = append(errs, fmt.Errorf("closing rule-list storage: %w", err))
		}

		// Set to nil so that a repeated Shutdown does not call Close again.
		d.storage = nil
	}

	return errors.Join(errs...)
}

func (d *DNSFilter) reset(ctx context.Context) {
	if d.rulesStorage != nil {
		if err := d.rulesStorage.Close(); err != nil {
			d.logger.ErrorContext(ctx, "closing rules storage", slogutil.KeyError, err)
		}
	}

	if d.rulesStorageAllow != nil {
		if err := d.rulesStorageAllow.Close(); err != nil {
			d.logger.ErrorContext(ctx, "closing allow rules storage", slogutil.KeyError, err)
		}
	}
}

// ProtectionStatus returns the status of protection and time until it's
// disabled if so.
func (d *DNSFilter) ProtectionStatus() (status bool, disabledUntil *time.Time) {
	d.confMu.RLock()
	defer d.confMu.RUnlock()

	return d.conf.ProtectionEnabled, d.conf.ProtectionDisabledUntil
}

// SetProtectionStatus updates the status of protection and time until it's
// disabled.
func (d *DNSFilter) SetProtectionStatus(status bool, disabledUntil *time.Time) {
	d.confMu.Lock()
	defer d.confMu.Unlock()

	d.conf.ProtectionEnabled = status
	d.conf.ProtectionDisabledUntil = disabledUntil
}

// SetProtectionEnabled updates the status of protection.
func (d *DNSFilter) SetProtectionEnabled(status bool) {
	d.confMu.Lock()
	defer d.confMu.Unlock()

	d.conf.ProtectionEnabled = status
}

// SetBlockingMode sets blocking mode properties.
func (d *DNSFilter) SetBlockingMode(mode BlockingMode, bIPv4, bIPv6 netip.Addr) {
	d.confMu.Lock()
	defer d.confMu.Unlock()

	d.conf.BlockingMode = mode
	if mode == BlockingModeCustomIP {
		d.conf.BlockingIPv4 = bIPv4
		d.conf.BlockingIPv6 = bIPv6
	}
}

// BlockingMode returns blocking mode properties.
func (d *DNSFilter) BlockingMode() (mode BlockingMode, bIPv4, bIPv6 netip.Addr) {
	d.confMu.RLock()
	defer d.confMu.RUnlock()

	return d.conf.BlockingMode, d.conf.BlockingIPv4, d.conf.BlockingIPv6
}

// SetBlockedResponseTTL sets TTL for blocked responses.
func (d *DNSFilter) SetBlockedResponseTTL(ttl uint32) {
	d.confMu.Lock()
	defer d.confMu.Unlock()

	d.conf.BlockedResponseTTL = ttl
}

// BlockedResponseTTL returns TTL for blocked responses.
func (d *DNSFilter) BlockedResponseTTL() (ttl uint32) {
	d.confMu.Lock()
	defer d.confMu.Unlock()

	return d.conf.BlockedResponseTTL
}

// SafeBrowsingBlockHost returns a host for safe browsing blocked responses.
func (d *DNSFilter) SafeBrowsingBlockHost() (host string) {
	return d.conf.SafeBrowsingBlockHost
}

// ParentalBlockHost returns a host for parental protection blocked responses.
func (d *DNSFilter) ParentalBlockHost() (host string) {
	return d.conf.ParentalBlockHost
}

// Matched returns true if any match at all was found regardless of
// whether it was filtered or not.
func (r Reason) Matched() bool {
	return r != NotFilteredNotFound
}

// CheckHostRules tries to match the host against filtering rules only.
func (d *DNSFilter) CheckHostRules(host string, rrtype uint16, setts *Settings) (Result, error) {
	return d.matchHost(strings.ToLower(host), rrtype, setts)
}

// CheckHost tries to match the host against filtering rules, then safebrowsing
// and parental control rules, if they are enabled.
func (d *DNSFilter) CheckHost(
	host string,
	qtype uint16,
	setts *Settings,
) (res Result, err error) {
	// Sometimes clients try to resolve ".", which is a request to get root
	// servers.
	if host == "" {
		return Result{}, nil
	}

	host = strings.ToLower(host)

	if setts.FilteringEnabled {
		res = d.processRewrites(host, qtype)
		if res.Reason == Rewritten {
			return res, nil
		}
	}

	for _, hc := range d.hostCheckers {
		res, err = hc.check(host, qtype, setts)
		if err != nil {
			return Result{}, fmt.Errorf("%s: %w", hc.name, err)
		}

		if res.Reason.Matched() {
			return res, nil
		}
	}

	return Result{}, nil
}

// processRewrites performs filtering based on the legacy rewrite records.
//
// Firstly, it finds CNAME rewrites for host.  If the CNAME is the same as host,
// this query isn't filtered.  If it's different, repeat the process for the new
// CNAME, breaking loops in the process.
//
// Secondly, it finds A or AAAA rewrites for host and, if found, sets res.IPList
// accordingly.  If the found rewrite has a special value of "A" or "AAAA", the
// result is an exception.
func (d *DNSFilter) processRewrites(host string, qtype uint16) (res Result) {
	d.confMu.RLock()
	defer d.confMu.RUnlock()

	ctx := context.TODO()

	if !d.conf.RewritesEnabled {
		return Result{}
	}

	rewrites, matched := findRewrites(d.conf.Rewrites, host, qtype)
	if !matched {
		return Result{}
	}

	res.Reason = Rewritten

	return d.handleRewriteLoop(ctx, host, qtype, rewrites, matched, &res)
}

// handleRewriteLoop performs filtering rewrite processing based on the legacy
// rewrite records.  res must not be nil.
func (d *DNSFilter) handleRewriteLoop(
	ctx context.Context,
	host string,
	qtype uint16,
	rewrites []*LegacyRewrite,
	matched bool,
	res *Result,
) (resResult Result) {
	cnames := container.NewMapSet[string]()
	origHost := host

	for matched && len(rewrites) > 0 && rewrites[0].Type == dns.TypeCNAME {
		rw := rewrites[0]
		rwPat := rw.Domain
		rwAns := rw.Answer

		d.logger.DebugContext(ctx, "found rewrite", "host", host, "cname", rwAns)

		if origHost == rwAns || rwPat == rwAns {
			// Either a request for the hostname itself or a rewrite of
			// a pattern onto itself, both of which are an exception rules.
			// Return a not filtered result.
			return Result{}
		} else if host == rwAns && isWildcard(rwPat) {
			// An "*.example.com → sub.example.com" rewrite matching in a loop.
			//
			// See https://github.com/AdguardTeam/AdGuardHome/issues/4016.

			res.CanonName = host

			break
		}

		host = rwAns
		if cnames.Has(host) {
			d.logger.InfoContext(ctx, "cname loop", "host", host, "original", origHost)

			return *res
		}

		cnames.Add(host)
		res.CanonName = host
		rewrites, matched = findRewrites(d.conf.Rewrites, host, qtype)
	}

	d.setRewriteResult(ctx, res, host, rewrites, qtype)

	return *res
}

// matchBlockedServicesRules checks the host against the blocked services rules
// in settings, if any.  err is always nil, it is only there to make this a
// valid hostChecker function.
func (d *DNSFilter) matchBlockedServicesRules(
	host string,
	_ uint16,
	setts *Settings,
) (res Result, err error) {
	if !setts.ProtectionEnabled {
		return Result{}, nil
	}

	svcs := setts.ServicesRules
	if len(svcs) == 0 {
		return Result{}, nil
	}

	req := rules.NewRequestForHostname(host)
	for _, s := range svcs {
		for _, rule := range s.Rules {
			if rule.Match(req) {
				res.Reason = FilteredBlockedService
				res.IsFiltered = true
				res.ServiceName = s.Name

				ruleText := rule.Text()
				res.Rules = []*ResultRule{{
					// #nosec G115 -- The overflow is required for backwards
					// compatibility.
					FilterListID: rulelist.APIID(rule.GetFilterListID()),
					Text:         ruleText,
				}}

				d.logger.DebugContext(
					context.TODO(),
					"blocked services matched rule",
					"rule", ruleText,
					"host", host,
					"service", s.Name,
				)

				return res, nil
			}
		}
	}

	return res, nil
}

//
// Adding rule and matching against the rules
//

func newRuleStorage(filters []Filter) (rs *filterlist.RuleStorage, err error) {
	lists := make([]filterlist.Interface, 0, len(filters))
	for _, f := range filters {
		var rl filterlist.Interface
		var skip bool
		rl, skip, err = ruleListFromFilter(f)
		if skip {
			continue
		}

		if err != nil {
			// Don't wrap the error, because it's informative enough as is.
			return nil, err
		}

		lists = append(lists, rl)
	}

	rs, err = filterlist.NewRuleStorage(lists)
	if err != nil {
		return nil, fmt.Errorf("creating rule storage: %w", err)
	}

	return rs, nil
}

// ruleListFromFilter returns a rule list from a Filter.
func ruleListFromFilter(f Filter) (rl filterlist.Interface, skip bool, err error) {
	if len(f.Data) != 0 {
		return filterlist.NewBytes(&filterlist.BytesConfig{
			ID:             f.ID,
			RulesText:      f.Data,
			IgnoreCosmetic: true,
		}), false, nil
	}

	if f.FilePath == "" {
		return nil, true, nil
	}

	if runtime.GOOS == "windows" {
		// On Windows we don't pass a file to urlfilter because it's
		// difficult to update this file while it's being used.
		var data []byte
		data, err = os.ReadFile(f.FilePath)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, true, nil
		} else if err != nil {
			return nil, false, fmt.Errorf("reading filter content: %w", err)
		}

		return filterlist.NewBytes(&filterlist.BytesConfig{
			ID:             f.ID,
			RulesText:      data,
			IgnoreCosmetic: true,
		}), false, nil
	}

	rl, err = filterlist.NewFile(&filterlist.FileConfig{
		ID:             f.ID,
		Path:           f.FilePath,
		IgnoreCosmetic: true,
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil, true, nil
	} else if err != nil {
		return nil, false, fmt.Errorf("creating file rule list with %q: %w", f.FilePath, err)
	}

	return rl, false, nil
}

// Initialize urlfilter objects.
func (d *DNSFilter) initFiltering(ctx context.Context, allowFilters, blockFilters []Filter) (err error) {
	rulesStorage, err := newRuleStorage(blockFilters)
	if err != nil {
		return err
	}

	rulesStorageAllow, err := newRuleStorage(allowFilters)
	if err != nil {
		return err
	}

	filteringEngine := urlfilter.NewDNSEngine(rulesStorage)
	filteringEngineAllow := urlfilter.NewDNSEngine(rulesStorageAllow)

	func() {
		d.engineLock.Lock()
		defer d.engineLock.Unlock()

		d.reset(ctx)
		d.rulesStorage = rulesStorage
		d.filteringEngine = filteringEngine
		d.rulesStorageAllow = rulesStorageAllow
		d.filteringEngineAllow = filteringEngineAllow
	}()

	// Make sure that the OS reclaims memory as soon as possible.
	debug.FreeOSMemory()

	d.logger.DebugContext(ctx, "initialized filtering engine")

	return nil
}

// hostRules is a helper that converts a slice of host rules into a slice of the
// rules.Rule interface values.
func hostRulesToRules(netRules []*rules.HostRule) (res []rules.Rule) {
	if netRules == nil {
		return nil
	}

	res = make([]rules.Rule, len(netRules))
	for i, nr := range netRules {
		res[i] = nr
	}

	return res
}

// matchHostProcessAllowList processes the allowlist logic of host matching.
func (d *DNSFilter) matchHostProcessAllowList(
	ctx context.Context,
	host string,
	dnsres *urlfilter.DNSResult,
) (res Result, err error) {
	var matchedRules []rules.Rule
	if dnsres.NetworkRule != nil {
		matchedRules = []rules.Rule{dnsres.NetworkRule}
	} else if len(dnsres.HostRulesV4) > 0 {
		matchedRules = hostRulesToRules(dnsres.HostRulesV4)
	} else if len(dnsres.HostRulesV6) > 0 {
		matchedRules = hostRulesToRules(dnsres.HostRulesV6)
	}

	if len(matchedRules) == 0 {
		return Result{}, fmt.Errorf("invalid dns result: rules are empty")
	}

	d.logger.DebugContext(
		ctx,
		"allowlist rules for host",
		"host", host,
		"rules", matchedRules,
	)

	return makeResult(matchedRules, NotFilteredAllowList), nil
}

// matchHostProcessDNSResult processes the matched DNS filtering result.
func (d *DNSFilter) matchHostProcessDNSResult(
	qtype uint16,
	dnsres *urlfilter.DNSResult,
) (res Result) {
	if dnsres.NetworkRule != nil {
		reason := FilteredBlockList
		if dnsres.NetworkRule.Whitelist {
			reason = NotFilteredAllowList
		}

		return makeResult([]rules.Rule{dnsres.NetworkRule}, reason)
	}

	if result, ok := resultFromHostRules(qtype, dnsres); ok {
		return result
	}

	return hostResultForOtherQType(dnsres)
}

// resultFromHostRules handles the HostRulesV4/HostRulesV6 case for
// [matchHostProcessDNSResult].  dnsres must not be nil.
func resultFromHostRules(qtype uint16, dnsres *urlfilter.DNSResult) (res Result, ok bool) {
	if qtype == dns.TypeA && dnsres.HostRulesV4 != nil {
		res = makeResult(hostRulesToRules(dnsres.HostRulesV4), FilteredBlockList)
		for i, hr := range dnsres.HostRulesV4 {
			res.Rules[i].IP = hr.IP
		}

		return res, true
	}

	if qtype == dns.TypeAAAA && dnsres.HostRulesV6 != nil {
		res = makeResult(hostRulesToRules(dnsres.HostRulesV6), FilteredBlockList)
		for i, hr := range dnsres.HostRulesV6 {
			res.Rules[i].IP = hr.IP
		}

		return res, true
	}

	return Result{}, false
}

// hostResultForOtherQType returns a result based on the host rules in dnsres,
// if any.  dnsres.HostRulesV4 take precedence over dnsres.HostRulesV6.
func hostResultForOtherQType(dnsres *urlfilter.DNSResult) (res Result) {
	if len(dnsres.HostRulesV4) != 0 {
		return makeResult([]rules.Rule{dnsres.HostRulesV4[0]}, FilteredBlockList)
	}

	if len(dnsres.HostRulesV6) != 0 {
		return makeResult([]rules.Rule{dnsres.HostRulesV6[0]}, FilteredBlockList)
	}

	return Result{}
}

// matchHost is a low-level way to check only if host is filtered by rules,
// skipping expensive safebrowsing and parental lookups.  setts must not be nil.
func (d *DNSFilter) matchHost(
	host string,
	rrtype uint16,
	setts *Settings,
) (res Result, err error) {
	if !setts.FilteringEnabled {
		return Result{}, nil
	}

	strg := d.currentStorage()
	if strg == nil {
		return Result{}, nil
	}

	// TODO(d.kolyshev):  Remove this check when AGH-573 is finished.
	if _, ok := strg.(*rulelist.DefaultStorage); ok {
		return d.matchHostStorage(strg, host, rrtype, setts)
	}

	ctx := context.TODO()

	ufReq := newDNSReq(host, rrtype, setts)

	d.engineLock.RLock()
	// Keep in mind that this lock must be held no just when calling Match() but
	// also while using the rules returned by it.
	//
	// TODO(e.burkov):  Inspect if the above is true.
	defer d.engineLock.RUnlock()

	if setts.ProtectionEnabled && d.filteringEngineAllow != nil {
		dnsres, ok := d.filteringEngineAllow.MatchRequest(ufReq)
		if ok {
			return d.matchHostProcessAllowList(ctx, host, dnsres)
		}
	}

	if d.filteringEngine == nil {
		return Result{}, nil
	}

	dnsres, matchedEngine := d.filteringEngine.MatchRequest(ufReq)

	return d.processMatchResults(ctx, host, rrtype, setts, dnsres, matchedEngine), nil
}

// matchHostStorage is a low-level way to check only if host is filtered by
// rules, skipping expensive safebrowsing and parental lookups.  strg and setts
// must not be nil.
func (d *DNSFilter) matchHostStorage(
	strg rulelist.Storage,
	host string,
	rrtype uint16,
	setts *Settings,
) (res Result, err error) {
	ctx := context.TODO()
	req := newDNSReq(host, rrtype, setts)

	if setts.ProtectionEnabled {
		if allowRes, allowMatched := strg.FilterAllow(req); allowMatched {
			return d.matchHostProcessAllowList(ctx, host, allowRes)
		}
	}

	dnsRes, matched := strg.FilterRequest(req)

	return d.processMatchResults(ctx, host, rrtype, setts, dnsRes, matched), nil
}

// processMatchResults processes the DNS result.  dnsRes and setts must not be
// nil.
func (d *DNSFilter) processMatchResults(
	ctx context.Context,
	host string,
	rrtype uint16,
	setts *Settings,
	dnsRes *urlfilter.DNSResult,
	matched bool,
) (res Result) {
	// Check DNS rewrites first, because the API there is a bit awkward.
	dnsRWRes := d.processDNSResultRewrites(dnsRes, host)
	if dnsRWRes.Reason != NotFilteredNotFound {
		return dnsRWRes
	} else if !matched {
		return Result{}
	}

	if !setts.ProtectionEnabled {
		// Don't check non-dnsrewrite filtering results.
		return Result{}
	}

	res = d.matchHostProcessDNSResult(rrtype, dnsRes)
	for _, r := range res.Rules {
		d.logger.DebugContext(
			ctx,
			"found rule for host",
			"host", host,
			"rule", r.Text,
			"filter_list_id", r.FilterListID,
		)
	}

	return res
}

// newDNSReq returns a new DNS filtering request for host, rrtype, and setts.
// setts must not be nil.
func newDNSReq(host string, rrtype uint16, setts *Settings) *urlfilter.DNSRequest {
	// TODO(f.setrakov): Reuse client tags and identifiers.
	return &urlfilter.DNSRequest{
		Hostname:          host,
		ClientTags:        container.NewSortedSliceSet(setts.ClientTags...),
		ClientIP:          setts.ClientIP,
		ClientIdentifiers: container.NewSortedSliceSet(setts.ClientName),
		DNSType:           rrtype,
	}
}

// makeResult returns a properly constructed Result.
func makeResult(matchedRules []rules.Rule, reason Reason) (res Result) {
	resRules := make([]*ResultRule, len(matchedRules))
	for i, mr := range matchedRules {
		resRules[i] = NewResultRule(mr)
	}

	return Result{
		Rules:      resRules,
		Reason:     reason,
		IsFiltered: reason == FilteredBlockList,
	}
}

// InitModule manually initializes blocked services map.  l must not be nil.
func InitModule(ctx context.Context, l *slog.Logger) {
	initBlockedServices(ctx, l)
}

// New creates properly initialized DNS Filter that is ready to be used.  c must
// be non-nil.
func New(c *Config, blockFilters []Filter) (d *DNSFilter, err error) {
	ctx := context.TODO()

	d = &DNSFilter{
		logger: c.Logger,
		// #nosec G115 -- The Unix epoch time is highly unlikely to be negative.
		idGen:                  newIDGenerator(uint64(time.Now().Unix()), c.Logger),
		bufPool:                syncutil.NewSlicePool[byte](rulelist.DefaultRuleBufSize),
		safeSearch:             c.SafeSearch,
		refreshLock:            &sync.Mutex{},
		storageMu:              &sync.Mutex{},
		safeBrowsingChecker:    c.SafeBrowsingChecker,
		parentalControlChecker: c.ParentalControlChecker,
		applyClientFiltering:   c.ApplyClientFiltering,
		confMu:                 &sync.RWMutex{},
	}

	err = d.validateSafeFSPatterns(c.SafeFSPatterns)
	if err != nil {
		// Don't wrap the error, because it's informative enough as is.
		return nil, err
	}

	d.hostCheckers = []hostChecker{{
		check: d.matchSysHosts,
		name:  "hosts container",
	}, {
		check: d.matchHost,
		name:  "filtering",
	}, {
		check: d.matchBlockedServicesRules,
		name:  "blocked services",
	}, {
		check: d.checkSafeBrowsing,
		name:  "safe browsing",
	}, {
		check: d.checkParental,
		name:  "parental",
	}, {
		check: d.checkSafeSearch,
		name:  "safe search",
	}}

	defer func() { err = errors.Annotate(err, "filtering: %w") }()

	d.conf = c
	d.conf.filtersMu = &sync.RWMutex{}

	err = d.prepareRewrites(ctx)
	if err != nil {
		return nil, fmt.Errorf("rewrites: preparing: %w", err)
	}

	if d.conf.BlockedServices != nil {
		d.conf.BlockedServices.FilterUnknownIDs(ctx, d.logger)
		err = d.conf.BlockedServices.Validate()
		if err != nil {
			return nil, fmt.Errorf("initializing blocked services: %w", err)
		}
	}

	if blockFilters != nil {
		err = d.initFiltering(ctx, nil, blockFilters)
		if err != nil {
			d.Close()

			return nil, fmt.Errorf("initializing filtering subsystem: %w", err)
		}
	}

	err = os.MkdirAll(filepath.Join(d.conf.DataDir, filterDir), aghos.DefaultPermDir)
	if err != nil {
		d.Close()

		return nil, fmt.Errorf("making filtering directory: %w", err)
	}

	d.loadFilters(ctx, d.conf.Filters)
	d.loadFilters(ctx, d.conf.WhitelistFilters)

	d.conf.Filters = deduplicateFilters(d.conf.Filters)
	d.conf.WhitelistFilters = deduplicateFilters(d.conf.WhitelistFilters)

	d.idGen.fix(d.conf.Filters)
	d.idGen.fix(d.conf.WhitelistFilters)

	storage, err := d.initFilteringStorage(ctx)
	if err != nil {
		d.Close()

		// Do not wrap the error because it's informative enough as is.
		return nil, err
	}

	d.storage = storage

	return d, nil
}

// initFilteringStorage returns new ready-to-use rule-list storage built from
// the filters.
func (d *DNSFilter) initFilteringStorage(ctx context.Context) (s rulelist.Storage, err error) {
	storage, err := rulelist.NewStorage(&rulelist.DefaultStorageConfig{
		Logger:              d.logger,
		HTTPClient:          d.conf.HTTPClient,
		CacheDir:            filepath.Join(d.conf.DataDir, filterDir),
		AllowFilters:        d.toRuleListFilters(ctx, d.conf.WhitelistFilters),
		BlockFilters:        d.toRuleListFilters(ctx, d.conf.Filters),
		CustomRules:         d.conf.UserRules,
		MaxRuleListTextSize: d.conf.MaxHTTPSize,
	})
	if err != nil {
		return nil, fmt.Errorf("creating rule-list storage: %w", err)
	}

	err = storage.LoadFromCache(ctx)
	if err != nil {
		// Should not happen.  The only expected error here is
		// [rulelist.ErrClosed], which cannot happen right after construction.
		d.logger.ErrorContext(ctx, "loading rule-list storage from cache", slogutil.KeyError, err)
	}

	return storage, nil
}

// currentStorage returns the current rule-list storage.  It returns nil if the
// storage has not been initialized or has already been closed.  It is safe for
// concurrent use.
func (d *DNSFilter) currentStorage() (s rulelist.Storage) {
	d.storageMu.Lock()
	defer d.storageMu.Unlock()

	return d.storage
}

// validateSafeFSPatterns validates and stores patterns for local filtering‑rule
// files.
func (d *DNSFilter) validateSafeFSPatterns(patterns []string) (err error) {
	for i, p := range patterns {
		// Use Match to validate the patterns here.
		_, err = filepath.Match(p, "test")
		if err != nil {
			return fmt.Errorf("safe_fs_patterns: at index %d: %w", i, err)
		}

		d.safeFSPatterns = append(d.safeFSPatterns, p)
	}

	return nil
}

// Start registers web handlers and starts filters updates loop.
//
// TODO(d.kolyshev):  Implement [service.Interface].
func (d *DNSFilter) Start() {
	d.filtersInitializerChan = make(chan filtersInitializerParams, 1)
	d.done = make(chan struct{}, 1)

	d.RegisterFilteringHandlers()

	ctx := context.TODO()

	go d.updatesLoop(ctx)

	d.startStorageUpdateWorker(ctx)
}

// filtersUpdateIvl returns the current interval between filter-list updates.
// It must not be called while d.conf.filtersMu is held.
func (d *DNSFilter) filtersUpdateIvl() (ivl time.Duration) {
	d.conf.filtersMu.RLock()
	defer d.conf.filtersMu.RUnlock()

	return time.Duration(d.conf.FiltersUpdateIntervalHours) * time.Hour
}

// startStorageUpdateWorker populates the rule-list storage from the filter
// lists and starts a background worker that periodically updates the storage.
func (d *DNSFilter) startStorageUpdateWorker(ctx context.Context) {
	ivl := d.filtersUpdateIvl()

	d.storageMu.Lock()
	defer d.storageMu.Unlock()

	strg := d.storage
	if strg == nil {
		return
	}

	// Populate the storage.  This is done here, because the filter lists are
	// downloaded via the HTTP client that dials through the DNS server, which
	// isn't created until Start.  It is done regardless of the periodic update
	// interval, which may be zero.
	go d.refreshStorage(ctx, strg)

	if ivl <= 0 {
		return
	}

	errHdlr := service.NewSlogErrorHandler(
		d.logger,
		slog.LevelError,
		"refreshing storage",
	)

	// TODO(d.kolyshev):  Update the worker schedule when the filter-update
	// interval changes at runtime.
	d.storageWorker = service.NewRefreshWorker(&service.RefreshWorkerConfig{
		Clock: timeutil.SystemClock{},
		ErrorHandler: service.ErrorHandlerFunc(func(ctx context.Context, err error) {
			// Ignore [rulelist.ErrClosed], since the worker's timer may fire
			// after the storage has been closed during shutdown.  This is not
			// an error.
			if !errors.Is(err, rulelist.ErrClosed) {
				errHdlr.Handle(ctx, err)
			}
		}),
		Refresher:         strg,
		Schedule:          timeutil.NewConstSchedule(ivl),
		RefreshOnShutdown: false,
	})

	err := d.storageWorker.Start(ctx)
	if err != nil {
		d.logger.ErrorContext(ctx, "starting rule-list update worker", slogutil.KeyError, err)
	}
}

// refreshStorage refreshes strg if its rule lists have not been loaded from the
// cache.  It is intended to be used as a goroutine.  strg must not be nil.
func (d *DNSFilter) refreshStorage(ctx context.Context, strg rulelist.Storage) {
	defer slogutil.RecoverAndLog(ctx, d.logger)

	if strg.IsLoadedFromCache(ctx) {
		return
	}

	// TODO(d.kolyshev):  Sync the rule-list storage metadata to the legacy
	// FilterYAML entries after the refresh.
	err := strg.Refresh(ctx)
	if err != nil {
		if errors.Is(err, rulelist.ErrClosed) {
			// Discard closed storage.
			d.logger.DebugContext(ctx, "discarding closed storage", slogutil.KeyError, err)

			return
		}

		d.logger.ErrorContext(ctx, "refreshing rule-list storage", slogutil.KeyError, err)
	}
}

// updatesLoop initializes new filters and checks for filters updates in a loop.
// It is intended to be used as a goroutine.
func (d *DNSFilter) updatesLoop(ctx context.Context) {
	defer slogutil.RecoverAndLog(ctx, d.logger)

	ivl := time.Second * 5
	t := time.NewTimer(ivl)

	for {
		select {
		case params := <-d.filtersInitializerChan:
			err := d.initFiltering(ctx, params.allowFilters, params.blockFilters)
			if err != nil {
				d.logger.ErrorContext(ctx, "initializing", slogutil.KeyError, err)

				continue
			}
		case <-t.C:
			ivl = d.periodicallyRefreshFilters(ivl)
			t.Reset(ivl)
		case <-d.done:
			t.Stop()

			return
		}
	}
}

// periodicallyRefreshFilters checks for filters updates and returns time
// interval for the next update.
//
// TODO(d.kolyshev):  Read FiltersUpdateIntervalHours under filtersMu.
func (d *DNSFilter) periodicallyRefreshFilters(ivl time.Duration) (nextIvl time.Duration) {
	const maxInterval = time.Hour

	if d.filtersUpdateIvl() == 0 {
		return ivl
	}

	isNetErr, ok := false, false
	_, isNetErr, ok = d.tryRefreshFilters(true, true, false)

	if ok && !isNetErr {
		ivl = maxInterval
	} else if isNetErr {
		ivl *= 2
		ivl = max(ivl, maxInterval)
	}

	return ivl
}

// Safe browsing and parental control methods.

// TODO(a.garipov): Unify with checkParental.
func (d *DNSFilter) checkSafeBrowsing(
	host string,
	_ uint16,
	setts *Settings,
) (res Result, err error) {
	if !setts.ProtectionEnabled || !setts.SafeBrowsingEnabled {
		return Result{}, nil
	}

	ctx := context.TODO()
	if d.logger.Enabled(ctx, slogutil.LevelDebug) {
		startTime := time.Now()
		defer func() {
			elapsed := time.Since(startTime)
			d.logger.DebugContext(ctx, "safebrowsing lookup", "host", host, "elapsed", elapsed)
		}()
	}

	res = Result{
		Rules: []*ResultRule{{
			Text:         "adguard-malware-shavar",
			FilterListID: rulelist.APIIDSafeBrowsing,
		}},
		Reason:     FilteredSafeBrowsing,
		IsFiltered: true,
	}

	block, err := d.safeBrowsingChecker.Check(host)
	if !block || err != nil {
		return Result{}, err
	}

	return res, nil
}

// TODO(a.garipov): Unify with checkSafeBrowsing.
func (d *DNSFilter) checkParental(
	host string,
	_ uint16,
	setts *Settings,
) (res Result, err error) {
	if !setts.ProtectionEnabled || !setts.ParentalEnabled {
		return Result{}, nil
	}

	ctx := context.TODO()
	if d.logger.Enabled(ctx, slogutil.LevelDebug) {
		startTime := time.Now()
		defer func() {
			elapsed := time.Since(startTime)
			d.logger.DebugContext(ctx, "parental lookup", "host", host, "elapsed", elapsed)
		}()
	}

	res = Result{
		Rules: []*ResultRule{{
			Text:         "parental CATEGORY_BLACKLISTED",
			FilterListID: rulelist.APIIDParentalControl,
		}},
		Reason:     FilteredParental,
		IsFiltered: true,
	}

	block, err := d.parentalControlChecker.Check(host)
	if !block || err != nil {
		return Result{}, err
	}

	return res, nil
}
