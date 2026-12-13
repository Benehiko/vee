// Package build assembles a *vm.VMConfig from a set of options that mirror the
// `vee create` flag surface. Both the CLI flag handler and the TUI form
// converge on this package so the two entry points produce identical configs
// for identical inputs.
//
// Build does no interactive I/O. Templates that require interactive prompts
// (torrent VPN selection, passthrough device picker) accept their results via
// the Extras fields below; the caller is responsible for collecting them
// before calling Build.
package build

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"go.uber.org/zap"

	"github.com/Benehiko/vee/internal/backend"
	"github.com/Benehiko/vee/internal/gpu"
	"github.com/Benehiko/vee/internal/images"
	"github.com/Benehiko/vee/internal/media"
	"github.com/Benehiko/vee/internal/mirror"
	"github.com/Benehiko/vee/internal/platform"
	"github.com/Benehiko/vee/internal/qemu"
	"github.com/Benehiko/vee/internal/qemubin"
	"github.com/Benehiko/vee/internal/sshkeys"
	"github.com/Benehiko/vee/internal/templates"
	"github.com/Benehiko/vee/internal/vm"
	"github.com/Benehiko/vee/internal/vpn"
	"github.com/Benehiko/vee/provider"
)

// Opts is a flat representation of every value `vee create` can collect, from
// either flags or the TUI form. Bool pointers represent tri-state (unset / set
// to true / set to false) so we can replicate cobra's "Flags().Changed()"
// semantics — only override template defaults when the field was explicitly
// provided.
type Opts struct {
	// Required.
	Name     string
	Template string

	// Backend overrides the virtualization backend: "qemu" or "vz". Empty
	// keeps the template's choice (QEMU everywhere except the macos
	// template). Selecting vz for a Linux template runs the guest on Apple's
	// Virtualization.framework (Apple Silicon hosts; issue #127).
	Backend string

	// Common defaults — empty string / 0 means "use template default".
	Memory string
	CPUs   int

	// Distro selection (devbox/server/docker/ubuntu-server/windows).
	Distro        string
	DistroVersion string

	// Networking.
	NICMode   string
	NICBridge string
	NICMAC    string

	// Disk options.
	Disk      string   // primary qcow2 size, e.g. "50G"
	DataDisks []string // host block devices for passthrough, repeatable
	BootDisk  string   // path of the data-disk to mark as UEFI boot priority 1
	// BootDiskPath relocates the managed boot qcow2 disk to a host directory of
	// the caller's choosing (e.g. a fast NVMe) instead of the default
	// <storage_path>/<name>/storage. The value is a directory; vee keeps its
	// generated disk filename inside it. Only the disk image moves — the rest of
	// the VM directory (vm.yaml, logs, sockets, UEFI vars) stays under
	// <storage_path>/<name>. No effect on raw-device --boot-disk passthrough.
	BootDiskPath string

	// SPICE / display.
	SPICEPort *int
	Headless  *bool

	// UEFI.
	UEFI *bool

	// GPU.
	GPUMode    string
	GPUPCI     string
	GPUVendor  string // amd | nvidia | virtio (gaming templates)
	AntiDetect *bool
	// GLBackend selects the host OpenGL backend for virtio mode: "on" (Linux
	// EGL), "es" (ANGLE/Metal, macOS) or "core" (native macOS, unstable).
	GLBackend string
	// Venus enables Vulkan-over-virtio on the virtio-gpu-gl device.
	Venus *bool
	// HostMem sizes the host memory window for Venus blob resources (e.g. "8G").
	HostMem string
	// Pointer selects the guest pointing device on the virtio-GPU path:
	// "tablet" (absolute, default) or "mouse" (relative, for pointer-locked
	// games).
	Pointer string
	// FullScreen opens the VM window in full screen.
	FullScreen bool
	// Audio attaches an output-only sound card played through the host.
	Audio bool
	// NoClipboard keeps the host clipboard out of the guest.
	NoClipboard bool
	// Gamepad bridges the controller connected to the Mac into the guest.
	Gamepad bool
	// HeliosSetup is the host path to HeliosSetup.exe for GPU mode helios
	// (windows template only).
	HeliosSetup string
	// QemuBinary overrides the qemu-system binary for this VM (required by
	// GPU mode helios: the qemu-helios fork).
	QemuBinary string
	// QemuEnv adds KEY=VALUE entries to the QEMU process environment.
	QemuEnv []string
	// VNC is the VNC address for GPU mode helios (e.g. 127.0.0.1:3).
	VNC string
	// RenderNode pins GPU mode helios to one host GPU's DRM render node.
	RenderNode string
	// HeliosBootstrapVGA attaches a standard VGA adapter for the Windows
	// install only (GPU mode helios).
	HeliosBootstrapVGA bool

	// Virtiofs share.
	VirtiofsDir string
	VirtiofsTag string
	// VirtiofsReadonly serves the share read-only (virtiofsd --readonly).
	VirtiofsReadonly bool

	// SSH.
	SSHKeyFile string
	SSHShare   *bool
	SSHPort    int

	// Vsock attaches a virtio-vsock device for a private host↔guest channel
	// (issue #119).
	Vsock *bool

	// Hostname.
	Hostname string

	// User overrides the guest login username. Honored by the gaming-arch and
	// macos templates — the other cloud-init templates hard-code their
	// username in systemd units and file paths.
	User string
	// Password sets the guest login password (chpasswd) for any cloud-init
	// template. Empty means no password is set (SSH key-only).
	Password string

	// Passthrough template specifics.
	NVMeDev  string
	OVMFVars string

	// Nested exposes hardware virtualization (EL2) to the guest so it can run
	// its own hypervisor. arm64 (aarch64) QEMU guests only; see
	// vm.VMConfig.Nested.
	Nested bool

	// Emulate opts into running an x86_64-only guest under TCG emulation on a
	// non-x86_64 host (omarchy on Apple Silicon). Without it such templates
	// refuse with a hint, so nobody lands in an emulated guest by accident.
	Emulate bool

	// NoAutoInstall skips the auto-install pass. The VM boots directly from
	// its primary disk, treating it as already installed. Use when attaching
	// a disk that already has an OS on it.
	NoAutoInstall bool

	// Interactive-only fields. Populated by the CLI/TUI surface before
	// calling Build; Build itself does no prompting.
	TorrentExtras   *TorrentExtras
	JellyfinExtras  *JellyfinExtras
	DNSSinkExtras   *DNSSinkExtras
	BitmagnetExtras *BitmagnetExtras
	RunnerExtras    *RunnerExtras

	// MacOSExtras selects the macOS guest's image source (vz backend).
	MacOSExtras *MacOSExtras
}

