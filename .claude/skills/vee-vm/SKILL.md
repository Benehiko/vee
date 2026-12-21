---
name: vee-vm
description: "Drive QEMU/VZ test VMs with the vee CLI: create Linux/Windows/macOS guests, wait for SSH, copy files in and out, run commands and Go tests inside, read logs, screenshot, tear down. Use whenever a task needs a VM to reproduce or test something (Linux-only test failures, Windows-specific code paths, GUI apps, nested virtualization)."
---

# Driving vee VMs for testing

`~/.vee/bin/vee` (installed by `make install`) manages QEMU and Virtualization.framework VMs. On an Apple Silicon Mac guests are arm64; x86_64-only images need `--emulate`. Use the CLI via Bash. `vee <cmd> --help` is accurate; `vee mcp` exposes the same operations as MCP tools if wired up.

Never run the interactive commands from an agent: plain `vee`, `vee dashboard`, `vee monitor`, `vee create` without `--template`, and `vee ssh <vm>` without a `--` command all wait for a person at a terminal.

## Inventory first, teardown last

```sh
vee list            # NAME TEMPLATE MEMORY CPUs STATUS PID SPICE. VMs may already exist; reuse them.
vee status <vm>     # phase, uptime, ssh port, last panic line; --check runs health checks now
vee ip <vm>         # guest IP
```

Reuse an existing stopped VM rather than creating a new one. Do not touch VMs another session is actively using. Delete VMs you created when done: `vee delete <vm> [<vm>...]` (disks go; `~/.vee/vms/<vm>/backups/` stays).

## Create

```sh
vee create mylinux --template devbox --distro ubuntu --cpus 6 --memory 8G --headless   # Ubuntu + Docker, user dev, ~5 min first boot
vee create mywin   --template windows --cpus 6 --memory 8G                             # Win11 arm64, hardware checks bypassed; sshd ~5 min after create
vee create mydesk  --template desktop                                                  # GNOME GUI guest (GDM autologin); Fedora 45 by default, --distro ubuntu also works
vee create mymac   --template macos                                                    # macOS guest (VZ; ~14 GB IPSW download, cached)
vee create myvz    --template devbox --backend vz                                      # Linux cloud image on Virtualization.framework: headless, NAT only
```

- `--template` is what makes create non-interactive. Without it (and without `--boot-disk`/`--data-disk`/`--ipsw`/`--macosvm-dir`) vee opens the TUI form.
- `--no-start` writes the config without booting.
- Add `--nested` when the guest itself needs KVM (Docker Desktop, KubeVirt). arm64 QEMU guests only; under HVF it needs an M3 or newer host, QEMU 11.1 or newer, and macOS 15 or newer.
- Add `--vsock` for a private host-to-guest channel, `--audio` for an output-only sound card.
- `--virtiofs-dir` works on Linux hosts only (virtiofsd is Linux-only). On macOS use `vee cp`.
- Cloud-init run_cmds run once per instance. If first boot breaks provisioning, run `vee create <name> --template <t> --reinstall` rather than patching by hand. `--reinstall` deletes the disk and config first.
- Change an existing VM with `vee config <vm>` options (`--memory`, `--cpus`, `--gpu-venus`, `--qemu-env`, ...; `vee config --help` lists them). Without options it opens a TUI, so always pass one. For a field no option covers, `vee config <vm> --export > vm.yaml`, edit the file, then `vee config <vm> --import vm.yaml`. Configs live in `~/.vee/vee.db`; editing a `vm.yaml` in the VM's directory changes nothing. Changes apply on the next start.

## Wait for readiness

```sh
vee wait <vm>                        # authenticated SSH round-trip (Windows guests too); default --timeout 10m
vee wait <vm> --cloud-init           # also waits for first-boot provisioning (POSIX guests)
vee helios status <vm> --wait        # --gpu-mode=helios Windows guests: wait out driver provisioning (reboots 2-3x)
vee helios verify <vm>               # Helios' D3D11/D3D12/Vulkan/GL/CL smoke tests in the desktop session
```

`vee start <vm>` already waits for readiness on a stopped VM. Use `vee wait` for a VM that is already running, or to gate on cloud-init. `vee status` can show a stale boot phase while SSH already works; trust `vee wait`, not the phase.

## Copy files

```sh
vee cp ./local.bin <vm>:dest.bin          # host to guest ("<vm>:" = guest home)
vee cp <vm>:/var/log/syslog ./syslog      # guest to host
vee cp -r ./dir <vm>:                     # directories
vee cp winvm:C:\Users\vee\out.txt .       # Windows guest paths keep their drive letter
```

