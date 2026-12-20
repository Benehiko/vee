package qemubin

import "github.com/Benehiko/vee/internal/platform"

// PinnedVersion is the vee-qemu release tag to download.
// Update this (and Checksums) when a new QEMU build is published.
//
// Pinned to QEMU 11.1: 11.1 brings HVF EL2 (nested virtualization — vee's
// --nested) and Apple's in-kernel vGIC on Apple Silicon hosts, and the macOS
// bundle compiles against the startergo virglrenderer 1.x stack. vee2 adds
// the cocoa OpenGL patch (upstream ui/cocoa is 2D-only), so
// `-display cocoa,gl=es` has a windowed sink and desktop guests render on
// ANGLE/Metal instead of tripping the manager's GL-less retry. vee3 makes
// the macOS bundle Venus capable (UTM's virglrenderer and MoltenVK, a bundled
// render server, the blob-alignment patch) and paces its display: GL fences
// are polled every 1 ms and App Nap no longer delays guest timers. vee4
// moves to QEMU 11.1.4 and runs DirectX 12 games over Venus: blobs map as
// subregions under HVF, patched SPIRV-Cross emits MSL Metal accepts, and
// MoltenVK keeps destroyed resources resident until earlier GPU work ends.
// It also ships each bundled library's license. vee5 patches virglrenderer
// to read resource table entries under their lock, so multi-ring Venus
// guests no longer lose their context. vee6 adds what more games need (64-bit
// atomics, indirect-count draws, color depth images and a depth-clip extension
// in MoltenVK), compiles shaders faster, includes the qemu-vdagent chardev for
// the shared clipboard, and accepts resources in fragmented guest memory.
// vee7 keeps games running when Metal rejects a shader or a pipeline (compute
// shaders are retried without Metal's optimizer, and the draws of a failed
// pipeline are dropped), passes gl_DrawID to vertex shaders, keeps garbage
// dispatch sizes from hanging the GPU, and runs QEMU and the render server at
// user-interactive QoS, so macOS moves them back to the performance cores
// under thermal pressure.
const PinnedVersion = "qemu-11.1.4-vee7"

// releaseBaseURL is the GitHub Releases download base for vee-qemu assets.
const releaseBaseURL = "https://github.com/Benehiko/vee/releases/download"

// Checksums maps "<os>-<arch>" to the expected SHA-256 of the .tar.gz asset.
// Populated when a release is built. An empty string means no asset is
// published for that platform yet, so Ensure falls back to a system QEMU.
//
// These are the SHA-256 sums of the qemu-11.1.4-vee7 release assets. Each
// bundle ships the QEMU binary plus the edk2/OVMF firmware under share/qemu, so
// with a managed bundle vee needs neither a system QEMU nor an OVMF package.
var Checksums = map[string]string{
	"linux-amd64":   "a6dee3975f6f28215c788d339dc0fa014ccf0b47ede65e0c66b98250ad98551d",
	"linux-arm64":   "ec19bb189b1559eab89e6e8dd27a5b330cb21bc855ba95077d6ccc4e8db11301",
	"darwin-arm64":  "316eee6b97b65fb95890b0772af814ea492c8c6305e5c1b8458cba38cba27082",
	"windows-amd64": "0afdd4f5a7607a5d2ed84c18bd9cff217ed777577e51afb838127d88f31ae8d1",
}

// AssetName returns the release asset filename for the given os/arch pair. The
// embedded qemu-system binary name matches the guest architecture native to
// that host arch (qemu-system-aarch64 for arm64, qemu-system-x86_64 for amd64).
func AssetName(goos, goarch string) string {
	binName := platform.QemuBinaryName(platform.GuestArchForHostArch(goarch))
	return binName + "-" + goos + "-" + goarch + ".tar.gz"
}
