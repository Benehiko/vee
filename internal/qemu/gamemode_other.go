//go:build !darwin

package qemu

import "errors"

// gameModeBinary fails on hosts other than macOS, which has no Game Mode.
func gameModeBinary(string) (string, error) {
	return "", errors.New("game mode needs a macOS host")
}
