// Package platform provides small, cross-platform operating-system helpers.
package platform

import (
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
)

// CurrentOS returns the target operating system for this build.
func CurrentOS() string {
	return runtime.GOOS
}

// CurrentArch returns the target architecture for this build.
func CurrentArch() string {
	return runtime.GOARCH
}

// CurrentShell returns the current shell's short executable name when known.
func CurrentShell() string {
	return detectShell(runtime.GOOS, os.Getenv)
}

func detectShell(goos string, getenv func(string) string) string {
	var shell string
	if goos == "windows" {
		shell = getenv("COMSPEC")
		if shell == "" {
			shell = getenv("SHELL")
		}
	} else {
		shell = getenv("SHELL")
	}
	if shell == "" {
		return "unknown"
	}

	shell = strings.Trim(strings.TrimSpace(shell), `"`)
	if base := filepath.Base(shell); base != "." && base != string(filepath.Separator) && base != "" {
		return base
	}
	return shell
}

// HomeDir returns the current user's home directory as a clean absolute path.
func HomeDir() (string, error) {
	home, err := os.UserHomeDir()
	if err == nil && strings.TrimSpace(home) != "" {
		return filepath.Clean(home), nil
	}

	current, userErr := user.Current()
	if userErr == nil && strings.TrimSpace(current.HomeDir) != "" {
		return filepath.Clean(current.HomeDir), nil
	}
	if err != nil {
		return "", err
	}
	if userErr != nil {
		return "", userErr
	}
	return "", errors.New("current user home directory is unavailable")
}

// SettingsPath returns the default per-user Netsieve settings file path.
// For the Linux root user this resolves to /root/.netsieve/settings.json.
func SettingsPath() (string, error) {
	home, err := HomeDir()
	if err != nil {
		return "", err
	}
	return settingsPathForHome(home), nil
}

// RecoveryPath returns the private journal used to recover an interrupted
// system-DNS transaction on the next launch.
func RecoveryPath() (string, error) {
	home, err := HomeDir()
	if err != nil {
		return "", err
	}
	return recoveryPathForHome(home), nil
}

func recoveryPathForHome(home string) string {
	return filepath.Join(filepath.Clean(home), ".netsieve", "network-state.json")
}

func settingsPathForHome(home string) string {
	return filepath.Join(filepath.Clean(home), ".netsieve", "settings.json")
}
