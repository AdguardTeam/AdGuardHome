package stats

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"encoding/gob"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/AdguardTeam/AdGuardHome/internal/aghnet"
	"github.com/AdguardTeam/dnsproxy/proxy"
	"github.com/AdguardTeam/golibs/errors"
	"github.com/AdguardTeam/golibs/logutil/slogutil"
	"go.etcd.io/bbolt"
)

const (
	// maxDomains is the max number of top domains to return.
	maxDomains = 100

	// maxClients is the max number of top clients to return.
	maxClients = 100

	// maxUpstreams is the max number of top upstreams to return.
	maxUpstreams = 100
)

// UnitIDGenFunc is the signature of a function that generates a unique ID for
// the statistics unit.
type UnitIDGenFunc func() (id uint32)

// Supported values of [StatsResp.TimeUnits].
const (
	timeUnitsHours = "hours"
	timeUnitsDays  = "days"
)

// Result is the resulting code of processing the DNS request.
type Result int

// Supported Result values.
//
// TODO(e.burkov):  Think about better naming.
const (
	RNotFiltered Result = iota + 1
	RFiltered
	RSafeBrowsing
	RSafeSearch
	RParental

	resultLast = RParental + 1
)

// Entry is a statistics data entry.
type Entry struct {
	// Clients is the client's primary ID.
	//
	// TODO(a.garipov): Make this a {net.IP, string} enum?
	Client string

	// Domain is the domain name requested.
	Domain string

	// UpstreamStats contains the DNS query statistics for both the upstream and
	// fallback DNS servers.  Don't modify items in the slice.
	UpstreamStats []*proxy.UpstreamStatistics

	// Result is the result of processing the request.
	Result Result

	// ProcessingTime is the duration of the request processing from the start
	// of the request including timeouts.
	ProcessingTime time.Duration
}

// validate returns an error if entry is not valid.
func (e *Entry) validate() (err error) {
	switch {
	case e.Result == 0:
		return errors.Error("result code is not set")
	case e.Result >= resultLast:
		return fmt.Errorf("unknown result code %d", e.Result)
	case e.Domain == "":
		return errors.Error("domain is empty")
	case e.Client == "":
		return errors.Error("client is empty")
	default:
		return nil
	}
}

// unit collects the statistics data for a specific period of time.
type unit struct {
	// domains stores the number of requests for each domain.
	domains map[string]uint64

	// blockedDomains stores the number of requests for each domain that has
	// been blocked.
	blockedDomains map[string]uint64

	// clients stores the number of requests from each client.
	clients map[string]uint64

	// upstreamsResponses stores the number of responses from each upstream.
	upstreamsResponses map[string]uint64

	// upstreamsTimeSum stores the sum of durations of successful queries in
	// microseconds to each upstream.
	upstreamsTimeSum map[string]uint64

	// missingTimes marks response counts restored without their durations
	// from an older database.  Keep them out of averages for this hour.
	missingTimes map[string]bool

	// nResult stores the number of requests grouped by it's result.
	nResult []uint64

	// id is the unique unit's identifier.  It's set to an absolute hour number
	// since the beginning of UNIX time by the default ID generating function.
	//
	// Must not be rewritten after creating to be accessed concurrently without
	// using mu.
	id uint32

	// nTotal stores the total number of requests.
	nTotal uint64

	// timeSum stores the sum of processing time in microseconds of each request
	// written by the unit.
	timeSum uint64
}

// newUnit allocates the new *unit.
func newUnit(id uint32) (u *unit) {
	return &unit{
		domains:            map[string]uint64{},
		blockedDomains:     map[string]uint64{},
		clients:            map[string]uint64{},
		upstreamsResponses: map[string]uint64{},
		upstreamsTimeSum:   map[string]uint64{},
		nResult:            make([]uint64, resultLast),
		id:                 id,
	}
}

// countPair is a single name-number pair for deserializing statistics data into
// the database.
type countPair struct {
	Name  string
	Count uint64
}

