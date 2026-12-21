package cmd

import (
	"bytes"
	"database/sql"
	"slices"
	"testing"

	"github.com/spf13/pflag"
	"go.uber.org/zap"

	"github.com/Benehiko/vee/internal/vm"
	"github.com/Benehiko/vee/provider"
)

type configTestProvider struct{ cfg *provider.Config }

func (p *configTestProvider) Config() *provider.Config { return p.cfg }
func (p *configTestProvider) Logger() *zap.Logger      { return zap.NewNop() }
func (p *configTestProvider) DB() *sql.DB              { return nil }

func setUpConfigTest(t *testing.T) *vm.Manager {
	t.Helper()
	orig := prov
	prov = &configTestProvider{cfg: &provider.Config{StoragePath: t.TempDir()}}
	t.Cleanup(func() { prov = orig })
	mgr := vm.NewManager(prov)
	if err := mgr.SaveConfig(&vm.VMConfig{Name: "desk", Template: "desktop", Memory: "4G", CPUs: 2}); err != nil {
		t.Fatalf("save config: %v", err)
	}
	return mgr
}

func runConfig(t *testing.T, args ...string) (string, error) {
	t.Helper()
	for _, o := range configOptions {
		for _, f := range o.flags {
			configCmd.Flags().Lookup(f).Changed = false
		}
	}
	for _, f := range configTransferFlags {
		configCmd.Flags().Lookup(f).Changed = false
	}
	configExport, configImport = false, ""
	if err := configCmd.ParseFlags(args); err != nil {
		t.Fatalf("parse %q: %v", args, err)
	}
	var out bytes.Buffer
	configCmd.SetOut(&out)
	configCmd.SetContext(t.Context())
	t.Cleanup(func() { configCmd.SetOut(nil) })
	err := configCmd.RunE(configCmd, configCmd.Flags().Args())
	return out.String(), err
}

func TestConfigAppliesEveryOption(t *testing.T) {
	mgr := setUpConfigTest(t)
	out, err := runConfig(t, "desk", "--memory", "16G", "--cpus", "8", "--audio", "--clipboard=false", "--qemu-env", "A=1")
	if err != nil {
		t.Fatalf("vee config: %v", err)
	}
	got, err := mgr.LoadConfig("desk")
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if got.Memory != "16G" || got.CPUs != 8 || !got.Audio || !got.NoClipboard || !slices.Equal(got.QemuEnv, []string{"A=1"}) {
		t.Errorf("saved memory %q, cpus %d, audio %t, no_clipboard %t, qemu_env %q", got.Memory, got.CPUs, got.Audio, got.NoClipboard, got.QemuEnv)
	}
	want := "memory set to 16G\ncpus set to 8\nqemu_env is now A=1\naudio turned on\nclipboard sharing turned off\n" +
		"saved; takes effect the next time desk starts\n"
	if out != want {
		t.Errorf("output:\n%s\nwant:\n%s", out, want)
	}
}

func TestConfigSavesNothingWhenOneOptionFails(t *testing.T) {
	mgr := setUpConfigTest(t)
	if _, err := runConfig(t, "desk", "--memory", "16G", "--nic-mode", "pigeon"); err == nil {
		t.Fatal("vee config with a bad nic mode: want an error")
	}
	got, err := mgr.LoadConfig("desk")
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if got.Memory != "4G" {
		t.Errorf("memory = %q, want the original 4G", got.Memory)
	}
}

func TestConfigOptionNeedsVMName(t *testing.T) {
	setUpConfigTest(t)
	if _, err := runConfig(t, "--memory", "16G"); err == nil {
		t.Fatal("vee config --memory without a VM: want an error")
	}
}

func TestConfigOptionsCoverEveryFlag(t *testing.T) {
	var covered []string
	for _, o := range configOptions {
		covered = append(covered, o.flags...)
	}
	covered = append(covered, configTransferFlags...)
	configCmd.LocalNonPersistentFlags().VisitAll(func(f *pflag.Flag) {
		if f.Name != "help" && !slices.Contains(covered, f.Name) {
			t.Errorf("--%s has no entry in configOptions", f.Name)
		}
	})
}
