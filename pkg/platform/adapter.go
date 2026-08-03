package platform

import (
	"errors"
	"net"
	"runtime"
)

type interfaceCandidate struct {
	name  string
	flags net.Flags
	ips   []net.IP
}

// PrimaryAdapter returns the interface carrying the default IPv4 route when
// it can be discovered. It falls back to the conventional platform name.
func PrimaryAdapter() string {
	name, err := DetectPrimaryAdapter()
	if err == nil && name != "" {
		return name
	}
	return fallbackAdapterName(runtime.GOOS)
}

// DetectPrimaryAdapter discovers the active non-loopback interface, preferring
// the interface associated with the default IPv4 route.
func DetectPrimaryAdapter() (string, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return "", err
	}

	candidates := make([]interfaceCandidate, 0, len(interfaces))
	for _, iface := range interfaces {
		addrs, addrErr := iface.Addrs()
		if addrErr != nil {
			continue
		}
		candidate := interfaceCandidate{name: iface.Name, flags: iface.Flags}
		for _, addr := range addrs {
			ip, _, parseErr := net.ParseCIDR(addr.String())
			if parseErr == nil {
				candidate.ips = append(candidate.ips, ip)
			}
		}
		candidates = append(candidates, candidate)
	}

	name := selectPrimaryInterface(candidates, defaultRouteIP())
	if name == "" {
		return "", errors.New("no active network adapter found")
	}
	return name, nil
}

func defaultRouteIP() net.IP {
	connection, err := net.Dial("udp4", "1.1.1.1:53")
	if err != nil {
		return nil
	}
	defer connection.Close()

	if address, ok := connection.LocalAddr().(*net.UDPAddr); ok {
		return address.IP
	}
	return nil
}

func selectPrimaryInterface(candidates []interfaceCandidate, routeIP net.IP) string {
	if routeIP != nil {
		for _, candidate := range candidates {
			if candidate.flags&net.FlagUp == 0 || candidate.flags&net.FlagLoopback != 0 {
				continue
			}
			for _, ip := range candidate.ips {
				if ip.Equal(routeIP) {
					return candidate.name
				}
			}
		}
	}

	for _, candidate := range candidates {
		if candidate.flags&net.FlagUp == 0 || candidate.flags&net.FlagLoopback != 0 {
			continue
		}
		for _, ip := range candidate.ips {
			if ip.To4() != nil && !ip.IsLoopback() && !ip.IsUnspecified() {
				return candidate.name
			}
		}
	}
	return ""
}

func fallbackAdapterName(goos string) string {
	switch goos {
	case "windows":
		return "Wi-Fi"
	case "darwin":
		return "en0"
	default:
		return "eth0"
	}
}