// MacOSExtras carries the macos template's image-source and first-boot
// options.
type MacOSExtras struct {
	// IPSW is "latest" (default), an https URL, or a local .ipsw path.
	IPSW string
	// MacosvmDir imports an existing macosvm bundle instead of restoring.
	MacosvmDir string
	// SkipFirstBoot leaves the restored guest at Setup Assistant instead of
	// provisioning an admin account, SSH and Screen Sharing offline.
	SkipFirstBoot bool
}

// TorrentExtras carries the data that the torrent template needs to be built,
// which is normally collected from interactive prompts.
type TorrentExtras struct {
	Mounts      []templates.ShareMount
	NFSMounts   []templates.NFSMount
	NordConf    *vpn.NordVPNConfig
	WireGuard   *vpn.WireGuardConfig
	VPNProvider string
}

// JellyfinExtras carries the media sources and any secrets (SMB passwords)
// collected from the CLI/TUI before invoking the jellyfin template.
type JellyfinExtras struct {
	Libraries []media.Source
	Secrets   map[string]string
}

// DNSSinkExtras carries the AdGuard Home admin credentials collected before
// invoking the dns-sink template. PasswordHash is a bcrypt hash — the plaintext
// password never reaches the VM config or the cloud-init seed in clear form.
type DNSSinkExtras struct {
	AdminUser    string
	PasswordHash string
}

// BitmagnetExtras carries the values the bitmagnet template needs that are
// normally collected from interactive prompts: the WireGuard config that backs
// the kill-switch, the generated PostgreSQL password, and the host directory
// bind-mounted as the database's data directory.
type BitmagnetExtras struct {
	// PGDataHostDir is an absolute host path used as PostgreSQL's data
	// directory over virtiofs. Empty keeps the database on the VM's own disk.
	PGDataHostDir string
	// PGDataHostUID and PGDataHostGID own PGDataHostDir on the host. The guest's
	// postgres account is renumbered to match, because virtiofs will not let the
	// guest chown the share. See templates.BitmagnetOptions.
	PGDataHostUID int
	PGDataHostGID int
	// PGPassword is the password for the bitmagnet database role. It is
	// generated per-VM rather than supplied by the operator.
	PGPassword string
	// WireGuard, when nil, disables the VPN entirely — a deliberate and
	// warned-about choice, since the DHT crawler otherwise announces the
	// guest's real address to the swarm.
	WireGuard   *vpn.WireGuardConfig
	VPNProvider string
}

// RunnerExtras carries the GitHub Actions runner registration data collected
// interactively before invoking the github-runner template.
type RunnerExtras struct {
	URL    string   // repo or org URL, e.g. https://github.com/owner/repo
	Token  string   // short-lived registration token from the GitHub API
	Labels []string // runner labels; defaults to [self-hosted, linux, kvm] when empty
	// RestoredCreds, when non-empty, carries runner credential files decrypted
	// from a host snapshot. The template injects them and skips config.sh
	// registration, so a recreated runner rejoins GitHub without a new token.
	RestoredCreds []templates.RunnerCredFile
	// SSHPrivKey, when non-empty, is the OpenSSH private key (global or
	// per-instance) injected into the runner user so CI jobs can reach GitHub
	// over SSH. nil means no SSH key is provisioned.
	SSHPrivKey []byte
}

// Build returns a fully-populated *vm.VMConfig for the given Opts. It does not
// persist the config — that is the caller's job (typically vm.Manager.Create).
func Build(ctx context.Context, prov provider.Provider, opts Opts) (*vm.VMConfig, error) {
	if opts.Name == "" {
		return nil, fmt.Errorf("name is required")
	}
	if opts.Template == "" && opts.BootDisk == "" && len(opts.DataDisks) == 0 {
		return nil, fmt.Errorf("template is required")
	}

	if err := validateVirtiofsRequest(opts.VirtiofsDir, platform.SupportsVirtiofsd()); err != nil {
		return nil, err
	}

	sshKeys, err := loadSSHKeys(opts.SSHKeyFile)
	if err != nil {
		return nil, err
	}

	cfg, err := configFromTemplate(ctx, prov, opts, sshKeys)
	if err != nil {
		return nil, err
	}

	// Safety net behind the per-template checks: no config may reach the
	// manager with a cross-arch guest unless the user opted into emulation.
	// Templates refuse earlier (before downloading anything); this catches a
	// future template that sets Arch without wiring the opt-in through.
	if cfg.Arch != "" && cfg.Arch != platform.DefaultGuestArch() && !opts.Emulate {
		return nil, fmt.Errorf("template %q builds a %s guest but this host's native guest arch is %s — "+
			"pass --emulate to run it under TCG emulation (functional, but slower than a native guest)",
			opts.Template, cfg.Arch, platform.DefaultGuestArch())
	}

	if err := applyOverrides(ctx, cfg, opts, prov); err != nil {
		return nil, err
	}
	applyMirror(ctx, cfg, prov)
	return cfg, nil
}

