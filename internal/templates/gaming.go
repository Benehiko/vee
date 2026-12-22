package templates

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/Benehiko/vee/internal/images"
	"github.com/Benehiko/vee/internal/qemu"
	"github.com/Benehiko/vee/internal/vm"
	"github.com/Benehiko/vee/provider"
)

// GPUVendor describes the guest GPU type for driver selection.
type GPUVendor string

const (
	GPUVendorAMD    GPUVendor = "amd"
	GPUVendorNvidia GPUVendor = "nvidia"
	GPUVendorVirtio GPUVendor = "virtio"
)

// GamingOptions holds optional overrides for gaming VM creation.
type GamingOptions struct {
	// VirtiofsMountDir shares a host games directory (empty = skip).
	VirtiofsMountDir string
	// VirtiofsReadonly serves that share read-only, so a guest Steam cannot
	// write to a host library the host itself may have open.
	VirtiofsReadonly bool
	// GPUVendor selects guest GPU driver packages (amd, nvidia, virtio).
	// Defaults to "amd" when unset.
	GPUVendor GPUVendor
	// Passthrough enables GPU passthrough mode with KasmVNC for browser access.
	// When false, virgl / virtio-vga-gl is used (no PCI passthrough required).
	Passthrough bool
	// PCIAddr is required when Passthrough is true (e.g. "08:00.0").
	PCIAddr string
	// NICMode selects networking: "bridge" (default) or "user".
	// Use "user" with Headless+SSHPort for e2e testing without a bridge interface.
	NICMode string
	// Bridge NIC bridge interface (default "br0", only used when NICMode="bridge").
	Bridge string
	// MAC address for the bridge NIC (empty = let QEMU pick).
	MAC string
	// Headless suppresses the display window; SSH-only access.
	Headless bool
	// SSHPort is the host port forwarded to guest port 22 (user-mode NIC only).
	SSHPort int
	// User overrides the default guest login username ("gamer").
	User string
	// Password overrides the default guest login password (matches username).
	Password string
	// Emulate opts into TCG emulation when the distro image does not support
	// the host architecture (the Arch and Bazzite ISOs are x86_64-only).
	Emulate bool
}

// NewGamingArchConfig builds a VMConfig for an Arch Linux gaming VM.
// Arch + KDE Plasma + Wayland is used as the base; cloud-init handles setup.
func NewGamingArchConfig(ctx context.Context, p provider.Provider, name string, sshKeys []string, opts GamingOptions) (*vm.VMConfig, error) {
	if opts.GPUVendor == "" {
		opts.GPUVendor = GPUVendorAMD
	}
	if opts.Bridge == "" {
		opts.Bridge = "br0"
	}

	guestArch, err := guestArchFor(images.DistroArch, opts.Emulate)
	if err != nil {
		return nil, err
	}

	img, err := images.NewImage(p, images.DistroArch, "latest")
	if err != nil {
		return nil, fmt.Errorf("gaming-arch image: %w", err)
	}
	if err := img.Download(ctx); err != nil {
		return nil, fmt.Errorf("gaming-arch image download: %w", err)
	}

	conf := p.Config()
	vmDir := filepath.Join(conf.StoragePath, name)

	user := opts.User
	if user == "" {
		user = "gamer"
	}
	password := opts.Password
	if password == "" {
		password = user
	}
	writeFiles, runCmds := archGamingSetup(user, password, sshKeys, name, opts)

	gpuCfg := gamingGPUConfig(opts)
	if opts.Passthrough {
		gpuCfg = vm.GPUConfig{
			Mode:       vm.GPUPassthrough,
			PCIAddr:    opts.PCIAddr,
			AntiDetect: true,
		}
	}

	nicMode := opts.NICMode
	if nicMode == "" {
		nicMode = "bridge"
	}

	sshPort := opts.SSHPort
	if nicMode == "user" && sshPort == 0 {
		sshPort = deterministicSSHPort(name)
	}

	diskPath := filepath.Join(vmDir, "storage", "disk-os.qcow2")
	cfg := &vm.VMConfig{
		Name:     name,
		Template: "gaming-arch",
		Arch:     guestArch,
		Memory:   "16G",
		CPUs:     8,
		Sockets:  1,
		Cores:    8,
		Threads:  1,
		CPUModel: conf.DefaultCPUModel,
		NIC: vm.NICConfig{
			Mode:   nicMode,
			Bridge: opts.Bridge,
			Model:  "virtio-net-pci",
			MAC:    opts.MAC,
		},
		GPU:      gpuCfg,
		Headless: opts.Headless,
		SSHPort:  sshPort,
		UEFI:     vm.UEFIConfig{Enabled: true},
		Disks: []vm.DiskConfig{
			{
				Path:      diskPath,
				Size:      "80G",
				Format:    "qcow2",
				Interface: "virtio",
				Media:     "disk",
				Cache:     "writeback",
			},
			{
				Path:       img.AbsolutePath(),
				Interface:  "ide",
				Media:      "cdrom",
				Cache:      "none",
				Readonly:   true,
				InstallISO: true,
			},
		},
		CloudInit: &vm.CloudInitConfig{
			Hostname:   name,
			User:       user,
			SSHKeys:    sshKeys,
			RunCmds:    runCmds,
			WriteFiles: writeFiles,
		},
		SSHUser:    user,
		RTC:        "base=localtime,clock=host",
		GuestAgent: true,
		CreatedAt:  time.Now(),
	}

	setGamingArchDisplay(cfg, opts.Passthrough)

	if opts.VirtiofsMountDir != "" {
		cfg.VirtiofsMounts = []vm.VirtiofsMount{
			{SharedDir: opts.VirtiofsMountDir, Tag: "Games", Readonly: opts.VirtiofsReadonly},
		}
	}

	return cfg, nil
}

