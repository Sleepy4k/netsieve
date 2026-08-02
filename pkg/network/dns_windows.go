//go:build windows

package network

func setSystemDNS(adapter string) error {
	return runCommand(
		"netsh",
		"interface", "ip", "set", "dns",
		"name="+adapter,
		"static",
		"127.0.0.1",
		"primary",
	)
}

func restoreSystemDNS(adapter string) error {
	return runCommand(
		"netsh",
		"interface", "ip", "set", "dns",
		"name="+adapter,
		"dhcp",
	)
}
