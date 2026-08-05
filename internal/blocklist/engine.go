package blocklist

import (
	"sort"
	"strings"
	"sync/atomic"
	"time"
)

// Decision is the outcome of consulting the engine for one name.
type Decision struct {
	Blocked bool
	// Rule is the matching rule's domain, shown in the query log so a
	// surprising block can be traced to the entry that caused it.
	Rule   string
	Source string
}

// Stats summarizes the loaded rule set for the /status report.
type Stats struct {
	Enabled     bool
	Mode        Mode
	Deny        int
	Allow       int
	Cosmetic    int
	Unsupported int
	Invalid     int
	Truncated   bool
	Sources     []SourceStatus
	LoadedAt    time.Time
}

// SourceStatus is one source's contribution and health.
type SourceStatus struct {
	Name      string
	Rules     int
	Cosmetic  int
	Skipped   int
	Truncated bool
	FetchedAt time.Time
	Err       string
}

// ruleSet is an immutable snapshot. Refreshes build a new one and swap it in,
// so lookups never block on a download and never observe a half-loaded list.
type ruleSet struct {
	entries map[string]Rule
	stats   Stats
}

var emptyRuleSet = &ruleSet{entries: map[string]Rule{}}

// Engine matches domains against the loaded rules. It is safe for concurrent
// use: lookups read an immutable snapshot through an atomic pointer.
type Engine struct {
	current atomic.Pointer[ruleSet]
	mode    atomic.Pointer[Mode]
	enabled atomic.Bool
}

// New returns an engine with no rules loaded and filtering disabled.
func New() *Engine {
	engine := &Engine{}
	engine.current.Store(emptyRuleSet)
	mode := DefaultMode
	engine.mode.Store(&mode)
	return engine
}

// SetEnabled turns filtering on or off without discarding the loaded rules.
func (engine *Engine) SetEnabled(enabled bool) { engine.enabled.Store(enabled) }

// Enabled reports whether filtering is active.
func (engine *Engine) Enabled() bool { return engine.enabled.Load() }

// SetMode selects the answer returned for blocked names.
func (engine *Engine) SetMode(mode Mode) {
	if mode == "" {
		mode = DefaultMode
	}
	engine.mode.Store(&mode)
}

// Mode returns the configured block mode.
func (engine *Engine) Mode() Mode {
	if mode := engine.mode.Load(); mode != nil {
		return *mode
	}
	return DefaultMode
}

// Match reports whether name should be blocked.
//
// Rules match a domain and all of its subdomains. Parents are checked from most
// specific to least and the first rule found wins, so an allow rule on
// cdn.example.com carves an exception out of a deny on example.com while a deny
// on ads.example.com still applies under an allow on example.com.
func (engine *Engine) Match(name string) Decision {
	if !engine.enabled.Load() {
		return Decision{}
	}
	set := engine.current.Load()
	if set == nil || len(set.entries) == 0 {
		return Decision{}
	}
	domain := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(name), "."))
	if domain == "" || domain == "." {
		return Decision{}
	}
	for _, candidate := range parentDomains(domain) {
		rule, found := set.entries[candidate]
		if !found {
			continue
		}
		if rule.Action == ActionAllow {
			return Decision{}
		}
		return Decision{Blocked: true, Rule: rule.Domain, Source: rule.Source}
	}
	return Decision{}
}

// Replace atomically installs a new rule set. In-flight lookups continue
// against the previous snapshot and the next lookup sees the new one.
func (engine *Engine) Replace(rules []Rule, stats Stats) {
	entries := make(map[string]Rule, len(rules))
	for _, rule := range rules {
		existing, found := entries[rule.Domain]
		// An allow rule for the same domain wins over a deny, so an allowlist
		// entry cannot be undone by list ordering.
		if found && existing.Action == ActionAllow {
			continue
		}
		entries[rule.Domain] = rule
	}
	stats.Deny, stats.Allow = 0, 0
	for _, rule := range entries {
		if rule.Action == ActionAllow {
			stats.Allow++
			continue
		}
		stats.Deny++
	}
	stats.Mode = engine.Mode()
	stats.Enabled = engine.Enabled()
	sort.Slice(stats.Sources, func(left, right int) bool {
		return stats.Sources[left].Name < stats.Sources[right].Name
	})
	engine.current.Store(&ruleSet{entries: entries, stats: stats})
}

// Stats returns the loaded rule set's summary.
func (engine *Engine) Stats() Stats {
	set := engine.current.Load()
	if set == nil {
		return Stats{Enabled: engine.Enabled(), Mode: engine.Mode()}
	}
	stats := set.stats
	stats.Enabled = engine.Enabled()
	stats.Mode = engine.Mode()
	stats.Sources = append([]SourceStatus(nil), stats.Sources...)
	return stats
}

// Rules returns a copy of the loaded rules, used to rebuild the set when an
// interactive /block or /allow adds an entry.
func (engine *Engine) Rules() []Rule {
	set := engine.current.Load()
	if set == nil {
		return nil
	}
	rules := make([]Rule, 0, len(set.entries))
	for _, rule := range set.entries {
		rules = append(rules, rule)
	}
	return rules
}
