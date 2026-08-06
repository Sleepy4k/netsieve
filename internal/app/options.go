package app

import (
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"netsieve/internal/config"
	"netsieve/internal/dns"
	"netsieve/internal/storage"
)

// Flag names are referenced both when registering flags and when recording
// which of them the operator supplied explicitly, so they live in one place.
const (
	flagDoH             = "doh"
	flagLatencyInterval = "latency-interval"
	flagLatencyDomain   = "latency-domain"
	flagHealthDomain    = "health-domain"
	flagLatencyPath     = "latency-path"
	flagSettings        = "settings"
	flagListen          = "listen"
	flagBootstrap       = "bootstrap-dns"
	flagVersion         = "version"
	flagTray            = "tray"
)

// options holds command-line input. explicit records the flags the operator
// actually supplied so defaults never outrank saved settings or the
// environment; only explicit flags do.
type options struct {
	dohURL          string
	latencyInterval time.Duration
	latencyDomain   string
	latencyPath     string
	settingsPath    string
	listenAddr      string
	bootstrapDNS    string
	showVersion     bool
	tray            bool

	explicit map[string]bool
}

func (o options) isSet(name string) bool { return o.explicit[name] }

func parseOptions(args []string, stderr io.Writer) (options, error) {
	defaults := storage.Default()
	result := options{
		dohURL:          defaults.DoHURL,
		latencyInterval: defaults.LatencyInterval,
		latencyDomain:   defaults.LatencyCheckDomain,
		latencyPath:     defaults.LatencyCheckPath,
		listenAddr:      config.DefaultListenAddr,
		explicit:        map[string]bool{},
	}

	flags := flag.NewFlagSet("netsieve", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&result.dohURL, flagDoH, result.dohURL, "RFC 8484 DNS-over-HTTPS endpoint")
	flags.DurationVar(&result.latencyInterval, flagLatencyInterval, result.latencyInterval, "endpoint health interval; 0 disables scheduled checks")
	flags.StringVar(&result.latencyDomain, flagLatencyDomain, result.latencyDomain, "host used by endpoint latency checks")
	flags.StringVar(&result.latencyDomain, flagHealthDomain, result.latencyDomain, "deprecated alias for -latency-domain")
	flags.StringVar(&result.latencyPath, flagLatencyPath, result.latencyPath, "HTTP API path used by endpoint latency checks")
	flags.StringVar(&result.settingsPath, flagSettings, "", "settings JSON path (default: platform user configuration)")
	flags.StringVar(&result.listenAddr, flagListen, result.listenAddr, "comma-separated local DNS listen addresses")
	flags.StringVar(&result.bootstrapDNS, flagBootstrap, "", "comma-separated plain-UDP resolvers used to reach the DoH endpoint")
	flags.BoolVar(&result.showVersion, flagVersion, false, "print build version and exit")
	flags.BoolVar(&result.tray, flagTray, false, "minimize to system tray on startup (Windows only)")

	if err := flags.Parse(args); err != nil {
		return options{}, err
	}
	if flags.NArg() != 0 {
		return options{}, fmt.Errorf("unexpected arguments: %s", strings.Join(flags.Args(), " "))
	}
	flags.Visit(func(supplied *flag.Flag) {
		name := supplied.Name
		if name == flagHealthDomain {
			name = flagLatencyDomain
		}
		result.explicit[name] = true
	})
	return result, nil
}

// resolveSettings layers saved settings, the environment, and explicit flags in
// increasing order of precedence, then validates the result.
func resolveSettings(
	opts options,
	lookup func(string) (string, bool),
) (storage.Settings, *storage.Store, error) {
	store, err := settingsStore(opts, lookup)
	if err != nil {
		return storage.Settings{}, nil, err
	}
	resolved, err := store.Load()
	if err != nil {
		return storage.Settings{}, nil, err
	}
	resolved, err = storage.ApplyEnvironmentWithLookup(resolved, lookup)
	if err != nil {
		return storage.Settings{}, nil, err
	}

	if opts.isSet(flagDoH) {
		resolved.DoHURL = opts.dohURL
	}
	if opts.isSet(flagLatencyInterval) {
		resolved.LatencyInterval = opts.latencyInterval
	}
	if opts.isSet(flagLatencyDomain) {
		resolved.HealthCheckDomain = opts.latencyDomain
		resolved.LatencyCheckDomain = opts.latencyDomain
	}
	if opts.isSet(flagLatencyPath) {
		resolved.LatencyCheckPath = opts.latencyPath
	}

	resolved = resolved.Normalized()
	if err := resolved.Validate(); err != nil {
		return storage.Settings{}, nil, fmt.Errorf("command configuration: %w", err)
	}
	return resolved, store, nil
}

func settingsStore(opts options, lookup func(string) (string, bool)) (*storage.Store, error) {
	if opts.isSet(flagSettings) {
		return storage.NewStore(opts.settingsPath), nil
	}
	return storage.DefaultStoreWithLookup(lookup)
}

// applyEnvironmentOptions resolves the listen address and bootstrap resolvers,
// which are deliberately not persisted: they are per-run deployment details
// rather than user preferences.
func applyEnvironmentOptions(opts options, lookup func(string) (string, bool)) options {
	if lookup == nil {
		lookup = func(string) (string, bool) { return "", false }
	}
	if !opts.isSet(flagListen) {
		opts.listenAddr = config.DefaultListenAddr
		if value, configured := lookup(config.EnvListenAddr); configured {
			if trimmed := strings.TrimSpace(value); trimmed != "" {
				opts.listenAddr = trimmed
			}
		}
	}
	if !opts.isSet(flagBootstrap) {
		opts.bootstrapDNS = ""
		if value, configured := lookup(config.EnvBootstrapDNS); configured {
			opts.bootstrapDNS = strings.TrimSpace(value)
		}
	}
	return opts
}

// bootstrapServers returns the configured plain-UDP resolvers, or nil to select
// the built-in defaults.
func (o options) bootstrapServers() []string {
	if strings.TrimSpace(o.bootstrapDNS) == "" {
		return nil
	}
	return dns.ParseServerList(o.bootstrapDNS)
}

// layeredEnvironment reads from the process environment first and falls back to
// dotenv values, so a real environment variable always wins over a .env file.
func layeredEnvironment(
	primary func(string) (string, bool),
	fallback map[string]string,
) func(string) (string, bool) {
	return func(key string) (string, bool) {
		if primary != nil {
			if value, ok := primary(key); ok {
				return value, true
			}
		}
		value, ok := fallback[key]
		return value, ok
	}
}
