package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigExportThenImport(t *testing.T) {
	mgr := setUpConfigTest(t)
	exported, err := runConfig(t, "desk", "--export")
	if err != nil {
		t.Fatalf("vee config --export: %v", err)
	}
	if !strings.Contains(exported, "memory: 4G") {
		t.Fatalf("export lacks memory: 4G:\n%s", exported)
	}
	path := filepath.Join(t.TempDir(), "desk.yaml")
	if err := os.WriteFile(path, []byte(strings.Replace(exported, "memory: 4G", "memory: 12G", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := runConfig(t, "desk", "--import", path)
	if err != nil {
		t.Fatalf("vee config --import: %v", err)
	}
	if out != "imported; takes effect the next time desk starts\n" {
		t.Errorf("output %q", out)
	}
	got, err := mgr.LoadConfig("desk")
	if err != nil {
		t.Fatal(err)
	}
	if got.Memory != "12G" || got.CPUs != 2 {
		t.Errorf("after import: memory %q cpus %d, want 12G and 2", got.Memory, got.CPUs)
	}
}

func TestConfigImportFromStdin(t *testing.T) {
	mgr := setUpConfigTest(t)
	configCmd.SetIn(strings.NewReader("name: desk\ntemplate: desktop\nmemory: 6G\ncpus: 3\n"))
	t.Cleanup(func() { configCmd.SetIn(nil) })
	if _, err := runConfig(t, "desk", "--import", "-"); err != nil {
		t.Fatalf("vee config --import -: %v", err)
	}
	got, err := mgr.LoadConfig("desk")
	if err != nil {
		t.Fatal(err)
	}
	if got.Memory != "6G" || got.CPUs != 3 {
		t.Errorf("after import: memory %q cpus %d, want 6G and 3", got.Memory, got.CPUs)
	}
}

func TestConfigTransferRefuses(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"export with another option", []string{"desk", "--export", "--memory", "8G"}, "cannot be combined with other options"},
		{"export and import", []string{"desk", "--export", "--import", "x.yaml"}, "cannot be combined"},
		{"export without a VM", []string{"--export"}, "need a VM name"},
		{"import without a file", []string{"desk", "--import="}, "needs a file"},
		{"export=false", []string{"desk", "--export=false"}, "does nothing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mgr := setUpConfigTest(t)
			_, err := runConfig(t, tc.args...)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("vee config %q = %v, want an error containing %q", tc.args, err, tc.want)
			}
			got, err := mgr.LoadConfig("desk")
			if err != nil {
				t.Fatal(err)
			}
			if got.Memory != "4G" {
				t.Errorf("a refused call changed memory to %q", got.Memory)
			}
		})
	}
}
