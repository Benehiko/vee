package qemu

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"go.uber.org/zap"

	"github.com/Benehiko/vee/internal/platform"
	"github.com/Benehiko/vee/internal/utils"
	"github.com/Benehiko/vee/provider"
)

// Accelerator selects the QEMU acceleration backend emitted as -accel.
type Accelerator string

const (
	// AccelKVM is the Linux Kernel-based Virtual Machine accelerator.
	AccelKVM Accelerator = "kvm"
	// AccelHVF is the macOS Hypervisor.framework accelerator.
	AccelHVF Accelerator = "hvf"
	// AccelWHPX is the Windows Hypervisor Platform accelerator.
	AccelWHPX Accelerator = "whpx"
	// AccelTCG is the pure-software Tiny Code Generator (no hardware accel).
	AccelTCG Accelerator = "tcg"
)

type VGA string

const (
	VGACirrus VGA = "cirrus"
	VGAStd    VGA = "std"
	VGAVMWare VGA = "vmware"
	VGAQXL    VGA = "qxl"
	VGATCX    VGA = "tcx"
	VGACG3    VGA = "cg3"
	VGAVirtio VGA = "virtio"
	VGANone   VGA = "none"
)

type BaseMachine struct {
	provider     provider.Provider
	basePath     string
	name         string
	architecture string
	binaryPath   string
	gameMode     bool
	accelerator  Accelerator
	accelOpts    []string // extra -accel suboptions, e.g. "ipa-granule=4k"
	cpu          *CPU
	machineType  string
	memory       string
	vga          string
	display      string
	vnc          string
	extraEnv     []string
	headless     bool
	extraDevices []string
	disks        []*Disk
	virtiofsd    []*Virtiofsd
	spice        *Spice
	audio        *Audio
	nics         []*NIC
	uefi         *UEFI
	qmpSocket    string
	qgaSocket    string
	clipboard    bool // share the host clipboard through qemu-vdagent
	memfd        *MemfdBackend
	vfioDevices  []*VFIODevice
	tpm          *TPM
	vsock        *VSockDevice
	cpuPinning   []int    // host CPU indices; empty = no pinning
	rtc          string   // e.g. "base=localtime,clock=host"
	bootOrder    string   // e.g. "c" for disk-first; empty = firmware default
	globals      []string // extra -global args, e.g. "driver=cfi.pflash01,property=secure,value=on"
	nested       bool     // expose EL2 to aarch64 guests (-machine virt,virtualization=on)
	vmportOff    bool     // -machine ...,vmport=off: no VMware backdoor, so no vmmouse (x86 only)
}

var (
	_ Builder = &BaseMachine{}
	_ Machine = &BaseMachine{}
)

type QemuOptions func(*BaseMachine)

func WithName(name string) QemuOptions {
	return func(q *BaseMachine) {
		q.name = name
	}
}

// WithMachineType overrides the -machine type string (e.g. "q35,smm=on").
// Empty leaves the provider default in place.
func WithMachineType(machineType string) QemuOptions {
	return func(q *BaseMachine) {
		if machineType != "" {
			q.machineType = machineType
		}
	}
}

// WithGlobal appends a -global argument (the value after "-global"), e.g.
// "driver=cfi.pflash01,property=secure,value=on" to arm SMM-based Secure Boot.
func WithGlobal(global string) QemuOptions {
	return func(q *BaseMachine) {
		q.globals = append(q.globals, global)
	}
}

func WithVirtiofsd(socketPath, tag string) QemuOptions {
	return func(q *BaseMachine) {
		q.virtiofsd = append(q.virtiofsd, &Virtiofsd{
			SocketPath: socketPath,
			Tag:        tag,
			Chardev:    "virtiofs-" + tag,
			Device:     "vhost-user-fs-pci",
		})
	}
}

func WithVGA(vga string) QemuOptions {
	return func(q *BaseMachine) {
		q.vga = vga
	}
}

func AddDisk(disk *Disk) QemuOptions {
	return func(q *BaseMachine) {
		q.disks = append(q.disks, disk)
	}
}

func WithMemory(memory string) QemuOptions {
	return func(q *BaseMachine) {
		q.memory = memory
	}
}

func WithCPU(cpu *CPU) QemuOptions {
	return func(q *BaseMachine) {
		q.cpu = cpu
	}
}