// applyMirror wires the host pacman caching proxy into Arch cloud-init
// configs. It is a no-op for non-Arch templates, for VMs whose CloudInit is
// nil (the gaming installer scripts handle their own mirror config), and when
// the provider's mirror mode resolves to disabled.
func applyMirror(ctx context.Context, cfg *vm.VMConfig, prov provider.Provider) {
	if cfg.CloudInit == nil {
		return
	}
	if !isArchDistro(cfg) {
		return
	}
	pc := prov.Config()
	d := mirror.Resolve(ctx, mirror.ParseMode(pc.MirrorMode), cfg.NIC.Mode, pc.MirrorAddress)
	if !d.Enabled {
		if d.Reason != "" {
			prov.Logger().Info("mirror skipped", zap.String("vm", cfg.Name), zap.String("reason", d.Reason))
		}
		return
	}
	cfg.CloudInit.WriteFiles = append(cfg.CloudInit.WriteFiles, vm.CloudInitWriteFile{
		Path:        "/etc/pacman.d/mirrorlist",
		Content:     mirror.PacmanMirrorlistContent(d.GuestURL),
		Permissions: "0644",
	})
	prov.Logger().Info("mirror enabled", zap.String("vm", cfg.Name), zap.String("url", d.GuestURL))
}

// isArchDistro reports whether the VM cloud-init was built for Arch. Templates
// always set DefaultUser via images.DefaultUser; we match on that user as the
// stable signal (Arch's default cloud-image user is "arch").
func isArchDistro(cfg *vm.VMConfig) bool {
	if cfg.CloudInit == nil {
		return false
	}
	return cfg.CloudInit.DefaultUser == images.DefaultUser(images.DistroArch)
}

// loadSSHKeys reads the user's --ssh-keys file (if any) and always appends
// the vee-managed keypair so `vee ssh` works without manual configuration.
func loadSSHKeys(path string) ([]string, error) {
	var keys []string
	if path != "" {
		data, err := os.ReadFile(path) //nolint:gosec // G304: path is the user's own --ssh-keys file, intentionally caller-supplied.
		if err != nil {
			return nil, fmt.Errorf("read SSH key file: %w", err)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			line = strings.TrimSpace(line)
			if line != "" && !strings.HasPrefix(line, "#") {
				keys = append(keys, line)
			}
		}
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("get home dir: %w", err)
	}
	veePubKey, _, err := sshkeys.EnsureVeeKeyPair(home)
	if err != nil {
		return nil, fmt.Errorf("vee keypair: %w", err)
	}
	keys = append(keys, veePubKey)
	return keys, nil
}

// validateVirtiofsRequest refuses an explicit virtiofs share on hosts without
// virtiofsd (Linux-only). Refusing at create beats the alternative: the
// manager drops unsupported mounts at start with only a log-file warning, so
// the VM would come up silently missing its share.
func validateVirtiofsRequest(dir string, supported bool) error {
	if dir == "" || supported {
		return nil
	}
	return fmt.Errorf("virtiofs shares need virtiofsd, which is Linux-only (host: %s) — drop --virtiofs-dir and copy files with vee cp, or use an NFS mount", platform.HostOS())
}

// KnownTemplates is the canonical list of template names — exactly the case
// labels of configFromTemplate's switch. Surfaces that enumerate templates
// (CLI help, the MCP server's template_list) key off this list;
// TestKnownTemplatesMatchDispatch fails the build package's tests if the two
// drift apart, so add new templates in both places.
var KnownTemplates = []string{
	"ubuntu-server",
	"devbox",
	"server",
	"desktop",
	"omarchy",
	"docker",
	"gaming-arch",
	"gaming-bazzite",
	"gaming",
	"passthrough",
	"torrent",
	"jellyfin",
	"dns-sink",
	"bitmagnet",
	"github-runner",
	"windows",
	"truenas",
	"macos",
}

