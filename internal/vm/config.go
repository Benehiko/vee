package vm

import (
	"strings"
	"time"

	"github.com/Benehiko/vee/internal/backend"
)

type DiskConfig struct {
	Path        string `yaml:"path"         json:"path"`
	Size        string `yaml:"size"         json:"size"`
	Format      string `yaml:"format"       json:"format"`
	Interface   string `yaml:"interface"    json:"interface"`
	Media       string `yaml:"media"        json:"media"`
	Cache       string `yaml:"cache"        json:"cache"`
	Readonly    bool   `yaml:"readonly"     json:"readonly"`
	BackingFile string `yaml:"backing_file,omitempty" json:"backing_file,omitempty"`
	// Serial is passed to the virtio-blk-pci device (passthrough disks).
	Serial string `yaml:"serial,omitempty" json:"serial,omitempty"`
	// Passthrough marks this as a raw host block device (e.g. /dev/disk/by-id/...).
	// Path must point to the host device. Format, cache, aio are set automatically.
	Passthrough bool `yaml:"passthrough,omitempty" json:"passthrough,omitempty"`
	// ImageFile marks this as a pre-existing host image file that vee adopts
	// as-is (e.g. `vee create --boot-disk ubuntu.qcow2`). vee never creates,
	// resizes or deletes such a disk, and Format records the image's real
	// format so it is not misread as raw.
	ImageFile bool `yaml:"image_file,omitempty" json:"image_file,omitempty"`
	// BootIndex sets the UEFI boot priority for this disk. 1 = highest priority.
	// 0 means unset (firmware default ordering). Lower values boot first.
	BootIndex int `yaml:"boot_index,omitempty" json:"boot_index,omitempty"`
	// InstallISO marks a cdrom disk as a one-shot installer image. vee attaches
	// it on the first boot (InstallState = pending) and removes it from the
	// saved config once the install is complete (InstallState = ready), so the
	// VM never re-enters the installer on subsequent starts.
	InstallISO bool `yaml:"install_iso,omitempty" json:"install_iso,omitempty"`
	// Scratch marks a disk as one-shot install scratch space (e.g. the Windows
	// 11 24H2 template's writable copy of the install DVD). Like InstallISO it is
	// attached only during install and stripped once the install completes, but
	// unlike an ISO its backing qcow2 is VM-specific, so vee also deletes the
	// file on teardown instead of leaving it to waste disk.
	Scratch bool `yaml:"scratch,omitempty" json:"scratch,omitempty"`
}

// IsInstallISO reports whether this disk is a one-shot installer image that must
// be stripped once installation completes. It returns true for disks explicitly
// flagged with InstallISO, and also for any cdrom-media disk. The cdrom fallback
// keeps legacy configs written before the InstallISO field existed working: their
// installer disks carry media=cdrom but no install_iso flag, so keying strip
// logic on InstallISO alone would leave a dead cdrom attached forever once its
// backing ISO is removed.
func (d DiskConfig) IsInstallISO() bool {
	return d.InstallISO || d.Media == "cdrom"
}

// IsScratch reports whether this disk is one-shot install scratch space that
// must be stripped from the config AND have its backing file deleted once
// installation completes.
func (d DiskConfig) IsScratch() bool {
	return d.Scratch
}

type NICConfig struct {
	Mode     string   `yaml:"mode"              json:"mode"`
	Bridge   string   `yaml:"bridge,omitempty"  json:"bridge,omitempty"`
	Model    string   `yaml:"model"             json:"model"`
	MAC      string   `yaml:"mac"               json:"mac"`
	HostFwds []string `yaml:"host_fwds,omitempty" json:"host_fwds,omitempty"`
	// IPv6 controls guest IPv6 in user mode. Unset means automatic: on only
	// when the host has a global IPv6 address. See docs/networking.md.
	IPv6 *bool `yaml:"ipv6,omitempty" json:"ipv6,omitempty"`
}

type GPUMode string

