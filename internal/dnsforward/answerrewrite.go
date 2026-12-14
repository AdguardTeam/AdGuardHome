package dnsforward

import (
	"fmt"
	"hash/fnv"
	"math"
	"net"
	"net/netip"
	"slices"
	"strings"

	"github.com/AdguardTeam/golibs/netutil"
	"github.com/miekg/dns"
)

// AnswerRewrites is the configuration for rewriting IP addresses in DNS
// responses.
type AnswerRewrites struct {
	// Rules is the list of answer rewriting rules.
	Rules []AnswerRewriteRule `json:"rules"`

	// Enabled defines if answer rewriting is enabled.
	Enabled bool `json:"enabled"`
}

// AnswerRewriteRule is a single answer rewriting rule.
type AnswerRewriteRule struct {
	// Name is the human-readable name of the rule.
	Name string `json:"name,omitempty"`

	// From is the list of IP networks to match against answer addresses.
	From []netutil.Prefix `json:"from"`

	// To is the list of replacement IP addresses.
	To []netip.Addr `json:"to"`

	// TTL is the optional upper bound for the TTL of rewritten records.
	TTL *uint32 `json:"ttl,omitempty"`
}

// answerRewriteMatcher is a compiled answer rewriting configuration.  It is
// immutable and safe for concurrent use.
type answerRewriteMatcher struct {
	// v4 maps IPv4 prefixes to their rules.
	v4 map[netip.Prefix]*answerRewriteRule

	// v6 maps IPv6 prefixes to their rules.
	v6 map[netip.Prefix]*answerRewriteRule

	// bits4 contains the IPv4 prefix lengths present in v4, in descending
	// order.
	bits4 []int

	// bits6 contains the IPv6 prefix lengths present in v6, in descending
	// order.
	bits6 []int
}

// answerRewriteRule is a compiled answer rewriting rule.
type answerRewriteRule struct {
	// to4 is the list of replacement IPv4 addresses.
	to4 []netip.Addr

	// to6 is the list of replacement IPv6 addresses.
	to6 []netip.Addr

	// ttl is the TTL cap.  It is only used if hasTTL is true.
	ttl uint32

	// hasTTL defines if ttl should be applied.
	hasTTL bool
}

// rrsetKey identifies an RRset by its owner name and type.
type rrsetKey struct {
	// name is the lowercased owner name.
	name string

	// rrtype is the resource record type.
	rrtype uint16
}

// newAnswerRewriteMatcher validates cfg and compiles it into a matcher.  It
// returns a nil matcher if cfg is disabled or contains no rules.
func newAnswerRewriteMatcher(cfg AnswerRewrites) (m *answerRewriteMatcher, err error) {
	if len(cfg.Rules) == 0 {
		return nil, nil
	}

	m = &answerRewriteMatcher{
		v4: make(map[netip.Prefix]*answerRewriteRule),
		v6: make(map[netip.Prefix]*answerRewriteRule),
	}

	bits4 := make(map[int]struct{})
	bits6 := make(map[int]struct{})

	for i, r := range cfg.Rules {
		var rule *answerRewriteRule
		var from4, from6 []netip.Prefix
		rule, from4, from6, err = newAnswerRewriteRule(i, r)
		if err != nil {
			return nil, err
		}

		m.addRule(rule, from4, from6, bits4, bits6)
	}

	m.bits4 = sortedBitsDesc(bits4)
	m.bits6 = sortedBitsDesc(bits6)

	if !cfg.Enabled {
		return nil, nil
	}

	return m, nil
}

// addRule adds rule and its prefixes to m.  If a prefix is already present, the
// rule is not replaced, so the first rule wins.
func (m *answerRewriteMatcher) addRule(
	rule *answerRewriteRule,
	from4, from6 []netip.Prefix,
	bits4, bits6 map[int]struct{},
) {
	for _, p := range from4 {
		if _, ok := m.v4[p]; ok {
			continue
		}

		m.v4[p] = rule
		bits4[p.Bits()] = struct{}{}
	}

	for _, p := range from6 {
		if _, ok := m.v6[p]; ok {
			continue
		}

		m.v6[p] = rule
		bits6[p.Bits()] = struct{}{}
	}
}

