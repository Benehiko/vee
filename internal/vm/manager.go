package vm

import (
	"context"
	"crypto/sha1" //nolint:gosec // sha1 used only to derive a stable non-cryptographic vsock CID from the VM name; changing it would break existing VMs' CIDs
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"go.uber.org/zap"

	"github.com/Benehiko/vee/internal/backend"
	"github.com/Benehiko/vee/internal/boot"
	"github.com/Benehiko/vee/internal/cloudinit"
	cputil "github.com/Benehiko/vee/internal/cpu"
	"github.com/Benehiko/vee/internal/gpu"
	"github.com/Benehiko/vee/internal/platform"
	"github.com/Benehiko/vee/internal/qemu"
	"github.com/Benehiko/vee/internal/qemubin"
	"github.com/Benehiko/vee/internal/virtiofs"
	"github.com/Benehiko/vee/internal/virtiofsdinstall"
	"github.com/Benehiko/vee/internal/vzhelper"
	"github.com/Benehiko/vee/provider"
)

type Manager struct {
	provider provider.Provider
	db       *sql.DB
	// PromptFn is called when interactive input is needed (e.g. TrueNAS password).
	// If nil, operations requiring prompts are skipped with a warning.
	PromptFn func(prompt string) (string, error)

	// qmp tracks the live QMP owner connection for each running VM in this
	// process. Only the daemon keeps a Manager alive long enough for this to
	// hold entries; short-lived CLI Managers leave it empty and fall back to
	// dialing QMP sockets directly.
	qmp *qmpRegistry

	// sshProxies holds the daemon's loopback SSH proxies for running
	// bridge-mode VMs, keyed by VM name. Like qmp, only the daemon's
	// long-lived Manager populates it.
	sshProxyMu sync.Mutex
	sshProxies map[string]*sshLoopbackProxy

	// sshTunnelClients holds one shared SSH connection per VM, used by
	// background tunnels whose service is only reachable over SSH. Shared so
	// a page load does not pay a handshake per connection.
	sshTunnelMu      sync.Mutex
	sshTunnelClients map[string]*sshExecClient

	// tunnels holds the daemon's background service tunnels, reconciled from
	// the on-disk registry on every poll tick.
	tunnels tunnelState
	// tunnelRegistryPath overrides the registry location; set only by tests.
	tunnelRegistryPath string
}

func NewManager(p provider.Provider) *Manager {
	return &Manager{provider: p, db: p.DB(), qmp: newQMPRegistry()}
}

func (m *Manager) storagePath() string {
	return m.provider.Config().StoragePath
}

func (m *Manager) vmDir(name string) string {
	return filepath.Join(m.storagePath(), name)
}

func (m *Manager) SaveConfig(cfg *VMConfig) error {
	return m.saveConfig(cfg)
}

func (m *Manager) LoadConfig(name string) (*VMConfig, error) {
	return m.loadConfig(name)
}

func (m *Manager) LoadState(name string) (*VMState, error) {
	return m.loadState(name)
}

func (m *Manager) SaveState(name string, state *VMState) error {
	return m.saveState(name, state)
}

func (m *Manager) saveConfig(cfg *VMConfig) error {
	if m.db != nil {
		return dbSaveConfig(m.db, cfg)
	}
	return SaveConfig(m.storagePath(), cfg)
}

func (m *Manager) loadConfig(name string) (*VMConfig, error) {
	if m.db != nil {
		return dbLoadConfig(m.db, name)
	}
	return LoadConfig(m.storagePath(), name)
}

func (m *Manager) saveState(name string, state *VMState) error {
	if m.db != nil {
		// Ensure the vms row exists before inserting state (foreign key).
		_ = dbEnsureVM(m.db, name, "")
		return dbSaveState(m.db, name, state)
	}
	return SaveStateForVM(m.storagePath(), name, state)
}

func (m *Manager) loadState(name string) (*VMState, error) {
	if m.db != nil {
		return dbLoadState(m.db, name)
	}
	return LoadState(m.storagePath(), name)
}

func (m *Manager) listAllConfigs() ([]*VMConfig, error) {
	if m.db != nil {
		return dbListAll(m.db)
	}
	return ListAll(m.storagePath())
}

// SetAutoStart toggles the auto_start flag for a VM and persists the config.
func (m *Manager) SetAutoStart(name string, enabled bool) error {
	cfg, err := m.loadConfig(name)
	if err != nil {
		return err
	}
	cfg.AutoStart = enabled
	return m.saveConfig(cfg)
}

// ListAutoStart returns configs for all VMs that have AutoStart=true.
func (m *Manager) ListAutoStart() ([]*VMConfig, error) {
	all, err := m.listAllConfigs()
	if err != nil {
		return nil, err
	}
	var out []*VMConfig
	for _, c := range all {
		if c.AutoStart {
			out = append(out, c)
		}
	}
	return out, nil
}

// Create validates and persists a new VMConfig, creating disk images and OVMF vars.
func (m *Manager) Create(ctx context.Context, cfg *VMConfig) error {
	if !backend.Valid(backend.Name(cfg.Backend)) {
		return fmt.Errorf("unknown backend %q (valid: %q, %q)", cfg.Backend, backend.QEMU, backend.VZ)
	}

	// A macos: section carries Virtualization.framework restore artifacts;
	// only the vz backend can consume them.
	if cfg.MacOS != nil && cfg.BackendName() != backend.VZ {
		return fmt.Errorf("a macos: section requires the vz backend (backend: %q) — QEMU cannot run these guests", backend.VZ)
	}

	// Direct-kernel boot (issue #129) is wired only for vz Linux guests, where
	// VZLinuxBootLoader boots an external kernel image directly. Refuse other
	// pairings here, before the VM directory exists, rather than silently
	// ignoring the fields.
	if cfg.Kernel == "" && (cfg.Cmdline != "" || cfg.Initrd != "") {
		return fmt.Errorf("cmdline / initrd only apply to a direct-kernel boot — set kernel: too")
	}
	if cfg.Kernel != "" {
		if cfg.BackendName() != backend.VZ {
			return fmt.Errorf("direct-kernel boot (kernel:) requires the vz backend (backend: %q) — the QEMU backend boots guests from their disk or install media", backend.VZ)
		}
		if cfg.MacOS != nil {
			return fmt.Errorf("direct-kernel boot is for Linux guests — a macos: guest boots through the macOS boot loader")
		}
	}

	// Nested virtualization is wired only for arm64 QEMU guests (the aarch64
	// "virt" board's virtualization=on property). Refuse everything else here —
	// before the VM directory or any prompt, like the backend check above —
	// rather than at first start. vz guests can never nest: Virtualization.
	// framework does not expose EL2 to its guests. x86_64 KVM guests need no
	// machine property — they inherit the host's nested setting (the
	// kvm_intel/kvm_amd "nested" module parameter) through the host CPU model.
	if cfg.Nested {
		if cfg.BackendName() != backend.QEMU {
			return fmt.Errorf("the vz backend does not support nested virtualization: Virtualization.framework does not expose EL2 to its guests")
		}
		if platform.DefaultGuestArch() != "aarch64" {
			return fmt.Errorf("nested virtualization control is wired only for arm64 (aarch64) guests; "+
				"x86_64 KVM guests inherit the host's nested setting (kvm_intel/kvm_amd nested=1) without it — this host's guests are %s",
				platform.DefaultGuestArch())
		}
	}

	dir := m.vmDir(cfg.Name)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}

	// Warn if any disk appears to contain existing data.
	warnings, err := CheckDisksForData(cfg)
	if err != nil {
		return fmt.Errorf("disk check: %w", err)
	}
	if len(warnings) > 0 {
		fmt.Fprintln(os.Stderr, "Warning: the following disks appear to contain existing data:")
		for _, w := range warnings {
			fmt.Fprintf(os.Stderr, "  %s: %s\n", w.Path, w.Reason)
		}
		fmt.Fprint(os.Stderr, "Continue anyway? [y/N]: ")
		var answer string
		_, _ = fmt.Scanln(&answer)
		if strings.ToLower(strings.TrimSpace(answer)) != "y" {
			return fmt.Errorf("aborted")
		}
	}

	// vz-backed Linux guests (issue #127): refuse QEMU-only devices, drop the
	// harmless ones, and materialize raw boot disks — Virtualization.framework
	// reads no qcow2, so the template's cloud-image overlay is flattened here.
	if cfg.BackendName() == backend.VZ && cfg.MacOS == nil {
		if err := m.prepareVZLinuxCreate(ctx, cfg); err != nil {
			return err
		}
	}

	// The aarch64 "virt" board has no legacy BIOS/CSM, so UEFI is mandatory —
	// auto-enable it regardless of the template default. QEMU-only: other
	// backends bring their own boot loader (vz uses VZMacOSBootLoader / EFI
	// variable stores, not OVMF pflash).
	if cfg.BackendName() == backend.QEMU && platform.DefaultGuestArch() == "aarch64" {
		cfg.UEFI.Enabled = true
	}

	// Copy the UEFI vars template per-VM if UEFI is requested. The provider
	// default is arch-correct (OVMF on x86_64, AAVMF/edk2-arm on aarch64).
	// QEMU-only, like every block below guarded on the backend: vz VMs use
	// their auxiliary storage instead of OVMF vars, have no cloud-init
	// cidata path, and no SPICE server.
	if cfg.BackendName() == backend.QEMU && cfg.UEFI.Enabled {
		src := cfg.UEFI.VarsPath
		if src == "" {
			src = m.provider.Config().OVMFVarsPath
			// The provider default is host-arch firmware; a cross-arch guest
			// needs its own arch's vars template (e.g. edk2-i386-vars for an
			// x86_64 guest on an arm64 host, not the AAVMF vars).
			if cfg.Arch != "" && cfg.Arch != platform.DefaultGuestArch() {
				home, _ := os.UserHomeDir()
				_, src, _ = provider.FirmwareForArch(home, cfg.Arch)
			}
		}
		dst := filepath.Join(dir, "OVMF_VARS.fd")
		if err := copyFile(src, dst); err != nil {
			return fmt.Errorf("copy UEFI vars (%s): %w — UEFI firmware not found; install your distro's OVMF/edk2 package "+
				"(Arch: edk2-ovmf, Debian/Ubuntu/Mint: ovmf, Fedora: edk2-ovmf, macOS: brew install qemu), "+
				"or set ovmf_vars_path in ~/.vee/config.yaml", src, err)
		}
		cfg.UEFI.VarsPath = dst
	}

	// Generate cloud-init cidata ISO if requested. QEMU guests and vz Linux
	// guests both consume it; macOS guests (vz with a macos: section) are
	// provisioned offline at restore time instead.
	if cfg.CloudInit != nil && (cfg.BackendName() == backend.QEMU || cfg.MacOS == nil) {
		writeFiles := make([]cloudinit.WriteFile, len(cfg.CloudInit.WriteFiles))
		for i, wf := range cfg.CloudInit.WriteFiles {
			writeFiles[i] = cloudinit.WriteFile{
				Path:        wf.Path,
				Content:     wf.Content,
				Permissions: wf.Permissions,
				Owner:       wf.Owner,
				Defer:       wf.Defer,
				Encoding:    wf.Encoding,
			}
		}
		ci := &cloudinit.Config{
			Hostname:    cfg.CloudInit.Hostname,
			User:        cfg.CloudInit.User,
			Password:    cfg.CloudInit.Password,
			DefaultUser: cfg.CloudInit.DefaultUser,
			SSHKeys:     cfg.CloudInit.SSHKeys,
			Packages:    cfg.CloudInit.Packages,
			RunCmds:     cfg.CloudInit.RunCmds,
			WriteFiles:  writeFiles,
		}
		isoPath, err := cloudinit.Generate(dir, ci)
		if err != nil {
			return fmt.Errorf("cloud-init: %w", err)
		}
		// Append cidata ISO as an extra disk entry stored in the config. On x86
		// the seed rides the IDE bus (OVMF reads it on an install boot). The
		// aarch64 "virt" machine has no IDE controller, so an ide cdrom never
		// presents to the guest and cloud-init's NoCloud datasource finds no
		// seed; attach it via virtio there (cloud-init locates the "cidata"
		// volume on any block device).
		cidataInterface := "ide"
		if platform.HostArch() == "arm64" {
			cidataInterface = "virtio"
		}
		cfg.Disks = append(cfg.Disks, DiskConfig{
			Path:       isoPath,
			Interface:  cidataInterface,
			Media:      "cdrom",
			Cache:      "none",
			Readonly:   true,
			InstallISO: true,
		})
	}

	// Generate an installer seed ISO if requested: a cidata-labelled volume
	// carrying the template's own file set (Omarchy autoinstall). Attached the
	// same way as the cloud-init seed and likewise ejected once the installed
	// OS disk boots.
	if len(cfg.SeedFiles) > 0 && cfg.BackendName() == backend.QEMU {
		files := make([]cloudinit.SeedFile, len(cfg.SeedFiles))
		for i, f := range cfg.SeedFiles {
			files[i] = cloudinit.SeedFile{Name: f.Name, Content: []byte(f.Content)}
		}
		isoPath, err := cloudinit.GenerateSeed(dir, files)
		if err != nil {
			return fmt.Errorf("installer seed: %w", err)
		}
		seedInterface := "ide"
		if platform.HostArch() == "arm64" {
			seedInterface = "virtio"
		}
		cfg.Disks = append(cfg.Disks, DiskConfig{
			Path:       isoPath,
			Interface:  seedInterface,
			Media:      "cdrom",
			Cache:      "none",
			Readonly:   true,
			InstallISO: true,
		})
	}

	// Assign a random free SPICE port if the template left it at 0, then
	// back-fill any ServiceEntry with Protocol=spice so tunnel can find it.
	if cfg.BackendName() == backend.QEMU && cfg.SPICE != nil && cfg.SPICE.Port == 0 {
		port, err := freeTCPPort()
		if err != nil {
			return fmt.Errorf("alloc SPICE port: %w", err)
		}
		cfg.SPICE.Port = port
		for i := range cfg.Services {
			if cfg.Services[i].Protocol == ServiceSPICE {
				cfg.Services[i].Port = port
			}
		}
	}

	return m.saveConfig(cfg)
}

