package vm

import (
	"fmt"

	"github.com/Benehiko/vee/internal/backend"
)

// SetAudio turns the guest sound card on or off. QEMU fixes its devices at
// launch, so the change applies on the next start.
func (m *Manager) SetAudio(name string, enabled bool) error {
	cfg, err := m.loadConfig(name)
	if err != nil {
		return err
	}
	if enabled && cfg.BackendName() != backend.QEMU {
		return fmt.Errorf("audio needs the %s backend (this VM uses %s)", backend.QEMU, cfg.BackendName())
	}
	cfg.Audio = enabled
	return m.saveConfig(cfg)
}
