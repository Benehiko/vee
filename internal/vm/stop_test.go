package vm

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func startSleeper(t *testing.T) *exec.Cmd {
	t.Helper()
	bin, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip("sleep not installed")
	}
	cmd := exec.CommandContext(t.Context(), bin, "60") //nolint:gosec // test-owned command
	if err := cmd.Start(); err != nil {
		t.Fatalf("start sleep: %v", err)
	}
	go func() { _ = cmd.Wait() }()
	return cmd
}

func TestAwaitShutdown(t *testing.T) {
	timing := stopTiming{escalateAfter: 300 * time.Millisecond, grace: time.Second}

	t.Run("guest honours the first request", func(t *testing.T) {
		cmd := startSleeper(t)
		_ = cmd.Process.Kill()
		called := false
		if !awaitShutdown(cmd.Process.Pid, timing, func() error { called = true; return nil }) {
			t.Error("awaitShutdown = false, want true")
		}
		if called {
			t.Error("poweroff was requested from a guest that had already stopped")
		}
	})

	t.Run("guest needs the second request", func(t *testing.T) {
		cmd := startSleeper(t)
		if !awaitShutdown(cmd.Process.Pid, timing, cmd.Process.Kill) {
			t.Error("awaitShutdown = false, want true")
		}
	})

	t.Run("accepted request restarts the grace period", func(t *testing.T) {
		cmd := startSleeper(t)
		ok := awaitShutdown(cmd.Process.Pid, timing, func() error {
			time.Sleep(timing.grace)
			time.AfterFunc(timing.grace/4, func() { _ = cmd.Process.Kill() })
			return nil
		})
		if !ok {
			t.Error("awaitShutdown = false, want true")
		}
	})

	t.Run("guest ignores both requests", func(t *testing.T) {
		cmd := startSleeper(t)
		start := time.Now()
		if awaitShutdown(cmd.Process.Pid, timing, func() error { return errors.New("refused") }) {
			t.Error("awaitShutdown = true for a running process")
		}
		if elapsed := time.Since(start); elapsed > 2*timing.grace {
			t.Errorf("refused poweroff extended the wait to %s", elapsed)
		}
	})
}

func TestForceStopWaitsForExit(t *testing.T) {
	m := newTestManager(t)
	const name = "wedged"
	cmd := startSleeper(t)
	if err := m.SaveConfig(&VMConfig{Name: name}); err != nil {
		t.Fatalf("save config: %v", err)
	}
	if err := m.saveState(name, &VMState{Running: true, PID: cmd.Process.Pid}); err != nil {
		t.Fatalf("save state: %v", err)
	}

	if err := m.ForceStop(t.Context(), name); err != nil {
		t.Fatalf("ForceStop: %v", err)
	}
	if isAlive(cmd.Process.Pid) {
		t.Error("process still alive after ForceStop returned")
	}
	state, err := m.loadState(name)
	if err != nil {
		t.Fatalf("load state: %v", err)
	}
	if state.Running {
		t.Error("state still says running")
	}
}

func TestGuestPoweroffSkipsGuestsWithTheirOwnPath(t *testing.T) {
	m := newTestManager(t)
	if err := m.guestPoweroff(t.Context(), "mac", &VMState{Backend: "vz"}); err == nil {
		t.Error("vz guest: want an error")
	}
	if err := m.SaveConfig(&VMConfig{Name: "win", Template: "windows"}); err != nil {
		t.Fatalf("save config: %v", err)
	}
	if err := m.guestPoweroff(t.Context(), "win", &VMState{}); err == nil {
		t.Error("windows guest: want an error")
	}
}

func TestLinuxGrowHintListsManualSteps(t *testing.T) {
	for _, cfg := range []*VMConfig{{}, {CloudInit: &CloudInitConfig{}}} {
		hint := guestGrowHint(cfg)
		for _, want := range []string{"growpart", "btrfs filesystem resize", "resize2fs", "xfs_growfs"} {
			if !strings.Contains(hint, want) {
				t.Errorf("hint (cloud-init: %v) lacks %q:\n%s", cfg.CloudInit != nil, want, hint)
			}
		}
	}
}

func TestPoweroffAccepted(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "clean exit", want: true},
		{name: "session closed early", err: fmt.Errorf("run: %w", &ssh.ExitMissingError{}), want: true},
		{name: "refused", err: fmt.Errorf("run: %w", &ssh.ExitError{}), want: false},
		{name: "unreachable", err: errors.New("dial tcp: timeout"), want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := poweroffAccepted(tt.err); got != tt.want {
				t.Errorf("poweroffAccepted(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}
