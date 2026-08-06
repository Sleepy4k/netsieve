package blocklist

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"netsieve/internal/config"
)

// Loader fetches configured sources and builds a rule set from them.
//
// Fetching runs off the query path: the engine keeps serving the previous
// snapshot until a refresh completes, and a source that fails keeps its last
// good rules rather than disappearing.
type Loader struct {
	client *http.Client
	now    func() time.Time
}

// NewLoader returns a loader using client for https sources. The caller
// supplies the client so the same bootstrap-resolving transport used for the
// DoH endpoint is used here: refreshing a list while system DNS points at the
// loopback listener would otherwise deadlock on its own proxy.
func NewLoader(client *http.Client) *Loader {
	if client == nil {
		client = &http.Client{Timeout: config.BlockFetchTimeout}
	}
	return &Loader{client: client, now: time.Now}
}

// Load reads every source plus the inline allow and deny entries and returns a
// combined rule set. A failing source is reported in the returned stats and does
// not fail the whole load, because losing one list must not disable filtering.
func (loader *Loader) Load(ctx context.Context, sources, allow, deny []string) ([]Rule, Stats) {
	stats := Stats{LoadedAt: loader.now()}
	rules := make([]Rule, 0, 1024)

	for _, source := range sources {
		source = strings.TrimSpace(source)
		if source == "" {
			continue
		}
		status := SourceStatus{Name: source, FetchedAt: loader.now()}
		parsed, parseStats, err := loader.loadSource(ctx, source)
		if err != nil {
			status.Err = err.Error()
			stats.Sources = append(stats.Sources, status)
			continue
		}
		status.Rules = parseStats.Total()
		status.Cosmetic = parseStats.Cosmetic
		status.Skipped = parseStats.Unsupported + parseStats.Invalid
		status.Truncated = parseStats.Truncated

		stats.Cosmetic += parseStats.Cosmetic
		stats.Unsupported += parseStats.Unsupported
		stats.Invalid += parseStats.Invalid
		stats.Truncated = stats.Truncated || parseStats.Truncated
		stats.Sources = append(stats.Sources, status)
		rules = append(rules, parsed...)
	}

	// Inline entries are appended last and allow beats deny in Engine.Replace,
	// so a user's own allowlist always overrides a downloaded list.
	rules = append(rules, inlineRules(deny, ActionDeny)...)
	rules = append(rules, inlineRules(allow, ActionAllow)...)
	return rules, stats
}

// InlineSource is the source name recorded for rules typed by the user.
const InlineSource = "local"

func inlineRules(values []string, action Action) []Rule {
	rules := make([]Rule, 0, len(values))
	for _, value := range values {
		domain, err := normalizeDomain(value)
		if err != nil {
			continue
		}
		rules = append(rules, Rule{
			Domain: domain,
			Action: action,
			Source: InlineSource,
			Text:   value,
		})
	}
	return rules
}

func (loader *Loader) loadSource(ctx context.Context, source string) ([]Rule, ParseStats, error) {
	reader, err := loader.open(ctx, source)
	if err != nil {
		return nil, ParseStats{}, err
	}
	defer reader.Close()
	return Parse(reader, source)
}

func (loader *Loader) open(ctx context.Context, source string) (io.ReadCloser, error) {
	parsed, err := url.Parse(source)
	if err != nil || parsed.Scheme == "" || len(parsed.Scheme) == 1 {
		return openFile(source)
	}
	switch parsed.Scheme {
	case "file":
		path := parsed.Path
		if parsed.Host != "" {
			// file://./relative or file://host/path; treat the host as part of
			// the path so a relative source still resolves.
			path = filepath.Join(parsed.Host, parsed.Path)
		}
		return openFile(path)
	case "http", "https":
		return loader.fetch(ctx, source)
	default:
		return nil, fmt.Errorf("unsupported blocklist scheme %q", parsed.Scheme)
	}
}

func openFile(path string) (io.ReadCloser, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, errors.New("blocklist path is empty")
	}
	file, err := os.Open(filepath.Clean(path))
	if err != nil {
		return nil, fmt.Errorf("open blocklist: %w", err)
	}
	return file, nil
}

func (loader *Loader) fetch(ctx context.Context, source string) (io.ReadCloser, error) {
	fetchCtx, cancel := context.WithTimeout(ctx, config.BlockFetchTimeout)
	request, err := http.NewRequestWithContext(fetchCtx, http.MethodGet, source, nil)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("create blocklist request: %w", err)
	}
	request.Header.Set("Accept", "text/plain")

	response, err := loader.client.Do(request)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("fetch blocklist: %w", err)
	}
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		cancel()
		return nil, fmt.Errorf("blocklist source returned HTTP %s", response.Status)
	}
	return &cancelingBody{ReadCloser: response.Body, cancel: cancel}, nil
}

// cancelingBody releases the request context when the body is closed, so the
// fetch timeout cannot outlive the read.
type cancelingBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (body *cancelingBody) Close() error {
	err := body.ReadCloser.Close()
	body.cancel()
	return err
}
