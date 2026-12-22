package vm

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Benehiko/vee/internal/backend"
)

const launchGrace = time.Second

var noDisplayMarkers = []string{
	"Could not initialize SDL",
	"gtk initialization failed",
	"No available video device",
}

func (m *Manager) checkLaunched(cfg *VMConfig, pid int, helpers []int) error {
	if cfg.BackendName() != backend.QEMU || !waitExit(pid, launchGrace) {
		return nil
	}
	for _, helper := range helpers {
		if proc, err := os.FindProcess(helper); err == nil && isAlive(helper) {
			_ = terminateProcess(proc)
		}
	}
	return launchError(cfg.Name, filepath.Join(m.vmDir(cfg.Name), "qemu.log"))
}

func launchError(name, logPath string) error {
	section := latestBootSection(logPath)
	last := ""
	for line := range strings.SplitSeq(section, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "=== boot on ") {
			last = line
		}
	}
	if last == "" {
		return fmt.Errorf("VM %q did not start: QEMU exited at once without a message (log: %s)", name, logPath)
	}
	for _, marker := range noDisplayMarkers {
		if strings.Contains(section, marker) {
			return fmt.Errorf("VM %q did not start: QEMU could not open the VM's window (%s). "+
				"Run vee from a desktop session; over SSH, set WAYLAND_DISPLAY or DISPLAY to a session that is logged in on this machine. "+
				"To run without a window, set headless in: vee config %s", name, last, name)
		}
	}
	return fmt.Errorf("VM %q did not start: QEMU exited with %q (more: vee logs %s)", name, last, name)
}
