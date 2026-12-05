package vm

import (
	"errors"
	"fmt"

	"github.com/Benehiko/vee/internal/platform"
)

// ErrVenusUnsupportedHost is returned when a VM asks for Venus on a host where
// vee's bundled QEMU cannot run it. Callers wrap it with the fix that fits
// their entry point.
var ErrVenusUnsupportedHost = errors.New("vee's bundled QEMU cannot run Venus (Vulkan-over-virtio) on macOS: " +
	"its virglrenderer needs AF_UNIX SOCK_SEQPACKET sockets, which macOS lacks, so the guest hangs at firmware")

// ValidateVenusHost reports whether a VM that asks for Venus can start on a
// host running goos.
//
// The virglrenderer bundled with vee runs Venus in a separate render-server
// process, reached over an AF_UNIX SOCK_SEQPACKET socketpair. macOS does not
// implement SOCK_SEQPACKET for AF_UNIX (socketpair fails with EPROTONOSUPPORT),
// so virgl initialization fails on the guest's first GPU command. QEMU keeps
// running but drops every later GPU command, and the guest firmware waits on
// the dead adapter forever. A VM with its own qemu_binary may carry a
// virglrenderer that runs Venus in-process, so it is let through.
func ValidateVenusHost(goos string, cfg *VMConfig) error {
	if !cfg.GPU.Venus || goos != "darwin" || cfg.QemuBinary != "" {
		return nil
	}
	return ErrVenusUnsupportedHost
}

// SetVenus turns the Venus (Vulkan-over-virtio) path on or off for a
// virtio-GPU VM. Turning it off also clears host_mem, which only sizes the
// Venus blob window. QEMU fixes the GPU device at launch, so the change
// applies on the next start.
func (m *Manager) SetVenus(name string, enabled bool) error {
	cfg, err := m.loadConfig(name)
	if err != nil {
		return err
	}
	if enabled {
		if cfg.GPU.Mode != GPUVirtio {
			return fmt.Errorf("venus applies to GPU mode %q only (this VM is %q)", GPUVirtio, cfg.GPU.Mode)
		}
		probe := *cfg
		probe.GPU.Venus = true
		if err := ValidateVenusHost(platform.HostOS(), &probe); err != nil {
			return err
		}
	}
	cfg.GPU.Venus = enabled
	if !enabled {
		cfg.GPU.HostMem = ""
	}
	return m.saveConfig(cfg)
}
