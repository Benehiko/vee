package vm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadBootSection(t *testing.T) {
	const banner = "=== boot on 2026-01-01 ===\n"
	filler := strings.Repeat("x", 300)
	tests := []struct {
		name, log, want string
	}{
		{"short", "old\n" + banner + "new", banner + "new"},
		{"no banner", "plain", "plain"},
		{"banner near the end", filler + banner + "new", banner + "new"},
		{"long boot keeps both ends", "old\n" + banner + "start" + filler + "end", banner + "start"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "qemu.log")
			if err := os.WriteFile(path, []byte(tt.log), 0o600); err != nil {
				t.Fatal(err)
			}
			got := readBootSection(path, 64)
			if !strings.HasPrefix(got, tt.want) {
				t.Errorf("readBootSection() = %q, want prefix %q", got, tt.want)
			}
			if len(got) > 2*64+1 {
				t.Errorf("readBootSection() returned %d bytes, want at most %d", len(got), 2*64+1)
			}
			if tt.log[len(tt.log)-3:] != got[len(got)-3:] {
				t.Errorf("readBootSection() ends in %q, want the log's end", got[len(got)-3:])
			}
		})
	}
	if got := readBootSection(filepath.Join(t.TempDir(), "absent"), 64); got != "" {
		t.Errorf("readBootSection(absent) = %q, want empty", got)
	}
}
