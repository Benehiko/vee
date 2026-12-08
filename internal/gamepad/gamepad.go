// Package gamepad bridges a game controller on a macOS host into a Linux
// guest. vee-gamepad-helper (cmd/vee-gamepad-helper) reads the controller
// through Apple's GameController framework, so macOS keeps its own driver,
// and writes state lines; the agent embedded here runs in the guest over
// SSH and replays them through a uinput device that looks like a wired Xbox
// Series controller.
package gamepad

import (
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// HelperBinary is the name of the host-side controller reader.
const HelperBinary = "vee-gamepad-helper"

//go:embed agent.py
var agentScript string

// AgentCommand is the guest command that runs the agent. uinput needs root,
// and sudo -n fails at once instead of prompting when the guest user has no
// passwordless sudo. The script travels as an argument because stdin carries
// the controller state.
func AgentCommand() []string {
	return []string{"sudo", "-n", "python3", "-u", "-c", agentScript}
}

// FindHelper locates vee-gamepad-helper: $VEE_GAMEPAD_HELPER, next to the vee
// binary, the vee-managed bin dir, then PATH.
func FindHelper() (string, error) {
	if p := os.Getenv("VEE_GAMEPAD_HELPER"); p != "" {
		if _, err := os.Stat(p); err != nil { //nolint:gosec // deliberate operator-provided override
			return "", fmt.Errorf("VEE_GAMEPAD_HELPER: %w", err)
		}
		return p, nil
	}
	var candidates []string
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), HelperBinary))
	}
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates, filepath.Join(home, ".vee", "bin", HelperBinary))
	}
	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			return c, nil
		}
	}
	if p, err := exec.LookPath(HelperBinary); err == nil {
		return p, nil
	}
	return "", fmt.Errorf("%s not found (looked in $VEE_GAMEPAD_HELPER, next to the vee binary, ~/.vee/bin, $PATH); build it with `make gamepad-helper`", HelperBinary)
}
