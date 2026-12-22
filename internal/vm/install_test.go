package vm

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWaitReadyFollowsScriptedInstall(t *testing.T) {
	const deadPID = 1 << 30
	for name, tt := range map[string]struct {
		serial, wantErr, wantState string
		pid                        int
	}{
		"finished":      {"==> vee-install: stage=done\n", "", InstallStateReady, deadPID},
		"interrupted":   {"==> vee-install: stage=pacstrap\n", "before its install finished", InstallStatePending, deadPID},
		"still running": {"==> vee-install: stage=pacstrap\n", "still installing", InstallStatePending, os.Getpid()},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ln, err := net.Listen("tcp", "127.0.0.1:0") //nolint:noctx // a test listener that stands in for the live ISO's sshd.
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = ln.Close() })

			m := newTestManager(t)
			if err := m.SaveConfig(&VMConfig{Name: "arch", CloudInit: &CloudInitConfig{}, Disks: []DiskConfig{{Media: "cdrom", InstallISO: true}}}); err != nil {
				t.Fatal(err)
			}
			if err := m.SaveState("arch", &VMState{Running: true, PID: tt.pid, SSHPort: ln.Addr().(*net.TCPAddr).Port, InstallState: InstallStatePending}); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(m.vmDir("arch"), "serial.log"), []byte(tt.serial), 0o600); err != nil {
				t.Fatal(err)
			}

			err = m.WaitReady(t.Context(), "arch", time.Second)
			if tt.wantErr == "" && err != nil || tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Errorf("WaitReady() = %v, want %q", err, tt.wantErr)
			}
			if _, err := m.List(); err != nil {
				t.Fatal(err)
			}
			state, err := m.LoadState("arch")
			if err != nil {
				t.Fatal(err)
			}
			if state.InstallState != tt.wantState {
				t.Errorf("install state = %q, want %q", state.InstallState, tt.wantState)
			}
		})
	}
}

func TestStoppedInstallState(t *testing.T) {
	iso := []DiskConfig{{Media: "cdrom", InstallISO: true}}
	scripted := &VMConfig{Name: "arch", CloudInit: &CloudInitConfig{}, Disks: iso}
	manual := &VMConfig{Name: "bazzite", Disks: iso}

	for name, tt := range map[string]struct {
		cfg    *VMConfig
		state  string
		serial string
		want   string
	}{
		"finished":        {scripted, InstallStatePending, "==> vee-install: stage=done\n", InstallStateReady},
		"interrupted":     {scripted, InstallStatePending, "==> vee-install: stage=pacstrap\n", InstallStatePending},
		"failed":          {scripted, InstallStatePending, "==> vee-install: FAILED at line 9 (exit 1)\n", InstallStatePending},
		"other installer": {manual, InstallStatePending, "", InstallStateReady},
		"installed":       {scripted, InstallStateReady, "", InstallStateReady},
		"never started":   {scripted, "", "", ""},
		"config is gone":  {nil, InstallStatePending, "", InstallStateReady},
	} {
		t.Run(name, func(t *testing.T) {
			m := newTestManager(t)
			dir := m.vmDir("arch")
			if err := os.MkdirAll(dir, 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "serial.log"), []byte(tt.serial), 0o600); err != nil {
				t.Fatal(err)
			}
			if got := m.stoppedInstallState("arch", tt.cfg, &VMState{InstallState: tt.state}); got != tt.want {
				t.Errorf("stoppedInstallState() = %q, want %q", got, tt.want)
			}
		})
	}
}
