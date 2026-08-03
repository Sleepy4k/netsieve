//go:build !linux && !darwin && !windows

package proxy

func processAlive(int, string) bool   { return false }
func processStartIdentity(int) string { return "" }