// WithAccelerator overrides the acceleration backend (e.g. AccelHVF on macOS,
// AccelKVM on Linux). Empty leaves the host-derived default chosen in
// NewEmptyMachine.
func WithAccelerator(accel Accelerator) QemuOptions {
	return func(q *BaseMachine) {
		q.accelerator = accel
	}
}

// WithAccelOption appends a suboption to -accel (e.g. "ipa-granule=4k" gives
// -accel hvf,ipa-granule=4k). It applies to whichever accelerator the
// machine ends up with.
func WithAccelOption(opt string) QemuOptions {
	return func(q *BaseMachine) {
		q.accelOpts = append(q.accelOpts, opt)
	}
}

// WithArchitecture overrides the guest architecture (e.g. "aarch64", "x86_64").
func WithArchitecture(arch string) QemuOptions {
	return func(q *BaseMachine) {
		q.architecture = arch
	}
}

// WithBinary overrides the qemu-system binary for this machine. Empty keeps
// the provider-configured default (the host-native vee-managed QEMU); a
// cross-arch (TCG-emulated) guest points here at the matching qemu-system
// binary for its architecture.
func WithBinary(path string) QemuOptions {
	return func(q *BaseMachine) {
		q.binaryPath = path
	}
}

// WithGameMode runs QEMU from an app bundle that macOS treats as a game, so
// macOS turns on Game Mode while the VM window is in full screen. Only macOS
// hosts support it.
func WithGameMode(on bool) QemuOptions {
	return func(q *BaseMachine) {
		q.gameMode = on
	}
}

// WithNested exposes hardware virtualization (EL2) to the guest so it can run
// its own hypervisor — KVM, and with it Docker Desktop for Linux, KubeVirt,
// Firecracker. Only the aarch64 "virt" board takes the resulting
// virtualization=on machine property; other architectures ignore this option.
func WithNested(nested bool) QemuOptions {
	return func(q *BaseMachine) {
		q.nested = nested
	}
}

// WithVMPortOff disables the VMware backdoor port on x86 boards
// (-machine ...,vmport=off). QEMU's pc/q35 boards expose it by default, and
// the Linux psmouse driver probes it and binds VMware's vmmouse to the PS/2
// port; QEMU's vmmouse is an absolute pointer and, once the guest driver
// activates it, becomes QEMU's current mouse. Host motion then arrives in the
// guest as absolute coordinates again, which defeats a relative virtio-mouse.
// Ignored off x86 and when the machine type already pins a vmport= value.
func WithVMPortOff(off bool) QemuOptions {
	return func(q *BaseMachine) {
		q.vmportOff = off
	}
}

func WithNIC(nic *NIC) QemuOptions {
	return func(q *BaseMachine) {
		q.nics = append(q.nics, nic)
	}
}

func WithUEFI(uefi *UEFI) QemuOptions {
	return func(q *BaseMachine) {
		q.uefi = uefi
	}
}

func WithQMPSocket(path string) QemuOptions {
	return func(q *BaseMachine) {
		q.qmpSocket = path
	}
}

func WithQGASocket(path string) QemuOptions {
	return func(q *BaseMachine) {
		q.qgaSocket = path
	}
}

func WithMemfd(memfd *MemfdBackend) QemuOptions {
	return func(q *BaseMachine) {
		q.memfd = memfd
	}
}

func WithSpice(spice *Spice) QemuOptions {
	return func(q *BaseMachine) {
		q.spice = spice
	}
}

func WithVFIO(dev *VFIODevice) QemuOptions {
	return func(q *BaseMachine) {
		q.vfioDevices = append(q.vfioDevices, dev)
	}
}

// WithDevice appends a raw -device argument (e.g. "virtio-vga-gl").
func WithDevice(device string) QemuOptions {
	return func(q *BaseMachine) {
		q.extraDevices = append(q.extraDevices, device)
	}
}

// WithDisplay sets the -display argument (e.g. "gtk,gl=on").
func WithDisplay(display string) QemuOptions {
	return func(q *BaseMachine) {
		q.display = display
	}
}

// WithEnv adds KEY=VALUE entries to QEMU's process environment. They are
// appended after vee's own (inherited environment plus the Linux
// LD_LIBRARY_PATH augmentation), and for a duplicate key the last entry wins,
// so these override — e.g. LD_LIBRARY_PATH / RENDER_SERVER_EXEC_PATH pointing
// a forked QEMU at its paired virglrenderer build.
func WithEnv(env []string) QemuOptions {
	return func(q *BaseMachine) {
		q.extraEnv = append(q.extraEnv, env...)
	}
}

