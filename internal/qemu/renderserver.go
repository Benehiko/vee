package qemu

import (
	"os"
	"path/filepath"
)

// RenderServerPath returns the virglrenderer render server that ships in the
// same bundle as the QEMU binary (<bundle>/libexec/virgl_render_server, with
// QEMU at <bundle>/bin), or "" when the bundle has none. virglrenderer runs
// Venus contexts in that server, so a bundle without it cannot run Venus.
func RenderServerPath(binary string) string {
	if binary == "" {
		return ""
	}
	path := filepath.Join(filepath.Dir(filepath.Dir(binary)), "libexec", "virgl_render_server")
	if st, err := os.Stat(path); err != nil || st.IsDir() {
		return ""
	}
	return path
}
