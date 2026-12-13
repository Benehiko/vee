package vm

import (
	"fmt"

	"github.com/Benehiko/vee/internal/backend"
)

// SetAudio turns the guest sound card on or off. QEMU fixes its devices at
// launch, so the change applies on the next start.
func SetAudio(enabled bool) ConfigChange {
	return func(cfg *VMConfig) error {
		if enabled && cfg.BackendName() != backend.QEMU {
			return fmt.Errorf("audio needs the %s backend (this VM uses %s)", backend.QEMU, cfg.BackendName())
		}
		cfg.Audio = enabled
		return nil
	}
}
