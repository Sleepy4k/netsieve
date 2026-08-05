package app

import (
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"netsieve/internal/config"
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
	flagVersion         = "version"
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
	showVersion     bool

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
	flags.BoolVar(&result.showVersion, flagVersion, false, "print build version and exit")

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

// applyEnvironmentOptions resolves the listen address, which is deliberately not
// persisted: it is a per-run deployment detail rather than a user preference.
func applyEnvironmentOptions(opts options, lookup func(string) (string, bool)) options {
	if opts.isSet(flagListen) {
		return opts
	}
	opts.listenAddr = config.DefaultListenAddr
	if lookup == nil {
		return opts
	}
	if value, configured := lookup(config.EnvListenAddr); configured {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			opts.listenAddr = trimmed
		}
	}
	return opts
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
