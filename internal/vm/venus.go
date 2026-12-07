package vm

import (
	"errors"
	"fmt"

	"github.com/Benehiko/vee/internal/platform"
	"github.com/Benehiko/vee/internal/qemu"
	"github.com/Benehiko/vee/internal/qemubin"
)

// ErrVenusUnsupportedHost is returned when a VM asks for Venus on a macOS host
// whose QEMU bundle cannot run it. Callers wrap it with the fix that fits
// their entry point.
var ErrVenusUnsupportedHost = errors.New("this QEMU bundle cannot run Venus (Vulkan-over-virtio) on macOS: " +
	"it ships no virglrenderer render server (libexec/virgl_render_server), so the guest hangs at firmware")

// ErrVenusNeedsMacOS26 is returned when a VM asks for Venus on a macOS host
// older than macOS 26, whose Hypervisor.framework cannot map guest memory at
// the 4K granule Venus blobs need.
var ErrVenusNeedsMacOS26 = errors.New("venus (Vulkan-over-virtio) on macOS needs macOS 26 or later: " +
	"older Hypervisor.framework releases map guest memory in 16K pages only, so the guest cannot map Vulkan memory")

// VenusHost describes the host facts ValidateVenusHost checks.
type VenusHost struct {
	// GOOS is the host operating system ("darwin", "linux", ...).
	GOOS string
	// MacOSMajor is the macOS major version (26 for macOS 26.x), or 0 when
	// unknown.
	MacOSMajor int
	// QemuBinary is the QEMU binary the VM will run, or "" when it is not
	// resolved yet.
	QemuBinary string
}

// CurrentVenusHost returns the VenusHost for this machine with the given QEMU
// binary.
func CurrentVenusHost(qemuBinary string) VenusHost {
	return VenusHost{GOOS: platform.HostOS(), MacOSMajor: macOSMajor(), QemuBinary: qemuBinary}
}

// macOSMajor and installedQemu are swapped in tests.
var (
	macOSMajor    = platform.MacOSMajorVersion
	installedQemu = qemubin.InstalledBinPath
)

// ValidateVenusHost reports whether a VM that asks for Venus can start on
// host. With no QemuBinary only the host checks run, and the start-time call
// checks the bundle.
//
// On macOS, virglrenderer runs Venus in a separate render-server process,
// which vee-qemu bundles from its Venus release on as
// libexec/virgl_render_server. A bundle without it fails virgl
// initialization on the guest's first GPU command: QEMU keeps running but
// drops every later GPU command, and the guest firmware waits on the dead
// adapter forever. A VM with its own qemu_binary may carry a virglrenderer
// that runs Venus in-process, so it skips the bundle check.
//
// Venus guests use 4K pages and map host memory at 4K offsets, which HVF
// supports only from macOS 26 on.
func ValidateVenusHost(host VenusHost, cfg *VMConfig) error {
	if !cfg.GPU.Venus || host.GOOS != "darwin" {
		return nil
	}
	if host.MacOSMajor != 0 && host.MacOSMajor < 26 {
		return ErrVenusNeedsMacOS26
	}
	if cfg.QemuBinary != "" || host.QemuBinary == "" {
		return nil
	}
	if qemu.RenderServerPath(host.QemuBinary) == "" {
		return ErrVenusUnsupportedHost
	}
	return nil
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
		if err := ValidateVenusHost(CurrentVenusHost(installedQemu()), &probe); err != nil {
			return err
		}
	}
	cfg.GPU.Venus = enabled
	if !enabled {
		cfg.GPU.HostMem = ""
	}
	return m.saveConfig(cfg)
}
