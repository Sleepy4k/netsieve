//go:build linux

package proxy

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

type recordedCommand struct {
	name string
	args []string
}

type fakeRunner struct {
	commands []recordedCommand
	outputs  [][]byte
	errors   []error
}

func (runner *fakeRunner) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	runner.commands = append(runner.commands, recordedCommand{name: name, args: append([]string(nil), args...)})
	index := len(runner.commands) - 1
	var output []byte
	if index < len(runner.outputs) {
		output = runner.outputs[index]
	}
	if index < len(runner.errors) {
		return output, runner.errors[index]
	}
	return output, nil
}

func TestManagerRedirectRestorePreservesLinuxState(t *testing.T) {
	runner := &fakeRunner{outputs: [][]byte{
		[]byte("Link 2 (eth0): 1.1.1.1\n               2001:db8::53 9.9.9.9\n"),
		[]byte("Link 2 (eth0): corp.example ~internal.example\n"),
	}}
	manager := NewManager("eth0", WithRunner(runner))
	if err := manager.Redirect(context.Background()); err != nil {
		t.Fatalf("Redirect: %v", err)
	}
	if manager.State() != StateRedirected {
		t.Fatalf("State = %v", manager.State())
	}
	if err := manager.Restore(context.Background()); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if manager.State() != StateOriginal {
		t.Fatalf("State = %v", manager.State())
	}

	want := []recordedCommand{
		{"resolvectl", []string{"dns", "eth0"}},
		{"resolvectl", []string{"domain", "eth0"}},
		{"resolvectl", []string{"dns", "eth0", "127.0.0.1"}},
		{"resolvectl", []string{"domain", "eth0", "~."}},
		{"resolvectl", []string{"revert", "eth0"}},
		{"resolvectl", []string{"dns", "eth0", "1.1.1.1", "2001:db8::53", "9.9.9.9"}},
		{"resolvectl", []string{"domain", "eth0", "corp.example", "~internal.example"}},
	}
	if !reflect.DeepEqual(runner.commands, want) {
		t.Fatalf("commands = %#v\nwant %#v", runner.commands, want)
	}
	// Both calls must now be true no-ops.
	if err := manager.Restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := manager.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(runner.commands) != len(want) {
		t.Fatal("idempotent restore executed another command")
	}
}

func TestRecoveryJournalSurvivesInterruptedProcess(t *testing.T) {
	path := filepath.Join(t.TempDir(), "network-state.json")
	runner := &fakeRunner{outputs: [][]byte{
		[]byte("Link 2 (eth0): 1.1.1.1\n"),
		[]byte("Link 2 (eth0): corp.example\n"),
	}}
	manager := NewManager("eth0", WithRunner(runner), WithJournalPath(path), withOwnerPID(0))
	if err := manager.Redirect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil {
		t.Fatalf("journal stat: %v", err)
	} else if info.Mode().Perm() != 0o600 {
		t.Fatalf("journal mode = %o", info.Mode().Perm())
	}

	recoveryRunner := &fakeRunner{}
	recovery := NewManager("unused", WithRunner(recoveryRunner), WithJournalPath(path))
	if err := recovery.recoverJournal(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("journal still exists: %v", err)
	}
	if recovery.State() != StateOriginal || recovery.Adapter() != "eth0" {
		t.Fatalf("recovery state=%v adapter=%q", recovery.State(), recovery.Adapter())
	}
}