`--user`/`-u` overrides the login user. Exactly one side names the guest; prefix a local path containing a colon with `./`.

For a whole git tree, a tar pipe beats `cp -r` over many small files:

```sh
git archive --format=tar HEAD | vee ssh <vm> -- sh -c 'rm -rf myrepo && mkdir -p myrepo && tar -x -C myrepo'
```

Wipe the old tree first; deleted files linger otherwise.

## Run commands inside

`vee ssh <vm> -- <argv...>` quotes every argument for the guest's shell, so the guest sees exactly the argv given.

- Linux guests: one argv is one command. For `&&`, pipes, redirects or globs, run a shell: `vee ssh <vm> -- sh -c 'cd myrepo && make test 2>&1 | tail -50'`.
- Windows guests (user `vee`, shell cmd.exe): run the program directly, `vee ssh winvm -- x.exe -test.v`. Backslashes and spaces in arguments survive. `%NAME%` still expands even inside quotes, since cmd.exe does that.
- Multi-line scripts: `printf '…' | vee ssh <vm> -- bash -s`, or `vee cp` a script in and run it.
- Backgrounded processes must fully redirect stdin, stdout and stderr, or the ssh session never returns.
- ssh(1) flags go before the VM name (`vee ssh -L 8080:localhost:8080 <vm> -- …`); vee's own `-v`/`--config` go before `ssh`.

## Run Go tests

Linux: containerized, with a named volume for the build cache.

```sh
vee ssh <vm> -- sh -c 'docker run --rm -v "$HOME/myrepo:/src" -w /src -v gocache:/root/.cache/go-build golang:1.27 go test -count=1 -run "<Test>" ./<pkg>/'
```

Windows: cross-compile on the host, copy, run. No race detector on windows/arm64.

```sh
GOOS=windows GOARCH=arm64 go test -c -o x.exe ./pkg/
vee cp x.exe mywin:
vee ssh mywin -- x.exe -test.run <Test> -test.v -test.count=1 -test.timeout 180s
```

Real Windows COM (INetworkListManager etc.) works in the VM, which suits code paths cross-compilation cannot exercise.

## Logs and crashes

```sh
vee logs <vm> -n 300           # end of qemu.log (vz-helper.log for vz guests); -f follows. The log keeps every boot up to 16 MiB, so always pass -n
vee logs <vm> --journal        # guest systemd journal; --kernel for kernel messages only
vee debug crashes <vm>         # core dumps, kernel errors, Proton logs, macOS crash reports (--since 24h)
```

## Stop and start

```sh
vee stop <vm>          # graceful (QMP powerdown)
vee stop <vm> --force  # SIGKILL when a graceful stop has wedged
vee start <vm>         # boots and waits for SSH
```

## GUI

- `vee screenshot <vm> [out.png]` captures over QMP and prints the PNG's absolute path on stdout. It works headless; QEMU guests only (vz guests have no QMP). `vee view <vm>` opens the display.
- GUI automation inside Linux guests: GTK accepts `xdotool type` and XTEST synthetic input; Qt needs real pointer clicks (`xdotool mousemove --sync … click 1`).
- On QEMU builds without cocoa OpenGL, vee retries desktop-template boots with the 2D adapter and warns on stderr ("no OpenGL support"). The guest renders in software (llvmpipe), which is fine for app testing.

## Gotchas

- **SPICE is unavailable on macOS QEMU builds.** They ship without spice-server (`-spice: invalid option`), and a `spice:` block in a VM's config makes every start die instantly (vee misreads it as "install pass finished; powered off"; check `vee logs <vm> -n 100`). For remote display use guest-side VNC instead: GNOME on Xorg (`WaylandEnable=false` in /etc/gdm/custom.conf plus `gnome-session-xsession` and `xorg-x11-server-Xorg` on Fedora) and `x11vnc -display :0 -auth /run/user/1000/gdm/Xauthority -localhost -rfbauth ~/.vnc/passwd` as a user unit, then `vee ssh -f -N -L 5900:127.0.0.1:5900 <vm>` and connect with macOS Screen Sharing (`open vnc://127.0.0.1:5900`). Bonus: the Xorg session also makes xdotool automation work.
- **Never `sudo reboot` inside a guest.** QEMU does not restart it: the VM wedges ("Display output is not active", ssh connection reset, `vee status` stuck in "Init"). Power-cycle with `vee stop <vm>` and `vee start <vm>` instead.
- **`vee wait` returns before first-boot provisioning finishes** (SSH comes up mid-cloud-init). On desktop-template guests the GUI (graphical.target/GDM) becomes default only after provisioning, so gnome-shell is not running yet. Gate on `vee wait <vm> --cloud-init`, then power-cycle to boot into the GUI.
- Desktop-template GDM autologin sessions can sit **locked** (black screenshot, `loginctl show-session <N> -p LockedHint` = yes): `sudo loginctl unlock-session <N>`. Screenshots can still come back black after that (compositor/virtio-gpu presentation issue). Drive the app under test via its API or logs instead of pixels where possible.
- **Avoid restarting the vee daemon while VMs run.** It can treat the restart as a host shutdown and gracefully stop every running VM, corrupting one mid-install. The daemon reads `~/.vee/config.yaml` only at startup.
- A running VM keeps the QEMU bundle it started with; stop and start it after updating vee.
- Go post-quantum TLS handshakes can hang under QEMU user-mode (slirp) networking. Set `GODEBUG=tlsmlkem=0` for network-heavy Go programs in the guest.

