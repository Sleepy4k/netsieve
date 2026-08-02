package network

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// SetSystemDNS points the selected adapter at Netsieve's loopback listener.
// Administrative privileges are normally required.
func SetSystemDNS(adapter string) error {
	adapter = strings.TrimSpace(adapter)
	if adapter == "" {
		return errors.New("network adapter is empty")
	}
	return setSystemDNS(adapter)
}

// RestoreSystemDNS returns the adapter to its OS-managed DNS configuration.
func RestoreSystemDNS(adapter string) error {
	adapter = strings.TrimSpace(adapter)
	if adapter == "" {
		return errors.New("network adapter is empty")
	}
	return restoreSystemDNS(adapter)
}

func runCommand(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		detail := strings.TrimSpace(stderr.String())
		if detail == "" {
			return fmt.Errorf("%s: %w", name, err)
		}
		return fmt.Errorf("%s: %w: %s", name, err, detail)
	}
	return nil
}