// StartOption tweaks a single Start invocation. Options apply to that start
// only — nothing they request is persisted into the VM config.
type StartOption func(*startOptions)

type startOptions struct {
	// recovery boots the guest into its recovery/rescue environment where the
	// backend can express that at launch (see RecoveryPlan, issue #134).
	recovery bool
}

// WithRecovery boots the guest into its recovery/rescue environment for this
// start only: recoveryOS for a vz macOS guest, the systemd rescue target for
// a vz direct-kernel Linux guest. Where the guest's boot method has no
// launch-time hook (EFI/GRUB whole-disk images, Windows), the start proceeds
// normally and the no-op is logged — callers that need the warning in front
// of the user should consult RecoveryPlan first.
func WithRecovery() StartOption {
	return func(o *startOptions) { o.recovery = true }
}

// Start launches a VM. If foreground is true it blocks; otherwise it detaches.
func (m *Manager) Start(ctx context.Context, name string, foreground bool, opts ...StartOption) error {
	var so startOptions
	for _, opt := range opts {
		opt(&so)
	}

	cfg, err := m.loadConfig(name)
	if err != nil {
		return err
	}

	// Resolve the recovery request against what this guest can express at
	// launch. Where it cannot, warn and boot normally — never silently report
	// a recovery boot that did not happen (issue #134).
	if so.recovery {
		if mode, note := RecoveryPlan(cfg); mode == RecoveryUnsupported {
			m.provider.Logger().Warn("--recovery is a no-op for this guest",
				zap.String("vm", name), zap.String("reason", note))
			so.recovery = false
		}
	}

	state, err := m.loadState(name)
	if err != nil {
		return err
	}
	if state.Running {
		if isAlive(state.PID) {
			return fmt.Errorf("VM %q is already running (PID %d)", name, state.PID)
		}
		// Stale state — VM shut itself down; unregister hostname and clean up.
		if cfg.Hostname != "" {
			if err := UnregisterHostname(cfg.Hostname); err != nil {
				m.provider.Logger().Warn("hostname unregistration failed",
					zap.String("hostname", cfg.Hostname), zap.Error(err))
			}
		}
		m.cleanupStaleVM(name, cfg, state)
		state = &VMState{}
	}

	// SkipInstall: treat the disk as already-installed. Strip any install ISOs
	// and mark state ready before the normal install-state logic runs.
	if cfg.SkipInstall && state.InstallState == "" {
		filtered := cfg.Disks[:0]
		for _, d := range cfg.Disks {
			if d.IsScratch() {
				m.deleteScratchDisk(cfg.Name, d)
				continue
			}
			if !d.IsInstallISO() {
				filtered = append(filtered, d)
			}
		}
		cfg.Disks = filtered
		cfg.InstallDevices = nil
		if err := m.saveConfig(cfg); err != nil {
			return fmt.Errorf("save config (skip install): %w", err)
		}
		state.InstallState = InstallStateReady
		now := time.Now()
		state.InstalledAt = &now
		if err := m.saveState(name, state); err != nil {
			return fmt.Errorf("save state (skip install): %w", err)
		}
	}

	// Detect any one-shot installer ISO disks (InstallISO=true or media=cdrom).
	hasInstallISO := false
	for _, d := range cfg.Disks {
		if d.IsInstallISO() {
			hasInstallISO = true
			break
		}
	}

	switch state.InstallState {
	case "":
		// First boot: mark install as pending when any one-shot ISO is present.
		if hasInstallISO {
			state.InstallState = InstallStatePending
			if err := m.saveState(name, state); err != nil {
				return fmt.Errorf("save install state: %w", err)
			}
		}
	case InstallStateReady:
		// Strip installer ISO disks — they are one-shot and must not be
		// re-attached after installation completes. Persist the stripped config
		// so future starts don't see the ISOs at all. IsInstallISO also matches
		// media=cdrom disks so legacy configs (written before the install_iso
		// flag) get their now-dead installer cdrom removed here too — otherwise a
		// deleted backing ISO makes every subsequent boot fail on the missing file.
		//
		// Scratch disks (e.g. the Windows 24H2 writable install copy) are also
		// one-shot: strip them AND delete their VM-specific backing files so they
		// don't waste disk after the install completes.
		filtered := cfg.Disks[:0]
		stripped := false
		for _, d := range cfg.Disks {
			if d.IsScratch() {
				stripped = true
				m.deleteScratchDisk(cfg.Name, d)
				continue
			}
			if d.IsInstallISO() {
				stripped = true
				continue
			}
			filtered = append(filtered, d)
		}
		cfg.Disks = filtered
		if len(cfg.InstallDevices) > 0 {
			cfg.InstallDevices = nil
			stripped = true
		}
		if stripped {
			if err := m.saveConfig(cfg); err != nil {
				return fmt.Errorf("save config after stripping install ISOs: %w", err)
			}
		}
	}

	// Re-allocate the SPICE port if the configured port is already in use
	// (e.g. a previous run crashed without releasing the port). QEMU-only:
	// vz has no SPICE server.
	if cfg.BackendName() == backend.QEMU && cfg.SPICE != nil && cfg.SPICE.Port > 0 {
		if isPortInUse(cfg.SPICE.Port) {
			port, portErr := freeTCPPort()
			if portErr != nil {
				return fmt.Errorf("alloc SPICE port: %w", portErr)
			}
			cfg.SPICE.Port = port
			for i := range cfg.Services {
				if cfg.Services[i].Protocol == ServiceSPICE {
					cfg.Services[i].Port = port
				}
			}
			if err := m.saveConfig(cfg); err != nil {
				return fmt.Errorf("save config after SPICE port realloc: %w", err)
			}
		}
	}

	machine, virtiofsdPIDs, err := m.buildBackendMachine(ctx, cfg, so.recovery)
	if err != nil {
		return err
	}

	if foreground {
		// Save config before launching (captures deterministic MAC etc.).
		if err := m.saveConfig(cfg); err != nil {
			return fmt.Errorf("save config: %w", err)
		}
		// Use StartDetached so we get the PID immediately and can persist
		// running state before blocking. Then poll until the process exits.
		result, err := machine.StartDetached(ctx)
		if err != nil {
			return err
		}
		if res2, retried, rerr := m.retryStartWithoutGL(ctx, cfg, so.recovery, result); rerr != nil {
			return rerr
		} else if retried {
			result = res2
		}
		if err := m.checkLaunched(cfg, result.PID, virtiofsdPIDs); err != nil {
			return err
		}
		fgState := &VMState{
			PID:          result.PID,
			Backend:      string(cfg.BackendName()),
			StartedAt:    ptr(time.Now()),
			Running:      true,
			DesiredState: DesiredStateRunning,
			InstallState: state.InstallState,
			InstalledAt:  state.InstalledAt,
		}
		assignControlSockets(fgState, cfg, result)
		if cfg.SPICE != nil {
			fgState.SPICEPort = cfg.SPICE.Port
		}
		if cfg.SSHPort > 0 && !effectiveBridge(cfg) {
			fgState.SSHPort = cfg.SSHPort
		}
		if err := m.saveState(name, fgState); err != nil {
			return fmt.Errorf("save state: %w", err)
		}
		m.startGamepadBridgeOrWarn(name)
		// Block until QEMU exits or context is cancelled.
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				fgState.Running = false
				_ = m.saveState(name, fgState)
				return ctx.Err()
			case <-ticker.C:
				if !isAlive(result.PID) {
					fgState.InstallState = m.stoppedInstallState(name, cfg, fgState)
					fgState.Running = false
					_ = m.saveState(name, fgState)
					return nil
				}
			}
		}
	}

	// Persist any fields assigned during buildMachine (e.g. deterministic MAC).
	if err := m.saveConfig(cfg); err != nil {
		return fmt.Errorf("save config: %w", err)
	}

	result, err := machine.StartDetached(ctx)
	if err != nil {
		return err
	}
	if res2, retried, rerr := m.retryStartWithoutGL(ctx, cfg, so.recovery, result); rerr != nil {
		return rerr
	} else if retried {
		result = res2
	}
	if err := m.checkLaunched(cfg, result.PID, virtiofsdPIDs); err != nil {
		return err
	}

	newState := &VMState{
		PID:           result.PID,
		Backend:       string(cfg.BackendName()),
		VirtiofsdPIDs: virtiofsdPIDs,
		StartedAt:     ptr(time.Now()),
		Running:       true,
		DesiredState:  DesiredStateRunning,
		InstallState:  state.InstallState,
		InstalledAt:   state.InstalledAt,
	}
	assignControlSockets(newState, cfg, result)
	if cfg.SPICE != nil {
		newState.SPICEPort = cfg.SPICE.Port
	}
	if cfg.SSHPort > 0 && !effectiveBridge(cfg) {
		newState.SSHPort = cfg.SSHPort
	}
	if err := m.saveState(name, newState); err != nil {
		return err
	}
	m.startGamepadBridgeOrWarn(name)

	// Watch for guest-initiated shutdowns so the daemon can tell "user shut
	// down inside the VM" apart from a crash. Best-effort. The watcher
	// outlives this Start call (it runs for the VM's lifetime), so detach it
	// from the request ctx — cancelling Start must not kill the watcher —
	// while still carrying any ctx values via WithoutCancel.
	switch {
	case cfg.BackendName() == backend.QEMU && newState.QMPSocket != "":
		go m.watchVMConnection(context.WithoutCancel(ctx), name, newState.QMPSocket)
	case cfg.BackendName() == backend.VZ && newState.ControlSocket != "":
		go m.watchVZShutdown(context.WithoutCancel(ctx), name, newState.ControlSocket)
	}

	// Register hostname → IP and inject SSH key. Best-effort: log but don't fail start.
	if cfg.Hostname != "" || cfg.Template == "truenas" {
		ip, ipErr := m.waitIP(ctx, cfg, newState, 30*time.Second)
		if ipErr != nil {
			m.provider.Logger().Warn("could not resolve VM IP",
				zap.String("vm", name), zap.Error(ipErr))
		} else {
			if cfg.Hostname != "" {
				switch {
				case !CanWriteHosts():
					// No passwordless sudo and /etc/hosts isn't writable — skip
					// registration rather than logging a sudo failure every boot.
					// The VM is still reachable by IP. See issue #40.
					m.provider.Logger().Info("skipping /etc/hosts registration: needs root (no passwordless sudo)",
						zap.String("hostname", cfg.Hostname), zap.String("ip", ip))
				default:
					if regErr := RegisterHostname(cfg.Hostname, ip); regErr != nil {
						m.provider.Logger().Warn("hostname registration failed",
							zap.String("hostname", cfg.Hostname), zap.Error(regErr))
					}
				}
			}
			if cfg.Template == "truenas" {
				pubKey, keyErr := veeSSHPublicKey()
				switch {
				case keyErr != nil:
					m.provider.Logger().Warn("read vee SSH public key failed", zap.Error(keyErr))
				case m.PromptFn == nil && cfg.TrueNASAPIKey == "":
					m.provider.Logger().Warn("skipping TrueNAS SSH key injection: no API key and no prompt available")
				default:
					apiKey, adminUser, ensureErr := EnsureTrueNASAPIKey(ctx, cfg, ip, m.storagePath(), m.PromptFn)
					if ensureErr != nil {
						m.provider.Logger().Warn("TrueNAS API key setup failed", zap.Error(ensureErr))
					} else if injectErr := InjectVeeSSHKey(ctx, ip, apiKey, adminUser, pubKey); injectErr != nil {
						m.provider.Logger().Warn("TrueNAS SSH key injection failed", zap.Error(injectErr))
					}
				}
			}
		}
	}
	return nil
}

