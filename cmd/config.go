package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Benehiko/vee/internal/gamepad"
	"github.com/Benehiko/vee/internal/platform"
	"github.com/Benehiko/vee/internal/tui"
	"github.com/Benehiko/vee/internal/vm"
)

var (
	configSSHPort      int
	configPointer      string
	configCPUPinning   string
	configMemory       string
	configCPUs         int
	configNICMode      string
	configNICBridge    string
	configGPUVenus     bool
	configAudio        bool
	configClipboard    bool
	configQemuBinary   string
	configQemuEnv      []string
	configQemuEnvUnset []string
	configFullScreen   bool
	configGameMode     bool
	configGamepad      bool
	configQoSBoost     bool
	configExport       bool
	configImport       string
)

// configOption is one setting vee config can change without the TUI.
type configOption struct {
	// flags lists the flags that ask for the change; any one of them does.
	flags []string
	// change builds the config edit from the flag values.
	change func() (vm.ConfigChange, error)
	// done describes the saved setting.
	done func(cfg *vm.VMConfig) string
	// live, when set, brings the change to a running VM. It reports false when
	// the change waits for the next start.
	live func(ctx context.Context, mgr *vm.Manager, name string) (bool, error)
}

// always wraps a change that cannot fail to build.
func always(c func() vm.ConfigChange) func() (vm.ConfigChange, error) {
	return func() (vm.ConfigChange, error) { return c(), nil }
}

