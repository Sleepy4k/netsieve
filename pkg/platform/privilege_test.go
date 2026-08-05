package platform

import (
	"fmt"
	"io/fs"
	"os/exec"
	"strings"
	"syscall"
	"testing"
)

func TestIsPermissionErrorUnwrapsWrappedErrors(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", err: nil, want: false},
		{name: "fs permission", err: fs.ErrPermission, want: true},
		{name: "wrapped EACCES", err: fmt.Errorf("listen: %w", syscall.EACCES), want: true},
		{name: "wrapped EPERM", err: fmt.Errorf("netsh: %w", syscall.EPERM), want: true},
		{name: "exec error", err: &exec.Error{Name: "resolvectl", Err: syscall.EACCES}, want: true},
		{name: "unrelated", err: fmt.Errorf("boom"), want: false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := IsPermissionError(test.err); got != test.want {
				t.Fatalf("IsPermissionError(%v) = %v, want %v", test.err, got, test.want)
			}
		})
	}
}

func TestIsCommandMissingUnwrapsExecError(t *testing.T) {
	err := fmt.Errorf("run: %w", &exec.Error{Name: "resolvectl", Err: exec.ErrNotFound})
	if !IsCommandMissing(err) {
		t.Fatal("wrapped exec.ErrNotFound should report a missing command")
	}
	if IsCommandMissing(syscall.EACCES) {
		t.Fatal("a permission error is not a missing command")
	}
	if IsCommandMissing(nil) {
		t.Fatal("nil is not a missing command")
	}
}

func TestElevationHintIsPlatformSpecific(t *testing.T) {
	for goos, want := range map[string]string{
		"windows": "Administrator",
		"darwin":  "sudo",
		"linux":   "sudo",
	} {
		hint := elevationHintFor(goos)
		if !strings.Contains(hint, want) {
			t.Fatalf("elevationHintFor(%q) = %q, want it to mention %q", goos, hint, want)
		}
	}
}
