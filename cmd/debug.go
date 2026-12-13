package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/Benehiko/vee/internal/debugtrace"
	"github.com/Benehiko/vee/internal/vm"
)

var (
	debugDuration time.Duration
	debugMatch    string
	debugSince    time.Duration
	debugJSON     bool
)

var debugCmd = &cobra.Command{
	Use:   "debug",
	Short: "Find out why a program in a Linux VM is slow or crashed",
}

var debugTraceCmd = &cobra.Command{
	Use:               "trace <vm>",
	Short:             "Record frame times with guest and host load, and name the bottleneck",
	ValidArgsFunction: completeVMNames,
	Long: `Records the program that draws most frames in a running Linux VM: the time of
every frame, the CPU use of its threads and, on a Mac, the load on the GPU, the
Venus render server and Metal's shader compiler. The report names what limits
the frame rate and lists the longest hitches with what was busy at the time.

Frame times come from the X server's Present extension, so games under Proton
and Wine and other X11 programs need no overlay or launch option. Programs that
draw straight to Wayland get CPU figures only.

Each recording is saved under the VM's traces directory; "vee debug report"
prints it again.

Examples:
  vee debug trace mydesk
  vee debug trace mydesk --duration 2m --match eldenring`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if !debugJSON {
			fmt.Fprintf(os.Stderr, "recording %s for %s; play on\n", args[0], debugDuration)
		}
		rec, path, err := debugtrace.Trace(cmd.Context(), vm.NewManager(prov), args[0],
			debugtrace.Options{Duration: debugDuration, Match: debugMatch})
		if err != nil {
			return err
		}
		if err := printTrace(rec); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "\nsaved %s\n", path)
		return nil
	},
}

var debugReportCmd = &cobra.Command{
	Use:   "report <file>",
	Short: "Print the report of a saved trace again",
	Args:  cobra.ExactArgs(1),
	RunE: func(_ *cobra.Command, args []string) error {
		rec, err := debugtrace.Load(args[0])
		if err != nil {
			return err
		}
		return printTrace(rec)
	},
}

var debugCrashesCmd = &cobra.Command{
	Use:               "crashes <vm>",
	Short:             "Collect crash evidence from the guest and the host",
	ValidArgsFunction: completeVMNames,
	Long: `Lists what recent crashes left behind: the guest's core dumps and its kernel's
messages about kills, faults and the GPU; errors from QEMU and the Venus render
server since the VM's latest boot; and, on a Mac, system reports about QEMU, the
render server and the window server, with the number of GPU resets.

The host sections also work while the VM is stopped.`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		r, err := debugtrace.Crashes(cmd.Context(), vm.NewManager(prov), args[0], debugSince)
		if err != nil {
			return err
		}
		if debugJSON {
			return json.NewEncoder(os.Stdout).Encode(r)
		}
		r.Print(os.Stdout)
		return nil
	},
}

var debugSetupCmd = &cobra.Command{
	Use:               "setup <vm>",
	Short:             "Install perf, gdb, strace and core dump capture in a Linux VM",
	ValidArgsFunction: completeVMNames,
	Long: `Installs the guest tools for looking closer than "vee debug trace" does: perf,
gdb, strace and systemd's core dump capture, which "vee debug crashes" reads.
Desktop VMs created by this version of vee already have them. Needs passwordless
sudo in the guest.`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := vm.NewManager(prov).GuestScript(cmd.Context(), args[0], debugtrace.SetupScript)
		if err != nil {
			return err
		}
		c.Stdout, c.Stderr = os.Stdout, os.Stderr
		if err := c.Run(); err != nil {
			return fmt.Errorf("install the debugging tools in %s: %w", args[0], err)
		}
		return nil
	},
}

func printTrace(rec *debugtrace.Recording) error {
	r := debugtrace.Analyze(rec)
	if debugJSON {
		return json.NewEncoder(os.Stdout).Encode(r)
	}
	r.Print(os.Stdout, rec)
	return nil
}

func init() {
	debugTraceCmd.Flags().DurationVarP(&debugDuration, "duration", "d", 30*time.Second, "How long to record")
	debugTraceCmd.Flags().StringVar(&debugMatch, "match", "", "Follow the window or process whose name contains this, instead of the one that draws most frames")
	debugCrashesCmd.Flags().DurationVar(&debugSince, "since", 24*time.Hour, "How far back to look")
	for _, c := range []*cobra.Command{debugTraceCmd, debugReportCmd, debugCrashesCmd} {
		c.Flags().BoolVar(&debugJSON, "json", false, "Print the report as JSON")
	}
	debugCmd.AddCommand(debugTraceCmd, debugReportCmd, debugCrashesCmd, debugSetupCmd)
	rootCmd.AddCommand(debugCmd)
}