// processEnv returns the QEMU process environment: nil (inherit) unless the
// host or WithEnv needs changes, with WithEnv entries last so they win.
func (q *BaseMachine) processEnv(binary string) []string {
	env := qemuEnv(binary)
	if len(q.extraEnv) == 0 {
		return env
	}
	if env == nil {
		env = os.Environ()
	}
	return append(env, q.extraEnv...)
}

// WithVNC adds a -vnc server at addr (e.g. "127.0.0.1:0" = TCP 5900). It is
// independent of -display, so it pairs with egl-headless for GL guests that
// have no host window.
func WithVNC(addr string) QemuOptions {
	return func(q *BaseMachine) {
		q.vnc = addr
	}
}

// WithBootOrder sets the QEMU -boot order (e.g. "c" for disk-first).
func WithBootOrder(order string) QemuOptions {
	return func(q *BaseMachine) {
		q.bootOrder = order
	}
}

// WithHeadless disables all graphical output (-display none -nographic).
func WithHeadless() QemuOptions {
	return func(q *BaseMachine) {
		q.headless = true
	}
}

func WithTPM(tpm *TPM) QemuOptions {
	return func(q *BaseMachine) {
		q.tpm = tpm
	}
}

func WithVSock(dev *VSockDevice) QemuOptions {
	return func(q *BaseMachine) {
		q.vsock = dev
	}
}

// WithCPUPinning sets the host CPU indices that vCPU threads will be pinned to
// after QEMU starts. Empty slice disables pinning.
func WithCPUPinning(cpus []int) QemuOptions {
	return func(q *BaseMachine) {
		q.cpuPinning = cpus
	}
}

// WithRTC sets the -rtc argument (e.g. "base=localtime,clock=host").
// Use for Windows/gaming VMs that need the RTC to match local wall-clock time.
func WithRTC(rtc string) QemuOptions {
	return func(q *BaseMachine) {
		q.rtc = rtc
	}
}

func NewEmptyMachine(provider provider.Provider) (*BaseMachine, error) {
	return &BaseMachine{
		provider:     provider,
		basePath:     provider.Config().StoragePath,
		name:         utils.GeneratePetname(),
		memory:       provider.Config().DefaultMemory,
		machineType:  provider.Config().DefaultMachineType,
		architecture: platform.DefaultGuestArch(),
		accelerator:  Accelerator(platform.DefaultAccelerator()),
		cpu:          NewCPU(provider),
	}, nil
}

func (q *BaseMachine) BuildMachine(opts ...QemuOptions) (*BaseMachine, error) {
	for _, opt := range opts {
		opt(q)
	}
	if err := q.Validate(); err != nil {
		return nil, err
	}
	return q, nil
}

func (q *BaseMachine) Validate() error {
	if len(q.disks) == 0 {
		return ErrNoDisks
	}
	return nil
}

// effectiveMachineType augments the base machine type with arch-specific
// options. The aarch64 "virt" board requires an explicit GIC version; under HVF
// on Apple Silicon that is GICv3, and gic-version=max resolves to the host's
// version. The option is only added when not already present so explicit
// machine-type configuration is respected.
func (q *BaseMachine) effectiveMachineType() string {
	mt := q.machineType
	if q.vmportOff && (strings.HasPrefix(mt, "q35") || strings.HasPrefix(mt, "pc")) &&
		!strings.Contains(mt, "vmport=") {
		mt += ",vmport=off"
	}
	if (q.architecture == "aarch64" || q.architecture == "arm64") &&
		strings.HasPrefix(mt, "virt") && !strings.Contains(mt, "gic-version") {
		mt += ",gic-version=max"
	}
	// Nested virtualization: virtualization=on makes the virt board expose EL2
	// so the guest can host its own VMs. Whether the host can honour it is the
	// accelerator's call at startup (HVF needs an M3-or-later Mac on macOS 15+;
	// KVM needs an ARM nested-virt kernel), so QEMU stays the authority and its
	// error reaches the user verbatim. Skipped when the machine type already
	// pins a virtualization= value, so explicit configuration wins.
	if q.nested && (q.architecture == "aarch64" || q.architecture == "arm64") &&
		strings.HasPrefix(mt, "virt") && !strings.Contains(mt, "virtualization=") {
		mt += ",virtualization=on"
	}
	// QEMU's HVF nested-virt path (11.1+) only works with Apple's in-kernel
	// vGIC: the merged series ships no EL2 timer emulation for the
	// userspace-GIC fallback, so EL2 with the default userspace GIC is refused
	// at start. Pair the nested request with kernel-irqchip=on under HVF,
	// unless the user pinned their own kernel-irqchip value.
	if q.nested && q.accelerator == AccelHVF &&
		strings.HasPrefix(mt, "virt") && !strings.Contains(mt, "kernel-irqchip") {
		mt += ",kernel-irqchip=on"
	}
	// WHPX's in-hypervisor APIC emulation is buggy in current QEMU/WHPX builds:
	// setting the virtual interrupt-controller state can fail with c0350005
	// (WHvSetVirtualProcessorInterruptControllerState … failed), killing the VM
	// at boot — notably when the WHPX guest is itself nested under another
	// hypervisor. Falling back to QEMU's userspace irqchip avoids that path.
	if q.accelerator == AccelWHPX && !strings.Contains(mt, "kernel-irqchip") {
		mt += ",kernel-irqchip=off"
	}
	return mt
}

