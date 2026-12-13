package vm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func saveQemuBinaryTestVM(t *testing.T, m *Manager, backendName string) {
	t.Helper()
	cfg := &VMConfig{Name: "desk", Template: "desktop", Backend: backendName, CreatedAt: time.Now()}
	if err := m.saveConfig(cfg); err != nil {
		t.Fatalf("save config: %v", err)
	}
}

func TestSetQemuBinary(t *testing.T) {
	m := newTestManager(t)
	saveQemuBinaryTestVM(t, m, "")
	dir := t.TempDir()
	bin := filepath.Join(dir, "qemu-system-aarch64")
	if err := os.WriteFile(bin, nil, 0o700); err != nil { //nolint:gosec // the stand-in qemu binary must be executable
		t.Fatal(err)
	}
	t.Chdir(dir)

	if err := m.UpdateConfig("desk", SetQemuBinary("qemu-system-aarch64")); err != nil {
		t.Fatalf("SetQemuBinary: %v", err)
	}
	got, err := m.loadConfig("desk")
	if err != nil {
		t.Fatalf("reload config: %v", err)
	}
	if got.QemuBinary != bin {
		t.Errorf("QemuBinary = %q, want the absolute path %q", got.QemuBinary, bin)
	}

	if err := m.UpdateConfig("desk", SetQemuBinary("")); err != nil {
		t.Fatalf("SetQemuBinary(\"\"): %v", err)
	}
	if got, _ := m.loadConfig("desk"); got.QemuBinary != "" {
		t.Errorf("QemuBinary = %q after clearing, want empty", got.QemuBinary)
	}
}

func TestSetQemuBinaryRejects(t *testing.T) {
	dir := t.TempDir()
	plain := filepath.Join(dir, "plain")
	if err := os.WriteFile(plain, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		backend string
		path    string
		want    string
	}{
		{name: "missing file", path: filepath.Join(dir, "nope"), want: "no such file"},
		{name: "directory", path: dir, want: "is a directory"},
		{name: "not executable", path: plain, want: "not executable"},
		{name: "vz backend", backend: "vz", path: plain, want: "qemu backend"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newTestManager(t)
			saveQemuBinaryTestVM(t, m, tt.backend)
			err := m.UpdateConfig("desk", SetQemuBinary(tt.path))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("SetQemuBinary(%q) = %v, want an error containing %q", tt.path, err, tt.want)
			}
		})
	}
}
