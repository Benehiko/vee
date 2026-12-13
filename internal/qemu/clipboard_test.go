package qemu

import (
	"slices"
	"strings"
	"testing"
)

func TestListsVDAgent(t *testing.T) {
	without := "Available chardev backend types: \n  stdio\n  vc\n  socket\n"
	if listsVDAgent(without) {
		t.Error("listsVDAgent() = true for a QEMU without the chardev")
	}
	if !listsVDAgent(without + "  qemu-vdagent\n") {
		t.Error("listsVDAgent() = false for a QEMU with the chardev")
	}
}

func TestSupportsClipboardMissingBinary(t *testing.T) {
	for _, bin := range []string{"", "/nonexistent/qemu-system-aarch64"} {
		if SupportsClipboard(t.Context(), bin) {
			t.Errorf("SupportsClipboard(%q) = true, want false", bin)
		}
	}
}

func TestClipboardArgsFollowGuestAgent(t *testing.T) {
	args := strings.Join(clipboardArgs(), " ")
	for _, want := range []string{"clipboard=on", "mouse=off", "name=com.redhat.spice.0", "bus=virtio-serial-clip.0"} {
		if !strings.Contains(args, want) {
			t.Errorf("clipboardArgs() = %q, want %q in it", args, want)
		}
	}

	q := &BaseMachine{qgaSocket: "/tmp/qga.sock", clipboard: true, cpu: &CPU{}}
	all := q.controlArgs()
	qga := slices.Index(all, "virtio-serial-pci,id=virtio-serial0")
	clip := slices.Index(all, "virtio-serial-pci,id=virtio-serial-clip")
	if qga < 0 || clip < qga {
		t.Errorf("guest agent controller at %d, clipboard controller at %d; want the clipboard last", qga, clip)
	}

	q.clipboard = false
	if slices.Contains(q.controlArgs(), "virtio-serial-pci,id=virtio-serial-clip") {
		t.Error("clipboard device attached with sharing off")
	}
}
