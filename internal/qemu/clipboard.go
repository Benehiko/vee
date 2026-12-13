package qemu

import (
	"context"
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

// SupportsClipboard reports whether the QEMU binary has the qemu-vdagent
// chardev, which exists only in builds that found the spice-protocol headers.
// QEMU refuses to start on a chardev it does not know.
func SupportsClipboard(ctx context.Context, binary string) bool {
	if binary == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, binary, "-machine", "none", "-chardev", "help").CombinedOutput() //nolint:gosec // binary is the QEMU vee is about to start.
	return err == nil && listsVDAgent(string(out))
}

func listsVDAgent(chardevHelp string) bool {
	return slices.Contains(strings.Fields(chardevHelp), vdagentChardev)
}
