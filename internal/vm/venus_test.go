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

func TestValidateVenusHost(t *testing.T) {
	tests := []struct {
		name    string
		goos    string
		cfg     VMConfig
		wantErr bool
	}{
		{name: "venus off on macOS", goos: "darwin", cfg: VMConfig{}},
		{name: "venus on Linux", goos: "linux", cfg: VMConfig{GPU: GPUConfig{Venus: true}}},
		{name: "venus on macOS with bundled QEMU", goos: "darwin", cfg: VMConfig{GPU: GPUConfig{Venus: true}}, wantErr: true},
		{name: "venus on macOS with custom QEMU", goos: "darwin", cfg: VMConfig{GPU: GPUConfig{Venus: true}, QemuBinary: "/opt/qemu/bin/qemu-system-aarch64"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateVenusHost(tt.goos, &tt.cfg)
			if tt.wantErr {
				if !errors.Is(err, ErrVenusUnsupportedHost) {
					t.Fatalf("ValidateVenusHost() = %v, want ErrVenusUnsupportedHost", err)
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

	if err := m.SetVenus("desk", false); err != nil {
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

	err := m.SetVenus("desk", true)
	if err == nil || !strings.Contains(err.Error(), string(GPUVirtio)) {
		t.Fatalf("SetVenus(true) on a GPU-less VM = %v, want an error naming %q", err, GPUVirtio)
	}
}

func TestSetVenusOnFollowsHost(t *testing.T) {
	m := newTestManager(t)
	saveVenusTestVM(t, m, GPUConfig{Mode: GPUVirtio})

	err := m.SetVenus("desk", true)
	if runtime.GOOS == "darwin" {
		if !errors.Is(err, ErrVenusUnsupportedHost) {
			t.Fatalf("SetVenus(true) on macOS = %v, want ErrVenusUnsupportedHost", err)
		}
		return
	}
	if err != nil {
		t.Fatalf("SetVenus(true): %v", err)
	}
	got, err := m.loadConfig("desk")
	if err != nil {
		t.Fatalf("reload config: %v", err)
	}
	if !got.GPU.Venus {
		t.Errorf("GPU config = %+v, want venus on", got.GPU)
	}
}

func TestSetVenusUnknownVM(t *testing.T) {
	m := newTestManager(t)
	if err := m.SetVenus("ghost", false); err == nil {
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
