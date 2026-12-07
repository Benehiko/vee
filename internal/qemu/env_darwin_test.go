//go:build darwin

package qemu

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestQemuEnvVenusBundle(t *testing.T) {
	t.Setenv("RENDER_SERVER_EXEC_PATH", "")
	t.Setenv("DYLD_FALLBACK_LIBRARY_PATH", "")
	root := t.TempDir()
	bin := filepath.Join(root, "bin", "qemu-system-aarch64")
	if env := qemuEnv(bin); env != nil {
		t.Fatalf("qemuEnv() without a render server = %v, want nil", env)
	}
	server := filepath.Join(root, "libexec", "virgl_render_server")
	if err := os.MkdirAll(filepath.Dir(server), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(server, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	env := qemuEnv(bin)
	for _, want := range []string{
		"RENDER_SERVER_EXEC_PATH=" + server,
		"DYLD_FALLBACK_LIBRARY_PATH=" + filepath.Join(root, "lib") + ":" + dyldDefaultFallback,
	} {
		if !slices.Contains(env, want) {
			t.Errorf("qemuEnv() lacks %q", want)
		}
	}

	t.Setenv("RENDER_SERVER_EXEC_PATH", "/mine/virgl_render_server")
	if slices.Contains(qemuEnv(bin), "RENDER_SERVER_EXEC_PATH="+server) {
		t.Error("qemuEnv() overrode the user's RENDER_SERVER_EXEC_PATH")
	}
}
