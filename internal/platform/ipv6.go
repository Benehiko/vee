package platform

import "net"

// HostHasGlobalIPv6 reports whether any host interface carries a global
// unicast IPv6 address, the minimum for QEMU user-mode networking to forward
// guest IPv6 traffic anywhere. It returns false when the interfaces cannot be
// listed.
func HostHasGlobalIPv6() bool {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	return hasGlobalIPv6(addrs)
}

// hasGlobalIPv6 reports whether addrs holds a global unicast IPv6 address.
// Loopback, link-local and unique local (fc00::/7) addresses do not count: a
// ULA such as a VPN's overlay address routes nowhere on the internet.
func hasGlobalIPv6(addrs []net.Addr) bool {
	for _, a := range addrs {
		var ip net.IP
		switch v := a.(type) {
		case *net.IPNet:
			ip = v.IP
		case *net.IPAddr:
			ip = v.IP
		default:
			continue
		}
		if ip.To4() != nil {
			continue
		}
		if ip.IsGlobalUnicast() && !ip.IsPrivate() {
			return true
		}
	}
	return false
}
