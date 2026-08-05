package blocklist

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestParseRecognizesEveryListFormat(t *testing.T) {
	source := strings.NewReader(`
# hosts format
0.0.0.0 ads.example.com tracker.example.com
127.0.0.1 localhost
192.168.1.10 printer.lan

! adblock format
||banner.example.net^
||metrics.example.net^$third-party
@@||cdn.example.net^

; plain format
analytics.example.org
*.wildcard.example.org

example.com##.ad-banner
##.global-banner
/ads/banner.gif
`)
	rules, stats, err := Parse(source, "test")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	got := map[string]Action{}
	for _, rule := range rules {
		got[rule.Domain] = rule.Action
	}
	wantDeny := []string{
		"ads.example.com", "tracker.example.com",
		"banner.example.net", "analytics.example.org", "wildcard.example.org",
	}
	for _, domain := range wantDeny {
		if action, found := got[domain]; !found || action != ActionDeny {
			t.Fatalf("%s: found=%v action=%v, want a deny rule", domain, found, action)
		}
	}
	if action, found := got["cdn.example.net"]; !found || action != ActionAllow {
		t.Fatalf("cdn.example.net: found=%v action=%v, want an allow rule", found, action)
	}

	// A real host mapping is not a block entry, and localhost must never be
	// blocked or local name resolution breaks.
	if _, found := got["printer.lan"]; found {
		t.Fatal("a hosts entry pointing at a real address became a block rule")
	}
	if _, found := got["localhost"]; found {
		t.Fatal("localhost was turned into a block rule")
	}
	// A request-scoped option cannot be evaluated from a DNS question.
	if _, found := got["metrics.example.net"]; found {
		t.Fatal("a $third-party rule was applied unconditionally")
	}

	if stats.Cosmetic != 2 {
		t.Fatalf("cosmetic = %d, want the two element-hiding rules counted", stats.Cosmetic)
	}
	if stats.Unsupported < 2 {
		t.Fatalf("unsupported = %d, want the path and option rules counted", stats.Unsupported)
	}
}

func TestEngineMatchesSubdomainsAndPrefersTheMostSpecificRule(t *testing.T) {
	engine := New()
	engine.SetEnabled(true)
	engine.Replace([]Rule{
		{Domain: "example.com", Action: ActionDeny, Source: "list"},
		{Domain: "cdn.example.com", Action: ActionAllow, Source: "local"},
		{Domain: "ads.cdn.example.com", Action: ActionDeny, Source: "local"},
	}, Stats{})

	cases := map[string]bool{
		"example.com":              true,
		"www.example.com":          true,
		"deep.www.example.com":     true,
		"cdn.example.com":          false,
		"images.cdn.example.com":   false,
		"ads.cdn.example.com":      true,
		"more.ads.cdn.example.com": true,
		"example.com.evil.test":    false,
		"notexample.com":           false,
		"":                         false,
	}
	for name, want := range cases {
		if got := engine.Match(name); got.Blocked != want {
			t.Fatalf("Match(%q).Blocked = %v, want %v", name, got.Blocked, want)
		}
	}
	if decision := engine.Match("WWW.EXAMPLE.COM."); !decision.Blocked || decision.Rule != "example.com" {
		t.Fatalf("case and trailing dot not normalized: %+v", decision)
	}
}

func TestEngineDisabledMatchesNothing(t *testing.T) {
	engine := New()
	engine.Replace([]Rule{{Domain: "ads.example.com", Action: ActionDeny}}, Stats{})
	if engine.Match("ads.example.com").Blocked {
		t.Fatal("a disabled engine blocked a query")
	}
	engine.SetEnabled(true)
	if !engine.Match("ads.example.com").Blocked {
		t.Fatal("an enabled engine did not block a listed domain")
	}
}

// An allowlist entry must survive a downloaded list that denies the same name,
// regardless of the order the rules arrive in.
func TestEngineAllowRuleWinsOverDenyForTheSameDomain(t *testing.T) {
	engine := New()
	engine.SetEnabled(true)
	for _, rules := range [][]Rule{
		{{Domain: "example.com", Action: ActionAllow}, {Domain: "example.com", Action: ActionDeny}},
		{{Domain: "example.com", Action: ActionDeny}, {Domain: "example.com", Action: ActionAllow}},
	} {
		engine.Replace(rules, Stats{})
		if engine.Match("example.com").Blocked {
			t.Fatalf("deny won over allow for rules %+v", rules)
		}
	}
}

