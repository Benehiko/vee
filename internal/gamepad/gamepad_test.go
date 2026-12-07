package gamepad

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAgentCommandRunsEmbeddedScriptAsRoot(t *testing.T) {
	cmd := AgentCommand()
	if len(cmd) < 2 || cmd[0] != "sudo" || cmd[1] != "-n" {
		t.Fatalf("AgentCommand() = %q, want a non-interactive sudo", cmd[:2])
	}
	script := cmd[len(cmd)-1]
	if !strings.Contains(script, "/dev/uinput") || !strings.Contains(script, "0x0B12") {
		t.Errorf("last argument is not the uinput agent script")
	}
}

func TestFindHelperHonoursOverride(t *testing.T) {
	bin := filepath.Join(t.TempDir(), HelperBinary)
	if err := os.WriteFile(bin, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VEE_GAMEPAD_HELPER", bin)
	got, err := FindHelper()
	if err != nil || got != bin {
		t.Fatalf("FindHelper() = %q, %v; want %q", got, err, bin)
	}

	t.Setenv("VEE_GAMEPAD_HELPER", filepath.Join(t.TempDir(), "missing"))
	if _, err := FindHelper(); err == nil {
		t.Error("FindHelper() with a missing override: want an error")
	}
}
