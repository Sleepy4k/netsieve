//go:build linux || darwin

package proxy

import (
	"errors"
	"syscall"
)

// processAlive reports whether the journal's owning process is still running.
// The start-time identity guards against PID reuse: without it a recycled PID
// would make recovery refuse to restore DNS and strand the host on loopback.
func processAlive(pid int, expectedStart string) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	if err != nil && !errors.Is(err, syscall.EPERM) {
		return false
	}
	actualStart := processStartIdentity(pid)
	if expectedStart == "" || actualStart == "" {
		return true
	}
	return actualStart == expectedStart
}