// newAnswerRewriteRule validates r and compiles it into a rule.  i is the index
// of the rule in the configuration.  from4 and from6 are the normalized
// matching prefixes.
func newAnswerRewriteRule(
	i int,
	r AnswerRewriteRule,
) (rule *answerRewriteRule, from4, from6 []netip.Prefix, err error) {
	if len(r.From) == 0 {
		return nil, nil, nil, fmt.Errorf("rule at index %d: from is empty", i)
	} else if len(r.To) == 0 {
		return nil, nil, nil, fmt.Errorf("rule at index %d: to is empty", i)
	}

	rule = &answerRewriteRule{}

	err = rule.setTTL(i, r.TTL)
	if err != nil {
		return nil, nil, nil, err
	}

	rule.to4, rule.to6, err = parseAnswerRewriteTo(i, r.To)
	if err != nil {
		return nil, nil, nil, err
	}

	from4, from6, err = parseAnswerRewriteFrom(i, r.From)
	if err != nil {
		return nil, nil, nil, err
	}

	err = rule.validateFamilies(i, from4, from6)
	if err != nil {
		return nil, nil, nil, err
	}

	return rule, from4, from6, nil
}

// setTTL sets the TTL cap of rule from p.
func (r *answerRewriteRule) setTTL(i int, p *uint32) (err error) {
	if p == nil {
		return nil
	}

	if *p > math.MaxInt32 {
		return fmt.Errorf("rule at index %d: ttl %d is too large", i, *p)
	}

	r.ttl = *p
	r.hasTTL = true

	return nil
}

// parseAnswerRewriteTo parses and validates the replacement addresses of a
// rule.
func parseAnswerRewriteTo(i int, to []netip.Addr) (to4, to6 []netip.Addr, err error) {
	for j, addr := range to {
		if !addr.IsValid() {
			return nil, nil, fmt.Errorf(
				"rule at index %d: to at index %d: invalid address",
				i,
				j,
			)
		} else if addr.Zone() != "" {
			return nil, nil, fmt.Errorf(
				"rule at index %d: to at index %d: address %s has a zone",
				i,
				j,
				addr,
			)
		}

		addr = addr.Unmap()
		if addr.Is4() {
			to4 = append(to4, addr)
		} else {
			to6 = append(to6, addr)
		}
	}

	return to4, to6, nil
}

// parseAnswerRewriteFrom parses and validates the matching prefixes of a rule.
func parseAnswerRewriteFrom(
	i int,
	from []netutil.Prefix,
) (from4, from6 []netip.Prefix, err error) {
	for j, pref := range from {
		if !pref.IsValid() {
			return nil, nil, fmt.Errorf(
				"rule at index %d: from at index %d: invalid prefix",
				i,
				j,
			)
		} else if pref.Addr().Zone() != "" {
			return nil, nil, fmt.Errorf(
				"rule at index %d: from at index %d: prefix %s has a zone",
				i,
				j,
				pref,
			)
		} else if pref.Addr().Is4In6() {
			return nil, nil, fmt.Errorf(
				"rule at index %d: from at index %d: prefix %s is an IPv4-mapped IPv6 prefix",
				i,
				j,
				pref,
			)
		}

		pref = netutil.Prefix{Prefix: pref.Prefix.Masked()}
		if pref.Addr().Is4() {
			from4 = append(from4, pref.Prefix)
		} else {
			from6 = append(from6, pref.Prefix)
		}
	}

	return from4, from6, nil
}

// validateFamilies checks that rule has a replacement for each address family
// present in from4 and from6.
func (r *answerRewriteRule) validateFamilies(
	i int,
	from4, from6 []netip.Prefix,
) (err error) {
	if len(from4) > 0 && len(r.to4) == 0 {
		return fmt.Errorf("rule at index %d: no IPv4 address in to for an IPv4 prefix", i)
	} else if len(from6) > 0 && len(r.to6) == 0 {
		return fmt.Errorf("rule at index %d: no IPv6 address in to for an IPv6 prefix", i)
	}

	return nil
}

// sortedBitsDesc returns the keys of set in descending order.
func sortedBitsDesc(set map[int]struct{}) (bits []int) {
	bits = make([]int, 0, len(set))
	for b := range set {
		bits = append(bits, b)
	}

	slices.Sort(bits)
	slices.Reverse(bits)

	return bits
}

// match returns the most specific rule matching addr.  If several rules have
// the same prefix length, the first one wins.
func (m *answerRewriteMatcher) match(addr netip.Addr) (r *answerRewriteRule, ok bool) {
	addr = addr.Unmap()
	if !addr.IsValid() {
		return nil, false
	}

	if addr.Is4() {
		return matchPrefix(m.v4, m.bits4, addr)
	}

	return matchPrefix(m.v6, m.bits6, addr)
}

