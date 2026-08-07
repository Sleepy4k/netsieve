// Package app contains NetSieve's outer application bootstrap: flag parsing,
// configuration layering, signal handling, and the Bubble Tea program lifecycle.
// It owns no domain logic of its own.
package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"netsieve/internal/config"
	"netsieve/internal/proxy"
	"netsieve/internal/storage"
	"netsieve/internal/tray"
	"netsieve/internal/ui"
	"netsieve/pkg/version"

	tea "github.com/charmbracelet/bubbletea"
)

// Run parses arguments, loads configuration, and runs the terminal UI. It
// always leaves system DNS in its original state, including on panic.
func Run(args []string, stdout, stderr io.Writer) (runErr error) {
	if stdout == nil {
		stdout = os.Stdout
	}
	if stderr == nil {
		stderr = os.Stderr
	}

	opts, err := parseOptions(args, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if opts.showVersion {
		_, err := fmt.Fprintln(stdout, version.String())
		return err
	}

	// Capture signals before anything slow happens, so an interrupt during
	// startup reaches the safe-shutdown path instead of killing the process.
	relay := startSignalRelay()
	defer relay.Stop()

	// Show the startup launcher only when the user didn't explicitly set
	// --listen or --tray, so flags still override the prompt.
	if !opts.isSet(flagListen) && !opts.isSet(flagTray) {
		listenAddr, useTray, ok := runLauncher(stdout)
		if !ok {
			return nil
		}
		opts.listenAddr = listenAddr
		opts.tray = useTray
		opts.explicit[flagListen] = true
	}

	controller, err := newController(opts)
	if err != nil {
		return err
	}

	queryLogger, err := storage.NewQueryLogger()
	if err != nil {
		return fmt.Errorf("open query log: %w", err)
	}
	defer queryLogger.Close()

	statusLogger, err := storage.NewStatusLogger()
	if err != nil {
		return fmt.Errorf("open status log: %w", err)
	}
	defer statusLogger.Close()

	// Keep restoration armed for normal returns, terminal errors, and panics.
	// The UI also invokes Shutdown for explicit commands; Controller.Shutdown is
	// idempotent, so this final guard closes every other exit path.
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), config.ShutdownTimeout)
		defer cancel()
		if cleanupErr := controller.Shutdown(cleanupCtx); cleanupErr != nil {
			runErr = errors.Join(runErr, cleanupErr)
		}
	}()

	initialStatus := "Ready. Type / to open the command input."
	if opts.tray && tray.Supported() {
		initialStatus = "Ready. Minimize the window to hide to the system tray."
	}

	program := tea.NewProgram(
		ui.NewModel(controller, queryLogger, statusLogger, initialStatus),
		tea.WithAltScreen(),
		tea.WithoutSignalHandler(),
		tea.WithInput(os.Stdin),
		tea.WithOutput(stdout),
	)
	relay.Attach(program)

	if opts.tray && tray.Supported() {
		tray.Run(
			func(hide, show func()) {},
			tray.Actions{
				Connect:    func() { program.Send(ui.TrayConnectMsg{}) },
				Disconnect: func() { program.Send(ui.TrayDisconnectMsg{}) },
				Quit:       func() { program.Send(ui.TrayQuitMsg{}) },
			},
		)
	}

	_, runErr = program.Run()
	relay.Stop()
	tray.Quit()
	return runErr
}

// newController resolves configuration and builds the proxy controller. Any
// interrupted system-DNS transaction from a previous process is restored first,
// so NetSieve never starts on top of a half-applied redirect.
func newController(opts options) (*proxy.Controller, error) {
	dotEnv, err := config.ReadDotEnv()
	if err != nil {
		return nil, err
	}
	lookup := layeredEnvironment(os.LookupEnv, dotEnv)

	recoveryCtx, cancel := context.WithTimeout(context.Background(), config.ShutdownTimeout)
	err = proxy.RecoverPending(recoveryCtx)
	cancel()
	if err != nil {
		return nil, fmt.Errorf("recover previous network configuration: %w", err)
	}

	opts = applyEnvironmentOptions(opts, lookup)
	resolved, store, err := resolveSettings(opts, lookup)
	if err != nil {
		return nil, err
	}
	return proxy.New(proxy.Config{
		Settings:         resolved,
		Store:            store,
		ListenAddr:       opts.listenAddr,
		BootstrapServers: opts.bootstrapServers(),
	})
}