func configFromTemplate(ctx context.Context, prov provider.Provider, opts Opts, sshKeys []string) (*vm.VMConfig, error) {
	gamingOpts := func() templates.GamingOptions {
		headless := opts.Headless != nil && *opts.Headless
		return templates.GamingOptions{
			VirtiofsMountDir: opts.VirtiofsDir,
			VirtiofsReadonly: opts.VirtiofsReadonly,
			GPUVendor:        resolveGPUVendor(opts.GPUVendor),
			Passthrough:      opts.GPUMode == "passthrough",
			PCIAddr:          opts.GPUPCI,
			NICMode:          opts.NICMode,
			Bridge:           opts.NICBridge,
			MAC:              opts.NICMAC,
			Headless:         headless,
			SSHPort:          opts.SSHPort,
			User:             opts.User,
			Password:         opts.Password,
			Emulate:          opts.Emulate,
		}
	}

	switch opts.Template {
	case "gaming-arch":
		return templates.NewGamingArchConfig(ctx, prov, opts.Name, sshKeys, gamingOpts())
	case "gaming-bazzite":
		return templates.NewGamingBazziteConfig(ctx, prov, opts.Name, gamingOpts())
	case "gaming":
		// Legacy alias — gaming-arch with passthrough implied if a PCI
		// address is given even when --gpu-mode wasn't set.
		gOpts := gamingOpts()
		if opts.GPUPCI != "" {
			gOpts.Passthrough = true
		}
		return templates.NewGamingArchConfig(ctx, prov, opts.Name, sshKeys, gOpts)
	case "passthrough":
		if opts.NVMeDev == "" || opts.OVMFVars == "" {
			return nil, fmt.Errorf("passthrough template requires --nvme-dev and --ovmf-vars (or use the TUI which prompts for them)")
		}
		return templates.NewPassthroughConfig(prov, opts.Name, opts.NVMeDev, opts.OVMFVars, opts.GPUPCI, opts.VirtiofsDir, opts.NICMAC), nil
	case "torrent":
		if opts.TorrentExtras == nil {
			return nil, fmt.Errorf("torrent template requires interactive prompts (mounts, VPN); collect them and pass via Opts.TorrentExtras")
		}
		spicePort := 0
		if opts.SPICEPort != nil {
			spicePort = *opts.SPICEPort
		}
		return templates.NewTorrentConfig(ctx, prov, opts.Name, sshKeys,
			opts.TorrentExtras.Mounts, opts.TorrentExtras.NFSMounts, opts.TorrentExtras.NordConf,
			opts.TorrentExtras.WireGuard, opts.TorrentExtras.VPNProvider, spicePort, opts.Distro, opts.Emulate)
	case "devbox":
		return templates.NewDevboxConfig(ctx, prov, opts.Name, sshKeys, opts.Distro, opts.DistroVersion, opts.Emulate)
	case "server":
		return templates.NewServerConfig(ctx, prov, opts.Name, sshKeys, opts.Distro, opts.DistroVersion, opts.Emulate)
	case "desktop":
		return templates.NewDesktopConfig(ctx, prov, opts.Name, sshKeys, opts.Distro, opts.DistroVersion, opts.Emulate)
	case "omarchy":
		return templates.NewOmarchyConfig(ctx, prov, opts.Name, sshKeys, opts.DistroVersion,
			templates.OmarchyOptions{User: opts.User, Password: opts.Password, Emulate: opts.Emulate})
	case "truenas":
		spicePort := 0
		if opts.SPICEPort != nil {
			spicePort = *opts.SPICEPort
		}
		return templates.NewTruenasConfig(ctx, prov, opts.Name, opts.DistroVersion, opts.NICBridge, spicePort, opts.DataDisks, opts.Emulate)
	case "macos":
		mopts := templates.MacOSOptions{
			DiskSize: opts.Disk,
			Memory:   opts.Memory,
			CPUs:     opts.CPUs,
			User:     opts.User,
			Password: opts.Password,
			// Authorize every key the caller configured: vee ssh presents the
			// vee-managed key, which loadSSHKeys appends last, so passing only
			// the first would lock vee out whenever --ssh-keys is used.
			SSHPublicKeys: sshKeys,
			Hostname:      opts.Hostname,
		}
		if opts.MacOSExtras != nil {
			mopts.IPSW = opts.MacOSExtras.IPSW
			mopts.MacosvmDir = opts.MacOSExtras.MacosvmDir
			mopts.SkipFirstBoot = opts.MacOSExtras.SkipFirstBoot
		}
		return templates.NewMacOSConfig(ctx, prov, opts.Name, mopts)
	case "windows":
		// Default to Windows 10 on x86_64: the battle-tested default from
		// when 24H2's ConX Setup broke unattended installs. 24H2 installs
		// end-to-end now (see docs/windows-24h2-install.md), but win11 stays
		// opt-in there via --distro-version win11. On arm64 the default flips
		// to Windows 11 — Windows-on-ARM matured with 11, and virtio-win's
		// ARM64 drivers target w11.
		winVersion := images.Windows10
		if images.WindowsHostArch() == "arm64" {
			winVersion = images.Windows11
		}
		if opts.DistroVersion != "" && opts.DistroVersion != "latest" {
			winVersion = images.WindowsVersion(opts.DistroVersion)
		}
		virtiofsTag := opts.VirtiofsTag
		if opts.VirtiofsDir != "" && virtiofsTag == "" {
			virtiofsTag = "share"
		}
		spicePort := 0
		if opts.SPICEPort != nil {
			spicePort = *opts.SPICEPort
		}
		var helios *templates.HeliosOptions
		if opts.GPUMode == string(vm.GPUHelios) {
			helios = &templates.HeliosOptions{
				SetupExe:     opts.HeliosSetup,
				QemuBinary:   opts.QemuBinary,
				HostMem:      opts.HostMem,
				VNC:          opts.VNC,
				RenderNode:   opts.RenderNode,
				BootstrapVGA: opts.HeliosBootstrapVGA,
			}
		}
		return templates.NewWindowsConfig(ctx, prov, winVersion, opts.Name, virtiofsTag, spicePort, sshKeys, helios)
	case "docker":
		return templates.NewDockerConfig(ctx, prov, opts.Name, sshKeys, opts.DistroVersion, opts.Emulate)
	case "jellyfin":
		var libs []media.Source
		var secrets map[string]string
		if opts.JellyfinExtras != nil {
			libs = opts.JellyfinExtras.Libraries
			secrets = opts.JellyfinExtras.Secrets
		}
		return templates.NewJellyfinConfig(ctx, prov, opts.Name, sshKeys, libs, opts.NICBridge, secrets)
	case "dns-sink":
		var adminUser, passwordHash string
		if opts.DNSSinkExtras != nil {
			adminUser = opts.DNSSinkExtras.AdminUser
			passwordHash = opts.DNSSinkExtras.PasswordHash
		}
		return templates.NewDNSSinkConfig(ctx, prov, opts.Name, sshKeys, opts.NICBridge, adminUser, passwordHash, opts.Emulate)
	case "bitmagnet":
		if opts.BitmagnetExtras == nil {
			return nil, fmt.Errorf("bitmagnet template requires interactive prompts (VPN, database password); collect them and pass via Opts.BitmagnetExtras")
		}
		return templates.NewBitmagnetConfig(ctx, prov, opts.Name, sshKeys, templates.BitmagnetOptions{
			PGDataHostDir: opts.BitmagnetExtras.PGDataHostDir,
			PGDataHostUID: opts.BitmagnetExtras.PGDataHostUID,
			PGDataHostGID: opts.BitmagnetExtras.PGDataHostGID,
			PGPassword:    opts.BitmagnetExtras.PGPassword,
			WireGuard:     opts.BitmagnetExtras.WireGuard,
			VPNProvider:   opts.BitmagnetExtras.VPNProvider,
			Bridge:        opts.NICBridge,
			DiskSize:      opts.Disk,
			Emulate:       opts.Emulate,
		})
	case "ubuntu-server":
		version := images.UbuntuVersion(opts.DistroVersion)
		if opts.DistroVersion == "" || opts.DistroVersion == "latest" {
			version = images.KnownUbuntuVersions[0]
		}
		if opts.NoAutoInstall {
			return templates.NewUbuntuServerConfigNoISO(prov, version, opts.Name)
		}
		return templates.NewUbuntuServerConfig(ctx, prov, version, opts.Name)
	case "github-runner":
		if opts.RunnerExtras == nil {
			return nil, fmt.Errorf("github-runner template requires interactive prompts; collect them and pass via Opts.RunnerExtras")
		}
		return templates.NewGitHubRunnerConfig(ctx, prov, opts.Name, sshKeys,
			opts.RunnerExtras.URL, opts.RunnerExtras.Token, opts.RunnerExtras.Labels,
			opts.RunnerExtras.RestoredCreds, opts.RunnerExtras.SSHPrivKey)
	default:
		return defaultConfig(prov, opts), nil
	}
}