// unitDB is the structure for serializing statistics data into the database.
//
// NOTE: Do not change the names or types of fields, as this structure is used
// for GOB encoding.
type unitDB struct {
	// NResult is the number of requests by the result's kind.
	NResult []uint64

	// Domains is the number of requests for each domain name.
	Domains []countPair

	// BlockedDomains is the number of requests blocked for each domain name.
	BlockedDomains []countPair

	// Clients is the number of requests from each client.
	Clients []countPair

	// UpstreamsResponses is the number of responses from each upstream.
	UpstreamsResponses []countPair

	// UpstreamsTimeSum is the sum of processing time in microseconds of
	// responses from each upstream.
	UpstreamsTimeSum []countPair

	// NTotal is the total number of requests.
	NTotal uint64

	// TimeAvg is the average of processing times in microseconds of all the
	// requests in the unit.
	TimeAvg uint32
}

// newUnitID is the default UnitIDGenFunc that generates the unique id hourly.
func newUnitID() (id uint32) {
	const secsInHour = int64(time.Hour / time.Second)

	return uint32(time.Now().Unix() / secsInHour)
}

func finishTxn(tx *bbolt.Tx, commit bool) (err error) {
	if commit {
		err = errors.Annotate(tx.Commit(), "committing: %w")
	} else {
		err = errors.Annotate(tx.Rollback(), "rolling back: %w")
	}

	return err
}

// bucketNameLen is the length of a bucket, a 64-bit unsigned integer.
//
// TODO(a.garipov): Find out why a 64-bit integer is used when IDs seem to
// always be 32 bits.
const bucketNameLen = 8

// idToUnitName converts a numerical ID into a database unit name.
func idToUnitName(id uint32) (name []byte) {
	n := [bucketNameLen]byte{}
	binary.BigEndian.PutUint64(n[:], uint64(id))

	return n[:]
}

// unitNameToID converts a database unit name into a numerical ID.  ok is false
// if name is not a valid database unit name.
func unitNameToID(name []byte) (id uint32, ok bool) {
	if len(name) < bucketNameLen {
		return 0, false
	}

	return uint32(binary.BigEndian.Uint64(name)), true
}

// compareCount orders counters by descending count.
func (a countPair) compareCount(b countPair) (res int) {
	return cmp.Compare(b.Count, a.Count)
}

// compareUpstream breaks ties by address so that the same upstreams are
// retained on successive snapshots of an hour.
func (a countPair) compareUpstream(b countPair) (res int) {
	if res = a.compareCount(b); res != 0 {
		return res
	}

	return cmp.Compare(a.Name, b.Name)
}

// convertMapToSlice returns the maxVal largest counters in descending order.
func convertMapToSlice(m map[string]uint64, maxVal int) (s []countPair) {
	return topCounts(m, maxVal, countPair.compareCount, nil)
}

// topCounts keeps the highest counts, skipping domains matched by ignored,
// which may be nil.  Both orderings rank by descending count, so only
// candidates that can enter the heap need to be checked for exclusions.
func topCounts(
	m map[string]uint64,
	limit int,
	compare func(a, b countPair) int,
	ignored *aghnet.IgnoreEngine,
) (s []countPair) {
	limit = min(limit, len(m))
	if limit <= 0 {
		return []countPair{}
	}

	s = make([]countPair, 0, limit)
	for name, count := range m {
		p := countPair{Name: name, Count: count}
		switch {
		case len(s) == limit && (p.Count < s[0].Count || compare(p, s[0]) >= 0):
			continue
		case ignored.Has(name):
			continue
		case len(s) < limit:
			s = append(s, p)
			if len(s) == limit && limit < len(m) {
				initCountHeap(s, compare)
			}
		default:
			s[0] = p
			siftDown(s, 0, compare)
		}
	}
	slices.SortFunc(s, compare)

	return s
}

// initCountHeap orders counters bottom up, starting at the last parent.
func initCountHeap(s []countPair, compare func(a, b countPair) int) {
	for i := len(s)/2 - 1; i >= 0; i-- {
		siftDown(s, i, compare)
	}
}

// siftDown restores the heap invariant after replacing the counter at i.
func siftDown(s []countPair, i int, compare func(a, b countPair) int) {
	for child := 2*i + 1; child < len(s); child = 2*i + 1 {
		if child+1 < len(s) && compare(s[child+1], s[child]) > 0 {
			child++
		}
		if compare(s[i], s[child]) >= 0 {
			return
		}

		s[i], s[child] = s[child], s[i]
		i = child
	}
}

func convertSliceToMap(a []countPair) (m map[string]uint64) {
	m = map[string]uint64{}
	for _, it := range a {
		m[it.Name] = it.Count
	}

	return m
}