const (
	GPUNone        GPUMode = "none"
	GPUVirtio      GPUMode = "virtio"
	GPUPassthrough GPUMode = "passthrough"
	// GPUAppleGFX uses Apple's ParavirtualizedGraphics.framework (QEMU >= 10.0,
	// macOS host). It accelerates macOS guests only.
	GPUAppleGFX GPUMode = "apple-gfx"
	// GPUHelios attaches the virtio-gpu-gl-pci + Venus device the WinBoat
	// Helios Windows display driver (https://github.com/winboat-org/helios)
	// binds to, giving Windows guests D3D11/D3D12 over Vulkan on the host GPU.
	// It needs the qemu-helios QEMU fork (VMConfig.QemuBinary) and renders
	// through egl-headless, so the guest screen is reached over VNC.
	// Experimental — Helios itself is pre-release.
	GPUHelios GPUMode = "helios"
)

type GPUConfig struct {
	Mode    GPUMode `yaml:"mode"              json:"mode"`
	PCIAddr string  `yaml:"pci_addr,omitempty" json:"pci_addr,omitempty"`
	// ExtraVFIOAddrs lists additional PCI addresses that must be passed through
	// alongside the primary GPU — typically the GPU's HDMI/DP audio function
	// (e.g. "0000:08:00.1"). All addresses in the same IOMMU reset domain must
	// be owned by the same VFIO container.
	ExtraVFIOAddrs []string `yaml:"extra_vfio_addrs,omitempty" json:"extra_vfio_addrs,omitempty"`
	// ROMFile is a path to a VBIOS dump to pass to the guest via romfile=.
	// Required on some AMD GPUs when rombar=1 alone is insufficient for the
	// guest driver to initialize display output.
	ROMFile string `yaml:"rom_file,omitempty"   json:"rom_file,omitempty"`
	// ROMBar enables the PCI ROM BAR for the GPU (rombar=1). Required on AMD
	// GPUs passed through via VFIO so the guest amdgpu driver can read the
	// VBIOS and initialize display CRTCs. Defaults to false (rombar=0) which
	// is correct for devices where no display output is needed.
	ROMBar bool `yaml:"rom_bar,omitempty"    json:"rom_bar,omitempty"`
	// RebindReset performs a vfio-pci → native driver → vfio-pci rebind cycle
	// before each VM start as a soft reset workaround for AMD GPUs that do not
	// support FLR (e.g. Navi31/RDNA3). The native driver name (e.g. "amdgpu")
	// must be provided via RebindResetDriver.
	RebindReset       bool   `yaml:"rebind_reset,omitempty"        json:"rebind_reset,omitempty"`
	RebindResetDriver string `yaml:"rebind_reset_driver,omitempty" json:"rebind_reset_driver,omitempty"`
	AntiDetect        bool   `yaml:"anti_detect,omitempty"         json:"anti_detect,omitempty"`
	// GLBackend selects the host OpenGL backend for the -display gl= suboption
	// when Mode is virtio. On macOS use "es" (ANGLE/Metal, stable) or "core"
	// (native, unstable); on Linux "on". Empty picks the host default.
	GLBackend string `yaml:"gl_backend,omitempty" json:"gl_backend,omitempty"`
	// Venus enables the Vulkan-over-virtio (Venus) path on the virtio-gpu-gl
	// device. Requires a virglrenderer/QEMU built with Venus and a host Vulkan
	// driver (MoltenVK on macOS). Experimental — desktop Vulkan compositing is
	// not reliable yet; prefer virgl OpenGL for the desktop.
	Venus bool `yaml:"venus,omitempty" json:"venus,omitempty"`
	// HostMem sizes the host memory window for blob resources used by Venus
	// (e.g. "8G"). Only relevant when Venus is true.
	HostMem string `yaml:"host_mem,omitempty" json:"host_mem,omitempty"`
	// Pointer selects the virtio pointing device on the virtio-GPU path:
	// "tablet" (absolute, the default — the host cursor maps onto the guest
	// screen with no grab) or "mouse" (relative — the host window grabs the
	// cursor and forwards deltas, which pointer-locked games need for
	// mouse-look; Wayland compositors turn absolute motion into a zero delta).
	Pointer string `yaml:"pointer,omitempty" json:"pointer,omitempty"`
	// FullScreen opens the VM's display window in full screen. The guest
	// follows the window's size, so the desktop takes the screen's
	// resolution.
	FullScreen bool `yaml:"full_screen,omitempty" json:"full_screen,omitempty"`
	// GameMode runs QEMU from an app bundle that macOS treats as a game, so
	// macOS turns on Game Mode while the VM window is in full screen: the VM
	// gets first claim on the CPU and GPU. macOS hosts only.
	GameMode bool `yaml:"game_mode,omitempty" json:"game_mode,omitempty"`
	// VNC is the -vnc display address for GPU mode helios (e.g.
	// "127.0.0.1:1" = TCP 5901). Helios renders through egl-headless, which
	// has no window, so VNC is how the guest screen is viewed. Empty picks
	// 127.0.0.1:0 (TCP 5900).
	VNC string `yaml:"vnc,omitempty" json:"vnc,omitempty"`
	// RenderNode pins egl-headless (and so virglrenderer/Venus) to one host
	// GPU in GPU mode helios, e.g. /dev/dri/renderD129 on a multi-GPU host.
	// Empty lets Mesa pick the default device.
	RenderNode string `yaml:"render_node,omitempty" json:"render_node,omitempty"`
	// disableGL forces the plain 2D adapter for one boot; set by the
	// start-time GL-crash retry when the resolved QEMU's windowed display
	// backend was built without OpenGL. Unexported so it never persists —
	// the limitation belongs to the QEMU binary, not the VM, and a future
	// GL-capable QEMU should pick GL back up.
	disableGL bool
}