// applyOverrides folds explicit Opts values onto the template-produced cfg.
// Mirrors the cobra `Flags().Changed(...)` checks of the original cmd/create.go
// so the CLI and TUI produce identical configs.
func applyOverrides(ctx context.Context, cfg *vm.VMConfig, opts Opts, prov provider.Provider) error {
	// Backend first: later overrides (extra disks) branch on the effective
	// backend.
	if opts.Backend != "" {
		cfg.Backend = opts.Backend
	}
	if opts.Memory != "" {
		cfg.Memory = opts.Memory
	}
	if opts.CPUs > 0 {
		cfg.CPUs = opts.CPUs
		cfg.Cores = opts.CPUs
	}
	if opts.NICMode != "" {
		cfg.NIC.Mode = opts.NICMode
	}
	if opts.NICBridge != "" {
		cfg.NIC.Bridge = opts.NICBridge
	}
	if opts.UEFI != nil {
		cfg.UEFI.Enabled = *opts.UEFI
	}
	if opts.GPUMode != "" {
		cfg.GPU.Mode = vm.GPUMode(opts.GPUMode)
	}
	if opts.QemuBinary != "" {
		cfg.QemuBinary = opts.QemuBinary
	}
	if len(opts.QemuEnv) > 0 {
		if err := vm.ValidateQemuEnv(opts.QemuEnv); err != nil {
			return err
		}
		cfg.QemuEnv = opts.QemuEnv
	}
	if opts.VNC != "" {
		cfg.GPU.VNC = opts.VNC
	}
	if opts.RenderNode != "" {
		cfg.GPU.RenderNode = opts.RenderNode
	}
	if opts.GPUPCI != "" {
		cfg.GPU.PCIAddr = opts.GPUPCI
		// Auto-detect the companion audio function and add it to
		// ExtraVFIOAddrs. GPU passthrough requires every device qemu will
		// touch during reset to be owned by the same VFIO container, so the
		// HDMI/DP audio function on a discrete GPU must be attached
		// alongside the VGA function. We look in two places: same IOMMU
		// group (typical), and same physical device (kernels with PCIe ACS
		// can place sibling functions in separate groups — without this
		// fallback qemu fails with "depends on group N which is not owned"
		// on bus-level FLR).
		if cfg.GPU.PCIAddr != "" && len(cfg.GPU.ExtraVFIOAddrs) == 0 {
			seen := map[string]bool{cfg.GPU.PCIAddr: true}
			candidates := append([]gpu.PCIDevice{}, gpu.IOMMUGroupPeers(cfg.GPU.PCIAddr)...)
			candidates = append(candidates, gpu.SiblingFunctions(cfg.GPU.PCIAddr)...)
			for _, peer := range candidates {
				if seen[peer.Address] {
					continue
				}
				seen[peer.Address] = true
				if gpu.IsAudioDevice(peer) {
					cfg.GPU.ExtraVFIOAddrs = append(cfg.GPU.ExtraVFIOAddrs, peer.Address)
				}
			}
		}
	}
	if opts.AntiDetect != nil {
		cfg.GPU.AntiDetect = *opts.AntiDetect
	}
	if opts.GLBackend != "" {
		cfg.GPU.GLBackend = opts.GLBackend
	}
	if opts.Venus != nil {
		cfg.GPU.Venus = *opts.Venus
	}
	if opts.Pointer != "" {
		cfg.GPU.Pointer = opts.Pointer
	}
	if opts.FullScreen {
		if cfg.Headless {
			return fmt.Errorf("--full-screen needs a window; drop --headless")
		}
		cfg.GPU.FullScreen = true
	}
	if opts.Audio {
		if cfg.BackendName() != backend.QEMU {
			return fmt.Errorf("--audio needs the %s backend (this VM uses %s)", backend.QEMU, cfg.BackendName())
		}
		cfg.Audio = true
	}
	if opts.NoClipboard {
		cfg.NoClipboard = true
	}
	if opts.Gamepad {
		if err := vm.ValidateGamepad(cfg, platform.HostOS()); err != nil {
			return fmt.Errorf("--gamepad: %w", err)
		}
		cfg.Gamepad = true
	}
	if opts.HostMem != "" {
		cfg.GPU.HostMem = opts.HostMem
	}
	if opts.Nested {
		cfg.Nested = true
	}
	if opts.SPICEPort != nil && *opts.SPICEPort > 0 {
		if cfg.SPICE == nil {
			cfg.SPICE = &vm.SPICEConfig{DisableTicketing: true}
		}
		cfg.SPICE.Port = *opts.SPICEPort
	}
	if opts.VirtiofsDir != "" {
		tag := opts.VirtiofsTag
		if tag == "" {
			tag = "share"
		}
		// Templates that take a share of their own (the gaming templates mount
		// VirtiofsMountDir as "Games") have already added this directory, and a
		// second entry would run a second virtiofsd over the same tree under a
		// different tag. Keep the template's entry, but let an explicit
		// --virtiofs-readonly still apply to it.
		existing := -1
		for i := range cfg.VirtiofsMounts {
			if cfg.VirtiofsMounts[i].SharedDir == opts.VirtiofsDir {
				existing = i
				break
			}
		}
		switch {
		case existing >= 0 && opts.VirtiofsTag != "":
			cfg.VirtiofsMounts[existing].Tag = tag
			cfg.VirtiofsMounts[existing].Readonly = opts.VirtiofsReadonly
		case existing >= 0:
			cfg.VirtiofsMounts[existing].Readonly = opts.VirtiofsReadonly
		default:
			cfg.VirtiofsMounts = append(cfg.VirtiofsMounts, vm.VirtiofsMount{
				SharedDir: opts.VirtiofsDir,
				Tag:       tag,
				Readonly:  opts.VirtiofsReadonly,
			})
		}
	}
	// vz macOS guests already consumed opts.Disk as the raw restore-disk
	// size inside the template; adding a generic qcow2 disk here would make
	// every start fail (the vz backend is raw-only). vz Linux guests take the
	// qcow2 entry — Manager.Create materializes it as a raw image (#127).
	if opts.Disk != "" && (cfg.BackendName() != backend.VZ || cfg.MacOS == nil) {
		// Append, never prepend: the template's cloud-image disk must keep
		// slot 0 or the firmware boots the empty extra disk and halts. Path
		// is absolute under the VM's storage directory — a bare relative
		// name would create the qcow2 in the caller's working directory.
		extra := vm.DiskConfig{
			Path:      filepath.Join(prov.Config().StoragePath, opts.Name, "storage", fmt.Sprintf("disk-extra-%s.qcow2", opts.Disk)),
			Size:      opts.Disk,
			Format:    "qcow2",
			Interface: "virtio",
			Media:     "disk",
			Cache:     "none",
		}
		cfg.Disks = append(cfg.Disks, extra)
	}
	// When skipping install with a boot disk, the user's disk (a passthrough
	// device or an adopted image file) is the OS disk — strip any
	// template-default qcow2 disks so they are not created. This runs before
	// those disks are appended below, so it only ever removes template defaults.
	if opts.NoAutoInstall && opts.BootDisk != "" {
		filtered := cfg.Disks[:0]
		for _, d := range cfg.Disks {
			if !d.Passthrough && d.Format == "qcow2" {
				continue
			}
			filtered = append(filtered, d)
		}
		cfg.Disks = filtered
	}
	// Merge DataDisks and BootDisk into a unified list, deduplicating by path.
	// --boot-disk implies --data-disk, so specifying only --boot-disk is enough.
	if opts.Template != "truenas" {
		allDisks := append([]string{}, opts.DataDisks...)
		if opts.BootDisk != "" {
			found := false
			for _, raw := range opts.DataDisks {
				if templates.ParseDataDisk(raw).Path == opts.BootDisk {
					found = true
					break
				}
			}
			if !found {
				allDisks = append(allDisks, opts.BootDisk)
			}
		}
		for _, raw := range allDisks {
			dd := templates.ParseDataDisk(raw)
			// A disk given here is either a host block device to pass through
			// (the common case: --data-disk /dev/disk/by-id/...) or a
			// pre-existing image file to adopt (--boot-disk ubuntu.qcow2).
			// These need different QEMU wiring: passthrough is always raw,
			// whereas an image file must be attached with its real format —
			// describing a qcow2 as raw shows the guest the container header
			// instead of the partition table, so the firmware finds nothing
			// bootable and drops to the EFI shell. Classify rather than assume.
			kind, format, err := classifyDisk(ctx, dd.Path)
			if err != nil {
				return err
			}
			disk := vm.DiskConfig{
				Path:      dd.Path,
				Format:    format,
				Interface: "virtio",
				Media:     "disk",
				Cache:     "none",
				Serial:    dd.Serial,
			}
			switch kind {
			case diskKindDevice:
				disk.Passthrough = true
			case diskKindImage:
				disk.ImageFile = true
			}
			if opts.BootDisk != "" && dd.Path == opts.BootDisk {
				disk.BootIndex = 1
			}
			cfg.Disks = append(cfg.Disks, disk)
		}
	}
	// Relocate the managed boot qcow2 disk to a caller-chosen directory. Runs
	// after the qcow2-strip block above so a --boot-disk passthrough VM (whose
	// managed OS disk was already removed) has nothing to retarget. The primary
	// OS disk is the first writable qcow2 "disk"; templates always list it first.
	// Setting Path to a bare directory makes Disk.AbsolutePath append the
	// generated disk filename, and Disk.Create MkdirAll's the parent, so the
	// target directory is created on demand.
	if opts.BootDiskPath != "" {
		for i := range cfg.Disks {
			d := &cfg.Disks[i]
			// Skip disks vee does not own: a passthrough device, and an adopted
			// image file (whose Path is the user's own qcow2, not a managed disk).
			if d.Passthrough || d.ImageFile || d.Media != "disk" || d.Format != "qcow2" {
				continue
			}
			d.Path = opts.BootDiskPath
			break
		}
	}
	if opts.SSHShare != nil {
		cfg.SSHShare = *opts.SSHShare
	}
	if opts.Vsock != nil {
		cfg.Vsock = *opts.Vsock
	}
	if opts.Headless != nil {
		cfg.Headless = *opts.Headless
	}
	if opts.SSHPort > 0 {
		cfg.SSHPort = opts.SSHPort
	}
	if opts.Hostname != "" {
		cfg.Hostname = opts.Hostname
	} else if cfg.Hostname == "" {
		cfg.Hostname = opts.Name
	}
	// Password is applied uniformly across any template that carries a
	// CloudInitConfig — chpasswd in the rendered runcmd handles both the
	// template's custom user and the distro's default user.
	if opts.Password != "" && cfg.CloudInit != nil {
		cfg.CloudInit.Password = opts.Password
	}
	if opts.NoAutoInstall || (opts.Template == "" && opts.BootDisk != "") {
		cfg.SkipInstall = true
	}

	if err := validateGPUAccel(cfg, opts); err != nil {
		return err
	}

	// Overrides must never push a macOS guest below its restored image's
	// requirements — the failure would only surface at start, long after
	// the expensive restore.
	templates.ClampMacOSMinimums(cfg)
	return nil
}

