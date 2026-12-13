package vm

import (
	"context"
	"fmt"

	"go.uber.org/zap"

	"github.com/Benehiko/vee/internal/backend"
	"github.com/Benehiko/vee/internal/platform"
	"github.com/Benehiko/vee/internal/qemu"
)

// SetClipboard shares the host clipboard with the guest, or stops sharing it.
// QEMU fixes its devices at launch, so the change applies on the next start.
func (m *Manager) SetClipboard(name string, share bool) error {
	cfg, err := m.loadConfig(name)
	if err != nil {
		return err
	}
	if share {
		if cfg.BackendName() != backend.QEMU {
			return fmt.Errorf("clipboard sharing needs the %s backend (this VM uses %s)", backend.QEMU, cfg.BackendName())
		}
		if cfg.Headless {
			return fmt.Errorf("VM %q is headless and opens no window to share a clipboard through", name)
		}
	}
	cfg.NoClipboard = !share
	return m.saveConfig(cfg)
}

// sharesClipboard reports whether the VM's window should carry the host
// clipboard. Only the cocoa display syncs QEMU's clipboard with the host's by
// default, and a SPICE VM shares through its SPICE client instead.
func sharesClipboard(cfg *VMConfig, hostOS string) bool {
	return hostOS == "darwin" && !cfg.NoClipboard && !cfg.Headless &&
		cfg.SPICE == nil && cfg.GPU.Mode == GPUVirtio
}

// clipboardOptions returns the options that share the clipboard with the VM,
// or none when the VM opted out or binary cannot do it.
func (m *Manager) clipboardOptions(ctx context.Context, cfg *VMConfig, binary string) []qemu.QemuOptions {
	if !sharesClipboard(cfg, platform.HostOS()) {
		return nil
	}
	if !qemu.SupportsClipboard(ctx, binary) {
		m.provider.Logger().Warn("this QEMU has no qemu-vdagent, so the VM starts without a shared clipboard",
			zap.String("vm", cfg.Name), zap.String("qemu", binary))
		return nil
	}
	return []qemu.QemuOptions{qemu.WithClipboard()}
}
