package vm

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func sampleConfig(name string) *VMConfig {
	return &VMConfig{
		Name:      name,
		Template:  "desktop",
		Memory:    "8G",
		CPUs:      4,
		QemuEnv:   []string{"MVK_CONFIG_FAST_MATH_ENABLED=0"},
		Disks:     []DiskConfig{{Path: "/tmp/disk.qcow2", Format: "qcow2", Size: "40G"}},
		NIC:       NICConfig{Mode: "user", MAC: "52:54:00:12:34:56"},
		GPU:       GPUConfig{Mode: "virtio", Venus: true, GameMode: true},
		Audio:     true,
		Gamepad:   true,
		CreatedAt: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC),
	}
}

func TestExportImportRoundTrip(t *testing.T) {
	m, _ := newDBTestManager(t)
	want := sampleConfig("desk")
	if err := m.SaveConfig(want); err != nil {
		t.Fatal(err)
	}
	data, err := m.ExportConfig("desk")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.ImportConfig("desk", data); err != nil {
		t.Fatalf("import of an unchanged export: %v", err)
	}
	got, err := m.LoadConfig("desk")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("config changed across export and import:\n got %+v\nwant %+v", got, want)
	}
}

func TestImportAppliesAnEdit(t *testing.T) {
	m, _ := newDBTestManager(t)
	if err := m.SaveConfig(sampleConfig("desk")); err != nil {
		t.Fatal(err)
	}
	data, err := m.ExportConfig("desk")
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(data), "memory: 8G", "memory: 16G", 1)
	if edited == string(data) {
		t.Fatalf("export has no line memory: 8G to edit:\n%s", data)
	}
	if err := m.ImportConfig("desk", []byte(edited)); err != nil {
		t.Fatal(err)
	}
	got, err := m.LoadConfig("desk")
	if err != nil {
		t.Fatal(err)
	}
	if got.Memory != "16G" || got.CPUs != 4 {
		t.Errorf("after import: memory %q cpus %d, want 16G and 4", got.Memory, got.CPUs)
	}
}

func TestImportRefuses(t *testing.T) {
	for _, tc := range []struct {
		name, yaml, want string
	}{
		{"another VM's name", "name: other\nmemory: 8G\n", `describes VM "other"`},
		{"an unknown key", "name: desk\nmemroy: 8G\n", "memroy"},
		{"an unknown backend", "name: desk\nbackend: bhyve\n", "unknown backend"},
		{"a backend change", "name: desk\nbackend: vz\n", "cannot move to vz"},
		{"a bad qemu_env entry", "name: desk\nqemu_env: [NOEQUALS]\n", "want KEY=VALUE"},
		{"an empty file", "", "holds no config"},
		{"two documents", "name: desk\n---\nname: desk\n", "more than one YAML document"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := newDBTestManager(t)
			before := sampleConfig("desk")
			if err := m.SaveConfig(before); err != nil {
				t.Fatal(err)
			}
			err := m.ImportConfig("desk", []byte(tc.yaml))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ImportConfig = %v, want an error containing %q", err, tc.want)
			}
			after, err := m.LoadConfig("desk")
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(after, before) {
				t.Errorf("a refused import changed the saved config")
			}
		})
	}
}

func TestImportFillsNameAndCreatedAt(t *testing.T) {
	m, _ := newDBTestManager(t)
	if err := m.SaveConfig(sampleConfig("desk")); err != nil {
		t.Fatal(err)
	}
	if err := m.ImportConfig("desk", []byte("template: desktop\nmemory: 4G\ncpus: 2\n")); err != nil {
		t.Fatal(err)
	}
	got, err := m.LoadConfig("desk")
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "desk" || !got.CreatedAt.Equal(sampleConfig("desk").CreatedAt) {
		t.Errorf("name %q created_at %v, want desk and the original time", got.Name, got.CreatedAt)
	}
}

func TestImportUnknownVM(t *testing.T) {
	m, _ := newDBTestManager(t)
	if err := m.ImportConfig("ghost", []byte("name: ghost\n")); err == nil {
		t.Error("ImportConfig for a VM that does not exist returned no error")
	}
}
