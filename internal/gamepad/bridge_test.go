//go:build !windows

package gamepad

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func bridgeRun(t *testing.T, helper, agent string) (received string, stop func()) {
	t.Helper()
	received = filepath.Join(t.TempDir(), "received")
	script := func(ctx context.Context, s string) *exec.Cmd {
		return exec.CommandContext(ctx, "/bin/sh", "-c", s, "sh", received) //nolint:gosec
	}
	b := Bridge{
		Helper: func(ctx context.Context) (*exec.Cmd, error) { return script(ctx, helper), nil },
		Agent:  func(ctx context.Context) (*exec.Cmd, error) { return script(ctx, agent), nil },
		Retry:  10 * time.Millisecond,
		Logf:   t.Logf,
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); b.Run(ctx) }()
	stop = func() {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("Run did not return after its context ended")
		}
	}
	t.Cleanup(stop)
	return received, stop
}

func waitFor(t *testing.T, path string, ok func(string) bool) {
	t.Helper()
	var got string
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		b, _ := os.ReadFile(path) //nolint:gosec
		if got = string(b); ok(got) {
			return
		}
	}
	t.Fatalf("the agent received %q", got)
}

func TestBridgeStartsAgentWhenControllerConnects(t *testing.T) {
	received, stop := bridgeRun(t,
		`echo "C Xbox"; echo "S 1 0 0 0 0 0 0 0 0"; echo D; echo "C Xbox"; exec cat`,
		`echo start >> "$1"; exec cat >> "$1"`)
	want := "start\nC Xbox\nS 1 0 0 0 0 0 0 0 0\nD\nC Xbox\n"
	waitFor(t, received, func(s string) bool { return s == want })
	stop()
}

func TestBridgeStartsNoAgentWithoutController(t *testing.T) {
	received, stop := bridgeRun(t, `exec cat`, `echo start >> "$1"; exec cat >> "$1"`)
	time.Sleep(200 * time.Millisecond)
	stop()
	if _, err := os.Stat(received); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the agent ran with no controller connected (stat: %v)", err)
	}
}

func TestBridgeRestartsFailedAgentWithCurrentState(t *testing.T) {
	received, _ := bridgeRun(t,
		`echo "C Xbox"; echo "S 1 0 0 0 0 0 0 0 0"; exec cat`,
		`if [ ! -e "$1.failed" ]; then touch "$1.failed"; sleep 0.2; exit 1; fi; exec cat >> "$1"`)
	waitFor(t, received, func(s string) bool { return s == "C Xbox\nS 1 0 0 0 0 0 0 0 0\n" })
}

func TestBridgeRestartsHelper(t *testing.T) {
	received, _ := bridgeRun(t, `echo "C Xbox"; sleep 0.1`, `echo start >> "$1"; exec cat >/dev/null`)
	waitFor(t, received, func(s string) bool { return strings.Count(s, "start") >= 2 })
}

func TestTryLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), LockFile)
	release, err := TryLock(path)
	if err != nil {
		t.Fatalf("TryLock: %v", err)
	}
	if _, err := TryLock(path); !errors.Is(err, ErrLocked) {
		t.Fatalf("second TryLock = %v, want ErrLocked", err)
	}
	release()
	release, err = TryLock(path)
	if err != nil {
		t.Fatalf("TryLock after release: %v", err)
	}
	release()
}

func TestBridgeStopsWhileHelperOutputStaysOpen(t *testing.T) {
	received, stop := bridgeRun(t,
		`trap "" INT; sleep 6 & echo "C Xbox"; wait`,
		`echo start >> "$1"; exec cat >/dev/null`)
	waitFor(t, received, func(s string) bool { return s == "start\n" })
	begin := time.Now()
	stop()
	if took := time.Since(begin); took > 5*time.Second {
		t.Errorf("Run took %s to stop; it waited for the helper's output to close", took)
	}
}
