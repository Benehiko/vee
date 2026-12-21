local s = { name = "vee-vm", version = "1", permissions = {} }

s.skill = {
  description = "Drive QEMU/VZ test VMs with the vee CLI: create Linux/Windows/macOS guests, wait for SSH, copy files in and out, run commands and Go tests inside, read logs, screenshot, tear down. Use whenever a task needs a VM to reproduce or test something (Linux-only test failures, Windows-specific code paths, GUI apps, nested virtualization).",
  tags = {
    "vee", "vm", "virtual-machine", "qemu", "vz", "virtualization-framework",
    "guest", "linux-guest", "windows-guest", "macos-guest", "ssh", "cloud-init",
    "test-vm", "reproduce", "go-test", "screenshot", "helios",
  },
  source = {
    path = ".claude/skills/vee-vm/SKILL.md",
  },
  instructions = [[
vee (~/.vee/bin/vee, installed by make install) manages QEMU and Virtualization.framework VMs. On an Apple Silicon Mac guests are arm64; x86_64-only images need --emulate.

Run it with run_program, program "vee", args as a list, never through run_shell. There is no shell: narrow output with grep, head or tail on the run_program call. .alki/vee.lua decides what runs:
- runs without asking (reads only): list, status, ip, ports, logs, wait, screenshot, check, network, view, tunnel, version, ssh with a -- command, cp from a guest to the host, qmp query-*, autostart <vm> with no on/off, helios status/verify, debug trace/report/crashes, gpu list/status, mirror status, and any --help.
- asks the user each time (writes or deletes): create, delete, stop, cp into a guest, config with flags, any other qmp command, pull, and every other subcommand. Do not retry or work around a refusal.
- refused: plain vee, dashboard, monitor, mcp, create without --template, ssh without -- <command>, config without flags. These wait for a person at a terminal.
- refused: start. alki stops every process a command leaves running, so a VM started through run_program dies the moment vee start returns. Ask the user to run vee start <vm> in their terminal, then use vee wait.
VM configs live in ~/.vee/vee.db, not in files. `vee config <vm> --export` prints the whole config as YAML and runs without asking; to change a field no vee config option covers, write the edited YAML to a file and run `vee config <vm> --import <file>`, which asks first and applies on the next start. ~/.vee/vms/<vm>/ holds the VM's logs (qemu.log, serial.log), readable with read_file.
`vee <cmd> --help` is accurate when a flag is in doubt.

1. Inventory. Run `vee list` (NAME TEMPLATE MEMORY CPUs STATUS PID SPICE). Reuse a stopped VM that fits rather than creating one. Leave VMs another session is using alone. `vee status <vm>` shows phase, uptime, ssh port and last panic line; `vee ip <vm>` the guest IP.

2. Create, only if nothing fits. --template makes it non-interactive:
   vee create mylinux --template=devbox --distro=ubuntu --cpus=6 --memory=8G --headless   (Ubuntu + Docker, user dev, ~5 min first boot)
   vee create mywin --template=windows --cpus=6 --memory=8G                              (Win11 arm64; sshd ~5 min after create)
   vee create mydesk --template=desktop                                                  (GNOME, GDM autologin; Fedora 45 default, --distro=ubuntu works)
   vee create mymac --template=macos                                                     (VZ; ~14 GB IPSW download, cached)
   vee create myvz --template=devbox --backend=vz                                        (Linux on Virtualization.framework: headless, NAT only)
   --nested gives the guest KVM (arm64 QEMU guests; M3+, QEMU 11.1+, macOS 15+). --vsock adds a host-guest channel, --audio a sound card, --no-start only writes the config. --virtiofs-dir works on Linux hosts only; on macOS use vee cp. Cloud-init runs once per instance: if first boot breaks provisioning, recreate with --reinstall (asks; it deletes the disk) rather than patching by hand.

3. Wait. `vee start <vm>` boots a stopped VM and already waits for SSH. For a VM that is already running: `vee wait <vm>` (default --timeout=10m; works for Windows). Add --cloud-init to wait for first-boot provisioning on POSIX guests. Trust vee wait, not the phase vee status shows.

4. Copy files in and out:
   vee cp ./local.bin <vm>:dest.bin        (<vm>: alone is the guest home)
   vee cp <vm>:/var/log/syslog ./syslog
   vee cp -r ./dir <vm>:
   vee cp winvm:C:\Users\vee\out.txt .
   Exactly one side names the guest; -u/--user overrides the login. For a repo, `git archive --format=tar -o tree.tar HEAD` with run_git, then vee cp tree.tar in and unpack it with `vee ssh <vm> -- sh -c 'rm -rf myrepo && mkdir -p myrepo && tar -xf tree.tar -C myrepo'`. Wipe the old tree first; deleted files linger otherwise. Remove tree.tar from the project afterwards.

5. Run commands: `vee ssh <vm> -- <argv...>`. vee quotes each argument for the guest's shell, so the guest sees exactly that argv.
   - Linux: one argv is one command. For &&, pipes, redirects, globs or $HOME, wrap it: vee ssh <vm> -- sh -c 'cd myrepo && make test 2>&1 | tail -50'.
   - Windows (user vee, cmd.exe): run the program directly, vee ssh winvm -- x.exe -test.v. Backslashes and spaces survive; %NAME% still expands, as cmd.exe always does.
   - Longer scripts: write the file in the project, vee cp it in, run it.
   - Backgrounded guest processes must redirect stdin, stdout and stderr, or the ssh session never returns.
   - ssh(1) flags go before the VM name; vee's -v/--config go before ssh.

6. Run Go tests. Linux, containerized with a cached build volume:
   vee ssh <vm> -- sh -c 'docker run --rm -v "$HOME/myrepo:/src" -w /src -v gocache:/root/.cache/go-build golang:1.27 go test -count=1 -run "<Test>" ./<pkg>/'
   Windows: cross-compile on the host with run_toolchain (`go test -c -o x.exe ./pkg/` with env GOOS=windows GOARCH=arm64), vee cp x.exe mywin:, then vee ssh mywin -- x.exe -test.run <Test> -test.v -test.count=1 -test.timeout 180s. No race detector on windows/arm64. Real Windows COM works in the VM.

7. Diagnose. `vee logs <vm> -n 300` prints the end of qemu.log (vz-helper.log for vz guests). Always pass -n: the log keeps every boot up to 16 MiB, more than run_program returns, so without it you see a cut-off middle instead of the end. Each boot starts with a line `=== boot on <time> ===`. --journal the guest systemd journal, --kernel kernel messages only. `vee debug crashes <vm>` collects core dumps, kernel errors, Proton and macOS crash reports. Never pass -f to logs: it follows forever.

8. Power-cycle with `vee stop <vm>` then `vee start <vm>`; never reboot from inside a guest. `vee stop <vm> --force` (asks) only when a graceful stop wedged.

9. Tear down what you created: `vee delete <vm> [<vm>...]` (asks). ~/.vee/vms/<vm>/backups stays.

Read section "gotchas" before trusting a result from a QEMU guest, "gui" for screenshots and desktop guests, and "windows" for Windows guests.
]],
  sections = {
    gotchas = [[
- Never `sudo reboot` inside a guest. QEMU does not restart it: the VM wedges ("Display output is not active", ssh connection reset, vee status stuck in "Init"). Use vee stop and vee start.
- vee wait returns before first-boot provisioning finishes; SSH comes up mid-cloud-init. Gate on vee wait <vm> --cloud-init. Desktop guests boot into the GUI only after provisioning, so power-cycle once it is done.
- Do not restart the vee daemon while VMs run. It can treat the restart as a host shutdown and gracefully stop every running VM, corrupting one mid-install. The daemon reads ~/.vee/config.yaml only at startup.
- A running VM keeps the QEMU bundle it started with; stop and start it after updating vee.
- SPICE is unavailable on macOS QEMU builds (no spice-server, "-spice: invalid option"). A spice: block in a VM's config makes every start die at once, which vee misreads as "install pass finished; powered off"; check vee logs <vm> -n 100.
- Go post-quantum TLS handshakes can hang under QEMU user-mode (slirp) networking. Set GODEBUG=tlsmlkem=0 for network-heavy Go programs in the guest.
]],
    gui = [[
- vee screenshot <vm> [out.png] captures over QMP, works headless, and prints the PNG's absolute path on stdout. QEMU guests only; vz guests have no QMP. Write it inside the project so read_file can open it.
- vee view <vm> opens the display window on the host.
- Linux GUI automation: GTK accepts xdotool type and XTEST synthetic input; Qt needs real pointer clicks (xdotool mousemove --sync ... click 1).
- On QEMU builds without cocoa OpenGL, vee retries desktop boots with the 2D adapter and warns "no OpenGL support". The guest renders in software (llvmpipe), which is fine for app testing.
- Desktop GDM autologin sessions can sit locked (black screenshot; loginctl show-session <N> -p LockedHint = yes): sudo loginctl unlock-session <N>. Screenshots can still come back black after that; drive the app through its API or logs instead of pixels where possible.
- Remote display on macOS hosts, since SPICE is missing: run GNOME on Xorg (WaylandEnable=false in /etc/gdm/custom.conf, plus gnome-session-xsession and xorg-x11-server-Xorg on Fedora), x11vnc -display :0 -auth /run/user/1000/gdm/Xauthority -localhost -rfbauth ~/.vnc/passwd as a user unit, then the user runs vee ssh -f -N -L 5900:127.0.0.1:5900 <vm> and opens vnc://127.0.0.1:5900. The Xorg session also makes xdotool work.
]],
    windows = [[
- The guest user vee is a local Administrator, and its SSH token has every privilege enabled (SeBackup, SeRestore, SeDebug, ...). File ACL denies do not bite it, so it does not represent an unelevated desktop app. To test as a standard user:
  1. New-LocalUser probe ...; Add-LocalGroupMember Users probe.
  2. Grant SeBatchLogonRight with secedit /export, edit [Privilege Rights], secedit /configure. Without it schtasks /run silently stays "Ready".
  3. Stage files where the user can read them, e.g. C:\probe with icacls ... /grant "probe:(OI)(CI)(RX,W)"; C:\Users\vee is private.
  4. schtasks /create /tn t /tr "cmd /c powershell -File C:\probe\x.ps1 > C:\probe\x.log 2>&1" /sc once /st 00:00 /ru probe /rp <pw> /rl LIMITED /f, then schtasks /run /tn t, poll schtasks /query /tn t /fo csv /nh until not Running, read the log.
  Start-Process -Credential from SSH does not work: the child dies with 0xC0000142 (no window station).
- Long PowerShell with nested quoting is easier as a .ps1: vee cp it in, run powershell -File C:\Users\vee\x.ps1.
- sc query, fsutil and fltmc need admin: run them over ssh, not in the standard-user task. Confirm a stop/start really rebooted with (Get-CimInstance Win32_OperatingSystem).LastBootUpTime.
- vee create --template=windows builds its unattend ISO with a host container run (nerdctl if on PATH, else docker; alpine image) and prints nothing for minutes. If Docker Desktop's API proxy hangs (containers stuck in Created while docker ps works), the raw socket still works: DOCKER_HOST=unix://$HOME/Library/Containers/com.docker.docker/Data/docker.raw.sock and TMPDIR under $HOME/.vee/tmp, since that socket maps /Users bind mounts but not /var/folders. .alki/vee.lua passes the user's DOCKER_HOST through; it cannot set TMPDIR, so ask the user to run that create themselves.
- Helios (DirectX) guests (--gpu-mode=helios, x86_64 Linux hosts only; need --helios-setup HeliosSetup.exe --qemu-binary <qemu-helios>, usually with --qemu-env LD_LIBRARY_PATH=... --qemu-env RENDER_SERVER_EXEC_PATH=...): display is VNC, Secure Boot is off. vee wait succeeds before the driver is in: gate tests on vee helios status <vm> --wait (reboots 2-3 times). Anything that makes a window or D3D device must run in the desktop session (interactive scheduled task), not straight from vee ssh. vee helios verify takes many minutes (D3D11 probes idle ~90 s each). vee screenshot fails while vee's watcher holds QMP; use gvnccapture 127.0.0.1:<display> out.png. See docs/windows-helios.md.
]],
  },
}

return s
