package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"time"

	"github.com/spf13/cobra"

	"github.com/Benehiko/vee/internal/gamepad"
	"github.com/Benehiko/vee/internal/vm"
)

// Timings of the automatic bridge.
const (
	// gamepadLockWait covers the bridge of the VM's previous run, which takes
	// a moment to notice that the VM stopped and let go of the lock.
	gamepadLockWait = 10 * time.Second
	gamepadVMPoll   = 2 * time.Second
	gamepadRetry    = 3 * time.Second
)

// gamepadServeCmd is the process behind the gamepad option (vee config
// --gamepad). vm.Manager.StartGamepadBridge starts it with the VM.
var gamepadServeCmd = &cobra.Command{
	Use:    "serve <vm>",
	Short:  "Bridge controllers into a VM for as long as it runs (started by vee)",
	Hidden: true,
	Args:   cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		name := args[0]
		mgr := vm.NewManager(prov)
		release, err := waitGamepadLock(cmd.Context(), mgr.GamepadLockPath(name), gamepadLockWait)
		if errors.Is(err, gamepad.ErrLocked) {
			return nil // the VM already has a bridge
		}
		if err != nil {
			return err
		}
		defer release()

		ctx, cancel := context.WithCancel(cmd.Context())
		defer cancel()
		go func() {
			defer cancel()
			waitGamepadUnwanted(ctx, gamepadVMPoll, func() (bool, error) { return mgr.GamepadWanted(name) })
		}()

		logf := func(format string, a ...any) {
			fmt.Fprintf(os.Stderr, "%s %s\n", time.Now().Format(time.DateTime), fmt.Sprintf(format, a...))
		}
		logf("waiting for a controller")
		bridge := gamepad.Bridge{
			Helper: func(ctx context.Context) (*exec.Cmd, error) {
				helper, err := gamepad.FindHelper()
				if err != nil {
					return nil, err
				}
				return exec.CommandContext(ctx, helper), nil //nolint:gosec // a binary vee resolved itself
			},
			Agent: func(ctx context.Context) (*exec.Cmd, error) { return gamepadAgentCmd(ctx, name) },
			Retry: gamepadRetry,
			Logf:  logf,
		}
		bridge.Run(ctx)
		logf("bridge stopped")
		return nil
	},
}

// waitGamepadLock takes the lock at path, waiting up to limit for another
// process to let go of it.
func waitGamepadLock(ctx context.Context, path string, limit time.Duration) (func(), error) {
	deadline := time.Now().Add(limit)
	for {
		release, err := gamepad.TryLock(path)
		if !errors.Is(err, gamepad.ErrLocked) || time.Now().After(deadline) {
			return release, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// waitGamepadUnwanted returns once wanted reports false, or fails five times
// in a row: one failure can be a busy database, a lasting one means the VM was
// deleted.
func waitGamepadUnwanted(ctx context.Context, poll time.Duration, wanted func() (bool, error)) {
	failures := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(poll):
		}
		ok, err := wanted()
		switch {
		case err != nil:
			if failures++; failures == 5 {
				return
			}
		case !ok:
			return
		default:
			failures = 0
		}
	}
}

// gamepadAgentCmd returns the ssh command that runs the gamepad agent in the
// running VM name.
func gamepadAgentCmd(ctx context.Context, name string) (*exec.Cmd, error) {
	t, err := resolveSSHTarget(ctx, name, "", "")
	if err != nil {
		return nil, err
	}
	if t.windowsGuest {
		return nil, fmt.Errorf("VM %q is a Windows guest; vee gamepad drives a Linux guest's uinput", name)
	}
	sshBin, err := exec.LookPath("ssh")
	if err != nil {
		return nil, fmt.Errorf("ssh not found in PATH: %w", err)
	}
	sshArgs := buildSSHArgs(t.user, t.host, t.port, t.identity, t.knownHosts, gamepad.AgentCommand(),
		[]string{"-T", "-o", "BatchMode=yes", "-o", "ConnectTimeout=10", "-o", "ServerAliveInterval=15"}, false)
	cmd := exec.CommandContext(ctx, sshBin, sshArgs...) //nolint:gosec // ssh from PATH with arguments vee built
	cmd.Env = sshEnv(os.Environ(), t.vz)
	return cmd, nil
}
