//go:build linux

package network

func setSystemDNS(adapter string) error {
	if err := runCommand("resolvectl", "dns", adapter, "127.0.0.1"); err != nil {
		return err
	}
	if err := runCommand("resolvectl", "domain", adapter, "~."); err != nil {
		_ = runCommand("resolvectl", "revert", adapter)
		return err
	}
	return nil
}

func restoreSystemDNS(adapter string) error {
	return runCommand("resolvectl", "revert", adapter)
}
