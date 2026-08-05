// Package proxy transactionally redirects an adapter's DNS configuration
// to Netsieve's loopback listener and restores the captured configuration.
package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"netsieve/internal/config"
	"netsieve/pkg/platform"
)

// State describes the manager's knowledge of the adapter configuration.
type State uint8

const (
	StateOriginal State = iota
	StateRedirected
	// StateUncertain means a command failed and loopback DNS may still be
	// active. Callers must keep the local proxy alive until Restore succeeds.
	StateUncertain
)

func (state State) String() string {
	switch state {
	case StateOriginal:
		return "original"
	case StateRedirected:
		return "redirected"
	case StateUncertain:
		return "uncertain"
	default:
		return "unknown"
	}
}

// Runner executes one command and returns its combined output. Implement it
// in tests to verify behavior without touching host DNS configuration.
type Runner interface {
	Run(context.Context, string, ...string) ([]byte, error)
}

type commandRunner struct{}

func (commandRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	command := exec.CommandContext(ctx, name, args...)
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		detail := strings.TrimSpace(stderr.String())
		if detail == "" {
			detail = strings.TrimSpace(stdout.String())
		}
		if detail == "" {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		return nil, fmt.Errorf("%s: %w: %s", name, err, detail)
	}
	return stdout.Bytes(), nil
}

// StateError reports a failed state transition and whether local loopback DNS
// may remain configured. Cause and Rollback are kept separately so callers do
// not accidentally discard a critical rollback failure.
type StateError struct {
	Operation           string
	State               State
	MayRemainRedirected bool
	Cause               error
	Rollback            error
}

func (err *StateError) Error() string {
	if err == nil {
		return ""
	}
	detail := fmt.Sprintf("system DNS %s failed (state: %s): %v", err.Operation, err.State, err.Cause)
	if err.Rollback != nil {
		detail += fmt.Sprintf("; rollback failed: %v", err.Rollback)
	}
	if err.MayRemainRedirected {
		detail += "; loopback DNS may remain active"
	}
	return detail
}

func (err *StateError) Unwrap() error {
	if err == nil {
		return nil
	}
	if err.Rollback != nil {
		return errors.Join(err.Cause, err.Rollback)
	}
	return err.Cause
}

// Option configures a Manager.
type Option func(*Manager)

// WithRunner replaces host command execution, primarily for tests.
func WithRunner(runner Runner) Option {
	return func(manager *Manager) {
		if runner != nil {
			manager.runner = runner
			manager.journalPath = ""
		}
	}
}

// WithJournalPath enables an explicit recovery journal. Passing an empty path
// disables journaling; custom paths are mainly useful for tests and embedders.
func WithJournalPath(path string) Option {
	return func(manager *Manager) {
		path = strings.TrimSpace(path)
		if path == "" {
			manager.journalPath = ""
			return
		}
		manager.journalPath = filepath.Clean(path)
	}
}

// WithTimeout sets a maximum duration for every individual OS command.
func WithTimeout(timeout time.Duration) Option {
	return func(manager *Manager) {
		if timeout > 0 {
			manager.timeout = timeout
		}
	}
}

// Manager owns the captured adapter state and serializes all transitions.
type Manager struct {
	mu          sync.Mutex
	adapter     string
	runner      Runner
	timeout     time.Duration
	state       State
	saved       platformState
	journalPath string
	ownerPID    int
}

// NewManager creates a manager for adapter. An empty adapter selects the
// current primary adapter.
func NewManager(adapter string, options ...Option) *Manager {
	adapter = strings.TrimSpace(adapter)
	if adapter == "" {
		adapter = platform.PrimaryAdapter()
	}
	manager := &Manager{
		adapter:  adapter,
		runner:   commandRunner{},
		timeout:  config.DefaultTimeout,
		state:    StateOriginal,
		ownerPID: os.Getpid(),
	}
	manager.journalPath, _ = platform.RecoveryPath()
	for _, option := range options {
		option(manager)
	}
	return manager
}

// State returns a race-free state snapshot.
func (manager *Manager) State() State {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	return manager.state
}

// Adapter returns the immutable selected adapter name.
func (manager *Manager) Adapter() string {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	return manager.adapter
}

