//go:build !windows

package gamepad

import (
	"errors"
	"os"
	"syscall"
)

// TryLock takes the lock file at path, which marks a VM as having a bridge.
// It returns ErrLocked when another process holds it. The lock goes away with
// the process, so a killed bridge never blocks the next one.
func TryLock(path string) (release func(), err error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec // path is inside the vee-managed VM directory
	if err != nil {
		return nil, err
	}
	//nolint:gosec // a file descriptor fits an int
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrLocked
		}
		return nil, err
	}
	return func() { _ = f.Close() }, nil
}