func TestRecoveryJournalRefusesLiveOwner(t *testing.T) {
	path := filepath.Join(t.TempDir(), "network-state.json")
	runner := &fakeRunner{outputs: [][]byte{
		[]byte("Link 2 (eth0): 1.1.1.1\n"),
		[]byte("Link 2 (eth0): corp.example\n"),
	}}
	manager := NewManager("eth0", WithRunner(runner), WithJournalPath(path))
	if err := manager.Redirect(context.Background()); err != nil {
		t.Fatal(err)
	}
	recovery := NewManager("unused", WithRunner(&fakeRunner{}), WithJournalPath(path))
	if err := recovery.recoverJournal(context.Background()); err == nil || !strings.Contains(err.Error(), "owns the DNS recovery journal") {
		t.Fatalf("recoverJournal error = %v", err)
	}
	if err := manager.Restore(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestRedirectRollbackFailureReturnsUncertainTypedError(t *testing.T) {
	redirectErr := errors.New("set domain failed")
	rollbackErr := errors.New("revert failed")
	runner := &fakeRunner{
		outputs: [][]byte{
			[]byte("Link 2 (eth0): 1.1.1.1\n"),
			[]byte("Link 2 (eth0): corp.example\n"),
		},
		errors: []error{nil, nil, nil, redirectErr, rollbackErr},
	}
	manager := NewManager("eth0", WithRunner(runner))
	err := manager.Redirect(context.Background())
	var stateErr *StateError
	if !errors.As(err, &stateErr) {
		t.Fatalf("Redirect error = %T %v", err, err)
	}
	if !stateErr.MayRemainRedirected || stateErr.State != StateUncertain || !errors.Is(err, redirectErr) || !errors.Is(err, rollbackErr) {
		t.Fatalf("StateError = %#v", stateErr)
	}
	if manager.State() != StateUncertain {
		t.Fatalf("State = %v", manager.State())
	}
}

func TestRestoreFailureIsExposedAndCanBeRetried(t *testing.T) {
	restoreErr := errors.New("temporary failure")
	runner := &fakeRunner{
		outputs: [][]byte{[]byte("Link: 1.1.1.1"), []byte("Link: example.com")},
		errors:  []error{nil, nil, nil, nil, restoreErr},
	}
	manager := NewManager("eth0", WithRunner(runner))
	if err := manager.Redirect(context.Background()); err != nil {
		t.Fatal(err)
	}
	err := manager.Restore(context.Background())
	var stateErr *StateError
	if !errors.As(err, &stateErr) || !stateErr.MayRemainRedirected || manager.State() != StateUncertain {
		t.Fatalf("Restore error/state = %v / %v", err, manager.State())
	}
	// The captured state is retained, so a later restore can recover.
	if err := manager.Restore(context.Background()); err != nil {
		t.Fatalf("retry Restore: %v", err)
	}
	if manager.State() != StateOriginal {
		t.Fatalf("State = %v", manager.State())
	}
}

func TestManagerAppliesPerCommandTimeout(t *testing.T) {
	runner := RunnerFunc(func(ctx context.Context, _ string, _ ...string) ([]byte, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	})
	manager := NewManager("eth0", WithRunner(runner), WithTimeout(time.Millisecond))
	err := manager.Redirect(context.Background())
	if err == nil || !strings.Contains(err.Error(), "deadline exceeded") {
		t.Fatalf("Redirect error = %v", err)
	}
}

func TestRedirectRollbackUsesFreshBoundedContext(t *testing.T) {
	var calls int
	runner := RunnerFunc(func(ctx context.Context, _ string, _ ...string) ([]byte, error) {
		calls++
		switch calls {
		case 1, 2, 3:
			return []byte("Link 2 (eth0): 1.1.1.1"), nil
		case 4:
			<-ctx.Done()
			return nil, ctx.Err()
		default:
			if ctx.Err() != nil {
				t.Fatalf("rollback received canceled context: %v", ctx.Err())
			}
			return nil, nil
		}
	})
	manager := NewManager("eth0", WithRunner(runner), WithTimeout(time.Millisecond))
	if err := manager.Redirect(context.Background()); err == nil {
		t.Fatal("Redirect returned nil error")
	}
	if manager.State() != StateOriginal {
		t.Fatalf("State = %v, want original after successful rollback", manager.State())
	}
}

type RunnerFunc func(context.Context, string, ...string) ([]byte, error)

func (function RunnerFunc) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	return function(ctx, name, args...)
}
