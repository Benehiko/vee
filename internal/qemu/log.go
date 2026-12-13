package qemu

import (
	"errors"
	"io/fs"
	"os"
)

// MaxOldLog is how large qemu.log may grow before the next boot starts a new
// one.
const MaxOldLog = 16 << 20

// rotateLog moves a log over limit bytes to <path>.1, replacing the one there.
func rotateLog(path string, limit int64) error {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil || info.Size() <= limit {
		return err
	}
	return os.Rename(path, path+".1")
}
