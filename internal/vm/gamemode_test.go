package vm

import (
	"testing"
	"time"
)

func TestSetGameMode(t *testing.T) {
	m := newTestManager(t)
	if err := m.saveConfig(&VMConfig{Name: "desk", Template: "desktop", CreatedAt: time.Now()}); err != nil {
		t.Fatalf("save config: %v", err)
	}
	for _, want := range []bool{true, false} {
		if err := m.UpdateConfig("desk", setGameMode(want, "darwin")); err != nil {
			t.Fatalf("setGameMode(%t): %v", want, err)
		}
		got, err := m.loadConfig("desk")
		if err != nil {
			t.Fatalf("reload config: %v", err)
		}
		if got.GPU.GameMode != want {
			t.Errorf("after setGameMode(%t), GameMode = %t", want, got.GPU.GameMode)
		}
	}
}

func TestSetGameModeRefusesHeadlessVZAndOtherHosts(t *testing.T) {
	m := newTestManager(t)
	for _, tc := range []struct {
		cfg    *VMConfig
		hostOS string
	}{
		{&VMConfig{Name: "srv", Template: "server", Headless: true, CreatedAt: time.Now()}, "darwin"},
		{&VMConfig{Name: "mac", Template: "macos", Backend: "vz", CreatedAt: time.Now()}, "darwin"},
		{&VMConfig{Name: "lin", Template: "desktop", CreatedAt: time.Now()}, "linux"},
	} {
		if err := m.saveConfig(tc.cfg); err != nil {
			t.Fatalf("save config: %v", err)
		}
		if err := m.UpdateConfig(tc.cfg.Name, setGameMode(true, tc.hostOS)); err == nil {
			t.Errorf("setGameMode(%s on %s, true) succeeded, want an error", tc.cfg.Name, tc.hostOS)
		}
		if err := m.UpdateConfig(tc.cfg.Name, setGameMode(false, tc.hostOS)); err != nil {
			t.Errorf("setGameMode(%s on %s, false): %v", tc.cfg.Name, tc.hostOS, err)
		}
	}
}