func (q *BaseMachine) Args() []string {
	var args []string
	args = append(args, "-machine", q.effectiveMachineType())
	for _, g := range q.globals {
		args = append(args, "-global", g)
	}
	if q.accelerator != "" {
		args = append(args, "-accel", strings.Join(append([]string{string(q.accelerator)}, q.accelOpts...), ","))
	}
	args = append(args, "-m", q.memory)

	if q.memfd != nil {
		args = append(args, q.memfd.Args()...)
	}

	args = append(args, q.cpu.Args()...)

	if q.uefi != nil {
		args = append(args, q.uefi.Args()...)
	}

	// Emit AHCI controller once if any disk uses InterfaceAHCI.
	for _, disk := range q.disks {
		if disk.Interface == InterfaceAHCI {
			args = append(args, "-device", "ahci,id=ahci0")
			break
		}
	}
	// Emit a dedicated xhci controller once if any disk rides USB. QEMU
	// resolves a device's bus at creation time in command-line order, and
	// disks are emitted before extraDevices — an extraDevices controller
	// (e.g. the Windows template's input xhci) comes too late, failing with
	// "No usb-bus bus found for device usb-storage". The usb-storage devices
	// pin bus= to this controller so they never race another one.
	for _, disk := range q.disks {
		if disk.Interface == InterfaceUSB {
			args = append(args, "-device", "qemu-xhci,id="+usbDiskControllerID)
			break
		}
	}
	for i, disk := range q.disks {
		disk.diskIndex = i
		args = append(args, disk.Args()...)
	}

	if q.vga != "" {
		args = append(args, "-vga", string(q.vga))
	}

	for _, nic := range q.nics {
		args = append(args, nic.Args()...)
	}

	for _, vfs := range q.virtiofsd {
		args = append(args, vfs.Args()...)
	}

	if q.spice != nil {
		args = append(args, q.spice.Args()...)
	}

	if q.audio != nil {
		args = append(args, q.audio.Args()...)
	}

	for _, vfio := range q.vfioDevices {
		args = append(args, vfio.Args()...)
	}

	if q.tpm != nil {
		args = append(args, q.tpm.Args()...)
	}

	if q.vsock != nil {
		args = append(args, q.vsock.Args()...)
	}

	for _, dev := range q.extraDevices {
		args = append(args, "-device", dev)
	}

	if q.headless {
		// Use -display none only. -nographic would re-route the serial port
		// to stdio, fighting our explicit -serial chardev:serial0 below.
		args = append(args, "-display", "none")
	} else if q.display != "" {
		args = append(args, "-display", q.display)
	}
	if q.vnc != "" {
		args = append(args, "-vnc", q.vnc)
	}

	if q.rtc != "" {
		args = append(args, "-rtc", q.rtc)
	}

	// Nested under HVF needs the boot-menu workaround from the upstream HVF
	// nested series: edk2 waits on the EL2 virtual timer, whose interrupt
	// Hypervisor.framework never delivers when the VM runs at EL2 (Apple
	// FB21649319), so the firmware hangs forever before the bootloader.
	// menu=on,splash-time=0 skips that wait; Linux itself is unaffected once
	// booted. Verified against the qemu-11.1.0-rc2 bundle on an M4 Max.
	nestedHVFBoot := q.nested && q.accelerator == AccelHVF
	switch {
	case q.bootOrder != "" && nestedHVFBoot:
		args = append(args, "-boot", fmt.Sprintf("order=%s,menu=on,splash-time=0", q.bootOrder))
	case q.bootOrder != "":
		args = append(args, "-boot", fmt.Sprintf("order=%s,menu=off", q.bootOrder))
	case nestedHVFBoot:
		args = append(args, "-boot", "menu=on,splash-time=0")
	}

	if q.qmpSocket != "" {
		args = append(args, "-qmp", qmpArg(q.qmpSocket))
	}

	// Capture the guest serial console (firmware POST, bootloader, kernel,
	// systemd, cloud-init) to a file so the boot phase watcher can tail it
	// and so users have a recoverable log even when the VM is wedged.
	serialLog := filepath.Join(q.AbsolutePath(), "serial.log")
	args = append(args, "-chardev", fmt.Sprintf("file,id=serial0,path=%s,signal=off", serialLog))
	args = append(args, "-serial", "chardev:serial0")

	return append(args, q.controlArgs()...)
}