// Redirect captures the current DNS state then installs loopback DNS. It is
// idempotent once redirected. A StateError with MayRemainRedirected=true means
// the proxy must remain available until Restore succeeds.
func (manager *Manager) Redirect(ctx context.Context) error {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if manager.adapter == "" {
		return errors.New("network adapter is empty")
	}
	if manager.state == StateRedirected {
		return nil
	}
	if manager.state == StateUncertain {
		return &StateError{
			Operation:           "redirect",
			State:               manager.state,
			MayRemainRedirected: true,
			Cause:               errors.New("restore uncertain DNS state before redirecting again"),
		}
	}

	saved, err := capturePlatformState(ctx, manager)
	if err != nil {
		return &StateError{Operation: "capture", State: StateOriginal, Cause: err}
	}
	manager.saved = saved
	if err := manager.writeJournal(saved); err != nil {
		manager.saved = platformState{}
		return &StateError{Operation: "journal", State: StateOriginal, Cause: err}
	}
	if err := redirectPlatform(ctx, manager); err != nil {
		// Rollback must remain possible when the triggering command exhausted or
		// canceled the caller's context. Preserve context values but give every
		// cleanup command its own bounded timeout through manager.run.
		rollbackCtx := context.WithoutCancel(nonNilContext(ctx))
		rollbackErr := restorePlatform(rollbackCtx, manager, saved)
		if rollbackErr != nil {
			manager.state = StateUncertain
			return &StateError{
				Operation:           "redirect",
				State:               manager.state,
				MayRemainRedirected: true,
				Cause:               err,
				Rollback:            rollbackErr,
			}
		}
		manager.saved = platformState{}
		manager.state = StateOriginal
		_ = manager.clearJournal()
		return &StateError{Operation: "redirect", State: manager.state, Cause: err}
	}
	manager.state = StateRedirected
	return nil
}

// Restore reapplies the captured state. It is idempotent in StateOriginal and
// never hides restoration errors.
func (manager *Manager) Restore(ctx context.Context) error {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if manager.state == StateOriginal {
		return nil
	}
	if manager.saved.isZero() {
		manager.state = StateUncertain
		return &StateError{
			Operation:           "restore",
			State:               manager.state,
			MayRemainRedirected: true,
			Cause:               errors.New("original DNS state was not captured"),
		}
	}
	if err := restorePlatform(ctx, manager, manager.saved); err != nil {
		manager.state = StateUncertain
		return &StateError{
			Operation:           "restore",
			State:               manager.state,
			MayRemainRedirected: true,
			Cause:               err,
		}
	}
	manager.state = StateOriginal
	manager.saved = platformState{}
	// DNS is already restored at this point. A stale journal is harmless and
	// will simply reapply the same original state on the next launch.
	_ = manager.clearJournal()
	return nil
}

// Close performs the same idempotent restoration as Restore. It exists so a
// Manager can be used directly in shutdown paths.
func (manager *Manager) Close(ctx context.Context) error { return manager.Restore(ctx) }

const recoveryJournalVersion = 1

type persistedJournal struct {
	Version      int             `json:"version"`
	Adapter      string          `json:"adapter"`
	PID          int             `json:"pid"`
	ProcessStart string          `json:"process_start,omitempty"`
	Platform     json.RawMessage `json:"platform"`
}

func withOwnerPID(pid int) Option {
	return func(manager *Manager) { manager.ownerPID = pid }
}

// RecoverPending restores an interrupted system-DNS transaction recorded by a
// previous process. A missing journal is a successful no-op.
func RecoverPending(ctx context.Context) error {
	path, err := platform.RecoveryPath()
	if err != nil {
		return fmt.Errorf("resolve DNS recovery path: %w", err)
	}
	manager := &Manager{
		runner:      commandRunner{},
		timeout:     config.DefaultTimeout,
		state:       StateOriginal,
		journalPath: path,
	}
	return manager.recoverJournal(ctx)
}

