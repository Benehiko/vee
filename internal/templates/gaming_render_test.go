package templates

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/Benehiko/vee/internal/vm"
)

func TestGamingInstallScriptRender(t *testing.T) {
	files, runs := archGamingSetup("alano", "s3cr3t", []string{"ssh-ed25519 AAAA..."}, "lotmonster-gaming", GamingOptions{
		GPUVendor:   GPUVendorAMD,
		Passthrough: false,
	})
	if len(files) == 0 {
		t.Fatal("no write_files generated")
	}
	if len(runs) == 0 {
		t.Fatal("no runcmd generated")
	}
	body := files[0].Content
	for _, want := range []string{
		"set -euxo pipefail",
		"timedatectl set-ntp true",
		"trap 'on_err $LINENO' ERR",
		"reflector --protocol https --latest",
		"pacstrap /mnt base linux",
		"USER=alano",
		"PASSWORD=s3cr3t",
		`echo "$USER:$PASSWORD" | arch-chroot /mnt chpasswd`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("install script missing %q", want)
		}
	}
	for _, bad := range []string{"%%", "%!", "%(MISSING)"} {
		if strings.Contains(body, bad) {
			t.Errorf("install script contains stray %q (Sprintf escape leaked)", bad)
		}
	}
}

// The udev rule that blanks the virtio render node is only correct when a VFIO
// GPU is present for RADV to bind to instead. On a non-passthrough VM the
// virtio node is the only GPU, so hiding it leaves guest Vulkan with no device
// at all — which also takes out the virgl/Venus path.
func TestGamingHideVirtioRenderOnlyForPassthrough(t *testing.T) {
	const rule = "90-vee-hide-virtio-render.rules"

	files, _ := archGamingSetup("alano", "s3cr3t", nil, "vm", GamingOptions{
		GPUVendor:   GPUVendorAMD,
		Passthrough: false,
	})
	if body := files[0].Content; strings.Contains(body, rule) {
		t.Error("non-passthrough install writes the virtio render-node hiding rule; it would blank the only GPU the guest has")
	}

	files, _ = archGamingSetup("alano", "s3cr3t", nil, "vm", GamingOptions{
		GPUVendor:   GPUVendorAMD,
		Passthrough: true,
		PCIAddr:     "08:00.0",
	})
	body := files[0].Content
	if !strings.Contains(body, rule) {
		t.Error("passthrough install is missing the virtio render-node hiding rule")
	}
	if !strings.Contains(body, `SUBSYSTEM=="drm", KERNEL=="renderD*", DRIVERS=="virtio-pci", MODE="0000"`) {
		t.Error("passthrough install is missing the udev match line")
	}
}

// The install script runs from the live ISO with the target root mounted at
// /mnt, so config written to a bare /etc lands on the ISO's tmpfs and is gone
// after the reboot. Every path the installer writes must be under /mnt.
func TestGamingInstallWritesIntoTargetRoot(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		files, _ := archGamingSetup("alano", "s3cr3t", nil, "vm", GamingOptions{
			GPUVendor:   GPUVendorAMD,
			Passthrough: passthrough,
		})
		for _, line := range strings.Split(files[0].Content, "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "#") {
				continue
			}
			for _, prefix := range []string{"cat > /etc/", "mkdir -p /etc/", "cat >> /etc/"} {
				if strings.HasPrefix(line, prefix) {
					t.Errorf("passthrough=%v: install writes to the live ISO instead of the target root: %q",
						passthrough, line)
				}
			}
		}
	}
}

// kwin's udmabuf import of wl_shm client buffers is fatal on virtio-gpu: the
// host virgl renderer cannot type a guest-memory blob, so the first texture
// sampled from one kills kwin's GL context ("Illegal resource") and the
// compositor freezes. The env file that disables it belongs only to the
// virtio (non-passthrough) install; a passthrough GPU imports udmabuf fine.
func TestGamingDisablesKwinUdmabufOnlyForVirtio(t *testing.T) {
	const conf = "/mnt/etc/environment.d/98-vee-kwin-udmabuf.conf"
	const setting = "KWIN_DISABLE_UDMABUF_IMPORT=1"

	files, _ := archGamingSetup("alano", "s3cr3t", nil, "vm", GamingOptions{
		GPUVendor:   GPUVendorAMD,
		Passthrough: false,
	})
	body := files[0].Content
	if !strings.Contains(body, "cat > "+conf) {
		t.Errorf("virtio install does not write %s", conf)
	}
	if !strings.Contains(body, setting) {
		t.Errorf("virtio install is missing %s", setting)
	}

	files, _ = archGamingSetup("alano", "s3cr3t", nil, "vm", GamingOptions{
		GPUVendor:   GPUVendorAMD,
		Passthrough: true,
		PCIAddr:     "08:00.0",
	})
	if body := files[0].Content; strings.Contains(body, setting) {
		t.Error("passthrough install disables kwin's udmabuf import; a real GPU handles it and the workaround costs upload bandwidth")
	}
}

