package qemu

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRotateLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "qemu.log")
	if err := rotateLog(path, 4); err != nil {
		t.Fatalf("no log: %v", err)
	}
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("1234")
	if err := rotateLog(path, 4); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("log at the limit was moved: %v", err)
	}
	write("12345")
	if err := rotateLog(path, 4); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path + ".1"); string(got) != "12345" { //nolint:gosec // test file
		t.Errorf("rotated log = %q, want 12345", got)
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("the old log is still in place")
	}
}