// controlArgs returns the virtio-serial channels to the guest: the guest agent
// and the shared clipboard.
func (q *BaseMachine) controlArgs() []string {
	var args []string
	if q.qgaSocket != "" {
		args = append(args, "-device", "virtio-serial-pci,id=virtio-serial0")
		args = append(args, "-chardev", qgaChardevArg(q.qgaSocket))
		args = append(args, "-device", "virtserialport,chardev=qga0,name=org.qemu.guest_agent.0")
	}
	if q.clipboard {
		args = append(args, clipboardArgs()...)
	}
	return args
}

// SerialLogPath returns the absolute path to this machine's captured serial
// console log. The file is created by QEMU on start.
func (q *BaseMachine) SerialLogPath() string {
	return filepath.Join(q.AbsolutePath(), "serial.log")
}

// StartResult holds the outcome of a detached VM start.
type StartResult struct {
	PID       int
	QMPSocket string
	QGASocket string
}

// Start runs QEMU in the foreground (blocks until the VM exits).
func (q *BaseMachine) Start(ctx context.Context) (*StartResult, error) {
	return q.start(ctx, false)
}

// StartDetached launches QEMU as a detached process (survives terminal close).
// It polls the QMP socket to confirm QEMU is alive before returning.
func (q *BaseMachine) StartDetached(ctx context.Context) (*StartResult, error) {
	return q.start(ctx, true)
}

