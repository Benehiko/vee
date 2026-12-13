package vm

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func fakeBundle(t *testing.T, withServer bool) string {
	t.Helper()
	root := t.TempDir()
	bin := filepath.Join(root, "bin", "qemu-system-aarch64")
	for _, f := range []string{bin, filepath.Join(root, "libexec", "virgl_render_server")} {
		if f != bin && !withServer {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(f), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return bin
}

func TestValidateVenusHost(t *testing.T) {
	venusBundle := fakeBundle(t, true)
	oldBundle := fakeBundle(t, false)
	venus := GPUConfig{Venus: true}
	tests := []struct {
		name    string
		host    VenusHost
		cfg     VMConfig
		wantErr error
	}{
		{name: "venus off on macOS", host: VenusHost{GOOS: "darwin", MacOSMajor: 15, QemuBinary: oldBundle}},
		{name: "venus on Linux", host: VenusHost{GOOS: "linux"}, cfg: VMConfig{GPU: venus}},
		{name: "venus bundle on macOS 26", host: VenusHost{GOOS: "darwin", MacOSMajor: 26, QemuBinary: venusBundle}, cfg: VMConfig{GPU: venus}},
		{name: "bundle without render server", host: VenusHost{GOOS: "darwin", MacOSMajor: 26, QemuBinary: oldBundle}, cfg: VMConfig{GPU: venus}, wantErr: ErrVenusUnsupportedHost},
		{name: "venus bundle on macOS 15", host: VenusHost{GOOS: "darwin", MacOSMajor: 15, QemuBinary: venusBundle}, cfg: VMConfig{GPU: venus}, wantErr: ErrVenusNeedsMacOS26},
		{name: "unresolved binary checks only the host", host: VenusHost{GOOS: "darwin", MacOSMajor: 26}, cfg: VMConfig{GPU: venus}},
		{name: "custom QEMU skips the bundle check", host: VenusHost{GOOS: "darwin", MacOSMajor: 26, QemuBinary: oldBundle}, cfg: VMConfig{GPU: venus, QemuBinary: "/opt/qemu/bin/qemu-system-aarch64"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateVenusHost(tt.host, &tt.cfg)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("ValidateVenusHost() = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ValidateVenusHost() = %v, want nil", err)
			}
		})
	}
}

func saveVenusTestVM(t *testing.T, m *Manager, gpu GPUConfig) {
	t.Helper()
	cfg := &VMConfig{Name: "desk", Template: "desktop", GPU: gpu, CreatedAt: time.Now()}
	if err := m.saveConfig(cfg); err != nil {
		t.Fatalf("save config: %v", err)
	}
}

// Turning Venus off must also drop host_mem, which only sizes the Venus blob
// window; this is the escape hatch for VMs the start-time check refuses.
func TestSetVenusOffClearsHostMem(t *testing.T) {
	m := newTestManager(t)
	saveVenusTestVM(t, m, GPUConfig{Mode: GPUVirtio, Venus: true, HostMem: "4G"})

	if err := m.UpdateConfig("desk", SetVenus(false)); err != nil {
		t.Fatalf("SetVenus(false): %v", err)
	}
	got, err := m.loadConfig("desk")
	if err != nil {
		t.Fatalf("reload config: %v", err)
	}
	if got.GPU.Venus || got.GPU.HostMem != "" {
		t.Errorf("GPU config = %+v, want venus off and host_mem cleared", got.GPU)
	}
}

func TestSetVenusOnRequiresVirtio(t *testing.T) {
	m := newTestManager(t)
	saveVenusTestVM(t, m, GPUConfig{Mode: GPUNone})

	err := m.UpdateConfig("desk", SetVenus(true))
	if err == nil || !strings.Contains(err.Error(), string(GPUVirtio)) {
		t.Fatalf("SetVenus(true) on a GPU-less VM = %v, want an error naming %q", err, GPUVirtio)
	}
}

func TestSetVenusOnFollowsBundle(t *testing.T) {
	for _, withServer := range []bool{false, true} {
		m := newTestManager(t)
		saveVenusTestVM(t, m, GPUConfig{Mode: GPUVirtio})
		bin := fakeBundle(t, withServer)
		prevQemu, prevMacOS := installedQemu, macOSMajor
		installedQemu = func() string { return bin }
		macOSMajor = func() int { return 26 }
		t.Cleanup(func() { installedQemu, macOSMajor = prevQemu, prevMacOS })

		err := m.UpdateConfig("desk", SetVenus(true))
		if runtime.GOOS == "darwin" && !withServer {
			if !errors.Is(err, ErrVenusUnsupportedHost) {
				t.Fatalf("SetVenus(true) on macOS without a render server = %v, want ErrVenusUnsupportedHost", err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("SetVenus(true) with render server %v: %v", withServer, err)
		}
		got, err := m.loadConfig("desk")
		if err != nil {
			t.Fatalf("reload config: %v", err)
		}
		if !got.GPU.Venus {
			t.Errorf("GPU config = %+v, want venus on", got.GPU)
		}
	}
}

func TestSetVenusUnknownVM(t *testing.T) {
	m := newTestManager(t)
	if err := m.UpdateConfig("ghost", SetVenus(false)); err == nil {
		t.Error("unknown VM: want a not-found error")
	}
}

func TestVirglInitFailure(t *testing.T) {
	const venusFail = "=== boot on 2026-12-05T12:42:20Z ===\n" +
		"proxy: failed to create socket pair: Protocol not supported\n" +
		"failed to initialize venus rendererqemu-system-aarch64: virgl could not be initialized: -1\n"
	tests := []struct {
		name      string
		content   string
		wantErr   bool
		wantVenus bool
	}{
		{name: "missing file"},
		{name: "healthy boot", content: "=== boot on 2026-12-05T12:00:00Z ===\ngl_version 30 - es profile enabled\n"},
		{name: "venus failed", content: venusFail, wantErr: true, wantVenus: true},
		{
			name:    "virgl failed without venus",
			content: "=== boot on 2026-12-05T12:00:00Z ===\nqemu-system-aarch64: virgl could not be initialized: -1\n",
			wantErr: true,
		},
		{
			name:    "old failure, latest boot healthy",
			content: venusFail + "=== boot on 2026-12-05T13:00:00Z ===\ngl_version 30 - es profile enabled\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "qemu.log")
			if tt.content != "" {
				if err := os.WriteFile(path, []byte(tt.content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			err := virglInitFailure("desk", path)
			if !tt.wantErr {
				if err != nil {
					t.Fatalf("virglInitFailure() = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatal("virglInitFailure() = nil, want an error")
			}
			if !strings.Contains(err.Error(), "vee stop desk") {
				t.Errorf("error %q does not tell the user how to stop the VM", err)
			}
			if got := strings.Contains(err.Error(), "--gpu-venus=false"); got != tt.wantVenus {
				t.Errorf("error %q mentions --gpu-venus=false: %v, want %v", err, got, tt.wantVenus)
			}
		})
	}
}