// matchPrefix returns the value from prefixes with the longest prefix matching
// addr.
func matchPrefix(
	prefixes map[netip.Prefix]*answerRewriteRule,
	bits []int,
	addr netip.Addr,
) (r *answerRewriteRule, ok bool) {
	for _, b := range bits {
		p := netip.PrefixFrom(addr, b).Masked()
		if r, ok = prefixes[p]; ok {
			return r, true
		}
	}

	return nil, false
}

// replacementFor returns a replacement address of the same family as addr.
func (r *answerRewriteRule) replacementFor(addr netip.Addr) (repl netip.Addr, ok bool) {
	if addr.Is4() {
		return pickReplacement(r.to4, addr)
	}

	return pickReplacement(r.to6, addr)
}

// pickReplacement returns a replacement for original from addrs.  If addrs
// contains more than one address, the choice is deterministic and depends on
// original.
func pickReplacement(addrs []netip.Addr, original netip.Addr) (repl netip.Addr, ok bool) {
	switch len(addrs) {
	case 0:
		return netip.Addr{}, false
	case 1:
		return addrs[0], true
	default:
		h := fnv.New32a()
		b := original.As16()
		_, _ = h.Write(b[:])

		// #nosec G115 -- The modulo result is less than len(addrs).
		idx := int(h.Sum32() % uint32(len(addrs)))

		return addrs[idx], true
	}
}

// rewrite replaces the IP addresses in resp according to m.  n is the number of
// modified resource records.
func (m *answerRewriteMatcher) rewrite(resp *dns.Msg) (n int) {
	if resp == nil || len(resp.Answer) == 0 {
		return 0
	}

	var changedSets map[rrsetKey]struct{}

	for _, rr := range resp.Answer {
		changed, ipChanged := m.rewriteRR(rr)
		if changed {
			n++
		}

		if !ipChanged {
			continue
		}

		if changedSets == nil {
			changedSets = make(map[rrsetKey]struct{}, 1)
		}

		hdr := rr.Header()
		changedSets[rrsetKey{
			name:   strings.ToLower(hdr.Name),
			rrtype: hdr.Rrtype,
		}] = struct{}{}
	}

	if len(changedSets) > 0 {
		removeAnswerRewriteRRSIGs(resp, changedSets)
	}

	return n
}

// rewriteRR rewrites a single resource record according to m.
func (m *answerRewriteMatcher) rewriteRR(rr dns.RR) (changed, ipChanged bool) {
	switch rr := rr.(type) {
	case *dns.A:
		return m.rewriteA(rr)
	case *dns.AAAA:
		return m.rewriteAAAA(rr)
	case *dns.HTTPS:
		return m.rewriteSVCB(&rr.Hdr, rr.Value)
	case *dns.SVCB:
		return m.rewriteSVCB(&rr.Hdr, rr.Value)
	default:
		return false, false
	}
}

// removeAnswerRewriteRRSIGs removes the RRSIGs covering the RRsets in
// changedSets from resp.
func removeAnswerRewriteRRSIGs(resp *dns.Msg, changedSets map[rrsetKey]struct{}) {
	resp.Answer = slices.DeleteFunc(resp.Answer, func(rr dns.RR) (del bool) {
		sig, ok := rr.(*dns.RRSIG)
		if !ok {
			return false
		}

		_, del = changedSets[rrsetKey{
			name:   strings.ToLower(sig.Hdr.Name),
			rrtype: sig.TypeCovered,
		}]

		return del
	})
}

// rewriteA replaces the address in rr according to m.  changed is true if the
// record was modified, and ipChanged is true if its address was replaced.
func (m *answerRewriteMatcher) rewriteA(rr *dns.A) (changed, ipChanged bool) {
	addr, ok := netip.AddrFromSlice(rr.A)
	if !ok {
		return false, false
	}

	addr = addr.Unmap()
	if !addr.Is4() {
		return false, false
	}

	rule, ok := m.match(addr)
	if !ok {
		return false, false
	}

	repl, ok := rule.replacementFor(addr)
	if !ok {
		return false, false
	}

	if repl != addr {
		rr.A = repl.AsSlice()
		ipChanged = true
	}

	if rule.hasTTL && rr.Hdr.Ttl > rule.ttl {
		rr.Hdr.Ttl = rule.ttl
		changed = true
	}

	return changed || ipChanged, ipChanged
}