// Replace swaps an immutable snapshot, so lookups never observe a half-loaded
// list and never block on a refresh.
func TestEngineReplaceIsSafeDuringConcurrentLookups(t *testing.T) {
	engine := New()
	engine.SetEnabled(true)
	engine.Replace([]Rule{{Domain: "ads.example.com", Action: ActionDeny}}, Stats{})

	var group sync.WaitGroup
	stop := make(chan struct{})
	for range 4 {
		group.Add(1)
		go func() {
			defer group.Done()
			for {
				select {
				case <-stop:
					return
				default:
					engine.Match("deep.ads.example.com")
					engine.Match("unlisted.example.org")
				}
			}
		}()
	}
	for round := range 200 {
		rules := []Rule{{Domain: "ads.example.com", Action: ActionDeny}}
		if round%2 == 0 {
			rules = append(rules, Rule{Domain: "extra.example.net", Action: ActionDeny})
		}
		engine.Replace(rules, Stats{})
	}
	close(stop)
	group.Wait()

	if !engine.Match("ads.example.com").Blocked {
		t.Fatal("rules were lost across concurrent replacement")
	}
}

func TestModeParsing(t *testing.T) {
	for value, want := range map[string]Mode{
		"":         DefaultMode,
		"nxdomain": ModeNXDomain,
		"ZeroIP":   ModeZeroIP,
		" refused": ModeRefused,
	} {
		got, err := ParseMode(value)
		if err != nil || got != want {
			t.Fatalf("ParseMode(%q) = %v, %v; want %v", value, got, err, want)
		}
	}
	if _, err := ParseMode("drop"); err == nil {
		t.Fatal("ParseMode accepted an unknown mode")
	}
}

func TestLoaderCombinesFileAndHTTPSourcesWithInlineRules(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "hosts.txt")
	if err := os.WriteFile(path, []byte("0.0.0.0 file.example.com\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = writer.Write([]byte("||remote.example.com^\nexample.com##.ad\n"))
	}))
	defer server.Close()

	loader := NewLoader(server.Client())
	rules, stats := loader.Load(context.Background(),
		[]string{path, server.URL}, []string{"safe.example.com"}, []string{"typed.example.com"})

	engine := New()
	engine.SetEnabled(true)
	engine.Replace(rules, stats)

	for _, domain := range []string{"file.example.com", "remote.example.com", "typed.example.com"} {
		if !engine.Match(domain).Blocked {
			t.Fatalf("%s was not blocked", domain)
		}
	}
	if engine.Match("safe.example.com").Blocked {
		t.Fatal("an inline allow rule was not honoured")
	}
	if got := engine.Stats().Cosmetic; got != 1 {
		t.Fatalf("cosmetic = %d, want the skipped element rule reported", got)
	}
	if len(engine.Stats().Sources) != 2 {
		t.Fatalf("sources = %+v, want one status per source", engine.Stats().Sources)
	}
}

// Losing one source must not disable filtering: the rest of the rules still
// load and the failure is reported rather than swallowed.
func TestLoaderReportsFailingSourceWithoutDroppingTheRest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		http.Error(writer, "gone", http.StatusNotFound)
	}))
	defer server.Close()

	directory := t.TempDir()
	path := filepath.Join(directory, "good.txt")
	if err := os.WriteFile(path, []byte("good.example.com\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	loader := NewLoader(server.Client())
	rules, stats := loader.Load(context.Background(), []string{server.URL, path}, nil, nil)
	if len(rules) != 1 {
		t.Fatalf("rules = %+v, want the working source to still load", rules)
	}
	var failures int
	for _, source := range stats.Sources {
		if source.Err != "" {
			failures++
		}
	}
	if failures != 1 {
		t.Fatalf("sources = %+v, want exactly one reported failure", stats.Sources)
	}
}

func TestNormalizeDomainRejectsMalformedInput(t *testing.T) {
	for _, value := range []string{"", ".", "..", "exa mple.com", "a..b", strings.Repeat("x", 64) + ".com"} {
		if _, err := normalizeDomain(value); err == nil {
			t.Fatalf("normalizeDomain(%q) accepted malformed input", value)
		}
	}
	for value, want := range map[string]string{
		"Example.COM.":    "example.com",
		"*.example.com":   "example.com",
		" ads.example. ":  "ads.example",
		"under_score.dev": "under_score.dev",
	} {
		got, err := normalizeDomain(value)
		if err != nil || got != want {
			t.Fatalf("normalizeDomain(%q) = %q, %v; want %q", value, got, err, want)
		}
	}
}