func setGamingArchDisplay(cfg *vm.VMConfig, passthrough bool) {
	if !passthrough {
		return
	}
	// Add a secondary virtio-gpu alongside the VFIO GPU for SPICE display.
	// KasmVNC service is not installed in-guest yet — see kasmvncSetup below.
	cfg.VGA = "none"
	cfg.ExtraDevices = []string{"virtio-gpu-pci,edid=on,xres=1920,yres=1080"}
	cfg.SPICE = &vm.SPICEConfig{Port: 0, DisableTicketing: true}
	cfg.Services = []vm.ServiceEntry{
		{Name: "spice", Port: 0, Protocol: vm.ServiceSPICE},        // port filled by manager
		{Name: "sunshine", Port: 47991, Protocol: vm.ServiceHTTPS}, // web UI = streaming port + 1
	}
}

// NewGamingBazziteConfig builds a VMConfig for a Bazzite gaming VM.
// Bazzite is an immutable Fedora Atomic derivative with Steam + Proton pre-installed.
// It boots from the Bazzite ISO directly — no cloud-init (Bazzite uses its own installer).
func NewGamingBazziteConfig(ctx context.Context, p provider.Provider, name string, opts GamingOptions) (*vm.VMConfig, error) {
	if opts.GPUVendor == "" {
		opts.GPUVendor = GPUVendorAMD
	}
	if opts.Bridge == "" {
		opts.Bridge = "br0"
	}

	guestArch, err := guestArchFor(images.DistroBazzite, opts.Emulate)
	if err != nil {
		return nil, err
	}

	img, err := images.NewImage(p, images.DistroBazzite, "latest")
	if err != nil {
		return nil, fmt.Errorf("gaming-bazzite image: %w", err)
	}
	if err := img.Download(ctx); err != nil {
		return nil, fmt.Errorf("gaming-bazzite image download: %w", err)
	}

	conf := p.Config()
	vmDir := filepath.Join(conf.StoragePath, name)

	gpuCfg := gamingGPUConfig(opts)
	if opts.Passthrough {
		gpuCfg = vm.GPUConfig{
			Mode:       vm.GPUPassthrough,
			PCIAddr:    opts.PCIAddr,
			AntiDetect: true,
		}
	}

	diskPath := filepath.Join(vmDir, "storage", "disk-os.qcow2")
	cfg := &vm.VMConfig{
		Name:     name,
		Template: "gaming-bazzite",
		Arch:     guestArch,
		Memory:   "16G",
		CPUs:     8,
		Sockets:  1,
		Cores:    8,
		Threads:  1,
		CPUModel: conf.DefaultCPUModel,
		NIC: vm.NICConfig{
			Mode:   "bridge",
			Bridge: opts.Bridge,
			Model:  "virtio-net-pci",
			MAC:    opts.MAC,
		},
		GPU:  gpuCfg,
		UEFI: vm.UEFIConfig{Enabled: true},
		Disks: []vm.DiskConfig{
			{
				// Install target disk — Bazzite installer writes here.
				Path:      diskPath,
				Size:      "80G",
				Format:    "qcow2",
				Interface: "virtio",
				Media:     "disk",
				Cache:     "writeback",
			},
			{
				// Boot from the Bazzite ISO for first-time install.
				Path:       img.AbsolutePath(),
				Format:     "raw",
				Interface:  "ide",
				Media:      "cdrom",
				Readonly:   true,
				InstallISO: true,
			},
		},
		RTC:        "base=localtime,clock=host",
		GuestAgent: true,
		CreatedAt:  time.Now(),
	}

	if opts.Passthrough {
		cfg.VGA = "none"
		cfg.ExtraDevices = []string{"virtio-gpu-pci,edid=on,xres=1920,yres=1080"}
		cfg.SPICE = &vm.SPICEConfig{Port: 0, DisableTicketing: true}
		cfg.Services = []vm.ServiceEntry{
			{Name: "spice", Port: 0, Protocol: vm.ServiceSPICE},
		}
	}

	if opts.VirtiofsMountDir != "" {
		cfg.VirtiofsMounts = []vm.VirtiofsMount{
			{SharedDir: opts.VirtiofsMountDir, Tag: "Games", Readonly: opts.VirtiofsReadonly},
		}
	}

	return cfg, nil
}

const gamingSunshineSetup = `
echo "==> vee-firstboot: stage=sunshine-install"
# Install sunshine from AUR using yay (installed at image build time).
sudo -u "$VEEUSER" yay -S --noconfirm --answerdiff None --answerclean None sunshine

echo "==> vee-firstboot: stage=sunshine-config"
SUNSHINE_CONF_DIR="/home/$VEEUSER/.config/sunshine"
mkdir -p "$SUNSHINE_CONF_DIR"

# Sane defaults: KMS capture for amdgpu passthrough, VAAPI encoder on the
# passthrough GPU render node (renderD129 — renderD128 is virtio-gpu).
# Sunshine's web UI listens on port+1, so port=47990 → web UI on 47991.
cat > "$SUNSHINE_CONF_DIR/sunshine.conf" <<'SEOF'
# Sunshine configuration — managed by vee
port = 47990
capture = kms
encoder = vaapi
adapter_name = /dev/dri/renderD129
sunshine_name = vee-gaming
min_log_level = info
SEOF

# Force VAAPI to use the passthrough GPU render node, not virtio-gpu.
mkdir -p "/home/$VEEUSER/.config/systemd/user/sunshine.service.d"
cat > "/home/$VEEUSER/.config/systemd/user/sunshine.service.d/vaapi-amd.conf" <<'SEOF'
[Service]
Environment=LIBVA_DRM_DEVICE=/dev/dri/renderD129
Environment=LIBVA_DRIVER_NAME=radeonsi
SEOF
chown -R "$VEEUSER:$VEEUSER" "$SUNSHINE_CONF_DIR" "/home/$VEEUSER/.config/systemd"

echo "==> vee-firstboot: stage=sunshine-enable"
loginctl enable-linger "$VEEUSER"
VEEUID=$(id -u "$VEEUSER")
sudo -u "$VEEUSER" systemctl --user enable sunshine
sudo -u "$VEEUSER" XDG_RUNTIME_DIR="/run/user/$VEEUID" systemctl --user start sunshine || true`

