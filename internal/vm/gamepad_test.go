package vm

import (
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Benehiko/vee/internal/gamepad"
)

func TestValidateGamepad(t *testing.T) {
	tests := []struct {
		name, hostOS string
		cfg          VMConfig
		wantErr      string
	}{
		{name: "linux guest on a mac", hostOS: "darwin", cfg: VMConfig{Template: "desktop"}},
		{name: "linux vz guest on a mac", hostOS: "darwin", cfg: VMConfig{Template: "desktop", Backend: "vz"}},
		{name: "windows guest", hostOS: "darwin", cfg: VMConfig{Template: "windows"}, wantErr: "Linux guest"},
		{name: "macos guest", hostOS: "darwin", cfg: VMConfig{Template: "macos", MacOS: &MacOSConfig{}}, wantErr: "Linux guest"},
		{name: "linux host", hostOS: "linux", cfg: VMConfig{Template: "desktop"}, wantErr: "macOS host"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateGamepad(&tt.cfg, tt.hostOS)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("ValidateGamepad() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("ValidateGamepad() = %v, want an error naming %q", err, tt.wantErr)
			}
		})
	}
}

func TestGamepadWantedFollowsConfigAndState(t *testing.T) {
	m := newTestManager(t)
	for _, tt := range []struct {
		option, running, want bool
	}{
		{option: true, running: true, want: true},
		{option: true, running: false, want: false},
		{option: false, running: true, want: false},
	} {
		if err := m.saveConfig(&VMConfig{Name: "desk", Gamepad: tt.option, CreatedAt: time.Now()}); err != nil {
			t.Fatalf("save config: %v", err)
		}
		if err := m.saveState("desk", &VMState{Running: tt.running, PID: os.Getpid()}); err != nil {
			t.Fatalf("save state: %v", err)
		}
		got, err := m.GamepadWanted("desk")
		if err != nil || got != tt.want {
			t.Errorf("option %t, running %t: GamepadWanted() = %t, %v; want %t", tt.option, tt.running, got, err, tt.want)
		}
	}
}

func TestReconcileGamepadBridgesSkipsLockedVM(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the bridge runs on macOS hosts only")
	}
	m := newTestManager(t)
	var spawned []string
	orig := spawnGamepadBridge
	spawnGamepadBridge = func(name, _ string) error {
		spawned = append(spawned, name)
		return nil
	}
	t.Cleanup(func() { spawnGamepadBridge = orig })

	if err := m.saveConfig(&VMConfig{Name: "desk", Template: "desktop", Gamepad: true, CreatedAt: time.Now()}); err != nil {
		t.Fatalf("save config: %v", err)
	}
	if err := m.saveState("desk", &VMState{Running: true, PID: os.Getpid()}); err != nil {
		t.Fatalf("save state: %v", err)
	}

	m.reconcileGamepadBridges()
	if len(spawned) != 1 || spawned[0] != "desk" {
		t.Fatalf("spawned = %q, want one bridge for desk", spawned)
	}

	release, err := gamepad.TryLock(m.GamepadLockPath("desk"))
	if err != nil {
		t.Fatalf("take lock: %v", err)
	}
	defer release()
	m.reconcileGamepadBridges()
	if len(spawned) != 1 {
		t.Errorf("a VM with a bridge got another one: spawned = %q", spawned)
	}
}