// MacOSConfig carries the artifacts a macOS guest needs, in backend-neutral
// form (issue #51). The blobs are the opaque Virtualization.framework
// hardware-model and machine-identifier values produced at restore time —
// base64 in JSON, !!binary in YAML, the same encoding macosvm.json uses, so
// macosvm bundles import directly. A future QEMU vmapple backend (issue #50)
// derives its ECID and trimmed aux image from these same artifacts.
type MacOSConfig struct {
	// AuxiliaryStorage is the path to the untrimmed auxiliary storage image
	// (NVRAM analog) created by the macOS restore.
	AuxiliaryStorage  string `yaml:"auxiliary_storage"  json:"auxiliary_storage"`
	HardwareModel     []byte `yaml:"hardware_model"     json:"hardware_model"`
	MachineIdentifier []byte `yaml:"machine_identifier" json:"machine_identifier"`
	// ScreenSharingGrantPending records that vee owes this guest the privacy
	// grants its Screen Sharing service needs. Provisioning cannot write them:
	// macOS creates the database they live in on the guest's first boot, and a
	// restored guest has never booted. So provisioning sets this, and every
	// start retries the grant while the disk is idle, clearing the flag once it
	// lands — a granted guest never attaches its disk again.
	ScreenSharingGrantPending bool `yaml:"screen_sharing_grant_pending,omitempty" json:"screen_sharing_grant_pending,omitempty"`
	// ScreenSharingUnsupported records that vee gave up authorizing Screen
	// Sharing because the guest's privacy database is not one it can write.
	// That never becomes writable, so the grant is not retried — and callers
	// must not read the cleared pending flag above as "authorized".
	ScreenSharingUnsupported bool `yaml:"screen_sharing_unsupported,omitempty" json:"screen_sharing_unsupported,omitempty"`
	// Display sizes the mandatory guest display; zero values pick defaults.
	DisplayWidthPx  int64 `yaml:"display_width_px,omitempty"  json:"display_width_px,omitempty"`
	DisplayHeightPx int64 `yaml:"display_height_px,omitempty" json:"display_height_px,omitempty"`
	DisplayPPI      int64 `yaml:"display_ppi,omitempty"       json:"display_ppi,omitempty"`
	// MinCPUs / MinMemoryBytes are the restored image's configuration
	// requirements. Persisted so every consumer (create-time overrides,
	// vee config edits, start) can clamp to them — a guest configured below
	// these will not boot.
	MinCPUs        uint64 `yaml:"min_cpus,omitempty"         json:"min_cpus,omitempty"`
	MinMemoryBytes uint64 `yaml:"min_memory_bytes,omitempty" json:"min_memory_bytes,omitempty"`
}