// serialize retains unfiltered rankings for storage, regardless of the
// current dashboard exclusions.
func (u *unit) serialize() (udb *unitDB) {
	return u.snapshot(nil)
}

// snapshot ranks the live counters.  Apply exclusions before truncating
// each domain list, while all names are still available.  ignored may be nil.
func (u *unit) snapshot(ignored *aghnet.IgnoreEngine) (udb *unitDB) {
	var timeAvg uint32 = 0
	if u.nTotal != 0 {
		timeAvg = uint32(u.timeSum / u.nTotal)
	}

	// Keep the same upstreams for counts and durations.  Ranking each
	// independently can pair a duration with a count from a different hour.
	responses := topCounts(u.upstreamsResponses, maxUpstreams, countPair.compareUpstream, nil)
	times := make([]countPair, 0, len(responses))
	for _, p := range responses {
		if sum, ok := u.upstreamsTimeSum[p.Name]; ok && !u.missingTimes[p.Name] {
			times = append(times, countPair{Name: p.Name, Count: sum})
		}
	}

	return &unitDB{
		NTotal:             u.nTotal,
		NResult:            append([]uint64{}, u.nResult...),
		Domains:            topCounts(u.domains, maxDomains, countPair.compareCount, ignored),
		BlockedDomains:     topCounts(u.blockedDomains, maxDomains, countPair.compareCount, ignored),
		Clients:            convertMapToSlice(u.clients, maxClients),
		UpstreamsResponses: responses,
		UpstreamsTimeSum:   times,
		TimeAvg:            timeAvg,
	}
}

// loadUnitFromDB loads unit by id from the database.
func (s *StatsCtx) loadUnitFromDB(tx *bbolt.Tx, id uint32) (udb *unitDB) {
	bkt := tx.Bucket(idToUnitName(id))
	if bkt == nil {
		return nil
	}

	s.logger.Debug("loading unit", "id", id)

	var buf bytes.Buffer
	buf.Write(bkt.Get([]byte{0}))
	udb = &unitDB{}

	err := gob.NewDecoder(&buf).Decode(udb)
	if err != nil {
		s.logger.Error("gob decode", slogutil.KeyError, err)

		return nil
	}

	return udb
}

// deserialize assigns the appropriate values from udb to u.  u must not be nil.
// It's safe for concurrent use.
func (u *unit) deserialize(udb *unitDB) {
	if udb == nil {
		return
	}

	u.nTotal = udb.NTotal
	u.nResult = make([]uint64, resultLast)
	copy(u.nResult, udb.NResult)
	u.domains = convertSliceToMap(udb.Domains)
	u.blockedDomains = convertSliceToMap(udb.BlockedDomains)
	u.clients = convertSliceToMap(udb.Clients)
	u.upstreamsResponses = convertSliceToMap(udb.UpstreamsResponses)
	u.upstreamsTimeSum = convertSliceToMap(udb.UpstreamsTimeSum)

	// Older versions ranked counts and totals separately.  Do not attach
	// an orphaned duration to the next response after a restart.
	maps.DeleteFunc(u.upstreamsTimeSum, func(name string, _ uint64) (drop bool) {
		return u.upstreamsResponses[name] == 0
	})
	u.missingTimes = nil
	if len(u.upstreamsResponses) != len(u.upstreamsTimeSum) {
		u.missingTimes = map[string]bool{}
		for name := range u.upstreamsResponses {
			_, ok := u.upstreamsTimeSum[name]
			u.missingTimes[name] = !ok
		}
	}

	u.timeSum = uint64(udb.TimeAvg) * udb.NTotal
}

// add adds new data to u.  It's safe for concurrent use.
func (u *unit) add(e *Entry) {
	u.nResult[e.Result]++
	if e.Result == RNotFiltered {
		u.domains[e.Domain]++
	} else {
		u.blockedDomains[e.Domain]++
	}

	u.clients[e.Client]++
	pt := uint64(e.ProcessingTime.Microseconds())
	u.timeSum += pt
	u.nTotal++

	for _, s := range e.UpstreamStats {
		if s.IsCached || s.Error != nil {
			continue
		}

		addr := s.Address
		u.upstreamsResponses[addr]++
		u.upstreamsTimeSum[addr] += uint64(s.QueryDuration.Microseconds())
	}
}

