//go:build darwin

package platform

import (
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// MacOSMajorVersion returns the host's macOS major version (26 for macOS
// 26.x), or 0 when the kernel does not report it.
func MacOSMajorVersion() int {
	v, err := unix.Sysctl("kern.osproductversion")
	if err != nil {
		return 0
	}
	major, _, _ := strings.Cut(v, ".")
	n, err := strconv.Atoi(major)
	if err != nil {
		return 0
	}
	return n
}