type UEFIConfig struct {
	Enabled  bool   `yaml:"enabled"            json:"enabled"`
	CodePath string `yaml:"code_path,omitempty" json:"code_path,omitempty"`
	VarsPath string `yaml:"vars_path"          json:"vars_path"`
}

type SPICEConfig struct {
	Port             int  `yaml:"port"               json:"port"`
	DisableTicketing bool `yaml:"disable_ticketing"  json:"disable_ticketing"`
}

type VirtiofsMount struct {
	SocketPath string `yaml:"socket_path" json:"socket_path"`
	SharedDir  string `yaml:"shared_dir"  json:"shared_dir"`
	Tag        string `yaml:"tag"         json:"tag"`
	// Readonly serves the share read-only, so the guest can read and traverse
	// it but virtiofsd refuses every write. Use it when the host directory is
	// live data the guest has no business modifying — a Steam library the host
	// also has open, for instance.
	Readonly bool `yaml:"readonly,omitempty" json:"readonly,omitempty"`
}

type TPMConfig struct {
	Enabled bool `yaml:"enabled" json:"enabled"`
}

// CloudInitWriteFile describes a file to drop on first boot.
type CloudInitWriteFile struct {
	Path        string `yaml:"path"                  json:"path"`
	Content     string `yaml:"content"               json:"content"`
	Permissions string `yaml:"permissions,omitempty" json:"permissions,omitempty"`
	Owner       string `yaml:"owner,omitempty"       json:"owner,omitempty"`
	Defer       bool   `yaml:"defer,omitempty"       json:"defer,omitempty"`
	// Encoding, when set (e.g. "b64"), is emitted as cloud-init's `encoding:`
	// key so Content can carry base64-encoded binary data verbatim. Empty means
	// the content is written literally.
	Encoding string `yaml:"encoding,omitempty"    json:"encoding,omitempty"`
}

// CloudInitConfig carries first-boot configuration rendered into a cidata ISO.
type CloudInitConfig struct {
	Hostname    string               `yaml:"hostname,omitempty"     json:"hostname,omitempty"`
	User        string               `yaml:"user,omitempty"         json:"user,omitempty"`
	Password    string               `yaml:"password,omitempty"     json:"password,omitempty"`
	DefaultUser string               `yaml:"default_user,omitempty" json:"default_user,omitempty"`
	SSHKeys     []string             `yaml:"ssh_keys,omitempty"     json:"ssh_keys,omitempty"`
	Packages    []string             `yaml:"packages,omitempty"     json:"packages,omitempty"`
	RunCmds     []string             `yaml:"run_cmds,omitempty"     json:"run_cmds,omitempty"`
	WriteFiles  []CloudInitWriteFile `yaml:"write_files,omitempty"  json:"write_files,omitempty"`
}

// SeedFile is one file placed in the root of an installer seed ISO.
type SeedFile struct {
	Name    string `yaml:"name"    json:"name"`
	Content string `yaml:"content" json:"content"`
}

// ServiceProtocol describes how a service should be accessed.
type ServiceProtocol string

const (
	ServiceHTTP  ServiceProtocol = "http"
	ServiceHTTPS ServiceProtocol = "https"
	ServiceSPICE ServiceProtocol = "spice"
	ServiceTCP   ServiceProtocol = "tcp"
)

