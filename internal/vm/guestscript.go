package vm

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// GuestScript returns an ssh command that runs a POSIX shell script in a
// running Linux guest as its login user. The caller sets the streams, so it
// can feed the script data and read its output as it arrives. script must not
// contain single quotes: they carry it past the login shell, which need not be
// a POSIX one.
func (m *Manager) GuestScript(ctx context.Context, name, script string) (*exec.Cmd, error) {
	if strings.Contains(script, "'") {
		return nil, fmt.Errorf("guest script contains a single quote")
	}
	cfg, err := m.LoadConfig(name)
	if err != nil {
		return nil, fmt.Errorf("VM %q not found: %w", name, err)
	}
	if cfg.WindowsGuest() || cfg.MacOS != nil {
		return nil, fmt.Errorf("VM %q is not a Linux guest", name)
	}
	state, err := m.LoadState(name)
	if err != nil {
		return nil, err
	}
	if state == nil || !state.Running {
		return nil, fmt.Errorf("VM %q is not running", name)
	}
	host, port, err := m.guestSSHEndpoint(ctx, cfg, state)
	if err != nil {
		return nil, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	knownHosts := filepath.Join(home, ".vee", "ssh", "known_hosts")
	ScrubKnownHost(knownHosts, host, port)
	args := []string{
		"-T", "-o", "BatchMode=yes", "-o", "LogLevel=ERROR", "-o", "ConnectTimeout=10",
		"-o", "UserKnownHostsFile=" + knownHosts, "-o", "StrictHostKeyChecking=accept-new",
		"-p", fmt.Sprint(port),
	}
	identity := filepath.Join(home, ".vee", "ssh", "id_ed25519")
	if _, err := os.Stat(identity); err == nil {
		args = append(args, "-i", identity)
	}
	user := cfg.SSHUsername()
	if user == "" {
		user = "root"
	}
	args = append(args, user+"@"+host, "sh -c '"+script+"'")
	return exec.CommandContext(ctx, "ssh", args...), nil //nolint:gosec // ssh is fixed; host, port and user come from the VM's config, and script from vee
}

// BootLog returns the part of the VM's qemu.log that its latest boot wrote, or
// "" when there is none.
func (m *Manager) BootLog(name string) string {
	return latestBootSection(filepath.Join(m.vmDir(name), "qemu.log"))
}

// TraceDir returns the directory that holds the VM's recorded traces.
func (m *Manager) TraceDir(name string) string {
	return filepath.Join(m.vmDir(name), "traces")
}