// flushUnitToDB puts udb to the database at id.
func (s *StatsCtx) flushUnitToDB(udb *unitDB, tx *bbolt.Tx, id uint32) (err error) {
	s.logger.Debug("flushing unit", "id", id, "req_num", udb.NTotal)

	bkt, err := tx.CreateBucketIfNotExists(idToUnitName(id))
	if err != nil {
		return fmt.Errorf("creating bucket: %w", err)
	}

	buf := &bytes.Buffer{}
	err = gob.NewEncoder(buf).Encode(udb)
	if err != nil {
		return fmt.Errorf("encoding unit: %w", err)
	}

	err = bkt.Put([]byte{0}, buf.Bytes())
	if err != nil {
		return fmt.Errorf("putting unit to database: %w", err)
	}

	return nil
}

func convertTopSlice(a []countPair) (m []map[string]uint64) {
	m = make([]map[string]uint64, 0, len(a))
	for _, it := range a {
		m = append(m, map[string]uint64{it.Name: it.Count})
	}

	return m
}

// pairsGetter is a signature for topsCollector argument.
type pairsGetter func(u *unitDB) (pairs []countPair)

// topsCollector combines the highest counters from pg.  The last unit is
// the live snapshot, already ranked with the request's exclusions.  Apply
// ignored to the retained history only.  It may be nil.
func topsCollector(
	units []*unitDB,
	max int,
	ignored *aghnet.IgnoreEngine,
	pg pairsGetter,
) (top []topAddrs) {
	if max <= 0 {
		return []topAddrs{}
	}

	// The client selector preserves the order of the live counters.
	if len(units) == 1 {
		pairs := pg(units[0])

		return convertTopSlice(pairs[:min(max, len(pairs))])
	}

	m := map[string]uint64{}
	for i, u := range units {
		live := i == len(units)-1
		for _, cp := range pg(u) {
			if live || !ignored.Has(cp.Name) {
				m[cp.Name] += cp.Count
			}
		}
	}

	a2 := convertMapToSlice(m, max)

	return convertTopSlice(a2)
}

// getData returns the statistics data using the following algorithm:
//
//  1. Prepare a slice of N units, where N is the value of "limit" configuration
//     setting.  Load data for the most recent units from the file.  If a unit
//     with required ID doesn't exist, just add an empty unit.  Get data for the
//     current unit.
//
//  2. Process data from the units and prepare an output map object, including
//     per time unit counters (DNS queries per time-unit, blocked queries per
//     time unit, etc.).  If the time unit is hour, just add values from each
//     unit to the slice; otherwise, the time unit is day, so aggregate per-hour
//     data into days.
//
//     To get the top counters (queries per domain, queries per blocked domain,
//     etc.), first sum up data for all units into a single map.  Then,  get the
//     pairs with the highest numbers.
//
//     The total counters (DNS queries, blocked, etc.) are just the sum of data
//     for all units.
func (s *StatsCtx) getData(limit uint32, ignored *aghnet.IgnoreEngine) (resp *StatsResp, ok bool) {
	if limit == 0 {
		return &StatsResp{
			TimeUnits: "days",

			TopBlocked:            []topAddrs{},
			TopClients:            []topAddrs{},
			TopQueried:            []topAddrs{},
			TopUpstreamsResponses: []topAddrs{},
			TopUpstreamsAvgTime:   []topAddrsFloat{},

			BlockedFiltering:     []uint64{},
			DNSQueries:           []uint64{},
			ReplacedParental:     []uint64{},
			ReplacedSafebrowsing: []uint64{},
		}, true
	}

	units, curID := s.loadUnitsFor(limit, ignored)
	if units == nil {
		return &StatsResp{}, false
	}

	resp = s.dataFromUnits(units, curID)
	resp.TopQueried = topsCollector(units, maxDomains, ignored, func(u *unitDB) (pairs []countPair) {
		return u.Domains
	})
	resp.TopBlocked = topsCollector(units, maxDomains, ignored, func(u *unitDB) (pairs []countPair) {
		return u.BlockedDomains
	})

	return resp, true
}

