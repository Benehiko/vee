package vm

import (
	"strings"
	"testing"
	"time"
)

func TestSetFullScreen(t *testing.T) {
	m := newTestManager(t)
	if err := m.saveConfig(&VMConfig{Name: "desk", Template: "desktop", CreatedAt: time.Now()}); err != nil {
		t.Fatalf("save config: %v", err)
	}
	for _, want := range []bool{true, false} {
		if err := m.UpdateConfig("desk", SetFullScreen(want)); err != nil {
			t.Fatalf("SetFullScreen(%t): %v", want, err)
		}
		got, err := m.loadConfig("desk")
		if err != nil {
			t.Fatalf("reload config: %v", err)
		}
		if got.GPU.FullScreen != want {
			t.Errorf("after SetFullScreen(%t), FullScreen = %t", want, got.GPU.FullScreen)
		}
	}
}

func TestSetFullScreenRefusesHeadlessAndVZ(t *testing.T) {
	m := newTestManager(t)
	for _, cfg := range []*VMConfig{
		{Name: "srv", Template: "server", Headless: true, CreatedAt: time.Now()},
		{Name: "mac", Template: "macos", Backend: "vz", CreatedAt: time.Now()},
	} {
		if err := m.saveConfig(cfg); err != nil {
			t.Fatalf("save config: %v", err)
		}
		if err := m.UpdateConfig(cfg.Name, SetFullScreen(true)); err == nil {
			t.Errorf("SetFullScreen(%s, true) succeeded, want an error", cfg.Name)
		}
		if err := m.UpdateConfig(cfg.Name, SetFullScreen(false)); err != nil {
			t.Errorf("SetFullScreen(%s, false): %v", cfg.Name, err)
		}
	}
}

func TestWindowedDisplay(t *testing.T) {
	cfg := &VMConfig{}
	if got := windowedDisplay(cfg, "cocoa,gl=es"); got != "cocoa,gl=es" {
		t.Errorf("windowed display = %q, want it unchanged", got)
	}
	cfg.GPU.FullScreen = true
	if got := windowedDisplay(cfg, "cocoa,gl=es"); !strings.HasSuffix(got, ",full-screen=on") {
		t.Errorf("full-screen display = %q, want a full-screen=on suffix", got)
	}
}
