---
title: vee debug
weight: 88
---

Find out why a program in a running Linux VM is slow or crashed.

```
vee debug trace <vm>
vee debug report <file>
vee debug crashes <vm>
vee debug setup <vm>
```

## Subcommands

### vee debug trace

Records the program that draws most frames: the time of every frame, the CPU
use of its threads and, on a Mac, the load on the GPU, the Venus render server
and Metal's shader compiler. The report names what limits the frame rate and
lists the longest hitches with what was busy at the time.

```sh
vee debug trace mydesk
vee debug trace mydesk --duration 2m --match eldenring
```

| Flag | Description |
|------|-------------|
| `-d`, `--duration` | How long to record (default `30s`, at most `10m`) |
| `--match` | Follow the window or process whose name contains this |
| `--json` | Print the report as JSON |

Frame times cover X11 programs, which include games under Proton and Wine.
Programs that draw straight to Wayland get CPU figures only.

### vee debug report

Prints the report of a saved trace again. Traces are kept in
`~/.vee/vms/<vm>/traces/`.

### vee debug crashes

Lists the guest's core dumps, kernel messages and Proton log errors, the errors
QEMU and its render server logged since the latest boot, macOS crash reports,
and the number of GPU resets. `--since` sets how far back to look (default
`24h`). The host sections also work while the VM is stopped.

### vee debug setup

Installs `perf`, `gdb`, `strace` and core dump capture in the guest. Desktop VMs
come with them. Needs passwordless `sudo` in the guest.

See [docs/debugging.md](https://github.com/Benehiko/vee/blob/main/docs/debugging.md)
for what each verdict means and what to do about it.
