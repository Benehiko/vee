package vm

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"go.uber.org/zap"

	"github.com/Benehiko/vee/internal/gamepad"
	"github.com/Benehiko/vee/internal/platform"
)

// SetGamepad turns the automatic controller bridge on or off. A running VM
// follows the change without a restart: StartGamepadBridge starts the bridge,
// and the bridge stops itself once the option is off.
func SetGamepad(enabled bool) ConfigChange {
	return func(cfg *VMConfig) error {
		if enabled {
			if err := ValidateGamepad(cfg, platform.HostOS()); err != nil {
				return err
			}
		}
		cfg.Gamepad = enabled
		return nil
	}
}

// ValidateGamepad reports whether a controller connected to a host running
// hostOS can be bridged into the VM: the host side reads it through Apple's
// GameController framework, the guest side replays it through Linux's uinput.
func ValidateGamepad(cfg *VMConfig, hostOS string) error {
	if hostOS != "darwin" {
		return errors.New("the gamepad bridge needs a macOS host: it reads the controller through Apple's GameController framework")
	}
	if cfg.WindowsGuest() || cfg.MacOS != nil || cfg.Template == "macos" {
		return fmt.Errorf("the gamepad bridge needs a Linux guest: it drives uinput, which VM %q does not have", cfg.Name)
	}
	return nil
}

// GamepadWanted reports whether the named VM is running with the automatic
// controller bridge on.
func (m *Manager) GamepadWanted(name string) (bool, error) {
	cfg, err := m.loadConfig(name)
	if err != nil {
		return false, err
	}
	state, err := m.loadState(name)
	if err != nil {
		return false, err
	}
	return cfg.Gamepad && state.Running && isAlive(state.PID), nil
}

// IsRunning reports whether the named VM runs.
func (m *Manager) IsRunning(name string) bool {
	state, err := m.loadState(name)
	return err == nil && state.Running && isAlive(state.PID)
}

// GamepadLockPath is the lock file held by the process that bridges a
// controller into the named VM.
func (m *Manager) GamepadLockPath(name string) string {
	return filepath.Join(m.vmDir(name), gamepad.LockFile)
}

// StartGamepadBridge starts the controller bridge of a running VM in its own
// process, which lives as long as the VM and logs to gamepad.log in the VM's
// directory. It does nothing when the VM has the option off, and the new
// process exits when the VM already has a bridge.
func (m *Manager) StartGamepadBridge(name string) error {
	wanted, err := m.GamepadWanted(name)
	if err != nil || !wanted {
		return err
	}
	cfg, err := m.loadConfig(name)
	if err != nil {
		return err
	}
	if err := ValidateGamepad(cfg, platform.HostOS()); err != nil {
		return err
	}
	return spawnGamepadBridge(name, filepath.Join(m.vmDir(name), gamepad.LogFile))
}

// spawnGamepadBridge runs `vee gamepad serve` detached. Swapped in tests.
var spawnGamepadBridge = func(name, logPath string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600) //nolint:gosec // path is inside the vee-managed VM directory
	if err != nil {
		return err
	}
	defer func() { _ = log.Close() }()
	//nolint:gosec,noctx // vee's own binary; the bridge outlives this call by design
	cmd := exec.Command(exe, "gamepad", "serve", name)
	cmd.Stdout, cmd.Stderr = log, log
	setDetachAttrs(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// startGamepadBridgeOrWarn starts the bridge for a VM that Start brought up. A
// VM without its controller is still a running VM, so a failure is logged.
func (m *Manager) startGamepadBridgeOrWarn(name string) {
	if err := m.StartGamepadBridge(name); err != nil {
		m.provider.Logger().Warn("gamepad bridge did not start", zap.String("vm", name), zap.Error(err))
	}
}

// reconcileGamepadBridges starts the bridge of every running VM that wants one
// and has none, so a bridge that died comes back.
func (m *Manager) reconcileGamepadBridges() {
	if !platform.IsMacOS() {
		return
	}
	entries, err := m.List()
	if err != nil {
		m.provider.Logger().Debug("gamepad reconcile: list failed", zap.Error(err))
		return
	}
	for _, e := range entries {
		if !e.Config.Gamepad || e.State == nil || !e.State.Running || !isAlive(e.State.PID) {
			continue
		}
		release, err := gamepad.TryLock(m.GamepadLockPath(e.Config.Name))
		if errors.Is(err, gamepad.ErrLocked) {
			continue
		}
		if err == nil {
			release()
		}
		m.startGamepadBridgeOrWarn(e.Config.Name)
	}
}