// dataFromUnits collects statistics independent of the domain exclusions.
func (s *StatsCtx) dataFromUnits(units []*unitDB, curID uint32) (resp *StatsResp) {
	topUpstreamsResponses, topUpstreamsAvgTime := topUpstreamsPairs(units)

	resp = &StatsResp{
		TopUpstreamsResponses: topUpstreamsResponses,
		TopUpstreamsAvgTime:   topUpstreamsAvgTime,
		TopClients:            topsCollector(units, maxClients, nil, topClientPairs(s)),
	}

	s.fillCollectedStats(resp, units, curID)

	// Total counters:
	sum := unitDB{
		NResult: make([]uint64, resultLast),
	}
	var timeN uint32
	for _, u := range units {
		sum.NTotal += u.NTotal
		sum.TimeAvg += u.TimeAvg
		if u.TimeAvg != 0 {
			timeN++
		}
		sum.NResult[RFiltered] += u.NResult[RFiltered]
		sum.NResult[RSafeBrowsing] += u.NResult[RSafeBrowsing]
		sum.NResult[RSafeSearch] += u.NResult[RSafeSearch]
		sum.NResult[RParental] += u.NResult[RParental]
	}

	resp.NumDNSQueries = sum.NTotal
	resp.NumBlockedFiltering = sum.NResult[RFiltered]
	resp.NumReplacedSafebrowsing = sum.NResult[RSafeBrowsing]
	resp.NumReplacedSafesearch = sum.NResult[RSafeSearch]
	resp.NumReplacedParental = sum.NResult[RParental]

	if timeN != 0 {
		resp.AvgProcessingTime = microsecondsToSeconds(float64(sum.TimeAvg / timeN))
	}

	return resp
}

// fillCollectedStats fills data with collected statistics.
func (s *StatsCtx) fillCollectedStats(data *StatsResp, units []*unitDB, curID uint32) {
	size := len(units)
	data.TimeUnits = timeUnitsHours

	daysCount := size / 24
	if daysCount > 7 {
		size = daysCount
		data.TimeUnits = timeUnitsDays
	}

	data.DNSQueries = make([]uint64, size)
	data.BlockedFiltering = make([]uint64, size)
	data.ReplacedSafebrowsing = make([]uint64, size)
	data.ReplacedParental = make([]uint64, size)

	if data.TimeUnits == timeUnitsDays {
		s.fillCollectedStatsDaily(data, units, curID, size)

		return
	}

	for i, u := range units {
		data.DNSQueries[i] += u.NTotal
		data.BlockedFiltering[i] += u.NResult[RFiltered]
		data.ReplacedSafebrowsing[i] += u.NResult[RSafeBrowsing]
		data.ReplacedParental[i] += u.NResult[RParental]
	}
}

// fillCollectedStatsDaily fills data with collected daily statistics.  units
// must contain data for the count of days.
//
// TODO(s.chzhen):  Improve collection of statistics for frontend.  Dashboard
// cards should contain statistics for the whole interval without rounding to
// days.
func (s *StatsCtx) fillCollectedStatsDaily(
	data *StatsResp,
	units []*unitDB,
	curHour uint32,
	days int,
) {
	// Per time unit counters: 720 hours may span 31 days, so we skip data for
	// the first hours in this case.  align_ceil(24)
	hours := countHours(curHour, days)
	units = units[len(units)-hours:]

	for i, u := range units {
		day := i / 24

		data.DNSQueries[day] += u.NTotal
		data.BlockedFiltering[day] += u.NResult[RFiltered]
		data.ReplacedSafebrowsing[day] += u.NResult[RSafeBrowsing]
		data.ReplacedParental[day] += u.NResult[RParental]
	}
}

// countHours returns the number of hours in the last days.
func countHours(curHour uint32, days int) (n int) {
	hoursInCurDay := int(curHour % 24)
	if hoursInCurDay == 0 {
		hoursInCurDay = 24
	}

	hoursInRestDays := (days - 1) * 24

	return hoursInRestDays + hoursInCurDay
}

func topClientPairs(s *StatsCtx) (pg pairsGetter) {
	return func(u *unitDB) (clients []countPair) {
		for _, c := range u.Clients {
			if c.Name != "" && !s.shouldCountClient([]string{c.Name}) {
				continue
			}

			clients = append(clients, c)
		}

		return clients
	}
}

