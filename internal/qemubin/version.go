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
// guests no longer lose their context.
const PinnedVersion = "qemu-11.1.4-vee5"

// releaseBaseURL is the GitHub Releases download base for vee-qemu assets.
const releaseBaseURL = "https://github.com/Benehiko/vee/releases/download"

// Checksums maps "<os>-<arch>" to the expected SHA-256 of the .tar.gz asset.
// Populated when a release is built. An empty string means no asset is
// published for that platform yet, so Ensure falls back to a system QEMU.
//
// These are the SHA-256 sums of the qemu-11.1.4-vee5 release assets. Each
// bundle ships the QEMU binary plus the edk2/OVMF firmware under share/qemu, so
// with a managed bundle vee needs neither a system QEMU nor an OVMF package.
var Checksums = map[string]string{
	"linux-amd64":   "2dcc291ee0e3976f1fe6bb3d6b043a94447ad5e7ccf526ea276c22ca280c1e92",
	"linux-arm64":   "2a100e58ff5b9145ddd2d09d79ab6eb8e0d3c6f879bb952cc99416895d9e3b8d",
	"darwin-arm64":  "364ac40740ccfd8b161d0434bf869997915ae9c4c663046c6d93e470aff79af6",
	"windows-amd64": "b6a56e07bbb71097da9e3a634c7ac2c11f18dc33f5775a7d5ec0057d1159b9e2",
}

// AssetName returns the release asset filename for the given os/arch pair. The
// embedded qemu-system binary name matches the guest architecture native to
// that host arch (qemu-system-aarch64 for arm64, qemu-system-x86_64 for amd64).
func AssetName(goos, goarch string) string {
	binName := platform.QemuBinaryName(platform.GuestArchForHostArch(goarch))
	return binName + "-" + goos + "-" + goarch + ".tar.gz"
}
