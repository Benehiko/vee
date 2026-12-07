package qemu

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRenderServerPath(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(root, "bin", "qemu-system-aarch64")
	if got := RenderServerPath(bin); got != "" {
		t.Errorf("RenderServerPath() without a server = %q, want empty", got)
	}
	server := filepath.Join(root, "libexec", "virgl_render_server")
	if err := os.MkdirAll(filepath.Dir(server), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(server, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := RenderServerPath(bin); got != server {
		t.Errorf("RenderServerPath() = %q, want %q", got, server)
	}
	if got := RenderServerPath(""); got != "" {
		t.Errorf("RenderServerPath(\"\") = %q, want empty", got)
	}
}
