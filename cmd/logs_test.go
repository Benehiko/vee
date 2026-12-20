package cmd

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func lastLines(t *testing.T, content string, n int) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "qemu.log")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path) //nolint:gosec // test file in t.TempDir.
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if err := seekLastLines(f, n); err != nil {
		t.Fatalf("seekLastLines(%d): %v", n, err)
	}
	out, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestSeekLastLines(t *testing.T) {
	for _, tc := range []struct {
		name, content string
		n             int
		want          string
	}{
		{"trailing newline", "a\nb\nc\n", 1, "c\n"},
		{"two of three", "a\nb\nc\n", 2, "b\nc\n"},
		{"no trailing newline", "a\nb\nc", 1, "c"},
		{"more than the file has", "a\nb\n", 5, "a\nb\n"},
		{"exactly the file", "a\nb\n", 2, "a\nb\n"},
		{"empty file", "", 3, ""},
		{"blank last line", "a\n\n", 1, "\n"},
	} {
		if got := lastLines(t, tc.content, tc.n); got != tc.want {
			t.Errorf("%s: last %d lines of %q = %q, want %q", tc.name, tc.n, tc.content, got, tc.want)
		}
	}
}

func TestSeekLastLinesAcrossChunks(t *testing.T) {
	var b strings.Builder
	for i := range 20000 {
		fmt.Fprintf(&b, "line %05d\n", i)
	}
	if b.Len() <= 2*tailChunk {
		t.Fatalf("test content is %d bytes, want more than two chunks", b.Len())
	}
	got := lastLines(t, b.String(), 7000)
	lines := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
	if len(lines) != 7000 || lines[0] != "line 13000" || lines[6999] != "line 19999" {
		t.Errorf("got %d lines from %q to %q, want 7000 from line 13000 to line 19999", len(lines), lines[0], lines[len(lines)-1])
	}
}