// validateHelios checks GPU mode helios and its helios-only flags. Helios is
// a Windows driver wired into the windows template (Secure Boot off, the
// installer on the extras ISO), so any other template is refused rather than
// producing a GPU nothing in the guest can drive.
func validateHelios(cfg *vm.VMConfig, opts Opts) error {
	if cfg.GPU.Mode != vm.GPUHelios {
		return fmt.Errorf("--helios-setup, --helios-bootstrap-vga, --vnc and --render-node apply to --gpu-mode=%s only", vm.GPUHelios)
	}
	if cfg.Template != "windows" {
		return fmt.Errorf("--gpu-mode=%s is a Windows driver and needs --template windows (got %q)", vm.GPUHelios, cfg.Template)
	}
	switch {
	case cfg.Headless:
		return fmt.Errorf("--gpu-mode=%s renders through egl-headless + VNC already; drop --headless", vm.GPUHelios)
	case cfg.SPICE != nil:
		return fmt.Errorf("--gpu-mode=%s shows the guest on VNC, not SPICE; drop --spice-port", vm.GPUHelios)
	case opts.GLBackend != "", opts.Venus != nil, opts.Pointer != "":
		return fmt.Errorf("--gpu-gl-backend/--gpu-venus/--pointer do not apply to --gpu-mode=%s (Venus is always on; input is USB HID)", vm.GPUHelios)
	case cfg.QemuBinary == "":
		return fmt.Errorf("--gpu-mode=%s needs --qemu-binary pointing at the qemu-helios fork", vm.GPUHelios)
	}
	return nil
}

