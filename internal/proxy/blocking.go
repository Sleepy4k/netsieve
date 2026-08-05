package proxy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"netsieve/internal/blocklist"
	"netsieve/internal/config"
	"netsieve/internal/dns"
	"netsieve/internal/storage"
)

// startBlocklistRefresher loads the configured rules once at startup and then
// on the configured interval. Loading runs off the query path: the engine keeps
// serving its previous snapshot until a refresh finishes, so a slow or
// unreachable source never stalls DNS.
func (controller *Controller) startBlocklistRefresher() {
	ctx, cancel := context.WithCancel(context.Background())
	controller.mu.Lock()
	controller.blocklistCancel = cancel
	controller.blocklistWake = make(chan struct{}, 1)
	wake := controller.blocklistWake
	controller.mu.Unlock()

	controller.blocklistWG.Add(1)
	go func() {
		defer controller.blocklistWG.Done()
		controller.refreshBlocklist(ctx)

		timer := time.NewTimer(controller.blocklistInterval())
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-wake:
			case <-timer.C:
			}
			if ctx.Err() != nil {
				return
			}
			controller.refreshBlocklist(ctx)
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(controller.blocklistInterval())
		}
	}()
}

func (controller *Controller) stopBlocklistRefresher() {
	controller.mu.Lock()
	cancel := controller.blocklistCancel
	controller.blocklistCancel = nil
	controller.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	controller.blocklistWG.Wait()
}

// blocklistInterval returns the refresh cadence. A configured zero means manual
// refresh only, which is expressed as a very long timer rather than a nil
// channel so the loop keeps one shape.
func (controller *Controller) blocklistInterval() time.Duration {
	controller.mu.RLock()
	interval := controller.settings.Blocking.RefreshInterval
	controller.mu.RUnlock()
	if interval <= 0 {
		return maximumBlocklistInterval
	}
	return interval
}

const maximumBlocklistInterval = 30 * 24 * time.Hour

// RefreshBlocklist asks the refresher to reload now and returns immediately.
// The reload is asynchronous so an interactive command never blocks the UI on a
// download.
func (controller *Controller) RefreshBlocklist() {
	controller.mu.RLock()
	wake := controller.blocklistWake
	controller.mu.RUnlock()
	if wake == nil {
		return
	}
	select {
	case wake <- struct{}{}:
	default:
		// A refresh is already queued.
	}
}

func (controller *Controller) refreshBlocklist(ctx context.Context) {
	controller.mu.RLock()
	blocking := controller.settings.Blocking
	controller.mu.RUnlock()

	controller.filter.SetEnabled(blocking.Enabled)
	controller.filter.SetMode(blocking.Mode)

	loader := blocklist.NewLoader(controller.blocklistClient())
	rules, stats := loader.Load(ctx, blocking.Sources, blocking.Allow, blocking.Deny)
	if ctx.Err() != nil {
		return
	}
	controller.filter.Replace(rules, stats)

	for _, source := range stats.Sources {
		if source.Err != "" {
			controller.emitError(fmt.Errorf("blocklist source %s: %s", source.Name, source.Err))
			continue
		}
		if source.Truncated {
			controller.emitError(fmt.Errorf(
				"blocklist source %s was truncated at %d rules or %d bytes; the rest was not loaded",
				source.Name, config.MaxBlockSourceRules, config.MaxBlockSourceBytes))
		}
	}
}

// blocklistClient builds an HTTP client that resolves through the bootstrap
// servers. Refreshing a list while system DNS points at NetSieve's own listener
// would otherwise have to resolve the list's host through the proxy it is about
// to reconfigure.
func (controller *Controller) blocklistClient() *http.Client {
	controller.mu.RLock()
	bootstrap := controller.bootstrapServers
	controller.mu.RUnlock()

	transport, ok := http.DefaultTransport.(*http.Transport)
	if !ok || transport == nil {
		return &http.Client{Timeout: config.BlockFetchTimeout}
	}
	clone := transport.Clone()
	if resolver := dns.NewBootstrapResolver(bootstrap); resolver != nil {
		dialer := &net.Dialer{Timeout: config.DefaultTimeout, Resolver: resolver}
		clone.DialContext = dialer.DialContext
	}
	return &http.Client{Transport: clone, Timeout: config.BlockFetchTimeout}
}

// BlockingStats reports the loaded rule set for the status report.
func (controller *Controller) BlockingStats() blocklist.Stats {
	return controller.filter.Stats()
}

// Block adds a deny rule, persists it, and applies it immediately. The rule
// covers the domain and all of its subdomains.
func (controller *Controller) Block(ctx context.Context, domain string) error {
	return controller.addRule(ctx, domain, false)
}

// Allow adds an allow rule that exempts a domain and its subdomains from every
// deny rule, including entries from downloaded lists.
func (controller *Controller) Allow(ctx context.Context, domain string) error {
	return controller.addRule(ctx, domain, true)
}

func (controller *Controller) addRule(ctx context.Context, domain string, allow bool) error {
	domain = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(domain), "."))
	if domain == "" {
		return errors.New("a domain is required")
	}

	controller.mu.RLock()
	next := controller.settings
	controller.mu.RUnlock()

	// A domain is only ever on one list, so adding it to one removes it from
	// the other. Otherwise a /allow after a /block would silently do nothing.
	next.Blocking.Allow = removeRule(next.Blocking.Allow, domain)
	next.Blocking.Deny = removeRule(next.Blocking.Deny, domain)
	if allow {
		next.Blocking.Allow = append(next.Blocking.Allow, domain)
	} else {
		next.Blocking.Deny = append(next.Blocking.Deny, domain)
	}

	if err := controller.ApplySettings(ctx, next); err != nil {
		return err
	}
	controller.RefreshBlocklist()
	return nil
}

func removeRule(rules []string, domain string) []string {
	return slices.DeleteFunc(slices.Clone(rules), func(value string) bool {
		return strings.EqualFold(strings.TrimSuffix(strings.TrimSpace(value), "."), domain)
	})
}

// blockingChanged reports whether new settings require the rule set to be
// rebuilt. Everything under Blocking does, because the engine holds a snapshot.
func blockingChanged(previous, next storage.Blocking) bool {
	return previous.Enabled != next.Enabled ||
		previous.Mode != next.Mode ||
		previous.RefreshInterval != next.RefreshInterval ||
		!slices.Equal(previous.Sources, next.Sources) ||
		!slices.Equal(previous.Allow, next.Allow) ||
		!slices.Equal(previous.Deny, next.Deny)
}