func (manager *Manager) recoverJournal(ctx context.Context) error {
	if manager.journalPath == "" {
		return nil
	}
	data, err := os.ReadFile(manager.journalPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read DNS recovery journal: %w", err)
	}
	var journal persistedJournal
	if err := json.Unmarshal(data, &journal); err != nil {
		return fmt.Errorf("decode DNS recovery journal: %w", err)
	}
	if journal.Version != recoveryJournalVersion || strings.TrimSpace(journal.Adapter) == "" || len(journal.Platform) == 0 {
		return errors.New("DNS recovery journal has an unsupported format")
	}
	if journal.PID > 0 && processAlive(journal.PID, journal.ProcessStart) {
		return fmt.Errorf("another NetSieve process (pid %d) owns the DNS recovery journal", journal.PID)
	}
	var saved platformState
	if err := json.Unmarshal(journal.Platform, &saved); err != nil {
		return fmt.Errorf("decode saved DNS state: %w", err)
	}
	// Validate before restoring: the journal is untrusted input from disk, and a
	// malformed record must not reach the platform restore commands.
	if err := saved.validate(); err != nil {
		return fmt.Errorf("DNS recovery journal is unusable: %w", err)
	}
	manager.adapter = strings.TrimSpace(journal.Adapter)
	manager.saved = saved
	manager.state = StateUncertain
	if err := manager.Restore(ctx); err != nil {
		return fmt.Errorf("restore interrupted DNS transaction: %w", err)
	}
	return nil
}

func (manager *Manager) writeJournal(saved platformState) error {
	if manager.journalPath == "" {
		return nil
	}
	platformData, err := json.Marshal(saved)
	if err != nil {
		return fmt.Errorf("encode saved DNS state: %w", err)
	}
	data, err := json.Marshal(persistedJournal{
		Version:      recoveryJournalVersion,
		Adapter:      manager.adapter,
		PID:          manager.ownerPID,
		ProcessStart: processStartIdentity(manager.ownerPID),
		Platform:     platformData,
	})
	if err != nil {
		return fmt.Errorf("encode DNS recovery journal: %w", err)
	}
	directory := filepath.Dir(manager.journalPath)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return fmt.Errorf("create DNS recovery directory: %w", err)
	}
	temporary, err := os.CreateTemp(directory, ".network-state-*.tmp")
	if err != nil {
		return fmt.Errorf("create DNS recovery journal: %w", err)
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if err := temporary.Chmod(0o600); err != nil {
		temporary.Close()
		return fmt.Errorf("protect DNS recovery journal: %w", err)
	}
	if _, err := temporary.Write(data); err != nil {
		temporary.Close()
		return fmt.Errorf("write DNS recovery journal: %w", err)
	}
	if err := temporary.Sync(); err != nil {
		temporary.Close()
		return fmt.Errorf("sync DNS recovery journal: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("close DNS recovery journal: %w", err)
	}
	if err := os.Rename(temporaryPath, manager.journalPath); err != nil {
		return fmt.Errorf("replace DNS recovery journal: %w", err)
	}
	return nil
}

func (manager *Manager) clearJournal() error {
	if manager.journalPath == "" {
		return nil
	}
	if err := os.Remove(manager.journalPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove DNS recovery journal: %w", err)
	}
	return nil
}

func (manager *Manager) run(ctx context.Context, name string, args ...string) ([]byte, error) {
	ctx = nonNilContext(ctx)
	commandCtx, cancel := context.WithTimeout(ctx, manager.timeout)
	defer cancel()
	output, err := manager.runner.Run(commandCtx, name, args...)
	if err != nil {
		if commandCtx.Err() != nil {
			// A timeout here is usually an authorization prompt rather than a
			// slow command: resolvectl, networksetup, and netsh all block on
			// one when the caller lacks privileges, and NetSieve has no way to
			// answer it.
			return output, fmt.Errorf("%s: %w (it may be waiting for authorization; %s)",
				name, commandCtx.Err(), platform.ElevationHint())
		}
		return output, explainCommandError(name, err)
	}
	return output, nil
}

// explainCommandError adds the operational context that a raw "exit status 1"
// or "permission denied" leaves out: changing system DNS needs elevation, and
// each platform depends on one specific tool being installed.
func explainCommandError(name string, err error) error {
	switch {
	case platform.IsCommandMissing(err):
		return fmt.Errorf("%w (%s)", err, requiredToolHint(name))
	case platform.IsPermissionError(err):
		return fmt.Errorf("%w (changing system DNS needs elevated privileges; %s)",
			err, platform.ElevationHint())
	default:
		return err
	}
}

func requiredToolHint(name string) string {
	switch name {
	case "resolvectl":
		return "NetSieve manages Linux DNS through systemd-resolved; install it or enable systemd-resolved"
	case "networksetup":
		return "networksetup is part of macOS and should be at /usr/sbin; check PATH"
	case "netsh":
		return "netsh is part of Windows and should be at %SystemRoot%\\System32; check PATH"
	default:
		return "install " + name + " or make it available on PATH"
	}
}

func nonNilContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}