func (q *BaseMachine) start(ctx context.Context, detach bool) (*StartResult, error) {
	for _, disk := range q.disks {
		if err := disk.Create(ctx); err != nil {
			return nil, err
		}
	}

	binary := q.binaryPath
	if binary == "" {
		binary = q.provider.Config().QemuBinaryPath
	}
	if q.gameMode {
		b, err := gameModeBinary(binary)
		if err != nil {
			return nil, fmt.Errorf("game mode: %w", err)
		}
		binary = b
	}
	args := q.Args()
	q.provider.Logger().Info("starting QEMU",
		zap.String("machine", q.name),
		zap.String("binary", binary),
		zap.Strings("args", args))

	// A detached VM must outlive the CLI that started it, so it is spawned with
	// a context that is never cancelled. exec.CommandContext kills the child
	// when its context is cancelled, and vee's root command cancels its signal
	// context as soon as the command returns — which would SIGKILL the VM the
	// instant `vee start` exits. A foreground run keeps the real context: there,
	// cancelling the command should stop the VM.
	spawnCtx := ctx
	if detach {
		spawnCtx = context.WithoutCancel(ctx)
	}
	//nolint:gosec // binary/args are the operator-configured QEMU command for this VM manager, not user shell input.
	cmd := exec.CommandContext(spawnCtx, binary, args...)
	cmd.Env = q.processEnv(binary)

	if detach {
		setDetachAttrs(cmd)
		// Redirect output to a log file so it is not lost.
		logPath := filepath.Join(q.AbsolutePath(), "qemu.log")
		if err := os.MkdirAll(q.AbsolutePath(), 0o750); err != nil {
			return nil, err
		}
		if err := rotateLog(logPath, MaxOldLog); err != nil {
			return nil, fmt.Errorf("rotate %s: %w", logPath, err)
		}
		//nolint:gosec // logPath is derived from the VM's own storage dir (AbsolutePath()/qemu.log), not user input.
		logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return nil, err
		}
		bootBanner := fmt.Sprintf("\n=== boot on %s ===\n", time.Now().Format(time.RFC3339))
		if _, err := fmt.Fprint(logFile, bootBanner); err != nil {
			_ = logFile.Close()
			return nil, err
		}
		cmd.Stdout = logFile
		cmd.Stderr = logFile
		if err := cmd.Start(); err != nil {
			_ = logFile.Close()
			return nil, err
		}
		if err := q.applyVFIOLimits(cmd.Process.Pid); err != nil {
			_ = cmd.Process.Kill()
			_ = logFile.Close()
			return nil, err
		}
		go q.applyCPUPinning(cmd.Process.Pid)
		// logFile fd is inherited by the detached child; close the parent's copy.
		// The child keeps it open until it exits.
		go func() {
			_ = cmd.Wait()
			_ = logFile.Close()
		}()

		pid := cmd.Process.Pid

		// If a QMP socket was configured, wait for the control endpoint to
		// become reachable (a socket file on unix; a bound loopback TCP port on
		// Windows — see control_unix.go / control_windows.go).
		if q.qmpSocket != "" {
			deadline := time.Now().Add(10 * time.Second)
			for time.Now().Before(deadline) {
				if controlReady(q.qmpSocket) || !checkAlive(pid) {
					break
				}
				time.Sleep(200 * time.Millisecond)
			}
			if !controlReady(q.qmpSocket) {
				q.provider.Logger().Warn("QMP socket did not appear — QEMU may have crashed; check qemu.log",
					zap.String("machine", q.name),
					zap.String("qmp_socket", q.qmpSocket),
					zap.Bool("process_alive", checkAlive(pid)),
				)
			} else {
				q.provider.Logger().Info("QEMU started",
					zap.String("machine", q.name),
					zap.Int("pid", pid),
					zap.String("qmp_socket", q.qmpSocket),
					zap.Bool("process_alive", checkAlive(pid)),
				)
			}
		} else {
			// No QMP socket — brief pause then check liveness.
			time.Sleep(500 * time.Millisecond)
			alive := checkAlive(pid)
			if !alive {
				q.provider.Logger().Warn("QEMU process exited immediately after start — check qemu.log",
					zap.String("machine", q.name),
					zap.Int("pid", pid),
				)
			} else {
				q.provider.Logger().Info("QEMU started",
					zap.String("machine", q.name),
					zap.Int("pid", pid),
				)
			}
		}

		return &StartResult{PID: pid, QMPSocket: q.qmpSocket, QGASocket: q.qgaSocket}, nil
	}

	// Foreground mode: pipe output through the logger.
	reader, writer := io.Pipe()
	cmd.Stdout = writer
	cmd.Stderr = writer
	defer func() { _ = writer.Close() }()

	go func() {
		scanner := bufio.NewScanner(reader)
		for scanner.Scan() {
			q.provider.Logger().Info(scanner.Text(), zap.String("machine", q.name))
		}
	}()

	if err := cmd.Start(); err != nil {
		return nil, err
	}
	if err := q.applyVFIOLimits(cmd.Process.Pid); err != nil {
		_ = cmd.Process.Kill()
		return nil, err
	}
	go q.applyCPUPinning(cmd.Process.Pid)
	pid := cmd.Process.Pid
	// Block until QEMU exits.
	if err := cmd.Wait(); err != nil {
		return &StartResult{PID: pid}, err
	}
	return &StartResult{PID: pid}, nil
}

// applyVFIOLimits and applyCPUPinning are host-platform specific. VFIO memlock
// raising (RLIMIT_MEMLOCK) and vCPU pinning (taskset + /proc) are Linux-only;
// see machine_linux.go for the real implementations and machine_darwin.go for
// the no-op fallbacks used on macOS.

// checkAlive returns true if the process with the given PID is still running.
// The platform-specific existence check lives in processAlive (see
// procattr_unix.go / procattr_windows.go).
func checkAlive(pid int) bool {
	return processAlive(pid)
}

func (q *BaseMachine) AbsolutePath() string {
	return filepath.Join(q.basePath, q.name)
}

func (q *BaseMachine) Name() string {
	return q.name
}