// configOptions lists the settings in the order vee config applies them.
// qemu-binary comes before gpu-venus, whose check depends on it.
var configOptions = []configOption{
	{
		flags:  []string{"memory"},
		change: always(func() vm.ConfigChange { return vm.SetMemory(configMemory) }),
		done:   func(cfg *vm.VMConfig) string { return "memory set to " + cfg.Memory },
	},
	{
		flags:  []string{"cpus"},
		change: always(func() vm.ConfigChange { return vm.SetCPUs(configCPUs) }),
		done:   func(cfg *vm.VMConfig) string { return fmt.Sprintf("cpus set to %d", cfg.CPUs) },
	},
	{
		flags: []string{"cpu-pinning"},
		change: func() (vm.ConfigChange, error) {
			cpus, err := vm.ParseCPUPinning(configCPUPinning)
			return vm.SetCPUPinning(cpus), err
		},
		done: func(cfg *vm.VMConfig) string {
			if len(cfg.CPUPinning) == 0 {
				return "CPU pinning cleared"
			}
			return "CPU pinning set to " + configCPUPinning
		},
	},
	{
		flags: []string{"nic-mode", "nic-bridge"},
		change: func() (vm.ConfigChange, error) {
			if configNICBridge != "" && configNICMode != "bridge" {
				return nil, errors.New("--nic-bridge needs --nic-mode=bridge")
			}
			return vm.SetNICMode(configNICMode, configNICBridge), nil
		},
		done: func(cfg *vm.VMConfig) string { return "nic mode set to " + cfg.NIC.Mode },
	},
	{
		flags:  []string{"ssh-port"},
		change: always(func() vm.ConfigChange { return vm.SetSSHPort(configSSHPort) }),
		done:   func(cfg *vm.VMConfig) string { return fmt.Sprintf("SSH port set to %d", cfg.SSHPort) },
		live: func(ctx context.Context, mgr *vm.Manager, name string) (bool, error) {
			return mgr.ApplySSHPort(ctx, name)
		},
	},
	{
		flags:  []string{"qemu-binary"},
		change: always(func() vm.ConfigChange { return vm.SetQemuBinary(configQemuBinary) }),
		done: func(cfg *vm.VMConfig) string {
			if cfg.QemuBinary == "" {
				return "qemu binary cleared, back to the vee-managed QEMU"
			}
			return "qemu binary set to " + cfg.QemuBinary
		},
	},
	{
		flags:  []string{"qemu-env", "qemu-env-unset"},
		change: always(func() vm.ConfigChange { return vm.SetQemuEnv(configQemuEnv, configQemuEnvUnset) }),
		done: func(cfg *vm.VMConfig) string {
			if len(cfg.QemuEnv) == 0 {
				return "qemu_env cleared"
			}
			return "qemu_env is now " + strings.Join(cfg.QemuEnv, " ")
		},
	},
	{
		flags:  []string{"gpu-venus"},
		change: always(func() vm.ConfigChange { return vm.SetVenus(configGPUVenus) }),
		done:   func(cfg *vm.VMConfig) string { return "venus turned " + onOff(cfg.GPU.Venus) },
	},
	{
		flags:  []string{"pointer"},
		change: always(func() vm.ConfigChange { return vm.SetPointer(configPointer) }),
		done:   func(cfg *vm.VMConfig) string { return "pointer set to " + cfg.GPU.Pointer },
	},
	{
		flags:  []string{"full-screen"},
		change: always(func() vm.ConfigChange { return vm.SetFullScreen(configFullScreen) }),
		done:   func(cfg *vm.VMConfig) string { return "full screen turned " + onOff(cfg.GPU.FullScreen) },
	},
	{
		flags:  []string{"game-mode"},
		change: always(func() vm.ConfigChange { return vm.SetGameMode(configGameMode) }),
		done:   func(cfg *vm.VMConfig) string { return "game mode turned " + onOff(cfg.GPU.GameMode) },
	},
	{
		flags:  []string{"qos-boost"},
		change: always(func() vm.ConfigChange { return vm.SetQoSBoost(configQoSBoost) }),
		done:   func(cfg *vm.VMConfig) string { return "QoS boost turned " + onOff(!cfg.NoQoSBoost) },
	},
	{
		flags:  []string{"audio"},
		change: always(func() vm.ConfigChange { return vm.SetAudio(configAudio) }),
		done:   func(cfg *vm.VMConfig) string { return "audio turned " + onOff(cfg.Audio) },
	},
	{
		flags:  []string{"clipboard"},
		change: always(func() vm.ConfigChange { return vm.SetClipboard(configClipboard) }),
		done:   func(cfg *vm.VMConfig) string { return "clipboard sharing turned " + onOff(!cfg.NoClipboard) },
	},
	{
		flags: []string{"gamepad"},
		change: func() (vm.ConfigChange, error) {
			// The bridge runs in the background, so a missing helper would
			// only show in its log.
			if configGamepad && platform.IsMacOS() {
				if _, err := gamepad.FindHelper(); err != nil {
					return nil, err
				}
			}
			return vm.SetGamepad(configGamepad), nil
		},
		done: func(cfg *vm.VMConfig) string { return "gamepad turned " + onOff(cfg.Gamepad) },
		live: func(_ context.Context, mgr *vm.Manager, name string) (bool, error) {
			if err := mgr.StartGamepadBridge(name); err != nil {
				return false, err
			}
			return mgr.IsRunning(name), nil
		},
	},
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

// applyConfigOptions makes the given changes to the VM in one save, so either
// all of them land or none does, then brings what it can to a running VM.
func applyConfigOptions(ctx context.Context, out io.Writer, mgr *vm.Manager, name string, options []configOption) error {
	changes := make([]vm.ConfigChange, 0, len(options))
	for _, o := range options {
		c, err := o.change()
		if err != nil {
			return err
		}
		changes = append(changes, c)
	}
	if err := mgr.UpdateConfig(name, changes...); err != nil {
		return err
	}
	cfg, err := mgr.LoadConfig(name)
	if err != nil {
		return err
	}

	var errs []error
	waiting := false
	for _, o := range options {
		applied := false
		if o.live != nil {
			if applied, err = o.live(ctx, mgr, name); err != nil {
				errs = append(errs, err)
			}
		}
		if applied {
			_, _ = fmt.Fprintf(out, "%s, applied to the running VM\n", o.done(cfg))
			continue
		}
		waiting = true
		_, _ = fmt.Fprintln(out, o.done(cfg))
	}
	if waiting {
		_, _ = fmt.Fprintf(out, "saved; takes effect the next time %s starts\n", name)
	}
	return errors.Join(errs...)
}

var configTransferFlags = []string{"export", "import"}

func runConfigTransfer(cmd *cobra.Command, name string, withOptions bool) error {
	switch {
	case cmd.Flags().Changed("export") && cmd.Flags().Changed("import"):
		return errors.New("--export and --import cannot be combined")
	case cmd.Flags().Changed("export") && !configExport:
		return errors.New("--export=false does nothing; leave it out")
	case withOptions:
		return errors.New("--export and --import cannot be combined with other options")
	case name == "":
		return errors.New("--export and --import need a VM name")
	}
	mgr := vm.NewManager(prov)
	if configExport {
		data, err := mgr.ExportConfig(name)
		if err != nil {
			return err
		}
		_, err = cmd.OutOrStdout().Write(data)
		return err
	}
	data, err := readConfigFile(cmd.InOrStdin(), configImport)
	if err != nil {
		return err
	}
	if err := mgr.ImportConfig(name, data); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "imported; takes effect the next time %s starts\n", name)
	return nil
}

func readConfigFile(stdin io.Reader, path string) ([]byte, error) {
	if path == "" {
		return nil, errors.New("--import needs a file, or - for standard input")
	}
	if path == "-" {
		return io.ReadAll(stdin)
	}
	return os.ReadFile(path) //nolint:gosec // the user names the file to import.
}