// rewriteAAAA replaces the address in rr according to m.  changed is true if
// the record was modified, and ipChanged is true if its address was replaced.
func (m *answerRewriteMatcher) rewriteAAAA(rr *dns.AAAA) (changed, ipChanged bool) {
	addr, ok := netip.AddrFromSlice(rr.AAAA)
	if !ok {
		return false, false
	}

	addr = addr.Unmap()
	if !addr.Is6() {
		return false, false
	}

	rule, ok := m.match(addr)
	if !ok {
		return false, false
	}

	repl, ok := rule.replacementFor(addr)
	if !ok {
		return false, false
	}

	if repl != addr {
		rr.AAAA = repl.AsSlice()
		ipChanged = true
	}

	if rule.hasTTL && rr.Hdr.Ttl > rule.ttl {
		rr.Hdr.Ttl = rule.ttl
		changed = true
	}

	return changed || ipChanged, ipChanged
}

// ttlCap accumulates the strictest TTL cap of the rules matching a record.
type ttlCap struct {
	// ttl is the current TTL cap.
	ttl uint32

	// ok is true if ttl is set.
	ok bool
}

// add updates c with the TTL cap of rule.
func (c *ttlCap) add(rule *answerRewriteRule) {
	if rule.hasTTL && (!c.ok || rule.ttl < c.ttl) {
		c.ttl = rule.ttl
		c.ok = true
	}
}

// apply applies c to hdr and returns true if the TTL was changed.
func (c *ttlCap) apply(hdr *dns.RR_Header) (changed bool) {
	if c.ok && hdr.Ttl > c.ttl {
		hdr.Ttl = c.ttl

		return true
	}

	return false
}

// replacementForIP returns the original address, its replacement, and the rule
// that matched ip.  is4 defines the expected address family.
func (m *answerRewriteMatcher) replacementForIP(
	ip net.IP,
	is4 bool,
) (addr, repl netip.Addr, rule *answerRewriteRule, ok bool) {
	addr, ok = netip.AddrFromSlice(ip)
	if !ok {
		return netip.Addr{}, netip.Addr{}, nil, false
	}

	addr = addr.Unmap()
	if addr.Is4() != is4 {
		return netip.Addr{}, netip.Addr{}, nil, false
	}

	rule, ok = m.match(addr)
	if !ok {
		return netip.Addr{}, netip.Addr{}, nil, false
	}

	repl, ok = rule.replacementFor(addr)

	return addr, repl, rule, ok
}

// rewriteHint replaces the addresses in hint according to m.  is4 defines the
// expected address family.  capState collects the TTL caps of the matched
// rules.
func (m *answerRewriteMatcher) rewriteHint(
	hint []net.IP,
	is4 bool,
	capState *ttlCap,
) (changed bool) {
	for i, ip := range hint {
		addr, repl, rule, ok := m.replacementForIP(ip, is4)
		if !ok {
			continue
		}

		if repl != addr {
			hint[i] = repl.AsSlice()
			changed = true
		}

		capState.add(rule)
	}

	return changed
}

// rewriteSVCB replaces the IP hints in values according to m.  changed is true
// if the record was modified, and ipChanged is true if any hint was replaced.
func (m *answerRewriteMatcher) rewriteSVCB(
	hdr *dns.RR_Header,
	values []dns.SVCBKeyValue,
) (changed, ipChanged bool) {
	var capState ttlCap

	for _, kv := range values {
		if m.rewriteSVCBValue(kv, &capState) {
			ipChanged = true
		}
	}

	if capState.apply(hdr) {
		changed = true
	}

	return changed || ipChanged, ipChanged
}

// rewriteSVCBValue replaces the IP hints in kv according to m.  capState
// collects the TTL caps of the matched rules.
func (m *answerRewriteMatcher) rewriteSVCBValue(
	kv dns.SVCBKeyValue,
	capState *ttlCap,
) (changed bool) {
	switch h := kv.(type) {
	case *dns.SVCBIPv4Hint:
		return m.rewriteHint(h.Hint, true, capState)
	case *dns.SVCBIPv6Hint:
		return m.rewriteHint(h.Hint, false, capState)
	default:
		return false
	}
}

// cloneAnswerRewrites returns a deep clone of r.
func cloneAnswerRewrites(r AnswerRewrites) (c AnswerRewrites) {
	c.Enabled = r.Enabled
	if r.Rules == nil {
		return c
	}

	c.Rules = make([]AnswerRewriteRule, len(r.Rules))
	for i, rule := range r.Rules {
		c.Rules[i] = AnswerRewriteRule{
			Name: rule.Name,
			From: slices.Clone(rule.From),
			To:   slices.Clone(rule.To),
			TTL:  cloneUint32(rule.TTL),
		}
	}

	return c
}

// cloneUint32 returns a clone of p.
func cloneUint32(p *uint32) (c *uint32) {
	if p == nil {
		return nil
	}

	v := *p

	return &v
}
