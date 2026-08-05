package platform

import (
	"errors"
	"io/fs"
	"os/exec"
	"runtime"
	"syscall"
)

// IsPermissionError reports whether err was caused by insufficient privileges.
// Changing system DNS and binding port 53 both require elevation, and the raw
// "permission denied" / "exit status 1" text does not say so.
func IsPermissionError(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, fs.ErrPermission) ||
		errors.Is(err, syscall.EACCES) ||
		errors.Is(err, syscall.EPERM)
}

// IsCommandMissing reports whether err was caused by an absent executable.
func IsCommandMissing(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist)
}

// ElevationHint returns the platform-appropriate instruction for re-running
// NetSieve with the privileges it needs.
func ElevationHint() string {
	return elevationHintFor(runtime.GOOS)
}

func elevationHintFor(goos string) string {
	switch goos {
	case "windows":
		return "run NetSieve from an Administrator terminal"
	case "darwin":
		return "re-run NetSieve with sudo"
	default:
		return "re-run NetSieve with sudo or as root"
	}
}