// hostOS reports the host operating system. Tests replace it to exercise
// host-specific validation from any host.
var hostOS = platform.HostOS

// macOSMajor and installedQemu report the macOS major version and the
// installed managed QEMU binary ("" when missing or stale). Tests replace
// them to pin the host and plant a bundle with or without Venus.
var (
	macOSMajor    = platform.MacOSMajorVersion
	installedQemu = qemubin.InstalledBinPath
)

// validateGPUAccel rejects virtio-GPU acceleration settings that would be
// silently ignored. gl_backend, venus and host_mem are only read on the
// GPUVirtio path (the GL branch of the machine builder), so setting them on a
// passthrough or GPU-less VM produces a VM that does not do what was asked
// without any signal at start. host_mem additionally only reaches the device
// string alongside venus.
func validateGPUAccel(cfg *vm.VMConfig, opts Opts) error {
	if err := vm.ValidatePointer(opts.Pointer); err != nil {
		return err
	}
	if cfg.GPU.Mode == vm.GPUHelios || opts.HeliosSetup != "" || opts.VNC != "" || opts.RenderNode != "" || opts.HeliosBootstrapVGA {
		return validateHelios(cfg, opts)
	}
	if cfg.GPU.Mode != vm.GPUVirtio {
		switch {
		case opts.Pointer != "":
			return fmt.Errorf("--pointer applies to GPU mode %q only (got %q) — add --gpu-mode=virtio", vm.GPUVirtio, cfg.GPU.Mode)
		case opts.GLBackend != "":
			return fmt.Errorf("--gpu-gl-backend applies to GPU mode %q only (got %q) — add --gpu-mode=virtio", vm.GPUVirtio, cfg.GPU.Mode)
		case opts.Venus != nil && *opts.Venus:
			return fmt.Errorf("--gpu-venus applies to GPU mode %q only (got %q) — add --gpu-mode=virtio", vm.GPUVirtio, cfg.GPU.Mode)
		case opts.HostMem != "":
			return fmt.Errorf("--gpu-hostmem applies to GPU mode %q only (got %q) — add --gpu-mode=virtio", vm.GPUVirtio, cfg.GPU.Mode)
		}
		return nil
	}
	// The GL-capable adapter needs a windowed display to hold the host GL
	// context; headless and SPICE VMs boot with -display none and silently take
	// the plain 2D adapter, so GL settings on them never reach QEMU. Mirrors the
	// fallback condition in Manager.buildBackendMachine.
	if asked := opts.GLBackend != "" || (opts.Venus != nil && *opts.Venus) || opts.HostMem != ""; asked {
		switch {
		case cfg.Headless:
			return fmt.Errorf("virtio-GPU acceleration (--gpu-gl-backend/--gpu-venus/--gpu-hostmem) needs a windowed display, but this VM is headless — drop --headless")
		case cfg.SPICE != nil:
			return fmt.Errorf("virtio-GPU acceleration (--gpu-gl-backend/--gpu-venus/--gpu-hostmem) needs a windowed display, but this VM uses SPICE, which boots with -display none — SPICE and host GL are mutually exclusive")
		}
	}
	if opts.HostMem != "" && !cfg.GPU.Venus {
		return fmt.Errorf("--gpu-hostmem sizes the Venus blob-resource window and is ignored without it — add --gpu-venus or drop --gpu-hostmem")
	}
	if err := vm.ValidateVenusHost(vm.VenusHost{GOOS: hostOS(), MacOSMajor: macOSMajor(), QemuBinary: installedQemu()}, cfg); err != nil {
		return fmt.Errorf("--gpu-venus: %w. Drop --gpu-venus (virgl OpenGL keeps working), update vee, or pass --qemu-binary with a QEMU whose virglrenderer runs Venus", err)
	}
	switch qemu.GLBackend(cfg.GPU.GLBackend) {
	case "", qemu.GLBackendOn, qemu.GLBackendES, qemu.GLBackendCore:
	default:
		return fmt.Errorf("invalid --gpu-gl-backend %q: want on (Linux EGL), es (ANGLE/Metal, macOS) or core (native macOS, unstable)", cfg.GPU.GLBackend)
	}
	return nil
}

