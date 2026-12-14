package vm

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/Benehiko/vee/internal/backend"
)

const (
	// macShutdownCmd is the one command the provisioned sudoers rule of a
	// macOS guest allows.
	macShutdownCmd = "sudo -n /sbin/shutdown -h now"
	// linuxShutdownCmd starts the poweroff target instead of calling
	// "systemctl poweroff", which goes through logind and is refused while a
	// program holds a shutdown inhibitor, even for root. The alternative is a
	// SIGKILL, which is worse for that program. The fallback covers guests
	// without systemd.
	linuxShutdownCmd = "sudo -n systemctl start poweroff.target --job-mode=replace-irreversibly --no-block || sudo -n /sbin/poweroff"
)

const (
	guestPoweroffTimeout = 10 * time.Second
	killTimeout          = 10 * time.Second
	exitPollInterval     = 200 * time.Millisecond
)

// stopTiming bounds the wait for a guest to power off.
type stopTiming struct {
	// escalateAfter is how long the guest gets to act on the first request.
	escalateAfter time.Duration
	// grace is the total wait, restarted once the guest accepts the second
	// request.
	grace time.Duration
}

var defaultStopTiming = stopTiming{escalateAfter: 10 * time.Second, grace: 30 * time.Second}

// awaitShutdown waits for pid to exit after a powerdown request and reports
// whether it did. If the guest is still up after escalateAfter it calls
// poweroff once: a desktop guest answers the ACPI power button with a
// confirmation dialog, which nobody may be there to click.
func awaitShutdown(pid int, t stopTiming, poweroff func() error) bool {
	deadline := time.Now().Add(t.grace)
	if waitExit(pid, t.escalateAfter) {
		return true
	}
	if err := poweroff(); err == nil {
		deadline = time.Now().Add(t.grace)
	}
	return waitExit(pid, time.Until(deadline))
}

// waitExit polls until pid is gone and reports whether that happened within
// timeout.
func waitExit(pid int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for isAlive(pid) {
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(exitPollInterval)
	}
	return true
}

// killAndWait SIGKILLs pid and waits until it is gone. A killed QEMU keeps its
// disk image locked until it has exited, so callers must not touch the image
// before then.
func killAndWait(pid int) error {
	if !isAlive(pid) {
		return nil
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	if err := proc.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return fmt.Errorf("kill process %d: %w", pid, err)
	}
	if !waitExit(pid, killTimeout) {
		return fmt.Errorf("process %d is still running %s after SIGKILL", pid, killTimeout)
	}
	return nil
}

// guestPoweroff asks a QEMU guest to power itself off over SSH. vz guests get
// the same request from gracefulShutdown, and Windows acts on the ACPI power
// button by itself.
func (m *Manager) guestPoweroff(ctx context.Context, name string, state *VMState) error {
	if state.BackendName() == backend.VZ {
		return errors.New("vz guests are asked over ssh first")
	}
	cfg, err := m.loadConfig(name)
	if err != nil {
		return err
	}
	if cfg.WindowsGuest() {
		return errors.New("windows guests act on the power button")
	}
	_, err = m.GuestRun(ctx, name, linuxShutdownCmd, guestPoweroffTimeout)
	if poweroffAccepted(err) {
		return nil
	}
	return err
}

// poweroffAccepted reports whether the outcome of a poweroff command means the
// guest is going down. The shutdown can end the SSH session before the command
// reports an exit status, or kill the command with a signal.
func poweroffAccepted(err error) bool {
	if err == nil {
		return true
	}
	if _, ok := errors.AsType[*ssh.ExitMissingError](err); ok {
		return true
	}
	exitErr, ok := errors.AsType[*ssh.ExitError](err)
	return ok && exitErr.Signal() != ""
}
