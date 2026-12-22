//go:build !windows

package vm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLaunchError(t *testing.T) {
	for name, tt := range map[string]struct{ log, want string }{
		"no log":     {"", "without a message"},
		"no display": {"\n=== boot on x ===\nCould not initialize SDL(No available video device) - exiting\n", "WAYLAND_DISPLAY"},
		"other":      {"\n=== boot on x ===\nqemu: could not open disk image\n", "could not open disk image"},
		"old crash":  {"=== boot on x ===\nCould not initialize SDL\n=== boot on y ===\nqemu: no KVM\n", "no KVM"},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "qemu.log")
			if err := os.WriteFile(path, []byte(tt.log), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := launchError("desk", path); !strings.Contains(err.Error(), tt.want) {
				t.Errorf("launchError() = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestFailedLaunchKeepsInstallerISO(t *testing.T) {
	m := newTestManager(t)
	dir := t.TempDir()
	iso := filepath.Join(dir, "installer.iso")
	if err := os.WriteFile(iso, []byte("iso"), 0o600); err != nil {
		t.Fatal(err)
	}
	fake := filepath.Join(dir, "qemu")
	script := "#!/bin/sh\necho 'Could not initialize SDL(No available video device) - exiting'\nexit 1\n"
	if err := os.WriteFile(fake, []byte(script), 0o700); err != nil { //nolint:gosec // G306: the fake QEMU must be executable.
		t.Fatal(err)
	}
	cfg := &VMConfig{
		Name: "desk", Memory: "1G", CPUs: 1, CPUModel: "host", QemuBinary: fake,
		NIC:   NICConfig{Mode: "user", Model: "virtio-net-pci"},
		GPU:   GPUConfig{Mode: GPUVirtio},
		Disks: []DiskConfig{{Path: iso, Interface: "ide", Media: "cdrom", Readonly: true, InstallISO: true}},
	}
	if err := m.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}

	for _, foreground := range []bool{false, true, false} {
		err := m.Start(t.Context(), "desk", foreground)
		if err == nil || !strings.Contains(err.Error(), "WAYLAND_DISPLAY") {
			t.Fatalf("Start(foreground=%v) = %v, want the display error", foreground, err)
		}
		state, err := m.LoadState("desk")
		if err != nil {
			t.Fatal(err)
		}
		if state.Running || state.InstallState != InstallStatePending {
			t.Errorf("state after a failed launch = %+v, want stopped with the install pending", state)
		}
		saved, err := m.LoadConfig("desk")
		if err != nil {
			t.Fatal(err)
		}
		if len(saved.Disks) != 1 {
			t.Fatal("a failed launch removed the installer ISO")
		}
	}
}