// WaitReady polls until SSH is accepting connections or QMP guest-agent responds,
// then marks the VM as ready (InstallState = "ready").
// If neither SSHPort nor QMPSocket is configured, returns immediately as long as
// the QEMU process is still alive — readiness cannot be probed without them.
// timeout is how long to wait total. Polls every 5s.
//
// WaitReady is a thin wrapper around WaitReadyWithPhases that drains the phase
// channel and returns only the terminal error. Callers that want to render a
// live phase spinner should use WaitReadyWithPhases directly.
func (m *Manager) WaitReady(ctx context.Context, name string, timeout time.Duration) error {
	phaseCh, errCh := m.WaitReadyWithPhases(ctx, name, timeout)
	for range phaseCh {
		// drain — caller doesn't want phase events
	}
	return <-errCh
}

// WaitReadyWithPhases is the same as WaitReady but also streams boot phase
// transitions on a channel. The channel is closed when readiness is reached or
// an error occurs; the error channel always receives exactly one value (nil on
// success). Phase events come from a serial-log watcher and are also persisted
// into VMState so vee status can render them out-of-band.
func (m *Manager) WaitReadyWithPhases(ctx context.Context, name string, timeout time.Duration) (<-chan boot.Event, <-chan error) {
	phaseCh := make(chan boot.Event, 16)
	errCh := make(chan error, 1)

	go func() {
		state, err := m.loadState(name)
		if err != nil {
			close(phaseCh)
			errCh <- err
			return
		}
		if !state.Running || state.PID == 0 {
			close(phaseCh)
			errCh <- fmt.Errorf("VM %q is not running", name)
			return
		}

		// vz VMs write no serial.log (macOS guests have no virtio console)
		// and have no host port-forward or QGA — skip the serial phase
		// watcher and probe DHCP-lease acquisition instead.
		if state.BackendName() == backend.VZ {
			close(phaseCh)
			errCh <- m.waitReadyVZ(ctx, name, state, timeout)
			return
		}

		watchCtx, cancelWatch := context.WithCancel(ctx)

		// Phase watcher: tail serial.log and forward events both to the caller
		// and into VMState. Failures abort the readiness probe.
		watcherEvents := make(chan boot.Event, 16)
		serialLogPath := filepath.Join(m.vmDir(name), "serial.log")
		watcher := boot.NewWatcher(serialLogPath)
		// IdleTimeout slightly less than the overall WaitReady timeout so a
		// completely silent boot still gets a synthetic Failed event.
		if timeout > 30*time.Second {
			watcher.IdleTimeout = timeout - 30*time.Second
		}

		go func() {
			defer close(watcherEvents)
			_ = watcher.Run(watchCtx, watcherEvents)
		}()

		// fanout drains watcherEvents and forwards to phaseCh. It owns the
		// close(phaseCh) so the outer goroutine can never close phaseCh while
		// this one is mid-send — avoiding the "send on closed channel" race.
		failedCh := make(chan boot.Event, 1)
		var fanoutDone sync.WaitGroup
		fanoutDone.Add(1)
		go func() {
			defer fanoutDone.Done()
			defer close(phaseCh)
			for ev := range watcherEvents {
				m.persistPhase(name, ev)
				select {
				case phaseCh <- ev:
				case <-watchCtx.Done():
					// Drain remaining watcherEvents so the watcher goroutine
					// can exit; discard them since the caller is gone.
					for range watcherEvents {
					}
					return
				}
				if ev.Phase == boot.PhaseFailed {
					select {
					case failedCh <- ev:
					default:
					}
				}
			}
		}()

		// cancelWatch stops the watcher and fanout goroutines; wait for fanout
		// to finish (and close phaseCh) before this goroutine returns.
		defer func() {
			cancelWatch()
			fanoutDone.Wait()
		}()

		// No probe configured — just confirm the process is alive and return.
		// QMP socket is always present; QGA socket only when GuestAgent=true.
		if state.SSHPort == 0 && state.QGASocket == "" {
			if !isAlive(state.PID) {
				errCh <- fmt.Errorf("VM %q process (PID %d) exited immediately — check: vee logs %s", name, state.PID, name)
				return
			}
			if state.InstallState == InstallStatePending {
				errCh <- nil
				return
			}
			errCh <- m.markReady(name)
			return
		}

		deadline := time.Now().Add(timeout)
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		qemuLogPath := filepath.Join(m.vmDir(name), "qemu.log")

		// Tiered probe: for guests vee's key can log into, ready means an
		// authenticated SSH exec round-trip succeeds — a bare port-accept can
		// flip before cloud-init has written authorized_keys (or, on Windows,
		// before the first-logon script ACLs them), leaving a "ready" VM that
		// vee ssh cannot enter. Guests without a known account (imported
		// disks, truenas) keep the reachability floor: TCP accept or QGA ping.
		var probeUser, probeCmd string
		var probeKey []byte
		cfg, cfgErr := m.loadConfig(name)
		if cfgErr == nil {
			if user, cmd, ok := authProbeSpec(cfg); ok {
				if home, herr := os.UserHomeDir(); herr == nil {
					if key, kerr := readVeePrivateKey(filepath.Join(home, ".vee", "ssh", "id_ed25519")); kerr == nil {
						probeUser, probeCmd, probeKey = user, cmd, key
					}
				}
			}
		}
		authTier := probeKey != nil
		installing := runsScriptedInstall(cfg, state)

		probe := func() bool {
			if installing {
				return false
			}
			if authTier {
				host, port, endpointErr := m.guestSSHEndpoint(watchCtx, cfg, state)
				if endpointErr != nil {
					return false
				}
				return m.sshExecProbe(watchCtx, fmt.Sprintf("%s:%d", host, port), probeUser, probeKey, probeCmd)
			}
			if state.SSHPort > 0 {
				addr := fmt.Sprintf("127.0.0.1:%d", state.SSHPort)
				dialer := net.Dialer{Timeout: 2 * time.Second}
				conn, dialErr := dialer.DialContext(watchCtx, "tcp", addr)
				if dialErr == nil {
					_ = conn.Close()
					return true
				}
			}
			if state.QGASocket != "" {
				client, qgaErr := qemu.NewQGAClient(watchCtx, state.QGASocket, 2*time.Second)
				if qgaErr == nil {
					pingErr := client.GuestPing()
					_ = client.Close()
					if pingErr == nil {
						return true
					}
				}
			}
			return false
		}

		if probe() {
			errCh <- m.markReady(name)
			return
		}

		for {
			select {
			case <-ctx.Done():
				errCh <- ctx.Err()
				return
			case ev := <-failedCh:
				errCh <- fmt.Errorf("VM %q boot failed: %s", name, strings.TrimSpace(ev.PanicLine))
				return
			case t := <-ticker.C:
				if installing && !isAlive(state.PID) {
					if !m.scriptedInstallDone(name) {
						errCh <- fmt.Errorf("VM %q stopped before its install finished (log: %s); vee start %s runs the install again", name, serialLogPath, name)
						return
					}
					m.recordGuestShutdown(name)
					if s, lerr := m.loadState(name); lerr == nil && s.Running {
						m.cleanupStaleVM(name, cfg, s)
					}
					errCh <- nil
					return
				}
				if !isAlive(state.PID) {
					// A guest-initiated poweroff during the install pass is
					// expected — install.sh ends with `poweroff`. Treat it as
					// success so the caller can proceed to the boot pass.
					if state.InstallState == InstallStatePending && state.LastShutdownReason == ShutdownReasonGuest {
						errCh <- nil
						return
					}
					errCh <- fmt.Errorf("VM %q process (PID %d) exited — check: vee logs %s", name, state.PID, name)
					return
				}
				if gpuErr := virglInitFailure(name, qemuLogPath); gpuErr != nil {
					errCh <- gpuErr
					return
				}
				if t.After(deadline) {
					if installing {
						errCh <- fmt.Errorf("VM %q is still installing after %s; it powers off when it is done (log: %s)", name, timeout, serialLogPath)
						return
					}
					if authTier {
						errCh <- fmt.Errorf("VM %q did not answer an authenticated SSH probe as %q within %s — check: vee logs %s", name, probeUser, timeout, name)
						return
					}
					errCh <- fmt.Errorf("VM %q did not become ready within %s", name, timeout)
					return
				}
				if s, lerr := m.loadState(name); lerr == nil {
					state = s
				}
				if probe() {
					errCh <- m.markReady(name)
					return
				}
			}
		}
	}()

	return phaseCh, errCh
}

// persistPhase writes a phase transition into VMState. Errors are logged at
// debug level only; phase persistence is best-effort and must not block the
// boot-progress UI when the DB is briefly contended.
func (m *Manager) persistPhase(name string, ev boot.Event) {
	state, err := m.loadState(name)
	if err != nil {
		return
	}
	state.BootPhase = string(ev.Phase)
	at := ev.At
	state.PhaseStartedAt = &at
	if ev.Phase == boot.PhaseFailed {
		state.LastPanicLine = strings.TrimSpace(ev.PanicLine)
	}
	if err := m.saveState(name, state); err != nil {
		m.provider.Logger().Debug("persist boot phase",
			zap.String("vm", name), zap.String("phase", string(ev.Phase)), zap.Error(err))
	}
}

func (m *Manager) markReady(name string) error {
	state, err := m.loadState(name)
	if err != nil {
		return err
	}
	state.InstallState = InstallStateReady
	state.InstalledAt = ptr(time.Now())
	// Finalize the boot phase: the serial log carries no reliable "ready"
	// marker, so without this the last matched phase (often Init) would sit
	// in vee status forever with a growing dwell time.
	state.BootPhase = string(boot.PhaseReady)
	state.PhaseStartedAt = ptr(time.Now())
	return m.saveState(name, state)
}

func ptr[T any](v T) *T { return &v }

// veeSSHPublicKey reads the vee-managed SSH public key from ~/.vee/ssh/id_ed25519.pub.
func veeSSHPublicKey() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(filepath.Join(home, ".vee", "ssh", "id_ed25519.pub")) //nolint:gosec // fixed path under the user's home dir, not untrusted input
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}