func TestGamingArchDisplay(t *testing.T) {
	cfg := &vm.VMConfig{GPU: gamingGPUConfig(GamingOptions{})}
	setGamingArchDisplay(cfg, false)
	if cfg.SPICE != nil {
		t.Error("virtio VM has SPICE, which replaces the accelerated window with a 2D adapter")
	}
	if len(cfg.Services) != 0 {
		t.Errorf("virtio VM lists services it does not run: %+v", cfg.Services)
	}

	cfg = &vm.VMConfig{GPU: vm.GPUConfig{Mode: vm.GPUPassthrough}}
	setGamingArchDisplay(cfg, true)
	if cfg.SPICE == nil || len(cfg.ExtraDevices) == 0 || cfg.VGA != "none" {
		t.Errorf("passthrough VM lost its SPICE display: %+v", cfg)
	}
	if len(cfg.Services) != 2 || cfg.Services[0].Protocol != vm.ServiceSPICE {
		t.Errorf("passthrough services = %+v, want spice and sunshine", cfg.Services)
	}
}

func TestGamingChecksMatchDisplay(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		files, _ := archGamingSetup("alano", "s3cr3t", nil, "vm", GamingOptions{Passthrough: passthrough})
		for _, check := range []string{"vulkan-radv", "spice-vdagent-chardev"} {
			if got := strings.Contains(files[0].Content, check); got != passthrough {
				t.Errorf("passthrough=%v: install has the %s check = %v", passthrough, check, got)
			}
		}
	}
}

func TestGamingFirstBoot(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		files, _ := archGamingSetup("alano", "s3cr3t", nil, "vm", GamingOptions{Passthrough: passthrough})
		install := files[0].Content
		_, rest, _ := strings.Cut(install, "<<'FBEOF'\n")
		firstBoot, _, ok := strings.Cut(rest, "\nFBEOF\n")
		if !ok {
			t.Fatal("no first-boot script")
		}
		if strings.Contains(firstBoot, "/mnt") {
			t.Errorf("passthrough=%v: first boot writes to /mnt, which exists only during the install", passthrough)
		}
		if got := strings.Contains(install, "sunshine"); got != passthrough {
			t.Errorf("passthrough=%v: install mentions sunshine = %v", passthrough, got)
		}
		bash, err := exec.LookPath("bash")
		if err != nil {
			continue
		}
		for name, script := range map[string]string{"install": install, "first boot": firstBoot} {
			cmd := exec.CommandContext(t.Context(), bash, "-n") //nolint:gosec // G204: checks the syntax of a generated script.
			cmd.Stdin = strings.NewReader(script)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("passthrough=%v: %s script has a syntax error: %v\n%s", passthrough, name, err, out)
			}
		}
	}
}

func TestGamingNvidiaDriverOnlyForPassthrough(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		files, _ := archGamingSetup("alano", "s3cr3t", nil, "vm", GamingOptions{
			GPUVendor:   GPUVendorNvidia,
			Passthrough: passthrough,
		})
		body := files[0].Content
		if got := strings.Contains(body, "nvidia-utils"); got != passthrough {
			t.Errorf("passthrough=%v: install has the NVIDIA driver = %v", passthrough, got)
		}
		if got := strings.Contains(body, "nvidia-persistenced"); got != passthrough {
			t.Errorf("passthrough=%v: install enables nvidia-persistenced = %v", passthrough, got)
		}
		if got := strings.Contains(body, "vulkan-virtio"); got == passthrough {
			t.Errorf("passthrough=%v: install has vulkan-virtio = %v", passthrough, got)
		}
	}
}

// Gaming VMs exist to run games, and games need relative mouse deltas for
// mouse-look, so the template's virtio configuration asks for the relative
// pointer by default. Passthrough keeps its own GPU block (real GPU, no
// virtio pointer concern).
func TestGamingDefaultsToRelativePointer(t *testing.T) {
	cfg := gamingGPUConfig(GamingOptions{GPUVendor: GPUVendorAMD})
	if cfg.Mode != vm.GPUVirtio {
		t.Fatalf("gaming GPU mode = %q, want %q", cfg.Mode, vm.GPUVirtio)
	}
	if cfg.Pointer != "mouse" {
		t.Errorf("gaming pointer = %q, want mouse", cfg.Pointer)
	}
}
