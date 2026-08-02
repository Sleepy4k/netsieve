package network

import (
	"net"
	"testing"
)

func TestInterfaceHasIP(t *testing.T) {
	ifaces, err := net.Interfaces()
	if err != nil {
		t.Fatalf("Interfaces: %v", err)
	}

	for _, iface := range ifaces {
		addrs, err := iface.Addrs()
		if err != nil || len(addrs) == 0 {
			continue
		}
		ip, _, err := net.ParseCIDR(addrs[0].String())
		if err != nil {
			continue
		}
		if !interfaceHasIP(iface, ip) {
			t.Fatalf("interfaceHasIP(%q, %s) = false", iface.Name, ip)
		}
		return
	}

	t.Skip("no interface address available")
}

func TestGetPrimaryAdapterReturnsName(t *testing.T) {
	if got := GetPrimaryAdapter(); got == "" {
		t.Fatal("GetPrimaryAdapter returned an empty name")
	}
}