const gamingVFIOChecks = `pkg_check sunshine

# Sunshine user service (runs under gamer user, enabled via linger)
VEEUSER=$(id -nu 1000 2>/dev/null || echo gamer)
VEEUID=$(id -u "$VEEUSER" 2>/dev/null || echo 1000)
sunshine_enabled=$(sudo -u "$VEEUSER" XDG_RUNTIME_DIR="/run/user/$VEEUID" systemctl --user is-enabled sunshine 2>/dev/null || true)
sunshine_enabled=${sunshine_enabled:-unknown}
if [[ "$sunshine_enabled" == "enabled" ]]; then
  checks+=("{\"name\":\"svc-user:sunshine\",\"ok\":true,\"detail\":\"enabled\"}")
else
  checks+=("{\"name\":\"svc-user:sunshine\",\"ok\":false,\"detail\":\"enabled=$sunshine_enabled\"}")
fi
file_check sunshine-conf "/home/$VEEUSER/.config/sunshine/sunshine.conf"

# Vulkan: verify radv can enumerate the amdgpu device.
# Arch Mesa 26 ships with -D amdgpu-virtio=true which breaks Vulkan on VFIO
# passthrough GPUs — radv routes init through vdrm_device_connect which fails
# on non-virtio fds. The fix is to rebuild mesa with -D amdgpu-virtio=false.
# Run as the user so DISPLAY/Wayland env isn't needed — we just check enumeration.
vulkan_out=$(vulkaninfo --summary 2>&1 || true)
if echo "$vulkan_out" | grep -q "PHYSICAL_DEVICE_TYPE_DISCRETE_GPU"; then
  gpu_name=$(echo "$vulkan_out" | grep "deviceName" | head -1 | awk -F'= ' '{print $2}' | xargs)
  checks+=("{\"name\":\"vulkan-radv\",\"ok\":true,\"detail\":\"$gpu_name\"}")
elif echo "$vulkan_out" | grep -q "vdrm_device_connect failed"; then
  checks+=("{\"name\":\"vulkan-radv\",\"ok\":false,\"detail\":\"amdgpu-virtio Mesa bug — rebuild mesa with -D amdgpu-virtio=false (see docs/gpu-passthrough-gaming.md)\"}")
else
  checks+=("{\"name\":\"vulkan-radv\",\"ok\":false,\"detail\":\"no discrete GPU in Vulkan enumeration\"}")
fi

# SPICE vdagent: the virtio-serial port must be present as a chardev.
# The kernel exposes it as /dev/virtio-ports/com.redhat.spice.0 (symlink to
# the vportNpM device). Its presence proves QEMU wired up the SPICE vdagent
# chardev and the guest kernel loaded the virtio-serial driver.
if [[ -e /dev/virtio-ports/com.redhat.spice.0 ]]; then
  checks+=("{\"name\":\"spice-vdagent-chardev\",\"ok\":true,\"detail\":\"/dev/virtio-ports/com.redhat.spice.0 present\"}")
else
  checks+=("{\"name\":\"spice-vdagent-chardev\",\"ok\":false,\"detail\":\"/dev/virtio-ports/com.redhat.spice.0 missing\"}")
fi
`

