package qemubin

import "github.com/Benehiko/vee/internal/platform"

// PinnedVersion is the vee-qemu release tag to download.
// Update this (and Checksums) when a new QEMU build is published.
//
// Pinned to QEMU 11.1.0: 11.1 brings HVF EL2 (nested virtualization — vee's
// --nested) and Apple's in-kernel vGIC on Apple Silicon hosts, and the macOS
// bundle compiles against the startergo virglrenderer 1.x stack. vee2 adds
// the cocoa OpenGL patch (upstream ui/cocoa is 2D-only), so
// `-display cocoa,gl=es` has a windowed sink and desktop guests render on
// ANGLE/Metal instead of tripping the manager's GL-less retry. vee3 makes
// the macOS bundle Venus capable (UTM's virglrenderer and MoltenVK, a bundled
// render server, the blob-alignment patch) and paces its display: GL fences
// are polled every 1 ms and App Nap no longer delays guest timers.
const PinnedVersion = "qemu-11.1.0-vee3"

// releaseBaseURL is the GitHub Releases download base for vee-qemu assets.
const releaseBaseURL = "https://github.com/Benehiko/vee/releases/download"

// Checksums maps "<os>-<arch>" to the expected SHA-256 of the .tar.gz asset.
// Populated when a release is built. An empty string means no asset is
// published for that platform yet, so Ensure falls back to a system QEMU.
//
// These are the SHA-256 sums of the qemu-11.1.0-vee3 release assets. Each
// bundle ships the QEMU binary plus the edk2/OVMF firmware under share/qemu, so
// with a managed bundle vee needs neither a system QEMU nor an OVMF package.
var Checksums = map[string]string{
	"linux-amd64":   "0c345bddeffca487cf6c79b872d4987831833bd308d6962b6cba97afb17d579f",
	"linux-arm64":   "f60e302e433376fd695f780e9d2986d1d0761bf5e76374c4ed11da33f61b4953",
	"darwin-arm64":  "457da5eb8c7442a3c1d5790b2be23a3e43c2bfe26627af4026e9c1f17e83028a",
	"windows-amd64": "263e1808563ce53e2c3f40ec244a3017e82ab7c206f4528664f63cee911a9770",
}

// AssetName returns the release asset filename for the given os/arch pair. The
// embedded qemu-system binary name matches the guest architecture native to
// that host arch (qemu-system-aarch64 for arm64, qemu-system-x86_64 for amd64).
func AssetName(goos, goarch string) string {
	binName := platform.QemuBinaryName(platform.GuestArchForHostArch(goarch))
	return binName + "-" + goos + "-" + goarch + ".tar.gz"
}
