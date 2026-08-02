//go:build darwin

package network

import (
	"bufio"
	"os/exec"
	"strings"
)

func setSystemDNS(adapter string) error {
	return runCommand(
		"networksetup",
		"-setdnsservers",
		darwinServiceName(adapter),
		"127.0.0.1",
	)
}

func restoreSystemDNS(adapter string) error {
	return runCommand(
		"networksetup",
		"-setdnsservers",
		darwinServiceName(adapter),
		"Empty",
	)
}

// networksetup accepts a network service name (for example "Wi-Fi"), while
// net.Interfaces reports a BSD device name (for example "en0").
func darwinServiceName(adapter string) string {
	out, err := exec.Command("networksetup", "-listnetworkserviceorder").Output()
	if err != nil {
		return adapter
	}

	var service string
	scanner := bufio.NewScanner(strings.NewReader(string(out)))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "(") && !strings.HasPrefix(line, "(Hardware Port:") {
			if closeIndex := strings.Index(line, ") "); closeIndex >= 0 {
				service = strings.TrimSpace(line[closeIndex+2:])
				service = strings.TrimPrefix(service, "*")
			}
			continue
		}
		if service != "" && strings.Contains(line, "Device: "+adapter+")") {
			return service
		}
	}
	return adapter
}
