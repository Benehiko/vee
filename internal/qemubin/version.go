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
// It also ships each bundled library's license.
const PinnedVersion = "qemu-11.1.4-vee4"

// releaseBaseURL is the GitHub Releases download base for vee-qemu assets.
const releaseBaseURL = "https://github.com/Benehiko/vee/releases/download"

// Checksums maps "<os>-<arch>" to the expected SHA-256 of the .tar.gz asset.
// Populated when a release is built. An empty string means no asset is
// published for that platform yet, so Ensure falls back to a system QEMU.
//
// These are the SHA-256 sums of the qemu-11.1.4-vee4 release assets. Each
// bundle ships the QEMU binary plus the edk2/OVMF firmware under share/qemu, so
// with a managed bundle vee needs neither a system QEMU nor an OVMF package.
var Checksums = map[string]string{
	"linux-amd64":   "788e4bde4c94a8a2b74d073c824315c4b857c3d169101cf640e7edab46dada0d",
	"linux-arm64":   "d78ac1c1acdd6038a584393badb4b65a9e6a9f98a048935c611114041e93d077",
	"darwin-arm64":  "9a31071e47c833bdd5a1c99135aa3b0f4baee2f3c1b0f4dd4eef032a88cbf172",
	"windows-amd64": "35b5516fefacf234321d953d988b3756b7b7841bd033cf2a1a62d925cdda2544",
}

// AssetName returns the release asset filename for the given os/arch pair. The
// embedded qemu-system binary name matches the guest architecture native to
// that host arch (qemu-system-aarch64 for arm64, qemu-system-x86_64 for amd64).
func AssetName(goos, goarch string) string {
	binName := platform.QemuBinaryName(platform.GuestArchForHostArch(goarch))
	return binName + "-" + goos + "-" + goarch + ".tar.gz"
}