## Windows guests: hard-won details

- **The SSH session token is a full admin token with every privilege enabled** (SeBackup, SeRestore, SeDebug, …). ACL denies on files do not bite it (MoveFileEx/DeleteFile open with backup intent), so it does not represent an unelevated desktop app. For ACL, delete/rename or filtered-token behaviour, run as a standard user:
  1. `New-LocalUser probe …; Add-LocalGroupMember Users probe`.
  2. Grant `SeBatchLogonRight` to that user with `secedit /export`, edit `[Privilege Rights]`, `secedit /configure` (standard users lack it, and `schtasks /run` silently stays "Ready" without it).
  3. Stage binaries and scripts somewhere the user can read, e.g. `C:\probe` with `icacls … /grant "probe:(OI)(CI)(RX,W)"`; `C:\Users\vee` is private.
  4. `schtasks /create /tn t /tr "cmd /c powershell -File C:\probe\x.ps1 > C:\probe\x.log 2>&1" /sc once /st 00:00 /ru probe /rp <pw> /rl LIMITED /f`, then `schtasks /run /tn t`, poll `schtasks /query /tn t /fo csv /nh` until not `Running`, read the log.
  `Start-Process -Credential` from an SSH session does not work: the child dies with 0xC0000142 (no window station).
- Long PowerShell with nested quoting is still easier as a `.ps1`: `vee cp` it in and run `powershell -File C:\Users\vee\x.ps1`.
- `sc query`, `fsutil` and `fltmc` need admin: run them over ssh, not in the standard-user task. Confirm a `vee stop`/`vee start` cycle really rebooted with `(Get-CimInstance Win32_OperatingSystem).LastBootUpTime`.
- **Helios (DirectX) Windows guests** (`--gpu-mode=helios`, x86_64 Linux only; needs `--helios-setup HeliosSetup.exe --qemu-binary <qemu-helios>` and usually `--qemu-env LD_LIBRARY_PATH=… --qemu-env RENDER_SERVER_EXEC_PATH=…`): display is VNC (`vee view`), not SPICE; Secure Boot is off. `vee wait` succeeds before the driver is installed: gate tests on `vee helios status <vm> --wait`. Anything that creates a window or D3D device must run in the desktop session (interactive scheduled task), not straight from `vee ssh`; Helios VMs auto-log on to that session on every boot. `vee helios verify` probes take 1-2 min each (the D3D11 ones idle about 90 s before succeeding), so the suite runs for many minutes. `vee screenshot` fails while vee's watcher holds QMP; capture with `gvnccapture 127.0.0.1:<display> out.png` (safe alongside an open viewer only on VMs started with VNC `share=force-shared`, which vee sets for Helios VMs; on older starts it disconnects the user's viewer). Install shows nothing on VNC between firmware and first logon (expected). See docs/windows-helios.md.
- **`vee create --template windows` builds its unattend ISO with a host container `run`** (nerdctl if on PATH, else docker; alpine image) and prints nothing while it runs (minutes). If the host Docker Desktop API proxy hangs (containers stuck in `Created`, `docker run` never returns, while `docker ps` works), the raw daemon socket still works: `DOCKER_HOST=unix://$HOME/Library/Containers/com.docker.docker/Data/docker.raw.sock TMPDIR=$HOME/.vee/tmp vee create …`. The raw socket maps `/Users/…` bind mounts into the VM but not `/var/folders/…`, hence `TMPDIR` under home. Check progress with `pgrep -fl "docker run"` and `ls -lat ~/.vee/iso`.
- The guest user `vee` is a local Administrator; `whoami /groups` shows S-1-5-32-544 enabled over ssh.
