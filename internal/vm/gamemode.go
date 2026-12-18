package vm

import (
	"fmt"

	"github.com/Benehiko/vee/internal/backend"
	"github.com/Benehiko/vee/internal/platform"
)

// SetGameMode has macOS treat the VM's QEMU as a game, so Game Mode turns on
// while the VM window is in full screen; on is false turns it off. The QEMU
// binary is chosen at launch, so the change applies on the next start.
func SetGameMode(on bool) ConfigChange {
	return setGameMode(on, platform.HostOS())
}

func setGameMode(on bool, hostOS string) ConfigChange {
	return func(cfg *VMConfig) error {
		if on {
			if hostOS != "darwin" {
				return fmt.Errorf("game mode needs a macOS host (this host runs %s)", hostOS)
			}
			if cfg.BackendName() != backend.QEMU {
				return fmt.Errorf("game mode needs the %s backend (this VM uses %s)", backend.QEMU, cfg.BackendName())
			}
			if cfg.Headless {
				return fmt.Errorf("VM %q is headless and opens no window for Game Mode", cfg.Name)
			}
		}
		cfg.GPU.GameMode = on
		return nil
	}
}