var configCmd = &cobra.Command{
	Use:               "config [name]",
	Short:             "Edit an existing VM's configuration (TUI, or flags for scripted changes)",
	ValidArgsFunction: completeVMNames,
	Long: `Open a TUI form to edit a VM's configuration and save it.

If a VM name is supplied the editor opens immediately.
If omitted, the VM list opens and you can navigate to the VM you want to edit.

With any option below, vee makes the change directly and opens no TUI. Give as
many options as you like in one call: vee saves all of them, or none when one
does not fit the VM. Changes take effect on the VM's next start, except two
that also reach a running VM: --gamepad, and --ssh-port on user-mode NAT.

For a setting no option covers, --export prints the VM's whole configuration
as YAML, and --import replaces it with an edited copy. vee keeps configs in
~/.vee/vee.db, so editing a file in the VM's directory changes nothing.`,
	Example: `  vee config mydesk --memory 16G --cpus 8 --audio --gamepad
  vee config mydesk --export > mydesk.yaml
  vee config mydesk --import mydesk.yaml`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		var asked []configOption
		for _, o := range configOptions {
			if slices.ContainsFunc(o.flags, cmd.Flags().Changed) {
				asked = append(asked, o)
			}
		}
		name := ""
		if len(args) == 1 {
			name = args[0]
		}
		if slices.ContainsFunc(configTransferFlags, cmd.Flags().Changed) {
			return runConfigTransfer(cmd, name, len(asked) > 0)
		}
		if len(asked) == 0 {
			return tui.RunConfigEditor(cmd.Context(), prov, name)
		}
		if name == "" {
			return fmt.Errorf("--%s needs a VM name", asked[0].flags[0])
		}
		return applyConfigOptions(cmd.Context(), cmd.OutOrStdout(), vm.NewManager(prov), name, asked)
	},
}

func init() {
	configCmd.Flags().BoolVar(&configFullScreen, "full-screen", false, "Open the VM window in full screen (--full-screen=false for a normal window); the guest desktop takes the screen's resolution. Applies on the next start")
	configCmd.Flags().BoolVar(&configGameMode, "game-mode", false, "Have macOS treat the VM as a game, so Game Mode gives it first claim on the CPU and GPU while its window is in full screen (--game-mode=false turns it off); macOS only, applies on the next start")
	configCmd.Flags().BoolVar(&configQoSBoost, "qos-boost", true, "Run QEMU and the render server at user-interactive QoS, so macOS keeps them on the performance cores under thermal pressure (--qos-boost=false turns it off); needs vee's macOS QEMU bundle, applies on the next start")
	configCmd.Flags().StringVar(&configPointer, "pointer", "", "Set the guest pointing device for a virtio-GPU VM: tablet (absolute, desktop default) or mouse (relative, for pointer-locked games); applies on the next start")
	configCmd.Flags().BoolVar(&configAudio, "audio", false, "Turn the guest sound card on or off, e.g. --audio or --audio=false; it plays through the host (Core Audio on macOS), output only; applies on the next start")
	configCmd.Flags().BoolVar(&configClipboard, "clipboard", true, "Share the host clipboard (text) with a windowed guest on macOS, or stop with --clipboard=false; applies on the next start")
	configCmd.Flags().BoolVar(&configGamepad, "gamepad", false, "Attach the game controller connected to this Mac to a Linux VM whenever the VM runs, or stop with --gamepad=false; applies to a running VM at once")
	configCmd.Flags().StringVar(&configQemuBinary, "qemu-binary", "", "Run this VM with its own qemu-system binary instead of the vee-managed one, e.g. a test bundle's bin/qemu-system-aarch64; --qemu-binary= goes back to the managed build; applies on the next start")
	configCmd.Flags().StringArrayVar(&configQemuEnv, "qemu-env", nil, "Set an environment variable for this VM's QEMU process, e.g. --qemu-env MVK_CONFIG_DEBUG=1; repeat for several, and a KEY already set is replaced; applies on the next start")
	configCmd.Flags().StringArrayVar(&configQemuEnvUnset, "qemu-env-unset", nil, "Remove an environment variable set with --qemu-env, e.g. --qemu-env-unset MVK_CONFIG_DEBUG; applies on the next start")
	configCmd.Flags().BoolVar(&configGPUVenus, "gpu-venus", false, "Turn Vulkan-over-virtio (Venus) on or off for a virtio-GPU VM, e.g. --gpu-venus=false; turning it off also clears host_mem; applies on the next start")
	configCmd.Flags().IntVar(&configSSHPort, "ssh-port", 0, "Set the host port forwarded to VM port 22 (applied live to a running user-mode NAT VM)")
	configCmd.Flags().StringVar(&configCPUPinning, "cpu-pinning", "", "Comma-separated host CPU indices to pin the VM's vCPU threads to, e.g. 2,3,4,5,6,7,8,9 (empty clears pinning); applies on the next start")
	configCmd.Flags().StringVar(&configMemory, "memory", "", "Set the VM's memory size, e.g. 10G; applies on the next start")
	configCmd.Flags().IntVar(&configCPUs, "cpus", 0, "Set the VM's vCPU count; applies on the next start")
	configCmd.Flags().StringVar(&configNICMode, "nic-mode", "", "Set the VM's NIC mode: user or bridge; applies on the next start")
	configCmd.Flags().StringVar(&configNICBridge, "nic-bridge", "", "Bridge interface when --nic-mode=bridge (default br0)")
	configCmd.Flags().BoolVar(&configExport, "export", false, "Print the VM's whole configuration as YAML, to edit and give back with --import; it can include secrets such as a TrueNAS API key")
	configCmd.Flags().StringVar(&configImport, "import", "", "Replace the VM's configuration with this YAML file (- reads standard input), as --export writes it; unknown keys are refused, and the change applies on the next start")
}
