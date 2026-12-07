package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"

	"github.com/spf13/cobra"

	"github.com/Benehiko/vee/internal/gamepad"
	"github.com/Benehiko/vee/internal/platform"
)

var gamepadCmd = &cobra.Command{
	Use:   "gamepad",
	Short: "Bridge a game controller on this Mac into a Linux VM",
}

var gamepadAttachCmd = &cobra.Command{
	Use:               "attach <vm>",
	Short:             "Make a controller on this Mac appear in a running Linux VM",
	ValidArgsFunction: completeVMNames,
	Long: `Reads the first game controller macOS knows about (Xbox, PlayStation and
others, over USB or Bluetooth) and replays it inside the VM as a wired Xbox
Series controller, which Steam, SDL and Proton recognise as one. macOS keeps
its own driver for the controller, so nothing needs root on the Mac.

The bridge runs in the foreground; press Ctrl-C to stop it, which removes the
virtual controller from the guest. The guest needs python3 and passwordless
sudo (the desktop template has both). Rumble does not reach the controller:
macOS refuses controller haptics to vee's helper.

Example:
  vee gamepad attach mydesk`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if !platform.IsMacOS() {
			return errors.New("vee gamepad needs a macOS host: it reads the controller through Apple's GameController framework")
		}
		helper, err := gamepad.FindHelper()
		if err != nil {
			return err
		}
		t, err := resolveSSHTarget(cmd.Context(), args[0], "", "")
		if err != nil {
			return err
		}
		if t.windowsGuest {
			return fmt.Errorf("VM %q is a Windows guest; vee gamepad drives a Linux guest's uinput", args[0])
		}
		sshBin, err := exec.LookPath("ssh")
		if err != nil {
			return fmt.Errorf("ssh not found in PATH: %w", err)
		}
		sshArgs := buildSSHArgs(t.user, t.host, t.port, t.identity, t.knownHosts, gamepad.AgentCommand(),
			[]string{"-T", "-o", "BatchMode=yes", "-o", "ServerAliveInterval=15"}, false)
		fmt.Fprintf(os.Stderr, "bridging the controller into %s; press Ctrl-C to stop\n", args[0])
		//nolint:gosec // helper and ssh are binaries vee resolved itself; runGamepadBridge stops both when ctx ends
		return runGamepadBridge(cmd.Context(), exec.Command(helper), exec.Command(sshBin, sshArgs...), sshEnv(os.Environ(), t.vz))
	},
}

// runGamepadBridge wires the helper's stdout to the agent's stdin and back,
// runs both until either exits or ctx ends, then stops the other.
func runGamepadBridge(ctx context.Context, helper, agent *exec.Cmd, agentEnv []string) error {
	toAgentR, toAgentW, err := os.Pipe()
	if err != nil {
		return err
	}
	toHelperR, toHelperW, err := os.Pipe()
	if err != nil {
		return err
	}
	helper.Stdout, helper.Stdin, helper.Stderr = toAgentW, toHelperR, os.Stderr
	agent.Stdin, agent.Stdout, agent.Stderr = toAgentR, toHelperW, os.Stderr
	agent.Env = agentEnv

	if err := agent.Start(); err != nil {
		return fmt.Errorf("start the guest agent: %w", err)
	}
	if err := helper.Start(); err != nil {
		_ = agent.Process.Kill()
		_ = agent.Wait()
		return fmt.Errorf("start %s: %w", gamepad.HelperBinary, err)
	}
	for _, f := range []*os.File{toAgentR, toAgentW, toHelperR, toHelperW} {
		_ = f.Close()
	}

	type exit struct {
		name string
		err  error
	}
	done := make(chan exit, 2)
	go func() { done <- exit{"guest agent", agent.Wait()} }()
	go func() { done <- exit{gamepad.HelperBinary, helper.Wait()} }()

	var first exit
	select {
	case first = <-done:
	case <-ctx.Done():
	}
	for _, p := range []*os.Process{helper.Process, agent.Process} {
		_ = p.Signal(os.Interrupt)
	}
	if first.name == "" {
		<-done
		<-done
		return nil
	}
	<-done
	if first.err != nil && ctx.Err() == nil {
		return fmt.Errorf("%s exited: %w", first.name, first.err)
	}
	return nil
}

func init() {
	gamepadCmd.AddCommand(gamepadAttachCmd)
	rootCmd.AddCommand(gamepadCmd)
}
