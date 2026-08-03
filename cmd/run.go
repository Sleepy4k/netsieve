// Package cmd contains Netsieve's outer application bootstrap.
package cmd

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"netsieve/internal/config"
	"netsieve/internal/proxy"
	"netsieve/internal/storage"
	"netsieve/internal/ui"
	"netsieve/pkg/version"

	tea "github.com/charmbracelet/bubbletea"
)

type options struct {
	dohURL          string
	latencyInterval time.Duration
	latencyDomain   string
	latencyPath     string
	settingsPath    string
	listenAddr      string
	showVersion     bool

	dohSet      bool
	latencySet  bool
	healthSet   bool
	pathSet     bool
	settingsSet bool
	listenSet   bool
}

// Run parses arguments, loads configuration, and runs the terminal UI.
func Run(args []string, stdout, stderr io.Writer) (runErr error) {
	if stdout == nil {
		stdout = os.Stdout
	}
	if stderr == nil {
		stderr = os.Stderr
	}
	options, err := parseOptions(args, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if options.showVersion {
		_, err := fmt.Fprintln(stdout, version.String())
		return err
	}

	dotEnv, err := config.ReadDotEnv()
	if err != nil {
		return err
	}
	lookupEnvironment := layeredEnvironment(os.LookupEnv, dotEnv)
	recoveryCtx, recoveryCancel := context.WithTimeout(context.Background(), config.ShutdownTimeout)
	err = proxy.RecoverPending(recoveryCtx)
	recoveryCancel()
	if err != nil {
		return fmt.Errorf("recover previous network configuration: %w", err)
	}
	options = applyEnvironmentOptionsWithLookup(options, lookupEnvironment)
	resolved, store, err := resolveSettingsWithLookup(options, lookupEnvironment)
	if err != nil {
		return err
	}
	controller, err := proxy.New(proxy.Config{
		Settings:   resolved,
		Store:      store,
		ListenAddr: options.listenAddr,
	})
	if err != nil {
		return err
	}
	signals := make(chan os.Signal, 2)
	signalDone := make(chan struct{})
	signalsClosed := false
	signalListenerStarted := false
	// Keep restoration armed for normal returns, terminal errors, and panics.
	// The UI also invokes Shutdown for explicit commands; Controller.Shutdown is
	// idempotent, so this final guard closes every other exit path.
	defer func() {
		signal.Stop(signals)
		if !signalsClosed {
			close(signals)
			if signalListenerStarted {
				<-signalDone
			}
			signalsClosed = true
		}
		cleanupCtx, cancel := context.WithTimeout(context.Background(), config.ShutdownTimeout)
		cleanupErr := controller.Shutdown(cleanupCtx)
		cancel()
		if cleanupErr != nil {
			runErr = errors.Join(runErr, cleanupErr)
		}
	}()

	model := ui.NewModel(controller)
	program := tea.NewProgram(
		model,
		tea.WithAltScreen(),
		tea.WithoutSignalHandler(),
		tea.WithInput(os.Stdin),
		tea.WithOutput(stdout),
	)

	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	go func() {
		defer close(signalDone)
		for processSignal := range signals {
			switch processSignal {
			case syscall.SIGTERM:
				program.Send(ui.TerminateMsg{})
			default:
				program.Send(ui.InterruptMsg{})
			}
		}
	}()
	signalListenerStarted = true

	_, runErr = program.Run()
	signal.Stop(signals)
	close(signals)
	<-signalDone
	signalsClosed = true
	return runErr
}

func parseOptions(args []string, stderr io.Writer) (options, error) {
	defaults := storage.Default()
	result := options{
		dohURL:          defaults.DoHURL,
		latencyInterval: defaults.LatencyInterval,
		latencyDomain:   defaults.LatencyCheckDomain,
		latencyPath:     defaults.LatencyCheckPath,
		listenAddr:      config.DefaultListenAddr,
	}
	flags := flag.NewFlagSet("netsieve", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&result.dohURL, "doh", result.dohURL, "RFC 8484 DNS-over-HTTPS endpoint")
	flags.DurationVar(&result.latencyInterval, "latency-interval", result.latencyInterval, "endpoint health interval; 0 disables scheduled checks")
	flags.StringVar(&result.latencyDomain, "latency-domain", result.latencyDomain, "host used by endpoint latency checks")
	flags.StringVar(&result.latencyDomain, "health-domain", result.latencyDomain, "deprecated alias for -latency-domain")
	flags.StringVar(&result.latencyPath, "latency-path", result.latencyPath, "HTTP API path used by endpoint latency checks")
	flags.StringVar(&result.settingsPath, "settings", "", "settings JSON path (default: platform user configuration)")
	flags.StringVar(&result.listenAddr, "listen", result.listenAddr, "local UDP DNS listen address")
	flags.BoolVar(&result.showVersion, "version", false, "print build version and exit")
	if err := flags.Parse(args); err != nil {
		return options{}, err
	}
	if flags.NArg() != 0 {
		return options{}, fmt.Errorf("unexpected arguments: %s", strings.Join(flags.Args(), " "))
	}
	flags.Visit(func(flagValue *flag.Flag) {
		switch flagValue.Name {
		case "doh":
			result.dohSet = true
		case "latency-interval":
			result.latencySet = true
		case "health-domain", "latency-domain":
			result.healthSet = true
		case "latency-path":
			result.pathSet = true
		case "settings":
			result.settingsSet = true
		case "listen":
			result.listenSet = true
		}
	})
	return result, nil
}

func resolveSettings(options options) (storage.Settings, *storage.Store, error) {
	return resolveSettingsWithLookup(options, os.LookupEnv)
}

func resolveSettingsWithLookup(
	options options,
	lookup func(string) (string, bool),
) (storage.Settings, *storage.Store, error) {
	var store *storage.Store
	var err error
	if options.settingsSet {
		store = storage.NewStore(options.settingsPath)
	} else {
		store, err = storage.DefaultStoreWithLookup(lookup)
		if err != nil {
			return storage.Settings{}, nil, err
		}
	}

	resolved, err := store.Load()
	if err != nil {
		return storage.Settings{}, nil, err
	}
	resolved, err = storage.ApplyEnvironmentWithLookup(resolved, lookup)
	if err != nil {
		return storage.Settings{}, nil, err
	}
	if options.dohSet {
		resolved.DoHURL = options.dohURL
	}
	if options.latencySet {
		resolved.LatencyInterval = options.latencyInterval
	}
	if options.healthSet {
		resolved.HealthCheckDomain = options.latencyDomain
		resolved.LatencyCheckDomain = options.latencyDomain
	}
	if options.pathSet {
		resolved.LatencyCheckPath = options.latencyPath
	}
	resolved = resolved.Normalized()
	if err := resolved.Validate(); err != nil {
		return storage.Settings{}, nil, fmt.Errorf("command configuration: %w", err)
	}
	return resolved, store, nil
}

func applyEnvironmentOptions(options options) options {
	return applyEnvironmentOptionsWithLookup(options, os.LookupEnv)
}

func applyEnvironmentOptionsWithLookup(
	options options,
	lookup func(string) (string, bool),
) options {
	if options.listenSet {
		return options
	}
	if lookup == nil {
		lookup = func(string) (string, bool) { return "", false }
	}
	value, configured := lookup(config.EnvListenAddr)
	if configured {
		options.listenAddr = strings.TrimSpace(value)
	} else {
		options.listenAddr = config.DefaultListenAddr
	}
	if options.listenAddr == "" {
		options.listenAddr = config.DefaultListenAddr
	}
	return options
}

func layeredEnvironment(
	primary func(string) (string, bool),
	fallback map[string]string,
) func(string) (string, bool) {
	if primary == nil {
		primary = func(string) (string, bool) { return "", false }
	}
	return func(key string) (string, bool) {
		if value, ok := primary(key); ok {
			return value, true
		}
		value, ok := fallback[key]
		return value, ok
	}
}