// waitIP polls until the VM's IP is resolvable via MAC→ARP or QGA, up to timeout.
func (m *Manager) waitIP(ctx context.Context, cfg *VMConfig, state *VMState, timeout time.Duration) (string, error) {
	deadline := time.Now().Add(timeout)
	for {
		if cfg.NIC.MAC != "" {
			if ip, err := ResolveIPFromMAC(cfg.NIC.MAC); err == nil {
				return ip, nil
			}
		}
		if state.QGASocket != "" {
			if ip, err := ResolveIPFromQGA(ctx, state.QGASocket); err == nil {
				return ip, nil
			}
		}
		if time.Now().After(deadline) {
			return "", fmt.Errorf("VM %q IP not resolvable within %s", cfg.Name, timeout)
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
}

// ResolveIPFromMAC scans the kernel neighbour table for the IP matching a MAC.
// If the MAC is not found on the first pass, it sweeps each local subnet to
// force ARP resolution of every host, then retries the neighbour table once.
// On macOS hosts (no iproute2) it consults the bootpd DHCP lease database and
// the ARP table instead.
func ResolveIPFromMAC(mac string) (string, error) {
	if runtime.GOOS == "darwin" {
		return resolveIPFromMACDarwin(mac)
	}
	//nolint:noctx // exported helper without ctx; adding one changes its signature and all cmd/ callers
	out, err := exec.Command("ip", "neigh").Output()
	if err != nil {
		return "", fmt.Errorf("ip neigh: %w", err)
	}
	if ip, err := parseIPNeigh(string(out), mac); err == nil {
		return ip, nil
	}

	// MAC not in neighbour table — the cache is cold (host reboot, guest
	// freshly booted, or entries aged out). Sweep the local subnets to
	// repopulate it, then scan again.
	arpSweepSubnets()
	//nolint:noctx // exported helper without ctx; adding one changes its signature and all cmd/ callers
	out, err = exec.Command("ip", "neigh").Output()
	if err != nil {
		return "", fmt.Errorf("ip neigh: %w", err)
	}
	return parseIPNeigh(string(out), mac)
}

// arpSweepMaxHosts caps how many addresses a subnet sweep will touch, so a
// host sitting on a huge prefix (corporate /16) doesn't stall resolution.
// A /22 fits exactly; anything larger sweeps only its first 1022 hosts.
const arpSweepMaxHosts = 1022

// arpSweepSubnets sends one UDP datagram to every host address on each local
// IPv4 subnet. The payload is irrelevant and no reply is expected: writing to
// an on-link address forces the kernel to ARP for it, and the guest's ARP
// reply lands in the neighbour table. Unlike a broadcast ping this needs no
// raw-socket privileges, and it works on guests that drop ICMP (Linux ignores
// broadcast echo by default; VPN kill-switch firewalls drop pings outright —
// ARP is layer 2 and unaffected).
func arpSweepSubnets() {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return
	}
	var wg sync.WaitGroup
	sem := make(chan struct{}, 128)
	for _, addr := range addrs {
		ipNet, ok := addr.(*net.IPNet)
		if !ok || ipNet.IP.IsLoopback() || ipNet.IP.To4() == nil {
			continue
		}
		self := ipNet.IP.To4()
		network := self.Mask(ipNet.Mask)
		ones, bits := ipNet.Mask.Size()
		if bits != 32 || ones >= 31 {
			continue
		}
		hosts := 1<<(bits-ones) - 2
		hosts = min(hosts, arpSweepMaxHosts)
		base := binary.BigEndian.Uint32(network)
		for i := 1; i <= hosts; i++ {
			ip := make(net.IP, 4)
			binary.BigEndian.PutUint32(ip, base+uint32(i)) //nolint:gosec // i <= arpSweepMaxHosts, no overflow
			if ip.Equal(self) {
				continue
			}
			wg.Add(1)
			sem <- struct{}{}
			go func(target string) {
				defer wg.Done()
				defer func() { <-sem }()
				// Port 9 (discard); the datagram itself is the point.
				//nolint:noctx // best-effort ARP stimulation; no ctx in this call chain
				conn, derr := net.DialTimeout("udp4", target+":9", 200*time.Millisecond)
				if derr != nil {
					return
				}
				_, _ = conn.Write([]byte{0})
				_ = conn.Close()
			}(ip.String())
		}
	}
	wg.Wait()
	// Give in-flight ARP replies a moment to land in the neighbour table.
	time.Sleep(time.Second)
}

func parseIPNeigh(output, wantMAC string) (string, error) {
	var ipv4, ipv6global string
	for line := range strings.SplitSeq(strings.TrimSpace(output), "\n") {
		fields := strings.Fields(line)
		for i, f := range fields {
			if f != "lladdr" || i+1 >= len(fields) {
				continue
			}
			if !equalMAC(fields[i+1], wantMAC) {
				continue
			}
			ip := fields[0]
			if !strings.Contains(ip, ":") {
				// IPv4 — best choice, return immediately.
				return ip, nil
			}
			// IPv6 — skip link-local (fe80::), keep global as fallback.
			if !strings.HasPrefix(strings.ToLower(ip), "fe80") && ipv6global == "" {
				ipv6global = ip
			}
		}
	}
	if ipv4 != "" {
		return ipv4, nil
	}
	if ipv6global != "" {
		return ipv6global, nil
	}
	return "", fmt.Errorf("MAC %s not found in neighbour table", wantMAC)
}

func equalMAC(a, b string) bool {
	norm := func(s string) string {
		out := make([]byte, 0, len(s))
		for i := 0; i < len(s); i++ {
			c := s[i]
			if c != ':' && c != '-' {
				if c >= 'A' && c <= 'F' {
					c += 32
				}
				out = append(out, c)
			}
		}
		return string(out)
	}
	return norm(a) == norm(b)
}

// ResolveIPFromQGA returns the first non-loopback IPv4 via the QEMU guest agent.
func ResolveIPFromQGA(ctx context.Context, qgaSocket string) (string, error) {
	client, err := qemu.NewQGAClient(ctx, qgaSocket, 3*time.Second)
	if err != nil {
		return "", fmt.Errorf("QGA dial: %w", err)
	}
	defer func() { _ = client.Close() }()
	ifaces, err := client.GuestNetworkGetInterfaces()
	if err != nil {
		return "", err
	}
	for _, iface := range ifaces {
		if iface.Name == "lo" {
			continue
		}
		for _, addr := range iface.IPAddresses {
			if addr.IPAddressType == "ipv4" && addr.IPAddress != "127.0.0.1" {
				return addr.IPAddress, nil
			}
		}
	}
	return "", fmt.Errorf("no non-loopback IPv4 found via guest agent")
}

// Stop asks the guest to power off and waits for the process to exit, killing
// it when the guest does not comply in time.
// The shutdown is recorded as user-initiated, so the daemon will NOT
// restart the VM on its next autostart pass.
func (m *Manager) Stop(ctx context.Context, name string) error {
	return m.stopWithReason(ctx, name, ShutdownReasonUser)
}

// stopWithReason is the internal stop path. The reason determines how
// DesiredState is written: ShutdownReasonUser parks the VM at
// DesiredStateStopped (the daemon honours that and won't restart it),
// whereas ShutdownReasonHost preserves DesiredStateRunning so autostart
// VMs come back up on the next host boot.
func (m *Manager) stopWithReason(ctx context.Context, name, reason string) error {
	state, err := m.loadState(name)
	if err != nil {
		return err
	}
	if !state.Running || state.PID == 0 {
		return fmt.Errorf("VM %q is not running", name)
	}

	m.gracefulShutdown(ctx, name, state)
	stopped := awaitShutdown(state.PID, defaultStopTiming, func() error {
		err := m.guestPoweroff(ctx, name, state)
		if err != nil {
			m.provider.Logger().Warn("guest poweroff over ssh failed",
				zap.String("vm", name), zap.Error(err))
		}
		return err
	})
	if !stopped {
		m.provider.Logger().Warn("guest did not power off in time; killing the VM",
			zap.String("vm", name), zap.Int("pid", state.PID))
		// stderr, not stdout: the manager also runs under the MCP server, whose
		// stdout carries the protocol.
		fmt.Fprintf(os.Stderr, "Warning: %q did not power off in time, so vee killed it; unsaved guest data may be lost\n", name)
		if err := killAndWait(state.PID); err != nil {
			return fmt.Errorf("stop VM %q: %w", name, err)
		}
	}

	for _, pid := range state.VirtiofsdPIDs {
		if pid > 0 && isAlive(pid) {
			proc, err := os.FindProcess(pid)
			if err == nil {
				_ = terminateProcess(proc)
			}
		}
	}

	// Unregister hostname if configured.
	cfg, cfgErr := m.loadConfig(name)
	if cfgErr == nil && cfg.Hostname != "" {
		if unregErr := UnregisterHostname(cfg.Hostname); unregErr != nil {
			m.provider.Logger().Warn("hostname unregistration failed",
				zap.String("hostname", cfg.Hostname), zap.Error(unregErr))
		}
	}

	// Preserve install state across stop; pending → ready on shutdown.
	preserved := &VMState{
		InstallState:       m.stoppedInstallState(name, cfg, state),
		InstalledAt:        state.InstalledAt,
		DesiredState:       desiredStateForReason(reason),
		LastShutdownReason: reason,
	}
	return m.saveState(name, preserved)
}

// desiredStateForReason maps a shutdown reason onto the DesiredState the
// daemon should observe next boot. Host-initiated stops and guest-requested
// reboots keep the VM marked "running" — autostart fires on the next cold
// boot, and a failed reboot relaunch gets retried; everything else (explicit
// user stop, guest poweroff) parks the VM as "stopped".
func desiredStateForReason(reason string) string {
	if reason == ShutdownReasonHost || reason == ShutdownReasonReboot {
		return DesiredStateRunning
	}
	return DesiredStateStopped
}

// ForceStop bypasses QMP and immediately SIGKILLs the qemu process plus its
// virtiofsd helpers. Cleans up state and hostname registration the same way
// Stop does. Use only when a graceful Stop has wedged.
func (m *Manager) ForceStop(ctx context.Context, name string) error {
	return m.forceStopWithReason(ctx, name, ShutdownReasonUser)
}

func (m *Manager) forceStopWithReason(_ context.Context, name, reason string) error {
	state, err := m.loadState(name)
	if err != nil {
		return err
	}
	if !state.Running || state.PID == 0 {
		return fmt.Errorf("VM %q is not running", name)
	}

	if err := killAndWait(state.PID); err != nil {
		return fmt.Errorf("stop VM %q: %w", name, err)
	}
	for _, pid := range state.VirtiofsdPIDs {
		if pid > 0 && isAlive(pid) {
			if proc, err := os.FindProcess(pid); err == nil {
				_ = proc.Kill()
			}
		}
	}

	cfg, cfgErr := m.loadConfig(name)
	if cfgErr == nil && cfg.Hostname != "" {
		if unregErr := UnregisterHostname(cfg.Hostname); unregErr != nil {
			m.provider.Logger().Warn("hostname unregistration failed",
				zap.String("hostname", cfg.Hostname), zap.Error(unregErr))
		}
	}

	preserved := &VMState{
		InstallState:       m.stoppedInstallState(name, cfg, state),
		InstalledAt:        state.InstalledAt,
		DesiredState:       desiredStateForReason(reason),
		LastShutdownReason: reason,
	}
	return m.saveState(name, preserved)
}

// StopAllRunning gracefully stops every VM that is currently Running per its
// state file. Stops run concurrently; total wall time is bounded by
// perVMTimeout regardless of VM count. Errors are logged but do not abort
// the batch — best-effort. The reason is recorded on each VM so the daemon
// can decide whether to restart autostart VMs on the next boot.
func (m *Manager) StopAllRunning(ctx context.Context, perVMTimeout time.Duration, reason string) error {
	entries, err := m.List()
	if err != nil {
		return fmt.Errorf("list VMs: %w", err)
	}

	log := m.provider.Logger()
	var running []string
	for _, e := range entries {
		if e.State != nil && e.State.Running && isAlive(e.State.PID) {
			running = append(running, e.Config.Name)
		}
	}
	if len(running) == 0 {
		return nil
	}

	log.Info("stopping all running VMs",
		zap.Int("count", len(running)),
		zap.Duration("perVMTimeout", perVMTimeout))

	errCh := make(chan error, len(running))
	var wg sync.WaitGroup
	for _, name := range running {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			stopCtx, cancel := context.WithTimeout(ctx, perVMTimeout)
			defer cancel()
			if err := m.stopWithReason(stopCtx, name, reason); err != nil {
				log.Warn("graceful stop failed during shutdown",
					zap.String("vm", name), zap.Error(err))
				errCh <- fmt.Errorf("%s: %w", name, err)
			}
		}(name)
	}
	wg.Wait()
	close(errCh)

	var errs []error
	for e := range errCh {
		errs = append(errs, e)
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	return nil
}

// cleanupStaleVM clears persisted running state for a VM whose process died on
// its own (e.g. guest OS shutdown). It does NOT touch /etc/hosts — callers
// that want hostname unregistration must call UnregisterHostname themselves.
//
// DesiredState is preserved so an explicit `vee stop` survives a daemon
// restart. LastShutdownReason is preserved if already set (e.g. by the QMP
// shutdown watcher noting a guest-initiated poweroff); otherwise the exit is
// recorded as a crash so the daemon can decide whether to restart.
func (m *Manager) cleanupStaleVM(name string, cfg *VMConfig, state *VMState) {
	preserved := &VMState{}
	if state != nil {
		preserved.InstallState = m.stoppedInstallState(name, cfg, state)
		preserved.InstalledAt = state.InstalledAt
		preserved.DesiredState = state.DesiredState
		preserved.LastShutdownReason = state.LastShutdownReason
		if preserved.LastShutdownReason == "" {
			// A vz helper records the stop outcome durably before exiting;
			// consult it so a clean guest poweroff observed by no watcher
			// (e.g. across a daemon restart) is not misfiled as a crash —
			// the daemon would restart a VM the user deliberately shut down.
			if state.BackendName() == backend.VZ {
				if res, err := vzhelper.LoadResult(m.vmDir(name)); err == nil && res.Error == "" && !res.StopRequested {
					preserved.LastShutdownReason = ShutdownReasonGuest
					preserved.DesiredState = DesiredStateStopped
				}
			}
		}
		if preserved.LastShutdownReason == "" {
			preserved.LastShutdownReason = ShutdownReasonCrash
		}
	}
	_ = m.saveState(name, preserved)
}

// diskFileSuffixes are the extensions AbsolutePath treats as an explicit file
// path (rather than a directory to join the generated disk name into). Mirrors
// qemu.Disk.AbsolutePath.
var diskFileSuffixes = []string{"qcow2", "qcow", "img", "raw", "iso", "vmdk", "vdi", "vhd"}

// managedBootDiskAbsPath resolves the on-disk path of a managed qcow2 disk the
// same way qemu.Disk.AbsolutePath / Disk.Name do: an explicit file path is used
// verbatim, otherwise Path is treated as a directory and the generated file name
// (disk-<vm>-<size>.<format>) is joined onto it.
func managedBootDiskAbsPath(vmName string, d DiskConfig) string {
	for _, suffix := range diskFileSuffixes {
		if strings.HasSuffix(d.Path, suffix) {
			return d.Path
		}
	}
	format := d.Format
	if format == "" {
		format = "qcow2"
	}
	name := fmt.Sprintf("disk-%s-%s.%s", vmName, d.Size, format)
	if d.Path == "" {
		// Empty Path resolves relative to the VM directory (where qemu-img
		// created the disk).
		return name
	}
	return filepath.Join(d.Path, name)
}

// findManagedBootDisk returns the index of the VM's managed boot qcow2 disk —
// the first writable, vee-owned qcow2 "disk". This is the same predicate
// used by build.applyOverrides when relocating with --boot-disk-path.
// Passthrough devices and adopted image files are excluded: vee does not own
// either, so it must not move them out from under their owner.
func findManagedBootDisk(cfg *VMConfig) int {
	for i := range cfg.Disks {
		d := &cfg.Disks[i]
		if d.Passthrough || d.ImageFile || d.Media != "disk" || d.Format != "qcow2" {
			continue
		}
		return i
	}
	return -1
}

// MoveBootDisk relocates a VM's managed boot qcow2 disk image into targetDir and
// updates the persisted config to point at the new location. The VM must be
// stopped — callers are responsible for stopping it first. The disk file is
// moved via rename when possible, falling back to copy+delete across
// filesystems. Only the boot disk image moves; vm.yaml, logs, sockets, UEFI vars
// and cidata.iso stay under <storage_path>/<name>.
func (m *Manager) MoveBootDisk(name, targetDir string) (oldPath, newPath string, err error) {
	state, err := m.loadState(name)
	if err != nil {
		return "", "", err
	}
	if state.Running && isAlive(state.PID) {
		return "", "", fmt.Errorf("VM %q is running; stop it first", name)
	}

	cfg, err := m.loadConfig(name)
	if err != nil {
		return "", "", err
	}

	idx := findManagedBootDisk(cfg)
	if idx < 0 {
		return "", "", fmt.Errorf("VM %q has no managed boot disk to move (raw-device --boot-disk VMs cannot be relocated)", name)
	}

	// Resolve the source path relative to the VM directory so an empty or
	// relative Path (stored verbatim by older configs) still resolves correctly.
	src := managedBootDiskAbsPath(name, cfg.Disks[idx])
	if !filepath.IsAbs(src) {
		src = filepath.Join(m.vmDir(name), src)
	}
	if _, statErr := os.Stat(src); statErr != nil {
		return "", "", fmt.Errorf("boot disk not found at %s: %w", src, statErr)
	}

	absTarget, err := filepath.Abs(targetDir)
	if err != nil {
		return "", "", fmt.Errorf("resolve target dir: %w", err)
	}
	dst := filepath.Join(absTarget, filepath.Base(src))

	if dst == src {
		return "", "", fmt.Errorf("boot disk is already at %s", dst)
	}
	if _, statErr := os.Stat(dst); statErr == nil {
		return "", "", fmt.Errorf("a file already exists at target path %s", dst)
	}

	if err := os.MkdirAll(absTarget, 0o750); err != nil {
		return "", "", fmt.Errorf("create target dir %s: %w", absTarget, err)
	}

	if err := moveFile(src, dst); err != nil {
		return "", "", fmt.Errorf("move boot disk: %w", err)
	}

	// Persist the explicit destination file path. Using the full path (rather than
	// a bare directory) is correct whether the source was a generated name
	// (disk-<vm>-<size>.<format>) or a custom file name like disk-os.img — a bare
	// directory would make AbsolutePath re-derive the generated name and lose a
	// custom basename.
	cfg.Disks[idx].Path = dst
	if err := m.saveConfig(cfg); err != nil {
		// Best-effort rollback: move the file back so config and disk stay in sync.
		if backErr := moveFile(dst, src); backErr != nil {
			return "", "", fmt.Errorf("save config after move failed (%w); disk left at %s — restore manually", err, dst)
		}
		return "", "", fmt.Errorf("save config: %w", err)
	}

	return src, dst, nil
}

// moveFile relocates src to dst, using rename when both live on the same
// filesystem and falling back to copy+remove across filesystems (rename returns
// EXDEV in that case).
func moveFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	} else if !errors.Is(err, syscall.EXDEV) {
		return err
	}
	// Cross-filesystem: copy then remove the source.
	if err := copyFile(src, dst); err != nil {
		_ = os.Remove(dst)
		return err
	}
	if err := os.Remove(src); err != nil {
		return fmt.Errorf("copied to %s but could not remove original %s: %w", dst, src, err)
	}
	return nil
}