// resolveGPUVendor turns the user-provided vendor string into the strongly
// typed GPUVendor used by the gaming templates. An empty string defers to
// host detection, then to AMD as the final fallback.
func resolveGPUVendor(v string) templates.GPUVendor {
	switch strings.ToLower(v) {
	case "amd":
		return templates.GPUVendorAMD
	case "nvidia":
		return templates.GPUVendorNvidia
	case "virtio":
		return templates.GPUVendorVirtio
	}
	switch gpu.DetectHostGPU() {
	case gpu.VendorAMD:
		return templates.GPUVendorAMD
	case gpu.VendorNvidia:
		return templates.GPUVendorNvidia
	case gpu.VendorVirtio:
		return templates.GPUVendorVirtio
	}
	return templates.GPUVendorAMD
}

func defaultConfig(prov provider.Provider, opts Opts) *vm.VMConfig {
	conf := prov.Config()
	memory := opts.Memory
	if memory == "" {
		memory = "2G"
	}
	cpus := opts.CPUs
	if cpus == 0 {
		cpus = 2
	}
	nicMode := opts.NICMode
	if nicMode == "" {
		nicMode = "user"
	}
	uefi := opts.BootDisk != "" // boot-disk VMs need UEFI; can be overridden by explicit --uefi flag
	if opts.UEFI != nil {
		uefi = *opts.UEFI
	}
	bridge := opts.NICBridge
	if bridge == "" && nicMode == "bridge" {
		bridge = "br0"
	}
	return &vm.VMConfig{
		Name:     opts.Name,
		Template: opts.Template,
		Memory:   memory,
		CPUs:     cpus,
		Sockets:  1,
		Cores:    cpus,
		Threads:  1,
		CPUModel: conf.DefaultCPUModel,
		NIC: vm.NICConfig{
			Mode:   nicMode,
			Bridge: bridge,
			Model:  "virtio-net-pci",
		},
		GPU:  vm.GPUConfig{Mode: vm.GPUNone},
		UEFI: vm.UEFIConfig{Enabled: uefi},
	}
}

// diskKind distinguishes the two things a --data-disk / --boot-disk path can
// name: a host block device to pass through, or an existing image file to adopt.
type diskKind int

const (
	diskKindDevice diskKind = iota
	diskKindImage
)

// classifyDisk decides how a --data-disk / --boot-disk path must be attached and
// returns the QEMU format string to describe it with.
//
// Block devices are passed through raw. Regular files are image files whose
// format is probed with `qemu-img info` — never assumed — because attaching a
// qcow2 as raw leaves the guest firmware looking at the qcow2 header where the
// partition table should be, which fails as an unbootable disk rather than as a
// clear error. Anything else (a directory, a missing path) is rejected here,
// where the message can still name the flag, instead of surfacing as a QEMU
// open() failure or a silent boot failure much later.
func classifyDisk(ctx context.Context, path string) (diskKind, string, error) {
	st, err := os.Stat(path)
	if err != nil {
		return 0, "", fmt.Errorf("disk %q: %w (expected a host block device such as "+
			"/dev/disk/by-id/..., or an existing disk image file)", path, err)
	}
	switch {
	case st.Mode()&os.ModeDevice != 0:
		return diskKindDevice, "raw", nil
	case st.Mode().IsRegular():
		format, err := probeImageFormat(ctx, path)
		if err != nil {
			return 0, "", fmt.Errorf("disk %q: %w", path, err)
		}
		return diskKindImage, format, nil
	default:
		return 0, "", fmt.Errorf("disk %q is neither a block device nor a regular file "+
			"(mode %s); pass a host block device such as /dev/disk/by-id/..., or a disk image file",
			path, st.Mode().Type())
	}
}

// probeImageFormat returns an image file's real format via `qemu-img info`.
// An unreadable or unrecognised image is an error, not a raw fallback: guessing
// raw is exactly the failure mode this exists to prevent.
func probeImageFormat(ctx context.Context, path string) (string, error) {
	qemuImg, err := exec.LookPath("qemu-img")
	if err != nil {
		return "", fmt.Errorf("qemu-img not found in $PATH; it is needed to detect the disk image format: %w", err)
	}
	//nolint:gosec // qemu-img resolved from $PATH; path is a user-supplied disk image path, passed as a single argv entry
	out, err := exec.CommandContext(ctx, qemuImg, "info", "--output=json", path).Output()
	if err != nil {
		return "", fmt.Errorf("qemu-img info: %w", err)
	}
	var info struct {
		Format string `json:"format"`
	}
	if err := json.Unmarshal(out, &info); err != nil {
		return "", fmt.Errorf("parse qemu-img info output: %w", err)
	}
	if info.Format == "" {
		return "", fmt.Errorf("qemu-img info reported no format")
	}
	return info.Format, nil
}
