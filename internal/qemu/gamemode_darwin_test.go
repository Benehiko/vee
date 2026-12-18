//go:build darwin

package qemu

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

//nolint:gosec // fixed tools and binaries the test itself creates in a temp dir
func runTool(t *testing.T, name string, args ...string) ([]byte, error) {
	t.Helper()
	return exec.CommandContext(t.Context(), name, args...).CombinedOutput()
}

func fakeQEMUBundle(t *testing.T) (root, binary string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"bin", "lib", "libexec"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	binary = filepath.Join(root, "bin", "qemu-system-aarch64")
	if err := copyFile("/usr/bin/true", binary, 0o755); err != nil {
		t.Fatal(err)
	}
	return root, binary
}

func TestGameModeBinaryBuildsGameBundle(t *testing.T) {
	root, binary := fakeQEMUBundle(t)

	exe, err := gameModeBinary(binary)
	if err != nil {
		t.Fatalf("gameModeBinary: %v", err)
	}
	contents := filepath.Join(root, "gamemode", "vee.app", "Contents")
	if want := filepath.Join(contents, "MacOS", "qemu-system-aarch64"); exe != want {
		t.Errorf("exe = %s, want %s", exe, want)
	}
	plist, err := os.ReadFile(filepath.Join(contents, "Info.plist")) //nolint:gosec // test-owned temp dir
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"public.app-category.games", "<string>qemu-system-aarch64</string>"} {
		if !strings.Contains(string(plist), want) {
			t.Errorf("Info.plist lacks %q", want)
		}
	}
	if target, err := os.Readlink(filepath.Join(contents, "lib")); err != nil || target != filepath.Join(root, "lib") {
		t.Errorf("Contents/lib -> %q (%v), want %s", target, err, filepath.Join(root, "lib"))
	}
	if _, err := os.Lstat(filepath.Join(contents, "share")); !os.IsNotExist(err) {
		t.Errorf("Contents/share exists for a bundle without share: %v", err)
	}
	if out, err := runTool(t, "codesign", "--verify", filepath.Join(root, "gamemode", "vee.app")); err != nil {
		t.Errorf("codesign --verify: %v: %s", err, out)
	}
}

func TestGameModeBinaryReusesAndRebuilds(t *testing.T) {
	_, binary := fakeQEMUBundle(t)
	exe, err := gameModeBinary(binary)
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(exe)
	if err != nil {
		t.Fatal(err)
	}
	oldSum, err := fileSHA256(exe)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := gameModeBinary(binary); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(exe)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) {
		t.Error("unchanged binary rebuilt the bundle")
	}

	if err := copyFile("/usr/bin/false", binary, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := gameModeBinary(binary); err != nil {
		t.Fatal(err)
	}
	if sum, err := fileSHA256(exe); err != nil || sum == oldSum {
		t.Errorf("bundle kept the old binary after it changed (sha256 %s, err %v)", sum, err)
	}
}