// Delete removes a VM directory and its DB records. Refuses if the VM is running.
func (m *Manager) Delete(name string) error {
	state, err := m.loadState(name)
	if err == nil && state.Running && isAlive(state.PID) {
		return fmt.Errorf("VM %q is running; stop it first", name)
	}
	// Resolve the relocated boot disk before the config row goes away.
	var relocated string
	if cfg, cerr := m.LoadConfig(name); cerr == nil {
		relocated = relocatedBootDisk(name, m.vmDir(name), cfg)
	}
	if m.db != nil {
		_ = dbDeleteVM(m.db, name)
	}
	if relocated != "" {
		if rerr := os.Remove(relocated); rerr != nil && !os.IsNotExist(rerr) {
			m.provider.Logger().Warn("could not delete relocated boot disk",
				zap.String("vm", name), zap.String("path", relocated), zap.Error(rerr))
		} else {
			m.provider.Logger().Info("deleted relocated boot disk",
				zap.String("vm", name), zap.String("path", relocated))
		}
	}
	// Drop any background tunnels for this VM; the registry outlives the VM
	// directory, so leaving them would have the daemon keep reporting tunnels
	// for a guest that no longer exists.
	if err := m.Tunnels().RemoveVM(name); err != nil {
		m.provider.Logger().Warn("could not remove background tunnels for deleted VM",
			zap.String("vm", name), zap.Error(err))
	}
	return deleteVMDir(m.vmDir(name))
}

// relocatedBootDisk returns the managed boot disk file that lives outside the
// VM directory — placed there by --boot-disk-path — or "" when there is none.
// deleteVMDir only clears the VM directory, so without this a deleted VM's
// relocated disk is orphaned. Only a file carrying vee's generated name
// (disk-<vm>-<size>.<format>) qualifies, i.e. one vee created inside a
// directory the user named: an explicit file path, a passthrough device or an
// adopted image is never vee's to delete.
func relocatedBootDisk(name, vmDir string, cfg *VMConfig) string {
	i := findManagedBootDisk(cfg)
	if i < 0 {
		return ""
	}
	d := cfg.Disks[i]
	if d.Path == "" {
		return ""
	}
	path := managedBootDiskAbsPath(name, d)
	if !filepath.IsAbs(path) || !strings.HasPrefix(filepath.Base(path), "disk-"+name+"-") {
		return ""
	}
	if rel, err := filepath.Rel(vmDir, path); err == nil && !strings.HasPrefix(rel, "..") {
		return "" // inside the VM directory: deleteVMDir handles it
	}
	return path
}

// deleteScratchDisk removes the backing qcow2 of a one-shot scratch disk once
// its install has completed. Best-effort: a missing file is fine, and any error
// is logged rather than failing the start (the config is stripped regardless, so
// the disk is no longer attached — a leftover file only wastes space).
//
// The path is resolved the same way qemu.Disk.AbsolutePath does: an explicit
// file path is used verbatim, an explicit directory gets the generated file name
// joined, and an empty Path resolves to the generated name relative to the
// working directory (where qemu-img created it).
func (m *Manager) deleteScratchDisk(vmName string, d DiskConfig) {
	path := scratchDiskPath(vmName, d)
	if path == "" {
		return
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		m.provider.Logger().Warn("failed to delete scratch disk",
			zap.String("vm", vmName), zap.String("path", path), zap.Error(err))
		return
	}
	m.provider.Logger().Info("deleted install scratch disk",
		zap.String("vm", vmName), zap.String("path", path))
}

// scratchDiskPath resolves a scratch disk's backing file path, mirroring
// qemu.Disk.AbsolutePath / Disk.Name (disk-<vm>-<size>.<format>).
func scratchDiskPath(vmName string, d DiskConfig) string {
	return managedBootDiskAbsPath(vmName, d)
}

// deleteVMDir removes all contents of dir except the backups/ subdirectory.
// If no backups exist the directory itself is removed; otherwise it is kept so
// backups remain accessible at their original path.
func deleteVMDir(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}

	hasBackups := false
	for _, e := range entries {
		if e.Name() == "backups" && e.IsDir() {
			hasBackups = true
			continue
		}
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}

	if !hasBackups {
		return os.Remove(dir)
	}
	return nil
}

type ListEntry struct {
	Config *VMConfig
	State  *VMState
}

// List returns all VMs with their current state.
func (m *Manager) List() ([]*ListEntry, error) {
	configs, err := m.listAllConfigs()
	if err != nil {
		return nil, err
	}
	var entries []*ListEntry
	for _, cfg := range configs {
		state, _ := m.loadState(cfg.Name)
		if state == nil {
			state = &VMState{}
		}
		// Verify the PID is still alive; clean up if VM shut itself down.
		if state.Running && !isAlive(state.PID) {
			m.cleanupStaleVM(cfg.Name, cfg, state)
			state.Running = false
		}
		entries = append(entries, &ListEntry{Config: cfg, State: state})
	}
	return entries, nil
}

// buildMachine constructs a BaseMachine from a VMConfig, starting virtiofsd if needed.
// effectiveBridge reports whether the VM actually attaches to a bridge when
// started: the config asks for one and the host supports it. A "bridge"
// config on a host without bridge support falls back to user-mode NAT, where
// hostfwds are real.
func effectiveBridge(cfg *VMConfig) bool {
	return cfg.NIC.Mode == "bridge" && platform.SupportsBridgeNetworking()
}

// userNetIPv6 decides whether a user-mode NIC keeps slirp's IPv6 stack. An
// explicit nic.ipv6 setting wins; otherwise IPv6 stays on only when the host
// has a global IPv6 address. Without one, guest IPv6 reaches nothing and
// slirp's forwarding of it can block QEMU's main loop and freeze the VM.
func userNetIPv6(configured *bool, hostHasGlobalIPv6 func() bool) bool {
	if configured != nil {
		return *configured
	}
	return hostHasGlobalIPv6()
}

