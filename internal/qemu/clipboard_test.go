package qemu

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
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
	if ok, err := SupportsClipboard(t.Context(), ""); ok || err != nil {
		t.Errorf("SupportsClipboard(\"\") = %t, %v; want false, nil", ok, err)
	}
	if ok, err := SupportsClipboard(t.Context(), "/nonexistent/qemu-system-aarch64"); ok || err == nil {
		t.Errorf("SupportsClipboard(missing binary) = %t, %v; want false and an error", ok, err)
	}
}

func fakeQEMU(t *testing.T, script string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake QEMU is a shell script")
	}
	bin := filepath.Join(t.TempDir(), "qemu-system-aarch64")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil { //nolint:gosec // the fake QEMU must be executable.
		t.Fatal(err)
	}
	return bin
}

func TestSupportsClipboardAsksTheBinary(t *testing.T) {
	with := fakeQEMU(t, "echo 'Available chardev backend types:'; echo '  qemu-vdagent'")
	if ok, err := supportsClipboard(t.Context(), with, 5*time.Second); !ok || err != nil {
		t.Errorf("supportsClipboard(QEMU with the chardev) = %t, %v; want true, nil", ok, err)
	}
	without := fakeQEMU(t, "echo 'Available chardev backend types:'; echo '  stdio'")
	if ok, err := supportsClipboard(t.Context(), without, 5*time.Second); ok || err != nil {
		t.Errorf("supportsClipboard(QEMU without the chardev) = %t, %v; want false, nil", ok, err)
	}
}

func TestSupportsClipboardTimeoutIsAnError(t *testing.T) {
	slow := fakeQEMU(t, "exec sleep 10")
	ok, err := supportsClipboard(t.Context(), slow, 100*time.Millisecond)
	if ok || err == nil {
		t.Fatalf("supportsClipboard(QEMU that hangs) = %t, %v; want false and an error", ok, err)
	}
	if !strings.Contains(err.Error(), "did not finish within") {
		t.Errorf("error = %q, want it to say the probe timed out", err)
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
