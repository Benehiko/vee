package vm

import (
	"testing"
	"time"
)

func TestUpdateConfigAppliesEveryChange(t *testing.T) {
	m := newTestManager(t)
	if err := m.saveConfig(&VMConfig{Name: "desk", Memory: "4G", CPUs: 2, CreatedAt: time.Now()}); err != nil {
		t.Fatalf("save config: %v", err)
	}
	if err := m.UpdateConfig("desk", SetMemory("8G"), SetCPUs(6), SetAudio(true)); err != nil {
		t.Fatalf("UpdateConfig: %v", err)
	}
	got, err := m.loadConfig("desk")
	if err != nil {
		t.Fatalf("reload config: %v", err)
	}
	if got.Memory != "8G" || got.CPUs != 6 || !got.Audio {
		t.Errorf("memory %q, cpus %d, audio %t; want 8G, 6, true", got.Memory, got.CPUs, got.Audio)
	}
}

func TestUpdateConfigSavesNothingWhenOneChangeFails(t *testing.T) {
	m := newTestManager(t)
	if err := m.saveConfig(&VMConfig{Name: "desk", Memory: "4G", CPUs: 2, CreatedAt: time.Now()}); err != nil {
		t.Fatalf("save config: %v", err)
	}
	if err := m.UpdateConfig("desk", SetMemory("8G"), SetCPUs(-1)); err == nil {
		t.Fatal("UpdateConfig with a bad cpus value: want an error")
	}
	got, err := m.loadConfig("desk")
	if err != nil {
		t.Fatalf("reload config: %v", err)
	}
	if got.Memory != "4G" || got.CPUs != 2 {
		t.Errorf("memory %q, cpus %d; want the original 4G and 2", got.Memory, got.CPUs)
	}
}