func (m *Manager) buildMachine(ctx context.Context, cfg *VMConfig) (*qemu.BaseMachine, []int, error) {
	// Create() refuses the pairing, but a hand-edited vm.yaml reaches here
	// directly — refuse rather than booting from disk with the fields
	// silently ignored (issue #129 wires them for the vz backend only).
	if cfg.Kernel != "" || cfg.Cmdline != "" || cfg.Initrd != "" {
		return nil, nil, fmt.Errorf("direct-kernel boot (kernel/cmdline/initrd) is wired only for the vz backend — remove the fields from the VM's config (vee config %s --export, then --import)", cfg.Name)
	}
	machine, err := qemu.NewEmptyMachine(m.provider)
	if err != nil {
		return nil, nil, err
	}

	opts := []qemu.QemuOptions{
		qemu.WithName(cfg.Name),
		qemu.WithMemory(cfg.Memory),
	}

	// Guest architecture: host-native by default; a cross-arch config runs
	// under TCG emulation with the matching qemu-system binary, q35/virt
	// machine type, and per-arch firmware resolved below.
	guestArch := cfg.Arch
	if guestArch == "" {
		guestArch = platform.DefaultGuestArch()
	}
	emulated := guestArch != platform.DefaultGuestArch()
	switch {
	case emulated:
		qemuPath, err := qemubin.EnsureForArch(guestArch)
		if err != nil {
			return nil, nil, fmt.Errorf("emulated %s guest: %w", guestArch, err)
		}
		opts = append(opts,
			qemu.WithArchitecture(guestArch),
			qemu.WithAccelerator(qemu.AccelTCG),
			qemu.WithBinary(qemuPath),
		)
		m.provider.Logger().Warn("cross-architecture guest runs under TCG emulation — expect it to be much slower than a native guest",
			zap.String("vm", cfg.Name),
			zap.String("guest_arch", guestArch),
			zap.String("host_arch", platform.HostArch()),
			zap.String("qemu", qemuPath))
	case cfg.QemuBinary != "":
		// Per-VM QEMU override (e.g. the qemu-helios fork for GPU mode
		// helios). Checked here so a typo fails at start with the path in the
		// error rather than as an opaque exec failure.
		if _, statErr := os.Stat(cfg.QemuBinary); statErr != nil {
			return nil, nil, fmt.Errorf("qemu_binary %q: %w", cfg.QemuBinary, statErr)
		}
		opts = append(opts, qemu.WithBinary(cfg.QemuBinary))
		m.provider.Logger().Info("using per-VM QEMU binary",
			zap.String("vm", cfg.Name),
			zap.String("qemu", cfg.QemuBinary))
	case cfg.GPU.Mode == GPUHelios:
		return nil, nil, fmt.Errorf("GPU mode helios needs the qemu-helios QEMU fork: set it with vee config %s --qemu-binary — stock QEMU has no max_hostmem and cannot display the Helios scanout", cfg.Name)
	}

	if env := qosBoostEnv(cfg); len(env) > 0 {
		opts = append(opts, qemu.WithEnv(env))
	}
	if len(cfg.QemuEnv) > 0 {
		if err := ValidateQemuEnv(cfg.QemuEnv); err != nil {
			return nil, nil, err
		}
		opts = append(opts, qemu.WithEnv(cfg.QemuEnv))
	}
	if cfg.GPU.GameMode {
		opts = append(opts, qemu.WithGameMode(true))
	}

	// CPU — gaming passthrough merges GamingCPUFlags before building.
	cpuModel := cfg.CPUModel
	cpuFlags := cfg.CPUFlags
	if cfg.GPU.Mode == GPUPassthrough && cfg.GPU.AntiDetect {
		cpuFlags = append(cpuFlags, qemu.GamingCPUFlags...)
	}
	if guestArch == "aarch64" {
		// The x86 CPU model catalogue and hyperv/anti-detect flags are invalid
		// on aarch64; HVF only supports host passthrough. Force -cpu host and
		// drop x86-specific flags.
		if cpuModel != "host" && cpuModel != "max" {
			cpuModel = "host"
		}
		if len(cpuFlags) > 0 {
			m.provider.Logger().Warn("dropping x86-specific CPU flags on aarch64 guest",
				zap.String("vm", cfg.Name),
				zap.Strings("flags", cpuFlags))
			cpuFlags = nil
		}
	}
	if emulated && (cpuModel == "" || cpuModel == "host") {
		// -cpu host requires a hardware accelerator; TCG guests take the
		// richest emulatable model instead.
		cpuModel = "max"
	}
	sockets, cores, threads := cputil.AdjustSMP(cfg.CPUs, cfg.Sockets, cfg.Cores, cfg.Threads)
	cpu := qemu.NewCPU(m.provider,
		qemu.WithCPUModel(qemu.CPUModel(cpuModel)),
		qemu.WithSMP(cfg.CPUs, sockets, threads, cores),
		qemu.WithCPUFlags(cpuFlags),
	)
	opts = append(opts, qemu.WithCPU(cpu))

	// Machine type override (e.g. "q35,smm=on" for Windows Secure Boot) and any
	// extra -global args (e.g. the secure-pflash global). The provider default
	// machine type is host-arch derived, so a cross-arch guest with no explicit
	// override needs its own arch's board instead (q35 for x86_64 on an arm64
	// host, not virt).
	machineType := cfg.MachineType
	if machineType == "" && emulated {
		machineType = platform.MachineTypeForArch(guestArch)
	}
	opts = append(opts, qemu.WithMachineType(machineType))
	// A relative pointer only stays relative if the guest cannot bind VMware's
	// absolute vmmouse through the vmport backdoor; see qemu.WithVMPortOff.
	if cfg.GPU.Mode == GPUVirtio && qemu.PointerDevice(cfg.GPU.Pointer) == qemu.PointerMouse {
		opts = append(opts, qemu.WithVMPortOff(true))
	}
	if cfg.Nested {
		// Create() refused non-aarch64 configs, but a hand-edited vm.yaml can
		// still carry the field anywhere; WithNested is a no-op off aarch64.
		opts = append(opts, qemu.WithNested(true))
	}
	for _, g := range cfg.Globals {
		opts = append(opts, qemu.WithGlobal(g))
	}

	// UEFI. The provider's firmware paths cover the host-native arch; a
	// cross-arch guest resolves its own arch's edk2 code file instead.
	if cfg.UEFI.Enabled {
		codePath := cfg.UEFI.CodePath
		if codePath == "" {
			codePath = m.provider.Config().OVMFCodePath
			if emulated {
				home, _ := os.UserHomeDir()
				codePath, _, _ = provider.FirmwareForArch(home, guestArch)
			}
		}
		opts = append(opts, qemu.WithUEFI(qemu.NewUEFI(codePath, cfg.UEFI.VarsPath)))
	}

	// NIC
	if cfg.NIC.MAC == "" {
		cfg.NIC.MAC = qemu.DeterministicMAC(cfg.Name)
	}
	nicMode := cfg.NIC.Mode
	if nicMode == "bridge" && !effectiveBridge(cfg) {
		m.provider.Logger().Warn("bridge networking is unsupported on this host (Linux only) — falling back to user-mode NAT",
			zap.String("vm", cfg.Name),
			zap.String("host_os", platform.HostOS()))
		nicMode = "user"
	}
	nicHostFwds := cfg.NIC.HostFwds
	// A hostfwd only exists through user-mode NAT; on a bridge it would
	// silently forward nothing (#110). Bridge VMs keep cfg.SSHPort as the
	// *desired* loopback port — the daemon's SSH loopback proxy serves it —
	// but no hostfwd is added and Start does not record it in state; the
	// proxy records the port it actually bound.
	if cfg.SSHPort > 0 && nicMode != "bridge" {
		port := availablePort(cfg.SSHPort, 2200, 2299)
		cfg.SSHPort = port
		nicHostFwds = append(nicHostFwds, fmt.Sprintf("tcp:127.0.0.1:%d-:22", port))
	}
	nic := qemu.NewNIC(qemu.NICMode(nicMode), cfg.NIC.Bridge, cfg.NIC.MAC, nicHostFwds...)
	if nicMode != "bridge" {
		nic.IPv6 = userNetIPv6(cfg.NIC.IPv6, platform.HostHasGlobalIPv6)
		if !nic.IPv6 {
			m.provider.Logger().Debug("user-mode NAT: guest IPv6 off",
				zap.String("vm", cfg.Name),
				zap.Bool("configured", cfg.NIC.IPv6 != nil))
		}
	}
	if nicMode == "bridge" {
		helperPath := m.provider.Config().BridgeHelperPath
		if helperPath != "" {
			if _, statErr := os.Stat(helperPath); statErr == nil {
				// Always pass the detected helper: the managed vee-qemu bundle's
				// compiled-in default (/usr/local/libexec/qemu-bridge-helper)
				// does not exist on typical hosts.
				nic.BridgeHelper = helperPath
				if cfg.CPUs > 1 {
					nic.Queues = min(cfg.CPUs, 8)
				}
			} else {
				m.provider.Logger().Warn("qemu-bridge-helper not found, multiqueue disabled",
					zap.String("path", helperPath))
			}
		}
	}
	opts = append(opts, qemu.WithNIC(nic))

	// Disks
	for i, d := range cfg.Disks {
		// A cdrom installer whose backing ISO no longer exists must not be
		// attached: QEMU hard-fails at open() and the VM can never boot. This is
		// the last line of defence — the install-state machine strips such disks
		// once install completes — but a stale config (e.g. a manually-restored
		// vm.yaml, or a still-pending install with a deleted ISO) can slip a
		// missing cdrom through to here. Skip it with a warning rather than
		// aborting the boot of an already-installed guest.
		if d.Media == "cdrom" && d.Path != "" {
			if _, statErr := os.Stat(d.Path); os.IsNotExist(statErr) {
				m.provider.Logger().Warn("skipping cdrom disk: backing file is missing",
					zap.String("vm", cfg.Name), zap.String("path", d.Path))
				continue
			}
		}
		disk := qemu.NewDisk(m.provider, machine,
			qemu.WithCustomPath(d.Path),
			qemu.WithSize(d.Size),
			qemu.WithFormat(qemu.DiskFormat(d.Format)),
			qemu.WithInterface(qemu.DiskInterface(d.Interface)),
			qemu.WithMedia(qemu.DiskMedia(d.Media)),
			qemu.WithCache(qemu.DiskCache(d.Cache)),
			qemu.WithReadonly(d.Readonly),
			qemu.WithBackingFile(d.BackingFile),
			qemu.WithSerial(d.Serial),
			qemu.WithPassthrough(d.Passthrough),
			qemu.WithImageFile(d.ImageFile),
			qemu.WithBootIndex(d.BootIndex),
		)
		_ = i
		opts = append(opts, qemu.AddDisk(disk))
	}

	// GPU
	// Tracks whether a shared-memory backend (memory-backend-memfd,share=on)
	// has been added. Both VFIO passthrough and virtiofs use the vhost-user
	// protocol, which requires guest RAM to live in a shareable backing so the
	// helper process can map it. Passthrough adds it below; virtiofs mounts on
	// non-passthrough VMs (e.g. the windows template) must add it themselves.
	memfdAdded := false
	switch cfg.GPU.Mode {
	case GPUPassthrough:
		// VFIO PCI passthrough is a Linux kernel feature with no macOS
		// equivalent; refuse rather than emit a vfio-pci device that cannot bind.
		if !platform.SupportsVFIO() {
			return nil, nil, fmt.Errorf("GPU passthrough (gpu.mode=passthrough) is only supported on Linux hosts; "+
				"on %s use gpu.mode=virtio for accelerated virtio-gpu instead", platform.HostOS())
		}
		if cfg.GPU.PCIAddr != "" {
			pf := gpu.PreflightCheck(cfg.GPU.PCIAddr, cfg.Memory)
			fields := []zap.Field{
				zap.String("pci_addr", pf.PCIAddr),
				zap.String("driver", pf.Driver),
				zap.Int("iommu_group", pf.IOMMUGroup),
				zap.String("vfio_dev", pf.VFIODevPath),
				zap.Bool("vfio_accessible", pf.VFIOAccessible),
				zap.String("memlock_soft", gpu.FormatBytes(pf.MemlockSoftBytes)),
				zap.String("memlock_hard", gpu.FormatBytes(pf.MemlockHardBytes)),
				zap.String("memlock_required", gpu.FormatBytes(pf.MemlockRequiredBytes)),
				zap.Bool("memlock_ok", pf.MemlockOK()),
			}
			for key, err := range pf.Errors {
				fields = append(fields, zap.String("preflight_fail_"+key, err.Error()))
			}
			if pf.OK() {
				m.provider.Logger().Info("VFIO preflight passed", fields...)
			} else {
				m.provider.Logger().Warn("VFIO preflight issues detected — passthrough may fail", fields...)
			}
			for _, peer := range pf.GroupPeers {
				m.provider.Logger().Info("IOMMU group peer",
					zap.String("pci_addr", peer.Address),
					zap.String("driver", peer.Driver),
					zap.Bool("is_gpu", peer.IsGPU),
				)
			}
			// Ensure all VFIO devices are in a clean power state before handing
			// them to QEMU. An unclean previous exit can leave the GPU in D3cold,
			// which causes "error getting device from group N: No such device".
			// D3hot/suspended is handled by vfio-pci during open — warn only.
			allAddrs := append([]string{cfg.GPU.PCIAddr}, cfg.GPU.ExtraVFIOAddrs...)
			var stuck []string
			for _, addr := range allAddrs {
				ds, resetErr := gpu.EnsureReady(addr)
				switch {
				case resetErr != nil:
					m.provider.Logger().Warn("VFIO device wake/reset failed",
						zap.String("pci_addr", addr),
						zap.String("power_state", string(ds.PowerState)),
						zap.String("runtime_status", ds.RuntimeStatus),
						zap.Error(resetErr),
					)
					if ds.NeedsReset() {
						stuck = append(stuck, fmt.Sprintf("%s (%s/%s)", addr, ds.PowerState, ds.RuntimeStatus))
					}
				case ds.NeedsAttention():
					m.provider.Logger().Warn("VFIO device in D3hot/suspended — vfio-pci will attempt runtime resume",
						zap.String("pci_addr", addr),
						zap.String("power_state", string(ds.PowerState)),
						zap.String("runtime_status", ds.RuntimeStatus),
					)
				default:
					m.provider.Logger().Info("VFIO device ready",
						zap.String("pci_addr", addr),
						zap.String("power_state", string(ds.PowerState)),
						zap.String("runtime_status", ds.RuntimeStatus),
					)
				}
			}
			// QEMU asserts immediately (pci_irq_handler) when asked to attach
			// a device stuck in D3cold, so refuse to launch instead of
			// crashing into a confusing core dump. Wake requires writing
			// /sys/bus/pci/.../power/control which is root-only on most
			// kernels — installing the daemon polkit rules grants vee that
			// access. Past that, only a host cold reboot can revive a GPU
			// that lost power across an unclean exit.
			if len(stuck) > 0 {
				return nil, nil, fmt.Errorf(
					"VFIO device(s) stuck in D3cold: %s — fix with one of: "+
						"(1) sudo vee daemon install (one-time polkit setup so vee can wake the device), "+
						"(2) sudo bash -c 'echo on > /sys/bus/pci/devices/<addr>/power/control' for each address, "+
						"(3) cold reboot the host",
					strings.Join(stuck, ", "))
			}

			// Soft-reset AMD GPUs that lack FLR by cycling through the native
			// driver before handing back to vfio-pci. This is a best-effort
			// workaround for Navi31/RDNA3 and similar hardware; only the
			// primary GPU address is cycled (the audio sibling shares the same
			// reset domain and doesn't need a separate cycle).
			if cfg.GPU.RebindReset && cfg.GPU.RebindResetDriver != "" {
				m.provider.Logger().Info("performing driver rebind reset",
					zap.String("pci_addr", cfg.GPU.PCIAddr),
					zap.String("native_driver", cfg.GPU.RebindResetDriver),
				)
				if err := gpu.RebindReset(cfg.GPU.PCIAddr, cfg.GPU.RebindResetDriver); err != nil {
					m.provider.Logger().Warn("driver rebind reset failed — continuing anyway",
						zap.String("pci_addr", cfg.GPU.PCIAddr),
						zap.Error(err),
					)
				} else {
					m.provider.Logger().Info("driver rebind reset complete",
						zap.String("pci_addr", cfg.GPU.PCIAddr),
					)
				}
			}

			primary := qemu.NewVFIODevice(cfg.GPU.PCIAddr)
			if cfg.GPU.ROMBar || cfg.GPU.ROMFile != "" {
				primary.ROMBar = true
			}
			if cfg.GPU.ROMFile != "" {
				primary.ROMFile = cfg.GPU.ROMFile
			}
			opts = append(opts, qemu.WithVFIO(primary))
			// Peer devices fall into two buckets. If the peer is a sibling
			// PCI function of the primary (same domain:bus:slot — e.g. a
			// GPU's HDMI/DP audio at xx:yy.1 next to the VGA at xx:yy.0),
			// it MUST share the primary's pcie-root-port and sit at the
			// matching function number, otherwise QEMU's pci_irq_handler
			// asserts at boot. Unrelated peers each get their own port.
			nextSlot := 2
			for _, addr := range cfg.GPU.ExtraVFIOAddrs {
				if qemu.SameSlot(cfg.GPU.PCIAddr, addr) {
					fn := qemu.FunctionNumber(addr)
					sibling := qemu.NewVFIOSiblingFunction(addr, primary.BusID, fn)
					opts = append(opts, qemu.WithVFIO(sibling))
					m.provider.Logger().Info("attaching VFIO sibling function",
						zap.String("pci_addr", addr),
						zap.String("bus_id", primary.BusID),
						zap.Int("guest_function", fn),
					)
					continue
				}
				busID := fmt.Sprintf("pcie.%d", nextSlot)
				peer := qemu.NewVFIOPeerDevice(addr, busID, nextSlot)
				opts = append(opts, qemu.WithVFIO(peer))
				m.provider.Logger().Info("attaching VFIO peer device",
					zap.String("pci_addr", addr),
					zap.String("bus_id", busID),
				)
				nextSlot++
			}
		} else {
			m.provider.Logger().Warn("GPU mode is passthrough but no pci_addr configured — no VFIO device will be attached")
		}
		// Passthrough VMs need shared memory for the vhost-user protocol.
		opts = append(opts, qemu.WithMemfd(qemu.NewMemfdBackend(cfg.Memory)))
		memfdAdded = true
	case GPUVirtio:
		opts = append(opts, qemu.WithVGA("none"))
		arch := guestArch
		switch {
		case cfg.Headless || cfg.SPICE != nil || emulated:
			// The GL-capable virtio-gpu device requires a windowed display with
			// a host GL context; headless and SPICE VMs use -display none which
			// provides none. Fall back to a plain (2D) virtio-gpu adapter.
			// Cross-arch guests also take the 2D adapter: they resolve a system
			// QEMU whose build cannot be assumed to carry virglrenderer, and GL
			// forwarding buys little under TCG anyway.
			if emulated && !cfg.Headless {
				opts = append(opts, qemu.WithDisplay(windowedDisplay(cfg, qemu.DisplayArgFor(platform.HostOS(), false, "", qemu.PointerDevice(cfg.GPU.Pointer)))))
			}
			opts = append(opts, qemu.WithDevice(qemu.VirtioGPUDevice(arch, false, false, "")))
		case cfg.GPU.disableGL:
			// The GL start attempt crashed: this QEMU's windowed display
			// backend was built without OpenGL. Boot windowed with the plain
			// 2D adapter (the guest renders in software) and a fixed EDID
			// mode so the desktop comes up at a sane resolution.
			disp := qemu.DisplayArgFor(platform.HostOS(), false, "", qemu.PointerDevice(cfg.GPU.Pointer))
			if platform.IsMacOS() {
				disp += ",show-cursor=on"
			}
			opts = append(opts, qemu.WithDisplay(windowedDisplay(cfg, disp)))
			opts = append(opts, qemu.WithDevice(qemu.VirtioGPUDevice(arch, false, false, "")+",edid=on,xres=1920,yres=1080"))
		default:
			// Host- and arch-aware GL adapter + display. On macOS this is
			// virtio-gpu-gl-pci + "-display cocoa,gl=es" (ANGLE/Metal); on Linux
			// virtio-vga-gl + "-display gtk,gl=on". Hardware acceleration only
			// materializes when the resolved QEMU was built with virglrenderer.
			// The fixed EDID mode matches the 2D fallback branch above, so the
			// guest desktop comes up at the same resolution either way instead
			// of virtio-gpu's 1024x768 default.
			//
			// Refuse Venus where the bundled virglrenderer cannot run it,
			// rather than launch a guest that hangs at firmware. This also
			// catches configs that predate the create-time check.
			qemuBinary := cfg.QemuBinary
			if qemuBinary == "" {
				qemuBinary = m.provider.Config().QemuBinaryPath
			}
			if err := ValidateVenusHost(CurrentVenusHost(qemuBinary), cfg); err != nil {
				return nil, nil, fmt.Errorf("VM %q: %w. Turn Venus off with: vee config %s --gpu-venus=false (virgl OpenGL keeps working)", cfg.Name, err, cfg.Name)
			}
			dev := qemu.VirtioGPUDevice(arch, true, cfg.GPU.Venus, cfg.GPU.HostMem) + ",edid=on,xres=1920,yres=1080"
			opts = append(opts, qemu.WithDevice(dev))
			opts = append(opts, qemu.WithDisplay(windowedDisplay(cfg, qemu.DisplayArgFor(platform.HostOS(), true, qemu.GLBackend(cfg.GPU.GLBackend), qemu.PointerDevice(cfg.GPU.Pointer)))))
			if platform.IsMacOS() {
				m.provider.Logger().Info("virtio-gpu GL enabled — accelerated only with a virglrenderer-capable QEMU (vee-qemu, UTM, or a qemu-virgl tap); stock/Homebrew QEMU renders in software",
					zap.String("vm", cfg.Name),
					zap.String("device", dev))
			}
			if cfg.GPU.Venus && platform.IsMacOS() && qemu.RenderServerPath(qemuBinary) != "" {
				// Venus maps host-visible blobs into the guest at offsets the
				// guest picks with its own (4K) page size. HVF maps at the
				// host's 16K granule by default and drops anything finer, so
				// ask for a 4K IPA granule (macOS 26+). Only vee-qemu's Venus
				// bundle, recognized by its render server, has the option;
				// another QEMU would refuse to start on it.
				opts = append(opts, qemu.WithAccelOption("ipa-granule=4k"))
			}
			if cfg.GPU.Venus {
				m.provider.Logger().Warn("Venus (Vulkan-over-virtio) is experimental; desktop Vulkan compositing is unreliable — prefer virgl OpenGL for the desktop",
					zap.String("vm", cfg.Name))
			}
		}
		// The aarch64 "virt" board has no built-in input (x86 "q35" at least
		// has PS/2), so a guest with a display but no input devices renders
		// fine while dropping every click and keystroke. The USB keyboard
		// covers firmware and the boot menu, which have no virtio-input driver.
		if !cfg.Headless {
			for _, dev := range qemu.VirtioInputDevicesFor(qemu.PointerDevice(cfg.GPU.Pointer)) {
				opts = append(opts, qemu.WithDevice(dev))
			}
			for _, dev := range qemu.FirmwareKeyboardDevices() {
				opts = append(opts, qemu.WithDevice(dev))
			}
		}
	case GPUHelios:
		// WinBoat Helios: Windows WDDM driver over virtio-gpu + Venus. Unlike
		// the virtio path there is no 2D fallback — a Helios VM without its
		// device is just a Windows VM with no GPU, which is never what was
		// asked for — so emulated guests are refused outright.
		if emulated || guestArch != "x86_64" {
			return nil, nil, fmt.Errorf("GPU mode helios needs a KVM-accelerated x86_64 guest (Helios ships an x64 Windows driver only); got guest arch %s", guestArch)
		}
		if !platform.IsLinux() {
			return nil, nil, fmt.Errorf("GPU mode helios needs a Linux host (virglrenderer + Venus + egl-headless); got %s", platform.HostOS())
		}
		opts = append(opts, qemu.WithVGA("none"))
		opts = append(opts, qemu.WithDevice(qemu.HeliosGPUDevice(cfg.GPU.HostMem)))
		opts = append(opts, qemu.WithDisplay(qemu.HeliosDisplay(cfg.GPU.RenderNode)))
		vnc := cfg.GPU.VNC
		if vnc == "" {
			vnc = qemu.DefaultHeliosVNC
		}
		opts = append(opts, qemu.WithVNC(qemu.HeliosVNCArg(vnc)))
		m.provider.Logger().Warn("GPU mode helios is experimental (Helios is pre-release); the guest screen is on VNC",
			zap.String("vm", cfg.Name),
			zap.String("vnc", vnc))
	case GPUAppleGFX:
		// apple-gfx (ParavirtualizedGraphics.framework) accelerates macOS guests
		// only and needs the vmapple machine, AVPBooter firmware, and a
		// code-signed binary. The device/machine building blocks exist
		// (qemu.AppleGFXDevice / qemu.VMAppleMachineType); full template wiring
		// is pending, so refuse clearly rather than emit a half-configured VM.
		if !platform.IsMacOS() {
			return nil, nil, fmt.Errorf("GPU mode apple-gfx requires a macOS host (got %s)", platform.HostOS())
		}
		return nil, nil, fmt.Errorf("GPU mode apple-gfx is unavailable: QEMU's vmapple machine is compiled out upstream " +
			"and does not run on current macOS hosts (https://github.com/Benehiko/vee/issues/50). Run macOS guests on " +
			"the vz backend instead (vee create <name> --template macos); for Linux guests use gpu.mode=virtio")
	}

	// Explicit VGA override (e.g. "none" for passthrough VMs using virtio-gpu-pci via ExtraDevices).
	if cfg.VGA != "" {
		opts = append(opts, qemu.WithVGA(cfg.VGA))
	}

	// Headless
	if cfg.Headless {
		opts = append(opts, qemu.WithHeadless())
	}

	// SPICE
	if cfg.SPICE != nil {
		spice := qemu.NewSpice(
			qemu.WithSpicePort(cfg.SPICE.Port),
			qemu.WithSpiceDisableTicketing(cfg.SPICE.DisableTicketing),
		)
		opts = append(opts, qemu.WithSpice(spice))
	}

	// QMP control channel (unix socket on unix hosts, loopback TCP on Windows).
	qmpSock, err := controlSocketAddr(m.vmDir(cfg.Name), "qmp")
	if err != nil {
		return nil, nil, err
	}
	opts = append(opts, qemu.WithQMPSocket(qmpSock))

	// QGA control channel (guest agent), same transport rules as QMP.
	if cfg.GuestAgent {
		qgaSock, qgaErr := controlSocketAddr(m.vmDir(cfg.Name), "qga")
		if qgaErr != nil {
			return nil, nil, qgaErr
		}
		opts = append(opts, qemu.WithQGASocket(qgaSock))
	}

	clipboardBinary := cfg.QemuBinary
	if clipboardBinary == "" {
		clipboardBinary = m.provider.Config().QemuBinaryPath
	}
	if !emulated {
		opts = append(opts, m.clipboardOptions(ctx, cfg, clipboardBinary)...)
	}

	// Extra devices (e.g. virtio-serial-pci for guest agent)
	for _, dev := range cfg.ExtraDevices {
		opts = append(opts, qemu.WithDevice(dev))
	}
	// Install-only devices; Start strips them from the config once the
	// install is ready, so their presence here means the install is pending.
	for _, dev := range cfg.InstallDevices {
		opts = append(opts, qemu.WithDevice(dev))
	}

	// Virtiofsd mounts — ensure the binary exists before starting any daemon.
	// virtiofsd is Linux only; on other hosts skip mounts with a warning rather
	// than emitting a vhost-user-fs device that cannot be backed.
	var virtiofsdPIDs []int
	virtiofsMounts := cfg.VirtiofsMounts
	if len(virtiofsMounts) > 0 && !platform.SupportsVirtiofsd() {
		m.provider.Logger().Warn("virtiofs shares are unsupported on this host (virtiofsd is Linux only) — skipping",
			zap.String("vm", cfg.Name),
			zap.Int("mounts", len(virtiofsMounts)),
			zap.String("host_os", platform.HostOS()))
		virtiofsMounts = nil
	}
	if len(virtiofsMounts) > 0 {
		// virtiofs uses vhost-user, which needs guest RAM in a shareable
		// backing. Passthrough already added the memfd backend; add it here for
		// non-passthrough VMs (e.g. the windows template) so the share works.
		if !memfdAdded {
			opts = append(opts, qemu.WithMemfd(qemu.NewMemfdBackend(cfg.Memory)))
		}
		home, homeErr := os.UserHomeDir()
		if homeErr == nil {
			//nolint:contextcheck // EnsureVirtiofsd lives in internal/virtiofsdinstall and takes no ctx; adding one is out of scope for this package
			path, ensureErr := virtiofsdinstall.EnsureVirtiofsd(home)
			if ensureErr != nil && errors.Is(ensureErr, virtiofsdinstall.ErrNoContainerRuntime) {
				// No host container runtime — fall back to compiling inside a
				// throwaway VM.
				path, ensureErr = m.buildVirtiofsdInVM(ctx, home)
			}
			if ensureErr == nil {
				m.provider.Config().VirtiofsdPath = path
			} else {
				m.provider.Logger().Warn("virtiofsd not available", zap.Error(ensureErr))
			}
		}
	}
	for _, mount := range virtiofsMounts {
		sockPath := mount.SocketPath
		if sockPath == "" {
			sockPath = filepath.Join(m.vmDir(cfg.Name), mount.Tag+".sock")
		}

		vd := virtiofs.NewVirtiofsd(m.provider,
			virtiofs.WithVirtiofsdSocketPath(sockPath),
			virtiofs.WithVirtiofsdSharedDir(mount.SharedDir),
			virtiofs.WithReadonly(mount.Readonly),
		)
		pid, err := vd.StartDetached(ctx)
		if err != nil {
			m.provider.Logger().Warn("failed to start virtiofsd",
				zap.String("tag", mount.Tag),
				zap.Error(err))
		} else {
			virtiofsdPIDs = append(virtiofsdPIDs, pid)
			// Wait for virtiofsd to create its socket before QEMU starts.
			deadline := time.Now().Add(5 * time.Second)
			for time.Now().Before(deadline) {
				if _, statErr := os.Stat(sockPath); statErr == nil {
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
		}
		opts = append(opts, qemu.WithVirtiofsd(sockPath, mount.Tag))
	}

	// TPM — start swtpm daemon before QEMU. swtpm wiring is Linux-only in vee;
	// on other hosts warn and continue without a TPM rather than aborting.
	if cfg.TPM != nil && cfg.TPM.Enabled && !platform.SupportsSwTPM() {
		m.provider.Logger().Warn("software TPM (swtpm) is unsupported on this host — continuing without a TPM",
			zap.String("vm", cfg.Name),
			zap.String("host_os", platform.HostOS()))
	} else if cfg.TPM != nil && cfg.TPM.Enabled {
		tpmDir := filepath.Join(m.vmDir(cfg.Name), "tpm")
		tpmSock := filepath.Join(m.vmDir(cfg.Name), "tpm.sock")
		if err := startSwtpm(tpmDir, tpmSock); err != nil {
			return nil, nil, fmt.Errorf("swtpm: %w", err)
		}
		opts = append(opts, qemu.WithTPM(qemu.NewTPM(tpmSock)))
	}

	// VSock — add vhost-vsock-pci device when SSH sharing or vsock is
	// enabled. vhost is Linux-only; on other hosts SSH sharing relies on
	// user-mode port forwarding.
	if wantVsock := cfg.SSHShare || cfg.Vsock; wantVsock && !platform.SupportsVsock() {
		m.provider.Logger().Warn("vsock (vhost-vsock-pci) is unsupported on this host — SSH share falls back to user-mode port forwarding",
			zap.String("vm", cfg.Name),
			zap.String("host_os", platform.HostOS()))
	} else if wantVsock {
		cid := cfg.VsockCID
		if cid == 0 {
			cid = deterministicCID(cfg.Name)
		}
		opts = append(opts, qemu.WithVSock(qemu.NewVSockDevice(cid)))
	}

	// CPU pinning — applied post-launch via taskset on vCPU threads.
	if len(cfg.CPUPinning) > 0 {
		opts = append(opts, qemu.WithCPUPinning(cfg.CPUPinning))
	}

	// Sound card played through the host audio API.
	if cfg.Audio {
		opts = append(opts, qemu.WithAudio(&qemu.Audio{
			Backend: qemu.DefaultAudioBackend(platform.HostOS()),
			Windows: cfg.WindowsGuest(),
		}))
	}

	// RTC
	if cfg.RTC != "" {
		opts = append(opts, qemu.WithRTC(cfg.RTC))
	}

	// Force disk-first boot order for installed VMs so UEFI doesn't waste
	// time on PXE before finding the GRUB EFI entry on the disk.
	state, stateErr := m.loadState(cfg.Name)
	if stateErr == nil && state.InstallState == InstallStateReady {
		opts = append(opts, qemu.WithBootOrder("c"))
	}

	built, err := machine.BuildMachine(opts...)
	if err != nil {
		return nil, nil, err
	}

	return built, virtiofsdPIDs, nil
}

// startSwtpm launches a swtpm daemon for the given VM TPM state directory.
// swtpm must be installed on the host.
func startSwtpm(stateDir, socketPath string) error {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	// swtpm socket --tpmstate dir=<dir> --ctrl type=unixio,path=<sock> --tpm2 --daemon
	cmd := newSwtpmCmd(stateDir, socketPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s", err, out)
	}
	// Give swtpm a moment to create the socket.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(socketPath); err == nil {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("swtpm socket not created at %s", socketPath)
}

func newSwtpmCmd(stateDir, socketPath string) *exec.Cmd {
	//nolint:gosec,noctx // swtpm is a fixed binary; args are vee-controlled VM paths; cmd is returned for the caller to run, so no ctx is threaded here
	return exec.Command("swtpm", "socket",
		"--tpmstate", "dir="+stateDir,
		"--ctrl", "type=unixio,path="+socketPath,
		"--tpm2",
		"--daemon",
	)
}

// deterministicCID returns a stable guest CID (>= 3) derived from the VM name.
// CIDs 0-2 are reserved: hypervisor, local, host.
func deterministicCID(name string) uint32 {
	h := sha1.Sum([]byte(name)) //nolint:gosec // non-cryptographic: stable CID derivation from VM name
	cid := uint32(h[0])<<24 | uint32(h[1])<<16 | uint32(h[2])<<8 | uint32(h[3])
	if cid < 3 {
		cid += 3
	}
	return cid
}

// availablePort returns preferred if it is free, otherwise scans [min, max] for
// the first free port. Falls back to preferred if none found (QEMU will error).
func availablePort(preferred, min, max int) int {
	if isPortFree(preferred) {
		return preferred
	}
	for p := min; p <= max; p++ {
		if p != preferred && isPortFree(p) {
			return p
		}
	}
	return preferred
}

func isPortFree(port int) bool {
	//nolint:noctx // local port-availability probe; no ctx available and adding one requires an API change across callers
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return false
	}
	_ = ln.Close()
	return true
}

func isAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	return processAlive(pid)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src) //nolint:gosec // src is a vee-controlled VM file path, not untrusted input
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.Create(dst) //nolint:gosec // dst is a vee-controlled VM file path, not untrusted input
	if err != nil {
		return err
	}
	defer func() { _ = out.Close() }()
	_, err = io.Copy(out, in)
	return err
}

