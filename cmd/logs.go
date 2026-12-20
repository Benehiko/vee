package cmd

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/Benehiko/vee/internal/backend"
	"github.com/Benehiko/vee/internal/journal"
	"github.com/Benehiko/vee/internal/vm"
	"github.com/Benehiko/vee/internal/vzhelper"
)

var (
	logsFollow  bool
	logsJournal bool
	logsKernel  bool
	logsLines   int
)

var logsCmd = &cobra.Command{
	Use:               "logs <name>",
	Short:             "Stream logs for a VM",
	ValidArgsFunction: completeVMNames,
	Long: `Stream logs for a VM.

By default, shows the VM process log — QEMU's qemu.log, or vz-helper.log for a
guest on Virtualization.framework. Use --journal to stream
the guest's systemd journal forwarded by systemd-journal-upload.
(vz Linux guests also write their boot console to serial.log in the VM
directory.)

Examples:
  vee logs myvm                   — QEMU process log
  vee logs myvm -n 200            — its last 200 lines
  vee logs myvm -f                — follow QEMU log
  vee logs myvm --journal         — guest systemd journal
  vee logs myvm --journal -f      — follow guest journal
  vee logs myvm --journal --kernel — kernel messages only`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		name := args[0]

		if logsJournal || logsKernel {
			return runJournalLogs(cmd, name)
		}
		return runProcessLog(cmd, name)
	},
}

func runProcessLog(cmd *cobra.Command, name string) error {
	// Each backend writes its VM process log under a different name: QEMU's
	// stdout/stderr goes to qemu.log, the Virtualization.framework helper's to
	// vz-helper.log.
	logName := "qemu.log"
	mgr := vm.NewManager(prov)
	if state, err := mgr.LoadState(name); err == nil && state.BackendName() == backend.VZ {
		logName = vzhelper.LogFileName
	}
	logPath := filepath.Join(prov.Config().StoragePath, name, logName)

	f, err := os.Open(logPath) //nolint:gosec // logPath is derived from vee-managed storage path and VM name.
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("no log found for VM %q (has it been started?)", name)
		}
		return err
	}
	defer func() { _ = f.Close() }()

	if logsLines > 0 {
		if err := seekLastLines(f, logsLines); err != nil {
			return err
		}
	}
	if _, err := io.Copy(os.Stdout, f); err != nil {
		return err
	}

	if !logsFollow {
		return nil
	}

	for {
		select {
		case <-cmd.Context().Done():
			return nil
		case <-time.After(250 * time.Millisecond):
			if _, err := io.Copy(os.Stdout, f); err != nil {
				return err
			}
		}
	}
}

const tailChunk = 64 << 10

func seekLastLines(f *os.File, n int) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	end := info.Size()
	if end > 0 {
		last := make([]byte, 1)
		if _, err := f.ReadAt(last, end-1); err != nil {
			return err
		}
		if last[0] == '\n' {
			end--
		}
	}
	buf := make([]byte, tailChunk)
	found := 0
	for pos := end; pos > 0; {
		size := min(int64(tailChunk), pos)
		pos -= size
		if _, err := f.ReadAt(buf[:size], pos); err != nil {
			return err
		}
		for i := size - 1; i >= 0; i-- {
			if buf[i] != '\n' {
				continue
			}
			found++
			if found == n {
				_, err := f.Seek(pos+i+1, io.SeekStart)
				return err
			}
		}
	}
	_, err = f.Seek(0, io.SeekStart)
	return err
}

func runJournalLogs(cmd *cobra.Command, name string) error {
	dir := filepath.Join(prov.Config().StoragePath, name, "journal")
	return journal.Tail(cmd.Context(), dir, journal.TailOptions{
		KernelOnly: logsKernel,
		Follow:     logsFollow,
		Lines:      logsLines,
	})
}

func init() {
	logsCmd.Flags().BoolVarP(&logsFollow, "follow", "f", false, "Follow log output (like tail -f)")
	logsCmd.Flags().BoolVar(&logsJournal, "journal", false, "Stream guest systemd journal (requires gaming-arch VM with journal-upload)")
	logsCmd.Flags().BoolVar(&logsKernel, "kernel", false, "Filter to kernel messages only (implies --journal)")
	logsCmd.Flags().IntVarP(&logsLines, "lines", "n", 0, "Show only the last N lines (0 = all), then follow from there with -f")
}