// ServiceEntry declares a named guest service that vee tunnel can connect to.
// Port is the port inside the VM (or on the host for user-mode HostFwds).
type ServiceEntry struct {
	Name     string          `yaml:"name"     json:"name"`
	Port     int             `yaml:"port"     json:"port"`
	Protocol ServiceProtocol `yaml:"protocol" json:"protocol"`
}

type VMConfig struct {
	Name     string `yaml:"name"                    json:"name"`
	Template string `yaml:"template"                json:"template"`
	// Backend selects the virtualization backend: "qemu" (default) or "vz"
	// (Apple Virtualization.framework, Apple Silicon hosts — issue #51).
	// Empty means QEMU, so configs written before this field existed keep
	// working unchanged.
	Backend string `yaml:"backend,omitempty"       json:"backend,omitempty"`
	// Arch is the guest CPU architecture in QEMU naming ("aarch64", "x86_64").
	// Empty means the host's native arch (hardware-accelerated). A cross-arch
	// value runs the guest under TCG emulation — functional but much slower —
	// with the matching system qemu binary, firmware, and machine type resolved
	// automatically. QEMU backend only.
	Arch string `yaml:"arch,omitempty"          json:"arch,omitempty"`
	// QemuBinary overrides the qemu-system binary for this VM only, instead
	// of the vee-managed build. GPU mode helios needs it: the Helios display
	// path depends on the qemu-helios fork (max_hostmem, native OPTIMAL
	// scanout). Point it at an installed build (meson install), not the build
	// tree, so QEMU finds its modules and firmware data. Ignored for
	// cross-arch (emulated) guests, which resolve their own binary.
	QemuBinary string `yaml:"qemu_binary,omitempty"   json:"qemu_binary,omitempty"`
	// QemuEnv adds KEY=VALUE entries to the QEMU process environment,
	// overriding inherited values — e.g. LD_LIBRARY_PATH and
	// RENDER_SERVER_EXEC_PATH for a QEMU fork paired with its own
	// virglrenderer build (GPU mode helios).
	QemuEnv  []string `yaml:"qemu_env,omitempty" json:"qemu_env,omitempty"`
	Memory   string   `yaml:"memory"                  json:"memory"`
	CPUs     int      `yaml:"cpus"                    json:"cpus"`
	Sockets  int      `yaml:"sockets"                 json:"sockets"`
	Cores    int      `yaml:"cores"                   json:"cores"`
	Threads  int      `yaml:"threads"                 json:"threads"`
	CPUModel string   `yaml:"cpu_model"               json:"cpu_model"`
	CPUFlags []string `yaml:"cpu_flags,omitempty"     json:"cpu_flags,omitempty"`
	// MachineType overrides the -machine type (e.g. "q35,smm=on"). Empty uses
	// the provider default.
	MachineType string `yaml:"machine_type,omitempty" json:"machine_type,omitempty"`
	// Nested exposes hardware virtualization (EL2) to the guest so it can run
	// its own hypervisor — KVM, and with it Docker Desktop for Linux, KubeVirt,
	// Firecracker (issue #85). Wired only for arm64 (aarch64) QEMU guests,
	// where it becomes -machine virt,virtualization=on; the accelerator decides
	// at start whether the host can honour it (HVF: M3 or later on macOS 15+;
	// KVM: an ARM nested-virt kernel). macOS guests can never nest — Apple's
	// frameworks do not work inside a VM.
	Nested bool `yaml:"nested,omitempty" json:"nested,omitempty"`
	// Globals are extra -global args (e.g. the secure-pflash global that arms
	// SMM-based Secure Boot).
	Globals []string     `yaml:"globals,omitempty" json:"globals,omitempty"`
	Disks   []DiskConfig `yaml:"disks"                   json:"disks"`
	NIC     NICConfig    `yaml:"nic"                     json:"nic"`
	GPU     GPUConfig    `yaml:"gpu,omitempty"           json:"gpu,omitempty"`
	UEFI    UEFIConfig   `yaml:"uefi,omitempty"          json:"uefi,omitempty"`
	// MacOS holds the macOS-guest artifacts (vz backend, issue #51).
	MacOS          *MacOSConfig     `yaml:"macos,omitempty"         json:"macos,omitempty"`
	SPICE          *SPICEConfig     `yaml:"spice,omitempty"         json:"spice,omitempty"`
	VirtiofsMounts []VirtiofsMount  `yaml:"virtiofs_mounts,omitempty" json:"virtiofs_mounts,omitempty"`
	CloudInit      *CloudInitConfig `yaml:"cloud_init,omitempty"    json:"cloud_init,omitempty"`
	// SeedFiles, when set, are rendered into a "cidata"-labelled seed ISO
	// attached as a read-only cdrom at create time — for installer ISOs whose
	// autoinstall keys off the cidata volume label but reads its own file set
	// instead of the NoCloud user-data/meta-data pair (Omarchy). Mutually
	// independent from CloudInit; QEMU guests only.
	SeedFiles []SeedFile `yaml:"seed_files,omitempty" json:"seed_files,omitempty"`
	TPM       *TPMConfig `yaml:"tpm,omitempty"           json:"tpm,omitempty"`
	SSHUser   string     `yaml:"ssh_user,omitempty"      json:"ssh_user,omitempty"`
	// SSHHost overrides IP resolution for SSH-based operations (backup, status).
	// Set this for non-template VMs whose IP cannot be resolved from the MAC.
	// Format: host or host:port (port defaults to 22).
	SSHHost  string `yaml:"ssh_host,omitempty"      json:"ssh_host,omitempty"`
	SSHShare bool   `yaml:"ssh_share,omitempty"     json:"ssh_share,omitempty"`
	// Vsock attaches a virtio-vsock device for a private host↔guest channel
	// (issue #119). QEMU backend: vhost-vsock-pci (Linux hosts only), the
	// same device ssh_share enables, with vsock_cid picking the guest CID.
	// vz backend: a VZVirtioSocketDevice, driven through the helper control
	// protocol (Manager.VZVsockConnect / VZVsockListen).
	Vsock        bool     `yaml:"vsock,omitempty"         json:"vsock,omitempty"`
	VsockCID     uint32   `yaml:"vsock_cid,omitempty"     json:"vsock_cid,omitempty"`
	Headless     bool     `yaml:"headless,omitempty"      json:"headless,omitempty"`
	SSHPort      int      `yaml:"ssh_port,omitempty"      json:"ssh_port,omitempty"`
	GuestAgent   bool     `yaml:"guest_agent,omitempty"   json:"guest_agent,omitempty"`
	ExtraDevices []string `yaml:"extra_devices,omitempty" json:"extra_devices,omitempty"`
	// Audio attaches an output-only sound card played through the host's
	// audio API (Core Audio on macOS). QEMU backend only.
	Audio bool `yaml:"audio,omitempty"         json:"audio,omitempty"`
	// NoClipboard keeps the host clipboard out of the guest. vee shares it by
	// default with windowed QEMU guests on macOS.
	NoClipboard bool `yaml:"no_clipboard,omitempty" json:"no_clipboard,omitempty"`
	NoQoSBoost  bool `yaml:"no_qos_boost,omitempty" json:"no_qos_boost,omitempty"`
	// Gamepad bridges the game controller connected to the Mac into the guest
	// for as long as the VM runs. macOS hosts and Linux guests only.
	Gamepad bool `yaml:"gamepad,omitempty" json:"gamepad,omitempty"`
	// InstallDevices are -device values attached only while the install is
	// pending, then stripped from the config on the first start after it
	// completes — like InstallISO disks. E.g. a bootstrap VGA adapter that
	// shows Windows Setup before the guest's real display driver exists.
	InstallDevices []string `yaml:"install_devices,omitempty" json:"install_devices,omitempty"`
	VGA            string   `yaml:"vga,omitempty"           json:"vga,omitempty"`
	Hostname       string   `yaml:"hostname,omitempty"      json:"hostname,omitempty"`
	TrueNASAPIKey  string   `yaml:"truenas_api_key,omitempty" json:"truenas_api_key,omitempty"`
	TrueNASUser    string   `yaml:"truenas_user,omitempty"  json:"truenas_user,omitempty"`
	VPNProvider    string   `yaml:"vpn_provider,omitempty"  json:"vpn_provider,omitempty"`
	// Services lists named guest services available via vee tunnel.
	Services []ServiceEntry `yaml:"services,omitempty" json:"services,omitempty"`
	// CPUPinning is a list of host CPU indices to pin the VM's vCPU threads to
	// (e.g. [4,5,6,7]). Empty means no pinning. The host kernel can still
	// schedule other work on those cores; add isolcpus= to the host kernel
	// cmdline for full isolation.
	CPUPinning []int `yaml:"cpu_pinning,omitempty" json:"cpu_pinning,omitempty"`
	// RTC overrides the -rtc argument (e.g. "base=localtime,clock=host").
	// Leave empty for the default (UTC). Set for Windows and gaming VMs.
	RTC string `yaml:"rtc,omitempty"         json:"rtc,omitempty"`
	// AutoStart marks the VM to be started automatically by the vee daemon on boot.
	AutoStart bool `yaml:"auto_start,omitempty"  json:"auto_start,omitempty"`
	// SkipInstall skips the auto-install pass on first boot. The VM boots
	// directly from its primary disk as if installation were already complete.
	// Set this when attaching a disk that already has an OS on it.
	SkipInstall bool `yaml:"skip_install,omitempty" json:"skip_install,omitempty"`
	// Kernel boots a Linux guest directly from this external kernel image
	// instead of a bootloader on the disk — for minimal/appliance images that
	// ship as kernel + command line + data disk with no EFI bootloader (issue
	// #129). Absolute host path. Wired for the vz backend (VZLinuxBootLoader);
	// mutually exclusive with EFI disk boot per guest.
	Kernel string `yaml:"kernel,omitempty" json:"kernel,omitempty"`
	// Cmdline is the kernel command line for a direct-kernel boot (e.g.
	// "console=hvc0 root=/dev/vda"). Requires kernel.
	Cmdline string `yaml:"cmdline,omitempty" json:"cmdline,omitempty"`
	// Initrd is an optional initial ramdisk for a direct-kernel boot.
	// Absolute host path; requires kernel.
	Initrd    string    `yaml:"initrd,omitempty" json:"initrd,omitempty"`
	CreatedAt time.Time `yaml:"created_at"            json:"created_at"`
}