// RunHealthCheck runs /usr/local/bin/vee-check inside the VM, parses its JSON
// output, and persists the results into VMState. The VM must be running.
func (m *Manager) RunHealthCheck(ctx context.Context, name string) ([]HealthCheck, error) {
	cfg, err := m.loadConfig(name)
	if err != nil {
		return nil, err
	}
	state, err := m.loadState(name)
	if err != nil {
		return nil, err
	}
	if !state.Running {
		return nil, fmt.Errorf("VM %q is not running", name)
	}

	out, err := m.runCheckScript(ctx, cfg, state)
	if err != nil {
		return nil, fmt.Errorf("run vee-check: %w", err)
	}

	var result struct {
		Checks []HealthCheck `json:"checks"`
	}
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		return nil, fmt.Errorf("parse vee-check output: %w\noutput: %s", err, out)
	}

	now := time.Now()
	state.PostInstallChecks = result.Checks
	state.PostInstallCheckedAt = &now
	if saveErr := m.saveState(name, state); saveErr != nil {
		return nil, fmt.Errorf("persist health checks: %w", saveErr)
	}
	return result.Checks, nil
}

// runCheckScript executes /usr/local/bin/vee-check in the VM and returns stdout.
// Prefers QGA (works without network routing); falls back to SSH port.
func (m *Manager) runCheckScript(ctx context.Context, cfg *VMConfig, state *VMState) (string, error) {
	out, stderr, exitCode, err := m.execGuestShell(ctx, cfg, state, "/usr/local/bin/vee-check")
	if err != nil {
		return "", err
	}
	if exitCode != 0 {
		detail := strings.TrimSpace(stderr)
		if detail == "" {
			detail = strings.TrimSpace(out)
		}
		return "", fmt.Errorf("/usr/local/bin/vee-check exited %d: %s", exitCode, detail)
	}
	return strings.TrimSpace(out), nil
}

