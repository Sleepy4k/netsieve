//go:build !windows

package tray

import (
	"sync/atomic"
	"testing"
)

func TestSupportedReturnsFalse(t *testing.T) {
	if Supported() {
		t.Fatal("Supported() = true on non-Windows, want false")
	}
}

func TestInitIsNoOp(t *testing.T) {
	Init()
}

func TestRunCallsOnReady(t *testing.T) {
	var called atomic.Bool
	Run(func(hide, show func()) {
		called.Store(true)
		if hide == nil {
			t.Error("hide func is nil")
		}
		if show == nil {
			t.Error("show func is nil")
		}
		hide()
		show()
	}, Actions{})

	if !called.Load() {
		t.Fatal("onReady was never called")
	}
}

func TestRunNoOpFunctionsDoNotPanic(t *testing.T) {
	Run(func(hide, show func()) {
		hide()
		show()
	}, Actions{})
}

func TestRunOnQuitNotCalledAutomatically(t *testing.T) {
	var quitCalled atomic.Bool
	Run(func(hide, show func()) {}, Actions{
		Quit: func() { quitCalled.Store(true) },
	})
	if quitCalled.Load() {
		t.Fatal("onQuit was called without user action")
	}
}

func TestActionsNilSafe(t *testing.T) {
	Run(func(hide, show func()) {}, Actions{
		Connect:    nil,
		Disconnect: nil,
		Quit:       nil,
	})
}