// upstreamTotal stores cumulative statistics and the last hour's count.
// Older databases can contain a response count without a corresponding
// duration or vice versa, so only complete samples contribute to the mean.
type upstreamTotal struct {
	responses uint64
	timed     uint64
	sum       float64
	hour      int
	count     uint64
}

// upstreamTable indexes the cumulative counters by address.
type upstreamTable struct {
	index map[string]int
	rows  []upstreamTotal
}

// get returns the counters for name, adding a row on the first observation.
func (tab *upstreamTable) get(name string) (t *upstreamTotal) {
	i, ok := tab.index[name]
	if !ok {
		i = len(tab.rows)
		tab.rows = append(tab.rows, upstreamTotal{})
		tab.index[name] = i
	}

	return &tab.rows[i]
}

// add records a single hour.  New buckets align both lists by name.
func (tab *upstreamTable) add(hour int, u *unitDB) {
	if slices.EqualFunc(u.UpstreamsResponses, u.UpstreamsTimeSum, func(a, b countPair) (same bool) {
		return a.Name == b.Name
	}) {
		for i, p := range u.UpstreamsResponses {
			t := tab.get(p.Name)
			t.responses += p.Count
			t.timed += p.Count
			t.sum += float64(u.UpstreamsTimeSum[i].Count)
		}

		return
	}

	// Older buckets truncated each list independently.  Pair by name
	// only if both samples belong to the same hour.
	for _, p := range u.UpstreamsResponses {
		t := tab.get(p.Name)
		t.responses += p.Count
		t.hour, t.count = hour, p.Count
	}

	for _, p := range u.UpstreamsTimeSum {
		i, ok := tab.index[p.Name]
		if ok && tab.rows[i].hour == hour {
			t := &tab.rows[i]
			t.timed += t.count
			t.sum += float64(p.Count)
		}
	}
}

// topUpstreamsPairs returns sorted lists of number of total responses and the
// average of processing time for each upstream.
func topUpstreamsPairs(
	units []*unitDB,
) (topUpstreamsResponses []topAddrs, topUpstreamsAvgTime []topAddrsFloat) {
	// Use the latest hour as an estimate for the number of upstreams.
	n := 0
	if len(units) > 0 {
		n = len(units[len(units)-1].UpstreamsResponses)
	}

	tab := &upstreamTable{
		index: make(map[string]int, n),
		rows:  make([]upstreamTotal, 0, n),
	}
	for i, unit := range units {
		tab.add(i, unit)
	}

	upstreamsResponses := make(topAddrs, len(tab.index))
	upstreamsAvgTime := make([]upstreamAverage, 0, len(tab.index))
	for name, i := range tab.index {
		t := &tab.rows[i]
		upstreamsResponses[name] = t.responses
		if t.timed != 0 && t.sum != 0 {
			upstreamsAvgTime = append(upstreamsAvgTime, upstreamAverage{
				name:    name,
				seconds: microsecondsToSeconds(t.sum / float64(t.timed)),
			})
		}
	}

	upstreamsPairs := topCounts(upstreamsResponses, maxUpstreams, countPair.compareUpstream, nil)
	topUpstreamsResponses = convertTopSlice(upstreamsPairs)

	return topUpstreamsResponses, prepareTopUpstreamsAvgTime(upstreamsAvgTime)
}

// microsecondsToSeconds converts microseconds to seconds.
//
// NOTE:  Frontend expects time duration in seconds as floating-point number
// with double precision.
func microsecondsToSeconds(n float64) (r float64) {
	const micro = 1e-6

	return n * micro
}

// upstreamAverage holds the mean duration for one upstream.
type upstreamAverage struct {
	name    string
	seconds float64
}

// prepareTopUpstreamsAvgTime returns up to maxUpstreams highest means,
// ordered by descending duration and then ascending name.
func prepareTopUpstreamsAvgTime(avgs []upstreamAverage) (top []topAddrsFloat) {
	slices.SortFunc(avgs, func(a, b upstreamAverage) (res int) {
		if res = cmp.Compare(b.seconds, a.seconds); res != 0 {
			return res
		}

		return cmp.Compare(a.name, b.name)
	})

	avgs = avgs[:min(len(avgs), maxUpstreams)]
	top = make([]topAddrsFloat, 0, len(avgs))
	for _, avg := range avgs {
		top = append(top, topAddrsFloat{avg.name: avg.seconds})
	}

	return top
}
