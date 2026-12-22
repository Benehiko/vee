package vm

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const installDoneMarker = "==> vee-install: stage=done"

func runsScriptedInstall(cfg *VMConfig, state *VMState) bool {
	return cfg != nil && state != nil && cfg.CloudInit != nil &&
		state.InstallState == InstallStatePending &&
		slices.ContainsFunc(cfg.Disks, func(d DiskConfig) bool { return d.InstallISO })
}

func (m *Manager) InstallingFromScript(name string) bool {
	cfg, err := m.loadConfig(name)
	if err != nil {
		return false
	}
	state, err := m.loadState(name)
	return err == nil && runsScriptedInstall(cfg, state)
}

func (m *Manager) scriptedInstallDone(name string) bool {
	data, err := os.ReadFile(filepath.Join(m.vmDir(name), "serial.log"))
	return err == nil && strings.Contains(string(data), installDoneMarker)
}

func (m *Manager) stoppedInstallState(name string, cfg *VMConfig, state *VMState) string {
	if state.InstallState != InstallStatePending {
		return state.InstallState
	}
	if runsScriptedInstall(cfg, state) && !m.scriptedInstallDone(name) {
		return InstallStatePending
	}
	return InstallStateReady
}
