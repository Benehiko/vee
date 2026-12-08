package vm

import (
	"fmt"

	"github.com/Benehiko/vee/internal/backend"
	"github.com/Benehiko/vee/internal/qemu"
)

// SetFullScreen opens the VM's display window in full screen, or in a normal
// window when on is false. QEMU fixes its display at launch, so the change
// applies on the next start.
func (m *Manager) SetFullScreen(name string, on bool) error {
	cfg, err := m.loadConfig(name)
	if err != nil {
		return err
	}
	if on {
		if cfg.BackendName() != backend.QEMU {
			return fmt.Errorf("full screen needs the %s backend (this VM uses %s)", backend.QEMU, cfg.BackendName())
		}
		if cfg.Headless {
			return fmt.Errorf("VM %q is headless and opens no window to make full screen", name)
		}
	}
	cfg.GPU.FullScreen = on
	return m.saveConfig(cfg)
}

// windowedDisplay applies the VM's full-screen choice to a windowed -display
// value.
func windowedDisplay(cfg *VMConfig, display string) string {
	if cfg.GPU.FullScreen {
		return qemu.FullScreen(display)
	}
	return display
}
