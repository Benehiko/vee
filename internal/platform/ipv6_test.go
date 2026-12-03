package platform

import (
	"net"
	"testing"
)

func TestHasGlobalIPv6(t *testing.T) {
	cidr := func(s string) net.Addr {
		ip, n, err := net.ParseCIDR(s)
		if err != nil {
			t.Fatalf("parse %q: %v", s, err)
		}
		n.IP = ip
		return n
	}
	tests := []struct {
		name  string
		addrs []net.Addr
		want  bool
	}{
		{"none", nil, false},
		{"ipv4 only", []net.Addr{cidr("192.168.1.10/24"), cidr("127.0.0.1/8")}, false},
		{"loopback", []net.Addr{cidr("::1/128")}, false},
		{"link-local", []net.Addr{cidr("fe80::1/64")}, false},
		{"unique local", []net.Addr{cidr("fd66:e4e1:d42:debd::1/64"), cidr("fd7a:115c:a1e0::1/128")}, false},
		{"global", []net.Addr{cidr("fe80::1/64"), cidr("2001:db8:1::10/64")}, true},
		{"ipaddr form", []net.Addr{&net.IPAddr{IP: net.ParseIP("2a00:1450::1")}}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := hasGlobalIPv6(tt.addrs); got != tt.want {
				t.Errorf("hasGlobalIPv6() = %v, want %v", got, tt.want)
			}
		})
	}
}
