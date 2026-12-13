package vm

import (
	"strings"
	"testing"
	"time"
)

func TestSetAudio(t *testing.T) {
	m := newTestManager(t)
	if err := m.saveConfig(&VMConfig{Name: "desk", Template: "desktop", CreatedAt: time.Now()}); err != nil {
		t.Fatalf("save config: %v", err)
	}
	for _, want := range []bool{true, false} {
		if err := m.UpdateConfig("desk", SetAudio(want)); err != nil {
			t.Fatalf("SetAudio(%t): %v", want, err)
		}
		got, err := m.loadConfig("desk")
		if err != nil {
			t.Fatalf("reload config: %v", err)
		}
		if got.Audio != want {
			t.Errorf("after SetAudio(%t), Audio = %t", want, got.Audio)
		}
	}
}

func TestSetAudioRefusesVZ(t *testing.T) {
	m := newTestManager(t)
	if err := m.saveConfig(&VMConfig{Name: "mac", Template: "macos", Backend: "vz", CreatedAt: time.Now()}); err != nil {
		t.Fatalf("save config: %v", err)
	}
	err := m.UpdateConfig("mac", SetAudio(true))
	if err == nil || !strings.Contains(err.Error(), "qemu") {
		t.Fatalf("SetAudio(true) on a vz VM = %v, want an error naming the qemu backend", err)
	}
	// Turning audio off is always allowed.
	if err := m.UpdateConfig("mac", SetAudio(false)); err != nil {
		t.Errorf("SetAudio(false) on a vz VM: %v", err)
	}
}
