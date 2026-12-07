//go:build darwin

package qemu

import (
	"os"
	"path/filepath"

	"go.uber.org/zap"
)

// dyldDefaultFallback is dyld's built-in DYLD_FALLBACK_LIBRARY_PATH. Setting
// the variable replaces it, so vee appends it after the bundle's lib dir.
const dyldDefaultFallback = "/usr/local/lib:/usr/lib"

// qemuEnv returns the environment for the QEMU child process. The vee-qemu
// bundle carries its own dylibs and QEMU finds them through its install
// paths, so most bundles inherit the parent environment unchanged (nil).
//
// A bundle that ships the virglrenderer render server needs two additions
// for Venus. virglrenderer looks for the server at the path it was built
// with, which does not exist outside the build machine, so
// RENDER_SERVER_EXEC_PATH points it at the bundled copy. The server then
// dlopens the Vulkan loader by leaf name (libvulkan.1.dylib), which dyld
// resolves only through DYLD_FALLBACK_LIBRARY_PATH; the bundle links that
// name to MoltenVK in its lib dir. Values the user already set win.
func qemuEnv(binary string) []string {
	server := RenderServerPath(binary)
	if server == "" {
		return nil
	}
	env := os.Environ()
	if os.Getenv("RENDER_SERVER_EXEC_PATH") == "" {
		env = append(env, "RENDER_SERVER_EXEC_PATH="+server)
	}
	if os.Getenv("DYLD_FALLBACK_LIBRARY_PATH") == "" {
		lib := filepath.Join(filepath.Dir(filepath.Dir(binary)), "lib")
		env = append(env, "DYLD_FALLBACK_LIBRARY_PATH="+lib+":"+dyldDefaultFallback)
	}
	return env
}

// applyVFIOLimits is a no-op on macOS. VFIO PCI passthrough is a Linux kernel
// feature with no Hypervisor.framework equivalent, so no guest RAM is ever
// DMA-mapped into an IOMMU and there is no RLIMIT_MEMLOCK to raise. Passthrough
// requests are rejected earlier (see the VM manager), but warn defensively if a
// VFIO device somehow reached this point.
func (q *BaseMachine) applyVFIOLimits(_ int) error {
	if len(q.vfioDevices) > 0 {
		q.provider.Logger().Warn("VFIO devices configured but VFIO is unsupported on macOS — ignoring",
			zap.String("machine", q.name),
			zap.Int("vfio_devices", len(q.vfioDevices)),
		)
	}
	return nil
}

// applyCPUPinning is a no-op on macOS. Pinning relies on taskset and
// /proc/<pid>/task, neither of which exists on Darwin; Hypervisor.framework
// does not expose stable per-vCPU host threads to pin. Warn if pinning was
// requested so the user understands it is being ignored.
func (q *BaseMachine) applyCPUPinning(pid int) {
	if len(q.cpuPinning) > 0 {
		q.provider.Logger().Warn("CPU pinning requested but is unsupported on macOS — ignoring",
			zap.String("machine", q.name),
			zap.Int("pid", pid),
		)
	}
}
