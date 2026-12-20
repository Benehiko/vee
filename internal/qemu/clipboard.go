package qemu

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"
)

// vdagentChardev is the QEMU chardev that speaks the SPICE agent protocol to
// the guest without a SPICE server, and joins QEMU's clipboard to it.
const vdagentChardev = "qemu-vdagent"

// clipboardArgs connects the guest's spice-vdagent to QEMU's clipboard, which
// the cocoa display syncs with the macOS pasteboard. mouse=off leaves the
// pointer to the guest's input devices. The channel has its own virtio-serial
// controller, added after every other device, so it moves no PCI address the
// guest already knows.
func clipboardArgs() []string {
	return []string{
		"-device", "virtio-serial-pci,id=virtio-serial-clip",
		"-chardev", vdagentChardev + ",id=vdagent0,name=vdagent,clipboard=on,mouse=off",
		"-device", "virtserialport,bus=virtio-serial-clip.0,chardev=vdagent0,name=com.redhat.spice.0",
	}
}

// WithClipboard shares the host clipboard with the guest. The QEMU binary must
// pass SupportsClipboard.
func WithClipboard() QemuOptions {
	return func(q *BaseMachine) {
		q.clipboard = true
	}
}

const clipboardProbeTimeout = time.Minute

// SupportsClipboard reports whether the QEMU binary has the qemu-vdagent
// chardev, which exists only in builds that found the spice-protocol headers.
// QEMU refuses to start on a chardev it does not know. An error means the
// binary could not be asked, not that it lacks the chardev.
func SupportsClipboard(ctx context.Context, binary string) (bool, error) {
	return supportsClipboard(ctx, binary, clipboardProbeTimeout)
}

func supportsClipboard(ctx context.Context, binary string, timeout time.Duration) (bool, error) {
	if binary == "" {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, binary, "-machine", "none", "-chardev", "help").CombinedOutput() //nolint:gosec // binary is the QEMU vee is about to start.
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return false, fmt.Errorf("%s -chardev help did not finish within %s", binary, timeout)
	}
	if err != nil {
		return false, fmt.Errorf("%s -chardev help: %w", binary, err)
	}
	return listsVDAgent(string(out)), nil
}

func listsVDAgent(chardevHelp string) bool {
	return slices.Contains(strings.Fields(chardevHelp), vdagentChardev)
}
