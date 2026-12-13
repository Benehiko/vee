package vm

import (
	"testing"

	"github.com/Benehiko/vee/internal/backend"
)

func TestSharesClipboard(t *testing.T) {
	windowed := VMConfig{GPU: GPUConfig{Mode: GPUVirtio}}
	with := func(edit func(*VMConfig)) *VMConfig {
		cfg := windowed
		edit(&cfg)
		return &cfg
	}
	for _, tc := range []struct {
		name   string
		cfg    *VMConfig
		hostOS string
		want   bool
	}{
		{"windowed VM on macOS", &windowed, "darwin", true},
		{"opted out", with(func(c *VMConfig) { c.NoClipboard = true }), "darwin", false},
		{"headless", with(func(c *VMConfig) { c.Headless = true }), "darwin", false},
		{"SPICE", with(func(c *VMConfig) { c.SPICE = &SPICEConfig{} }), "darwin", false},
		{"no display", with(func(c *VMConfig) { c.GPU.Mode = "" }), "darwin", false},
		{"Linux host", &windowed, "linux", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := sharesClipboard(tc.cfg, tc.hostOS); got != tc.want {
				t.Errorf("sharesClipboard() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSetClipboard(t *testing.T) {
	m := newTestManager(t)
	saveVenusTestVM(t, m, GPUConfig{Mode: GPUVirtio})
	for _, share := range []bool{false, true} {
		if err := m.UpdateConfig("desk", SetClipboard(share)); err != nil {
			t.Fatalf("SetClipboard(%v): %v", share, err)
		}
		cfg, err := m.loadConfig("desk")
		if err != nil {
			t.Fatal(err)
		}
		if cfg.NoClipboard == share {
			t.Errorf("after SetClipboard(%v): NoClipboard = %v", share, cfg.NoClipboard)
		}
	}

	cfg, err := m.loadConfig("desk")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Backend = string(backend.VZ)
	if err := m.saveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if err := m.UpdateConfig("desk", SetClipboard(true)); err == nil {
		t.Error("SetClipboard(true) on a vz VM succeeded, want an error")
	}
}