// BackendName resolves the VM's virtualization backend, defaulting to QEMU
// when the field is empty (configs predating backend support).
func (c *VMConfig) BackendName() backend.Name {
	if c.Backend == "" {
		return backend.QEMU
	}
	return backend.Name(c.Backend)
}

// WindowsGuest reports whether the config describes a Windows guest. It
// matters wherever vee speaks to the inside of the VM: the shell an exec
// request lands in is cmd.exe, not a POSIX shell.
func (c *VMConfig) WindowsGuest() bool {
	return strings.Contains(strings.ToLower(c.Template), "windows")
}

// SSHUsername resolves the account SSH-based operations log in as: the
// explicit ssh_user override, then the cloud-init user created at build time,
// then the distro image's default user. Templates that skip creating a user
// (docker, desktop, dns-sink — the Alpine image ships no bash for useradd)
// inject the SSH keys into the image's default user only, so without the
// last fallback ssh(1) would silently substitute the host username. Returns
// "" when the config carries no account at all (e.g. macOS guests).
func (c *VMConfig) SSHUsername() string {
	if c.SSHUser != "" {
		return c.SSHUser
	}
	if c.CloudInit == nil {
		return ""
	}
	if c.CloudInit.User != "" {
		return c.CloudInit.User
	}
	return c.CloudInit.DefaultUser
}
