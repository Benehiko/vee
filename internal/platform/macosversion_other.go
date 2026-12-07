//go:build !darwin

package platform

// MacOSMajorVersion returns 0: the host is not macOS.
func MacOSMajorVersion() int { return 0 }