// archGamingSetup returns cloud-init write_files and runcmd for Arch gaming VMs.
//
// The live Arch ISO has only a 256M tmpfs root — package installation must
// target the real disk via pacstrap + arch-chroot, not the live environment.
// All configuration is written into the chroot; the VM powers off at the end
// so vee can eject the ISO and boot from the installed disk.
func archGamingSetup(user, password string, sshKeys []string, hostname string, opts GamingOptions) ([]vm.CloudInitWriteFile, []string) {
	gpuPkgs := "mesa lib32-mesa vulkan-radeon lib32-vulkan-radeon vulkan-icd-loader lib32-vulkan-icd-loader vulkan-tools"
	nvidia := opts.Passthrough && opts.GPUVendor == GPUVendorNvidia
	switch {
	case !opts.Passthrough:
		gpuPkgs += " vulkan-virtio lib32-vulkan-mesa-layers"
	case nvidia:
		gpuPkgs = "nvidia nvidia-utils lib32-nvidia-utils vulkan-icd-loader lib32-vulkan-icd-loader vulkan-tools"
	}

	// KasmVNC setup is temporarily disabled: kasmvncpasswd reads from /dev/tty
	// even with -w, which fails inside arch-chroot (no controlling terminal) and
	// aborts the install before vee-check is written. SPICE is the supported
	// remote display path for passthrough VMs until a TTY-free password seed is
	// wired up (e.g. writing ~/.kasm/passwd directly).
	kasmvncService := ""
	kasmvncSetup := ""

	// Only a passthrough VM has a second (VFIO) GPU for RADV to bind to, so
	// only there may the virtio render node be hidden; see the block this
	// substitutes into.
	hideVirtioRender := ""
	if opts.Passthrough {
		hideVirtioRender = `mkdir -p /mnt/etc/udev/rules.d
cat > /mnt/etc/udev/rules.d/90-vee-hide-virtio-render.rules <<'UEOF'
# Managed by vee — hide virtio-gpu render node from Vulkan/RADV so the VFIO GPU
# is selected. Keeps the virtio card (scanout) node available for SPICE.
SUBSYSTEM=="drm", KERNEL=="renderD*", DRIVERS=="virtio-pci", MODE="0000"
UEOF`
	} else {
		// virtio-gpu is the only GPU: keep its render node usable, and point the
		// Vulkan loader at the virtio (Venus) ICD. Without the second part RADV
		// still claims the node first and dies in vdrm_device_connect ("failed
		// to query GPU info"), leaving the guest with no Vulkan device at all.
		//
		// The third file works around a kwin/virgl incompatibility: kwin 6.7+
		// wraps client wl_shm buffers in udmabuf dma-bufs and imports them into
		// EGL. The virtio-gpu kernel driver turns such a foreign dma-buf into a
		// guest-memory blob resource; Mesa's virgl driver sends the host a
		// set_type for it, which virglrenderer silently rejects (no dmabuf fd),
		// so the resource never gets a GL texture. kwin's first sampler view
		// on it is then a fatal context error ("Illegal resource") and the
		// compositor freezes while the guest stays alive. Disabling the udmabuf
		// import makes kwin fall back to plain glTexImage2D uploads.
		hideVirtioRender = `mkdir -p /mnt/etc/udev/rules.d
cat > /mnt/etc/udev/rules.d/90-vee-virtio-render.rules <<'UEOF'
# Managed by vee — virtio-gpu is the only GPU here; keep its render node usable.
SUBSYSTEM=="drm", KERNEL=="renderD*", DRIVERS=="virtio-pci", MODE="0660", GROUP="render"
UEOF
mkdir -p /mnt/etc/environment.d
cat > /mnt/etc/environment.d/99-vee-venus-icd.conf <<'UEOF'
# Managed by vee — select the virtio (Venus) Vulkan ICD. RADV would otherwise
# claim the virtio render node and fail in vdrm_device_connect.
VK_DRIVER_FILES=/usr/share/vulkan/icd.d/virtio_icd.json
UEOF
cat > /mnt/etc/environment.d/98-vee-kwin-udmabuf.conf <<'UEOF'
# Managed by vee — keep kwin from importing client wl_shm buffers through
# udmabuf. On virtio-gpu those imports become guest-memory blob resources that
# the host virgl renderer cannot type; the first texture sampled from one is a
# fatal "Illegal resource" context error and kwin stops rendering for good.
# Triggered by any shm cursor image or software-rendered window (Steam,
# Chromium, glxgears under Xwayland). Not needed on a passthrough GPU.
KWIN_DISABLE_UDMABUF_IMPORT=1
UEOF`
	}

	nvidiaSetup := ""
	if nvidia {
		nvidiaSetup = `arch-chroot /mnt systemctl enable nvidia-persistenced`
	}

	sunshineSetup, vfioChecks := "", ""
	if opts.Passthrough {
		sunshineSetup, vfioChecks = gamingSunshineSetup, gamingVFIOChecks
	}

	installScript := fmt.Sprintf(`#!/bin/bash
# Redirect all output to both the install log and the serial console so that
# vee can tail the serial port and show live progress to the user.
exec > >(tee -a /var/log/vee-install.log /dev/ttyS0) 2>&1
set -euxo pipefail
DISK=/dev/vda
USER=%s
PASSWORD=%s

# On failure, surface the line + unwind any mounts so a subsequent re-run
# (manual or vee restart) is not blocked by stale partitions on $DISK.
on_err() {
  rc=$?
  echo "==> vee-install: FAILED at line $1 (exit $rc)"
  umount -R /mnt 2>/dev/null || true
  exit $rc
}
trap 'on_err $LINENO' ERR

echo "==> vee-install: stage=clock-sync"
# Wait for time sync — the live ISO boots with the clock at 1970-01-01,
# which makes every HTTPS cert look "not yet valid" and breaks pacman /
# reflector. Force NTP up before any network fetch.
timedatectl set-ntp true || true
for i in $(seq 1 30); do
  if timedatectl show -p NTPSynchronized --value | grep -q '^yes$'; then
    break
  fi
  sleep 2
done
echo "==> vee-install: stage=clock-sync-done clock=$(date -u '+%%Y-%%m-%%dT%%H:%%M:%%SZ')"

echo "==> vee-install: stage=network-wait"
# Wait for a default route + working DNS — runcmd fires before
# network-online.target on some images.
for i in $(seq 1 30); do
  if ip route show default | grep -q '^default ' && getent hosts archlinux.org >/dev/null 2>&1; then
    break
  fi
  sleep 2
done
echo "==> vee-install: stage=network-ready"

echo "==> vee-install: stage=partition"
# Partition: 512M EFI + rest as root
parted -s "$DISK" mklabel gpt
parted -s "$DISK" mkpart ESP fat32 1MiB 513MiB
parted -s "$DISK" set 1 esp on
parted -s "$DISK" mkpart primary ext4 513MiB 100%%

mkfs.fat -F32 "${DISK}1"
mkfs.ext4 -F "${DISK}2"

mount "${DISK}2" /mnt
mkdir -p /mnt/boot/efi
mount "${DISK}1" /mnt/boot/efi

echo "==> vee-install: stage=reflector"
# Pick fastest mirrors before pacstrap. Reflector reaches out over HTTPS
# only — rsync rate-tests routinely time out from this network. We write
# to a tempfile so a partial/failed reflector run never leaves an empty
# /etc/pacman.d/mirrorlist (which makes pacman -Sy fail with
# "no servers configured for repository").
pacman -Sy --noconfirm reflector
cp /etc/pacman.d/mirrorlist /etc/pacman.d/mirrorlist.iso
if reflector --protocol https --latest 20 --sort rate \
     --save /etc/pacman.d/mirrorlist.new 2>&1 \
   && [ -s /etc/pacman.d/mirrorlist.new ] \
   && grep -q '^Server = ' /etc/pacman.d/mirrorlist.new; then
  mv /etc/pacman.d/mirrorlist.new /etc/pacman.d/mirrorlist
  echo "==> vee-install: stage=reflector-done mirrors=$(grep -c '^Server = ' /etc/pacman.d/mirrorlist)"
else
  echo "==> vee-install: stage=reflector-failed using ISO mirrorlist"
  rm -f /etc/pacman.d/mirrorlist.new
  cp /etc/pacman.d/mirrorlist.iso /etc/pacman.d/mirrorlist
fi

# Enable multilib and strip empty/broken repo sections from live env pacman.conf.
# The ISO ships a bare [custom] section with no servers; any repo without a
# Server/Include line causes "no servers configured" for the whole sync.
python3 - <<'PYEOF'
import re, pathlib
p = pathlib.Path('/etc/pacman.conf')
txt = p.read_text()
# Split into [options] block + repo blocks. Keep only repos that have at
# least one Server= or Include= line, or are [core]/[extra] (which always do).
# Then append a clean [multilib] block regardless.
parts = re.split(r'(?=\n\[(?!options))', txt)
kept = []
for part in parts:
    header = re.search(r'^\[([^\]]+)\]', part.lstrip('\n'))
    if not header:
        kept.append(part)
        continue
    name = header.group(1)
    if name in ('options',):
        kept.append(part)
        continue
    # Drop commented-out or empty repo sections (no active Server/Include)
    if not re.search(r'^(?:Server|Include)\s*=', part, re.MULTILINE):
        continue
    # Drop any existing multilib block; we'll re-add a clean one below
    if name.startswith('multilib'):
        continue
    kept.append(part)
txt = ''.join(kept).rstrip('\n') + '\n\n[multilib]\nInclude = /etc/pacman.d/mirrorlist\n'
p.write_text(txt)
PYEOF
pacman -Sy --noconfirm

echo "==> vee-install: stage=pacstrap"
# Base system + gaming stack
pacstrap /mnt base linux linux-firmware grub efibootmgr sudo \
  networkmanager openssh qemu-guest-agent \
  plasma sddm xdg-desktop-portal-kde konsole \
  steam wine winetricks gamemode lib32-gamemode \
  pipewire pipewire-pulse pipewire-alsa wireplumber rtkit \
  libva-mesa-driver libva-utils \
  go git base-devel \
  %s

echo "==> vee-install: stage=pacstrap-done"

echo "==> vee-install: stage=fstab"
genfstab -U /mnt >> /mnt/etc/fstab

echo "==> vee-install: stage=locale"
# Locale + timezone
arch-chroot /mnt ln -sf /usr/share/zoneinfo/UTC /etc/localtime
echo "en_US.UTF-8 UTF-8" >> /mnt/etc/locale.gen
arch-chroot /mnt locale-gen
echo "LANG=en_US.UTF-8" > /mnt/etc/locale.conf

# Hostname
echo "%s" > /mnt/etc/hostname
cat >> /mnt/etc/hosts <<'HOSTSEOF'
127.0.0.1 localhost
::1       localhost
127.0.1.1 %s
HOSTSEOF

# Enable multilib in installed system (same robust approach as live env above)
python3 - <<'PYEOF'
import re, pathlib
p = pathlib.Path('/mnt/etc/pacman.conf')
txt = p.read_text()
parts = re.split(r'(?=\n\[(?!options))', txt)
kept = []
for part in parts:
    header = re.search(r'^\[([^\]]+)\]', part.lstrip('\n'))
    if not header:
        kept.append(part)
        continue
    name = header.group(1)
    if name in ('options',):
        kept.append(part)
        continue
    if not re.search(r'^(?:Server|Include)\s*=', part, re.MULTILINE):
        continue
    if name.startswith('multilib'):
        continue
    kept.append(part)
txt = ''.join(kept).rstrip('\n') + '\n\n[multilib]\nInclude = /etc/pacman.d/mirrorlist\n'
p.write_text(txt)
PYEOF

echo "==> vee-install: stage=users"
arch-chroot /mnt useradd -m -G wheel,gamemode,video,render,input -s /bin/bash "$USER"
echo "$USER:$PASSWORD" | arch-chroot /mnt chpasswd
sed -i 's/^# %%wheel ALL=(ALL:ALL) NOPASSWD: ALL/%%wheel ALL=(ALL:ALL) NOPASSWD: ALL/' /mnt/etc/sudoers

# SSH keys
mkdir -p /mnt/home/"$USER"/.ssh
chmod 700 /mnt/home/"$USER"/.ssh
echo "%s" > /mnt/home/"$USER"/.ssh/authorized_keys
chmod 600 /mnt/home/"$USER"/.ssh/authorized_keys
arch-chroot /mnt chown -R "$USER":"$USER" /home/"$USER"/.ssh

echo "==> vee-install: stage=yay"
# Build and install yay (AUR helper) as the gamer user inside the chroot.
# yay is a small Go binary — build is fast and does not require a GPU.
# GOPATH is set to a temp dir so the cache lands on the real disk, not tmpfs.
arch-chroot /mnt su - "$USER" -c '
  set -euo pipefail
  export GOPATH=/tmp/gopath
  mkdir -p /tmp/yay-build
  cd /tmp/yay-build
  git clone https://aur.archlinux.org/yay.git .
  makepkg -si --noconfirm
'
rm -rf /mnt/tmp/yay-build /mnt/tmp/gopath

# Performance tuning
cat > /mnt/etc/security/limits.d/99-gaming.conf <<'EOF'
* soft nofile 524288
* hard nofile 524288
* soft memlock unlimited
* hard memlock unlimited
* soft rtprio 99
* hard rtprio 99
* soft nice -11
* hard nice -11
EOF

cat > /mnt/etc/sysctl.d/99-gaming.conf <<'EOF'
vm.swappiness=10
kernel.split_lock_mitigate=0
vm.nr_hugepages=512
net.core.rmem_max=26214400
net.core.wmem_max=26214400
EOF

# PipeWire: raise quantum to 1024 frames to absorb VM CPU scheduling jitter.
# The default 256-frame quantum causes xruns when QEMU vCPU delivery is
# delayed by host preemption — manifests as crackling in Sunshine streams.
mkdir -p /mnt/etc/pipewire/pipewire.conf.d
cat > /mnt/etc/pipewire/pipewire.conf.d/99-vm-quantum.conf <<'EOF'
context.properties = {
    default.clock.rate          = 48000
    default.clock.quantum       = 1024
    default.clock.min-quantum   = 1024
    default.clock.max-quantum   = 8192
}
EOF

# WirePlumber: disable ALSA timer scheduling (tsched) and set a matching
# headroom. tsched relies on the system clock staying smooth — inside a VM
# the clock can stutter, causing the ALSA period to drift and produce xruns.
mkdir -p /mnt/etc/wireplumber/wireplumber.conf.d
cat > /mnt/etc/wireplumber/wireplumber.conf.d/99-vm-alsa.conf <<'EOF'
monitor.alsa.rules = [
    {
        matches = [ { node.name = "~alsa_*" } ]
        actions = {
            update-props = {
                api.alsa.period-size   = 1024
                api.alsa.headroom      = 8192
                api.alsa.disable-tsched = true
            }
        }
    }
]
EOF

# GRUB kernel params. console=ttyS0,115200 is critical for vee: vee's boot
# phase watcher tails serial.log to detect SSH-ready/multi-user. Without a
# serial console on the installed kernel, the watcher idles past install and
# vee start hangs until its 10-minute timeout even though SSH is up.
mkdir -p /mnt/etc/default/grub.d
cat > /mnt/etc/default/grub.d/99-gaming.cfg <<'EOF'
GRUB_CMDLINE_LINUX_DEFAULT="$GRUB_CMDLINE_LINUX_DEFAULT console=tty0 console=ttyS0,115200 split_lock_detect=off video=DP-1:e video=HDMI-A-1:e"
EOF

# SDDM autologin
mkdir -p /mnt/etc/sddm.conf.d
cat > /mnt/etc/sddm.conf.d/autologin.conf <<EOF
[Autologin]
User=$USER
Session=plasma
EOF

# journal-upload to vee host (gateway resolved at runtime)
cat > /mnt/etc/systemd/journal-upload.conf <<'EOF'
[Upload]
URL=http://vee-host:19532
EOF

# First-boot service to resolve vee-host and finish setup
cat > /mnt/etc/systemd/system/vee-firstboot.service <<'EOF'
[Unit]
Description=vee first-boot finalisation
After=network-online.target
Wants=network-online.target
ConditionPathExists=!/etc/vee-firstboot-done

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/bin/bash /etc/vee-firstboot.sh
ExecStartPost=/bin/touch /etc/vee-firstboot-done

[Install]
WantedBy=multi-user.target
EOF

cat > /mnt/etc/vee-firstboot.sh <<'FBEOF'
#!/bin/bash
set -euo pipefail
GW=$(ip route show default | awk '/default/{print $3; exit}')
if [ -n "$GW" ]; then
  sed -i '/vee-host/d' /etc/hosts
  echo "$GW vee-host" >> /etc/hosts
fi
systemctl enable --now systemd-journal-upload
sysctl --system

VEEUSER=$(id -nu 1000 2>/dev/null || echo gamer)
install -d -o "$VEEUSER" -g "$VEEUSER" "/home/$VEEUSER/.config"

# PipeWire RT priority drop-ins — rtkit grants elevated scheduling but only
# after PipeWire's direct setpriority() attempt fails. The drop-ins ensure
# the unit has sufficient RLIMIT_NICE/RLIMIT_RTPRIO for rtkit to act on.
mkdir -p "/home/$VEEUSER/.config/systemd/user/pipewire.service.d"
cat > "/home/$VEEUSER/.config/systemd/user/pipewire.service.d/99-limits.conf" <<'SEOF'
[Service]
LimitNICE=-11
LimitRTPRIO=99
LimitMEMLOCK=infinity
SEOF
mkdir -p "/home/$VEEUSER/.config/systemd/user/wireplumber.service.d"
cp "/home/$VEEUSER/.config/systemd/user/pipewire.service.d/99-limits.conf" \
   "/home/$VEEUSER/.config/systemd/user/wireplumber.service.d/99-limits.conf"

chown -R "$VEEUSER:$VEEUSER" "/home/$VEEUSER/.config/systemd"
%s
FBEOF
chmod +x /mnt/etc/vee-firstboot.sh

# Hide the virtio-gpu *render* node from Vulkan (passthrough VMs only).
#
# The passthrough VM carries a virtio-gpu-pci device alongside the VFIO GPU so
# SPICE/KMS has a scanout surface. Since Mesa 26, RADV enumerates every DRM
# render node during winsys init and routes each amdgpu device through the
# virtio "vdrm" winsys when a virtio-gpu render node is present. On the VFIO
# GPU that path fails ("could not get caps: Function not implemented" ->
# vdrm_device_connect failed -> failed to initialize winsys), RADV aborts
# entirely, and Vulkan silently falls back to llvmpipe — so Proton games run on
# the CPU. See docs/gpu-passthrough-gaming.md.
#
# Making the virtio *render* node unreadable (mode 0000) stops RADV from
# opening it, so RADV binds cleanly to the amdgpu node. The virtio *card* node
# (scanout) is left untouched, so SPICE/KMS display and Sunshine KMS capture
# keep working. Match by parent driver + render kernel name so the rule is
# robust to non-deterministic renderD* / card* numbering.
#
# This is only correct when there IS another GPU to fall back to. On a
# non-passthrough VM the virtio render node is the only one present, and
# blanking it leaves guest Vulkan with no device at all ("Failed to detect any
# valid GPUs"), which also kills the virgl/Venus path.
%s

%s

echo "==> vee-install: stage=services"
arch-chroot /mnt systemctl enable NetworkManager sshd sddm qemu-guest-agent vee-firstboot rtkit-daemon
arch-chroot /mnt systemctl --global enable pipewire pipewire-pulse wireplumber
%s

echo "==> vee-install: stage=grub"
arch-chroot /mnt grub-install --target=x86_64-efi --efi-directory=/boot/efi --bootloader-id=GRUB
# Disable os-prober: it scans all block devices which hangs inside a VM
# (IDE CDROMs, virtio disk) and is not needed — there is only one OS.
echo "GRUB_DISABLE_OS_PROBER=true" >> /mnt/etc/default/grub
arch-chroot /mnt grub-mkconfig -o /boot/grub/grub.cfg

# Set GRUB as the only boot entry — delete PXE/misc entries so the VM
# boots straight to GRUB on next start without waiting for PXE timeouts.
# Run in a subshell with -eu disabled: efibootmgr may not surface EFI vars
# inside the chroot on virtio VMs, so grub_num can be empty without error.
# NOTE: heredoc avoids the quote-juggling that previously leaked $grub_num
# into the outer (set -u) shell. Everything between BOOTORDER and BOOTORDER
# is fed verbatim to the chrooted bash, which runs with -eu disabled.
arch-chroot /mnt bash <<'BOOTORDER' || true
set +eu
grub_num=$(efibootmgr 2>/dev/null | grep -i "GRUB" | grep -oE "^Boot[0-9A-F]{4}" | head -1 | cut -c5- || true)
if [ -n "$grub_num" ]; then
  efibootmgr --quiet --bootorder "$grub_num" || true
  efibootmgr 2>/dev/null | grep -oE "^Boot[0-9A-F]{4}" | grep -v "Boot${grub_num}" | while read entry; do
    num="${entry#Boot}"
    efibootmgr --quiet --delete-bootnum --bootnum "$num" || true
  done
fi
BOOTORDER

%s

cat > /mnt/usr/local/bin/vee-check <<'CHECKEOF'
#!/bin/bash
# Outputs {"checks":[{"name":"...","ok":true,"detail":"..."},...]}
# Exit 0 always; callers inspect JSON for failures.
set -euo pipefail

checks=()

svc_check() {
  local name=$1
  local enabled active
  enabled=$(systemctl is-enabled "$name" 2>&1 || true)
  active=$(systemctl is-active "$name" 2>&1 || true)
  if [[ "$enabled" == "enabled" || "$enabled" == "static" ]] && [[ "$active" == "active" ]]; then
    checks+=("{\"name\":\"svc:$name\",\"ok\":true,\"detail\":\"enabled+active\"}")
  else
    checks+=("{\"name\":\"svc:$name\",\"ok\":false,\"detail\":\"enabled=$enabled active=$active\"}")
  fi
}

# svc_enabled_check asserts the unit is enabled (persists across reboots) but
# does not require it to be active right now. Used for display-manager services
# that cannot start in headless/virtio mode but must still be present for real
# hardware boots.
svc_enabled_check() {
  local name=$1
  local enabled
  enabled=$(systemctl is-enabled "$name" 2>&1 || true)
  if [[ "$enabled" == "enabled" || "$enabled" == "static" ]]; then
    checks+=("{\"name\":\"svc-enabled:$name\",\"ok\":true,\"detail\":\"enabled\"}")
  else
    checks+=("{\"name\":\"svc-enabled:$name\",\"ok\":false,\"detail\":\"enabled=$enabled\"}")
  fi
}

# svc_oneshot_check passes if a oneshot ran to completion at least once.
# A oneshot+RemainAfterExit unit gated by ConditionPathExists=!<marker> shows
# active=active during the boot that ran it and active=inactive on every
# subsequent boot (Condition suppresses the unit). Treat marker file presence
# AND ExecMainStatus=0 as success.
svc_oneshot_check() {
  local name=$1 marker=$2
  local active result
  active=$(systemctl is-active "$name" 2>&1 || true)
  result=$(systemctl show "$name" -p ExecMainStatus --value 2>/dev/null || true)
  if [[ "$active" == "active" ]]; then
    checks+=("{\"name\":\"svc:$name\",\"ok\":true,\"detail\":\"active (RemainAfterExit)\"}")
  elif [[ -e "$marker" && ( -z "$result" || "$result" == "0" ) ]]; then
    checks+=("{\"name\":\"svc:$name\",\"ok\":true,\"detail\":\"completed (marker=$marker exit=$result)\"}")
  else
    checks+=("{\"name\":\"svc:$name\",\"ok\":false,\"detail\":\"active=$active marker=$marker exit=$result\"}")
  fi
}

pkg_check() {
  local name=$1
  local out
  out=$(pacman -Q "$name" 2>&1 || true)
  if echo "$out" | grep -q "^$name "; then
    checks+=("{\"name\":\"pkg:$name\",\"ok\":true,\"detail\":\"$(echo "$out" | head -1)\"}")
  else
    checks+=("{\"name\":\"pkg:$name\",\"ok\":false,\"detail\":\"not installed\"}")
  fi
}

file_check() {
  local name=$1 path=$2
  if [[ -e "$path" ]]; then
    checks+=("{\"name\":\"file:$name\",\"ok\":true,\"detail\":\"$path exists\"}")
  else
    checks+=("{\"name\":\"file:$name\",\"ok\":false,\"detail\":\"$path missing\"}")
  fi
}

group_check() {
  local user=$1 group=$2
  if id -nG "$user" 2>/dev/null | grep -qw "$group"; then
    checks+=("{\"name\":\"group:$group\",\"ok\":true,\"detail\":\"$user in $group\"}")
  else
    checks+=("{\"name\":\"group:$group\",\"ok\":false,\"detail\":\"$user not in $group\"}")
  fi
}

# --- Point 1: self-integrity check -------------------------------------------
# Verify this script matches the SHA256 written at install time. A broken
# arch-chroot (wrong arch, missing deps) might still produce a file but with
# truncated or garbage content; this catches that without trusting the installer.
SELF_SHA=$(sha256sum /usr/local/bin/vee-check | awk '{print $1}')
EXPECTED_SHA=$(cat /etc/vee-check.sha256 2>/dev/null || true)
if [[ -n "$EXPECTED_SHA" && "$SELF_SHA" == "$EXPECTED_SHA" ]]; then
  checks+=("{\"name\":\"self-integrity\",\"ok\":true,\"detail\":\"sha256 matches\"}")
elif [[ -z "$EXPECTED_SHA" ]]; then
  checks+=("{\"name\":\"self-integrity\",\"ok\":false,\"detail\":\"no reference checksum at /etc/vee-check.sha256\"}")
else
  checks+=("{\"name\":\"self-integrity\",\"ok\":false,\"detail\":\"sha256 mismatch: got $SELF_SHA want $EXPECTED_SHA\"}")
fi

# --- Point 2: services -------------------------------------------------------
# sddm: assert enabled (survives reboots) but do not require active — headless
# virtio has no display so sddm will not activate on this boot.
svc_check NetworkManager
svc_check sshd
svc_enabled_check sddm
svc_check qemu-guest-agent
# vee-firstboot is oneshot+RemainAfterExit gated by ConditionPathExists=!marker.
# It is active only on the boot that ran it; subsequent boots skip via the
# condition. Treat marker presence as a successful prior run.
svc_oneshot_check vee-firstboot /etc/vee-firstboot-done

# --- Point 4: firstboot actually ran ----------------------------------------
# The service writes this sentinel after ExecStart succeeds. Checking
# is-active alone would pass if RemainAfterExit=yes is set but the script
# never actually ran (e.g. ConditionPathExists suppressed it).
file_check firstboot-done /etc/vee-firstboot-done

# vee-firstboot.sh resolves the host gateway as vee-host; verify the entry
# made it into /etc/hosts (proves the script body executed, not just the unit).
if grep -q 'vee-host' /etc/hosts 2>/dev/null; then
  checks+=("{\"name\":\"firstboot-vee-host\",\"ok\":true,\"detail\":\"vee-host in /etc/hosts\"}")
else
  checks+=("{\"name\":\"firstboot-vee-host\",\"ok\":false,\"detail\":\"vee-host missing from /etc/hosts\"}")
fi

# User/group
group_check gamer wheel
group_check gamer gamemode

# Packages
pkg_check steam
pkg_check plasma-desktop
pkg_check pipewire
pkg_check wireplumber
pkg_check gamemode
pkg_check yay

# PipeWire VM audio tuning — verify config files are in place
file_check pipewire-vm-quantum /etc/pipewire/pipewire.conf.d/99-vm-quantum.conf
file_check wireplumber-vm-alsa /etc/wireplumber/wireplumber.conf.d/99-vm-alsa.conf

# --- Point 3: GPU/SPICE validation ------------------------------------------
# /dev/dri must exist — virtio-gpu creates at least renderD128 at boot.
if [[ -d /dev/dri ]] && ls /dev/dri/renderD* /dev/dri/card* >/dev/null 2>&1; then
  dri_nodes=$(ls /dev/dri/ | tr '\n' ' ')
  checks+=("{\"name\":\"gpu-dri-nodes\",\"ok\":true,\"detail\":\"$dri_nodes\"}")
else
  checks+=("{\"name\":\"gpu-dri-nodes\",\"ok\":false,\"detail\":\"/dev/dri missing or empty\"}")
fi

%s
# Config files
file_check sddm-autologin /etc/sddm.conf.d/autologin.conf

# multilib in pacman.conf
if grep -q '\[multilib\]' /etc/pacman.conf 2>/dev/null; then
  checks+=("{\"name\":\"multilib\",\"ok\":true,\"detail\":\"pacman.conf has [multilib]\"}")
else
  checks+=("{\"name\":\"multilib\",\"ok\":false,\"detail\":\"[multilib] missing from pacman.conf\"}")
fi

# sudo nopasswd
if sudo -n true 2>/dev/null; then
  checks+=("{\"name\":\"sudo-nopasswd\",\"ok\":true,\"detail\":\"ok\"}")
else
  checks+=("{\"name\":\"sudo-nopasswd\",\"ok\":false,\"detail\":\"sudo -n true failed\"}")
fi

# fstab >= 2 real entries
fstab_lines=$(grep -vc '^\s*#\|^\s*$' /etc/fstab 2>/dev/null || true)
fstab_lines=${fstab_lines:-0}
if [[ "$fstab_lines" -ge 2 ]]; then
  checks+=("{\"name\":\"fstab\",\"ok\":true,\"detail\":\"$fstab_lines entries\"}")
else
  checks+=("{\"name\":\"fstab\",\"ok\":false,\"detail\":\"only $fstab_lines entries\"}")
fi

joined=$(IFS=,; echo "${checks[*]}")
printf '{"checks":[%%s]}\n' "$joined"
CHECKEOF
chmod 0755 /mnt/usr/local/bin/vee-check

# Point 1: write the reference checksum so vee-check can verify itself.
# The chroot is still mounted; compute against the mounted path.
sha256sum /mnt/usr/local/bin/vee-check | awk '{print $1}' > /mnt/etc/vee-check.sha256

echo "==> vee-install: stage=cleanup"
umount -R /mnt
echo "==> vee-install: stage=done"
poweroff`, user, password, gpuPkgs, hostname, hostname, strings.Join(sshKeys, "\n"), sunshineSetup, hideVirtioRender, kasmvncService, nvidiaSetup, kasmvncSetup, vfioChecks)

	writeFiles := []vm.CloudInitWriteFile{
		{
			Path:        "/install.sh",
			Content:     installScript,
			Permissions: "0755",
		},
	}
	runCmds := []string{`bash /install.sh`}

	return writeFiles, runCmds
}

// gamingGPUConfig is the virtio-GPU configuration a gaming VM starts from
// before any passthrough override. Games lock the pointer for mouse-look and
// read relative deltas, which the default absolute tablet never produces on a
// Wayland guest, so the gaming template defaults to the relative mouse (and
// with it QEMU's SDL window, which can lock the host pointer). --pointer
// tablet on create puts the desktop-style pointer back.
func gamingGPUConfig(_ GamingOptions) vm.GPUConfig {
	return vm.GPUConfig{Mode: vm.GPUVirtio, Pointer: string(qemu.PointerMouse)}
}
