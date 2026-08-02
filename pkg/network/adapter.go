package network

import (
	"net"
	"runtime"
)

// GetPrimaryAdapter returns the interface carrying the default IPv4 route
// when it can be determined, then falls back to the first usable interface.
func GetPrimaryAdapter() string {
	if localIP := defaultRouteIP(); localIP != nil {
		if ifaces, err := net.Interfaces(); err == nil {
			for _, iface := range ifaces {
				if interfaceHasIP(iface, localIP) {
					return iface.Name
				}
			}
		}
	}

	ifaces, err := net.Interfaces()
	if err != nil {
		return GetDefaultAdapterName()
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ip, _, err := net.ParseCIDR(addr.String())
			if err == nil && ip.To4() != nil && !ip.IsLoopback() {
				return iface.Name
			}
		}
	}
	return GetDefaultAdapterName()
}

func defaultRouteIP() net.IP {
	conn, err := net.Dial("udp4", "1.1.1.1:53")
	if err != nil {
		return nil
	}
	defer conn.Close()

	if addr, ok := conn.LocalAddr().(*net.UDPAddr); ok {
		return addr.IP
	}
	return nil
}

func interfaceHasIP(iface net.Interface, wanted net.IP) bool {
	addrs, err := iface.Addrs()
	if err != nil {
		return false
	}
	for _, addr := range addrs {
		ip, _, err := net.ParseCIDR(addr.String())
		if err == nil && ip.Equal(wanted) {
			return true
		}
	}
	return false
}

func GetDefaultAdapterName() string {
	switch runtime.GOOS {
	case "windows":
		return "Wi-Fi"
	case "darwin":
		return "en0"
	default:
		return "eth0"
	}
}
