//go:build darwin

package qemu

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/Benehiko/vee/internal/qemubin"
)

// gameModeInfoPlist marks the bundle as a game. macOS turns on Game Mode for
// a full-screen app in the games category: the game gets first claim on the
// CPU and GPU, and background work gets less.
const gameModeInfoPlist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleIdentifier</key><string>dev.vee.qemu</string>
	<key>CFBundleName</key><string>vee</string>
	<key>CFBundleDisplayName</key><string>vee</string>
	<key>CFBundleExecutable</key><string>%s</string>
	<key>CFBundlePackageType</key><string>APPL</string>
	<key>CFBundleVersion</key><string>1</string>
	<key>CFBundleShortVersionString</key><string>1</string>
	<key>LSApplicationCategoryType</key><string>public.app-category.games</string>
	<key>GCSupportsGameMode</key><true/>
	<key>NSHighResolutionCapable</key><true/>
</dict>
</plist>
`

// gameModeBinary returns a copy of binary inside an app bundle that macOS
// treats as a game. A bare executable never qualifies for Game Mode; only an
// app whose Info.plist names the games category does.
//
// The bundle lives at <root>/gamemode/vee.app, where <root> holds the QEMU
// bundle's bin, lib, libexec and share. Its Contents links to those
// directories, so the copy finds its dylibs (@loader_path/../lib), the render
// server and the firmware as the original does. vee rebuilds the bundle when
// binary changes and signs it ad hoc with the QEMU entitlements.
func gameModeBinary(binary string) (string, error) {
	real, err := filepath.EvalSymlinks(binary)
	if err != nil {
		return "", err
	}
	sum, err := fileSHA256(real)
	if err != nil {
		return "", err
	}
	root := filepath.Dir(filepath.Dir(real))
	dir := filepath.Join(root, "gamemode")
	app := filepath.Join(dir, "vee.app")
	exe := filepath.Join(app, "Contents", "MacOS", filepath.Base(real))
	marker := app + ".sha256"
	if b, err := os.ReadFile(marker); err == nil && string(b) == sum { //nolint:gosec // marker path derived from the QEMU binary's own directory.
		if _, err := os.Stat(exe); err == nil {
			return exe, nil
		}
	}

	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(dir, "vee.app.tmp-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	if err := buildGameModeBundle(tmp, root, real); err != nil {
		return "", err
	}
	if err := os.RemoveAll(app); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, app); err != nil {
		return "", err
	}
	if err := os.WriteFile(marker, []byte(sum), 0o600); err != nil {
		return "", err
	}
	return exe, nil
}

// buildGameModeBundle lays out and signs the app bundle at app.
func buildGameModeBundle(app, root, binary string) error {
	contents := filepath.Join(app, "Contents")
	macos := filepath.Join(contents, "MacOS")
	if err := os.MkdirAll(macos, 0o750); err != nil {
		return err
	}
	exe := filepath.Join(macos, filepath.Base(binary))
	if err := copyFile(binary, exe, 0o755); err != nil {
		return err
	}
	plist := fmt.Sprintf(gameModeInfoPlist, filepath.Base(binary))
	if err := os.WriteFile(filepath.Join(contents, "Info.plist"), []byte(plist), 0o644); err != nil { //nolint:gosec // Info.plist must be readable by LaunchServices.
		return err
	}
	for _, d := range []string{"lib", "libexec", "share"} {
		target := filepath.Join(root, d)
		if _, err := os.Stat(target); err != nil {
			continue
		}
		if err := os.Symlink(target, filepath.Join(contents, d)); err != nil {
			return err
		}
	}
	return qemubin.Sign(exe)
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path) //nolint:gosec // the QEMU binary vee is about to start.
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src) //nolint:gosec // the QEMU binary vee is about to start.
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode) //nolint:gosec // dst is inside vee's own bundle directory.
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
