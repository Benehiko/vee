package vm

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/Benehiko/vee/internal/backend"
)

// SetQemuBinary points a QEMU VM at its own qemu-system binary, or back at
// the vee-managed build when path is empty. The path must name an executable
// file; it is stored absolute. QEMU is launched from it on each start, so the
// change applies on the next start.
func (m *Manager) SetQemuBinary(name, path string) error {
	cfg, err := m.loadConfig(name)
	if err != nil {
		return err
	}
	if path != "" {
		if cfg.BackendName() != backend.QEMU {
			return fmt.Errorf("qemu_binary needs the %s backend (this VM uses %s)", backend.QEMU, cfg.BackendName())
		}
		abs, err := filepath.Abs(path)
		if err != nil {
			return fmt.Errorf("qemu binary %q: %w", path, err)
		}
		st, err := os.Stat(abs)
		if err != nil {
			return fmt.Errorf("qemu binary %q: %w", path, err)
		}
		if st.IsDir() {
			return fmt.Errorf("qemu binary %q is a directory; give the qemu-system binary inside it, e.g. %s", path, filepath.Join(abs, "bin", "qemu-system-aarch64"))
		}
		if st.Mode().Perm()&0o111 == 0 {
			return fmt.Errorf("qemu binary %q is not executable", path)
		}
		path = abs
	}
	cfg.QemuBinary = path
	return m.saveConfig(cfg)
}