// execGuestShell runs a shell command line inside the guest, preferring QGA
// (works without network routing) and falling back to the SSH port. Under QGA
// the script runs via /bin/sh -c; over SSH the remote login shell interprets
// it, which is equivalent for POSIX command lines. A nonzero guest exit is
// not an error — callers inspect exitCode; err reports transport failures.
func (m *Manager) execGuestShell(ctx context.Context, cfg *VMConfig, state *VMState, script string) (stdout, stderr string, exitCode int, err error) {
	if state.QGASocket != "" {
		client, cerr := qemu.NewQGAClient(ctx, state.QGASocket, 10*time.Second)
		if cerr != nil {
			return "", "", 0, fmt.Errorf("connect QGA socket %s: %w", state.QGASocket, cerr)
		}
		defer func() { _ = client.Close() }()
		out, errOut, code, runErr := client.RunCommand("/bin/sh", []string{"-c", script})
		if runErr != nil {
			return "", "", 0, fmt.Errorf("QGA exec %q: %w", script, runErr)
		}
		return out, errOut, code, nil
	}
	if state.SSHPort > 0 {
		home, _ := os.UserHomeDir()
		identity := home + "/.vee/ssh/id_ed25519"
		user := cfg.SSHUsername()
		if user == "" {
			user = "root"
		}
		args := []string{
			"-i", identity,
			"-o", "StrictHostKeyChecking=no",
			"-o", "UserKnownHostsFile=/dev/null",
			"-o", "ConnectTimeout=5",
			"-o", "LogLevel=ERROR",
			"-p", fmt.Sprintf("%d", state.SSHPort),
			fmt.Sprintf("%s@127.0.0.1", user),
			script,
		}
		out, execErr := exec.CommandContext(ctx, "ssh", args...).Output() //nolint:gosec // ssh binary is fixed; args are vee-controlled identity/port/user for the managed VM
		if execErr != nil {
			var ee *exec.ExitError
			// 255 is ssh's own exit code for connection/auth failures; any
			// other nonzero code came from the remote command itself.
			if errors.As(execErr, &ee) && ee.ExitCode() != 255 {
				return string(out), string(ee.Stderr), ee.ExitCode(), nil
			}
			return "", "", 0, fmt.Errorf("ssh exec: %w", execErr)
		}
		return string(out), "", 0, nil
	}
	return "", "", 0, fmt.Errorf("no QGA socket or SSH port available for guest exec")
}
