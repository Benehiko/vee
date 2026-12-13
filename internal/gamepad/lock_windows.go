//go:build windows

package gamepad

import "errors"

// TryLock is unsupported on Windows: the bridge runs on macOS hosts only.
func TryLock(string) (release func(), err error) {
	return nil, errors.New("the gamepad bridge needs a macOS host")
}
