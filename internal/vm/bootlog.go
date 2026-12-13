package vm

import (
	"io"
	"os"
	"strings"

	"github.com/Benehiko/vee/internal/qemu"
)

// bootLogPart is how much latestBootSection reads from each end of the log.
// The head covers what a rotated log may still hold of earlier boots, so the
// latest boot's banner is in it.
const bootLogPart = qemu.MaxOldLog + 8<<20

// latestBootSection returns the part of qemu.log written by the most recent
// boot, or "" when the log cannot be read. Sections are delimited by the
// "=== boot on ===" banner StartDetached writes. A render server can log
// gigabytes in one boot, so of a long section only the start and the end are
// returned.
func latestBootSection(logPath string) string {
	return readBootSection(logPath, bootLogPart)
}

func readBootSection(logPath string, part int64) string {
	f, err := os.Open(logPath) //nolint:gosec // logPath is the VM's own qemu.log under vee's storage dir.
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return ""
	}
	size := info.Size()
	if size <= 2*part {
		s, _ := readRange(f, 0, size)
		section, _ := afterLastBanner(s)
		return section
	}
	tail, err := readRange(f, size-part, part)
	if err != nil {
		return ""
	}
	if section, ok := afterLastBanner(tail); ok {
		return section
	}
	head, err := readRange(f, 0, part)
	if err != nil {
		return tail
	}
	// Without a banner the head belongs to an unknown boot.
	if section, ok := afterLastBanner(head); ok {
		return section + "\n" + tail
	}
	return tail
}

func readRange(f *os.File, offset, n int64) (string, error) {
	data, err := io.ReadAll(io.NewSectionReader(f, offset, n))
	return string(data), err
}

// afterLastBanner returns s from its last boot banner on, and whether it has
// one; without one it returns s whole.
func afterLastBanner(s string) (string, bool) {
	i := strings.LastIndex(s, "=== boot on ")
	return s[max(0, i):], i >= 0
}
