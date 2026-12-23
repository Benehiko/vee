# Finding slow frames and crashes (`vee debug`)

`vee debug` answers two questions about a program in a running Linux VM: what
limits its frame rate, and what did the last crash leave behind. It reads the
guest and the host together, because a game's frame passes through both.

```sh
vee debug trace mydesk                              # 30 seconds of the busiest window
vee debug trace mydesk -d 2m --match eldenring      # a particular program
vee debug report ~/.vee/vms/mydesk/traces/20261213-005802.json
vee debug crashes mydesk --since 2h
vee debug setup mydesk                              # perf, gdb, strace in an older guest
```

## Slow frames: `vee debug trace`

Start the game, get to the slow part, run the command and keep playing:

```
SWTFU2.exe (pid 9004), window steam_app_32500

CPU-bound in the guest on thread "SWTFU2.exe": one thread uses a full core.

Frames shown    40.9 fps
Frame time      13.9 ms median, 35.6 ms p90, 38.4 ms p99, 2905.9 ms max

Average load
  host GPU                 19%
  render server thread      7% of a core (busiest)
  Metal shader compiler    13% of a core
  guest CPUs               23% of 8, 2% in the kernel
...
Hitches: 7 frames stood out as late
     6.2 s    2906 ms  Metal shader compiler busy (1.0 cores)
    18.1 s     378 ms  guest thread "SWTFU2.exe" busy (100% of a core)
```

The line under the program's name is the verdict. It is one of these:

| Verdict | What helps |
|---------|------------|
| A frame cap or vsync sets the pace | Nothing is slow. Lift the cap in the game if you want more. |
| GPU-bound | Lower the resolution or the graphics settings. |
| Bound by the host's Venus render thread | Fewer draw calls: shorter view distance, fewer shadows. Resolution does not matter. |
| CPU-bound in the guest on one thread | The game's own thread, translated by FEX, is the limit. Lower the settings that cost CPU time. |
| CPU-bound in the guest on all cores | More CPUs for the VM, or fewer programs in it. |
| Waiting for Metal to compile shaders | Play on. Metal caches the result, so the same place is smooth the next time. |
| macOS reset the GPU | A GPU command hung. See `vee debug crashes`. |
| Nothing is saturated | Threads wait on each other or on round trips to the host. Profile the top threads with `perf`. |

A hitch is a frame that took over twice the median and one and a half times
the 90th percentile. Its cause is what was saturated while it was late.
"Nothing saturated" points at waiting, such as disk reads or a lock.

### How it works

vee copies a small program, `vee-guest-probe`, to the guest over SSH, runs it
and removes it. The probe asks the X server's Present extension to report every
frame of the window that presents most. Xwayland reports Proton and Wine games
this way, so a game needs no overlay, layer or launch option, and 32-bit games
work too. Every 250 ms the probe also reads the CPU time of all threads from
`/proc`.

On a Mac, vee meanwhile samples the GPU's utilization with `ioreg`, and the CPU
time of QEMU, the VM's render server and Metal's shader compiler with `ps`.
Neither needs root. The GPU figure covers all programs on the Mac.

Limits:

- Programs that draw straight to Wayland report no frames. Their trace has CPU
  figures only.
- Hosts other than macOS get the guest's half of the report.
- vee needs the probe for the guest's architecture next to its own binary or in
  `~/.vee/bin`. Release tarballs contain both; from a checkout,
  `make install` builds them. `VEE_GUEST_PROBE_DIR` points vee elsewhere.

Recordings stay in `~/.vee/vms/<vm>/traces/` as JSON, with every frame time, so
you can compare two settings later. `--json` prints the report for scripts.

## A whole play session: `play-log`

On an Apple Silicon Mac with [Nix](development.md#tools-from-nix), `play-log` starts
a game through [Veneer](https://github.com/Benehiko/veneer) and records the Mac and
the VM until the game exits:

```sh
nix build .#play-log
./result/bin/play-log mydesk steam:2638890 Onimusha
```

The arguments are the VM, the game's Veneer id, and the start of its process name.
The command returns at once and records in the background to
`~/.vee/vms/<vm>/play/<time>/`:

| File | Contents |
|------|----------|
| `summary.txt` | Averages and peaks, and one line of frame times, temperatures, clocks and power per 30 seconds. Written about a minute after the game exits |
| `mac.jsonl` | The Mac every 2 seconds, from `macmon`: temperatures, CPU and GPU load and clocks, fans, power, memory |
| `vm.csv` | The VM every 2 seconds: CPU, memory, swap, and the game's memory |
| `frames.jsonl` | The `vee debug trace` report of each 30 seconds |

It needs no root. The Mac's figures cover every program on it, so close builds and
other heavy work first.

## Crashes: `vee debug crashes`

The report has one section for each place a crash leaves evidence:

- **Guest core dumps**, from `coredumpctl`. `coredumpctl gdb <pid>` in the guest
  opens one.
- **Guest kernel**: out-of-memory kills, faults, hung tasks and GPU errors, also
  from before the last reboot.
- **Proton logs**: the last exception in each `~/steam-<appid>.log`. Proton
  writes these for games started with `PROTON_LOG=1`. A Windows program that
  crashes leaves no core dump, so this is where to look for one.
- **QEMU and render server errors** since the VM's latest boot, counted.
- **Host reports** that macOS wrote about QEMU, the render server, the window
  server or the GPU.
- **Host GPU resets** since the Mac booted. After a reset, reboot the Mac
  before you trust another measurement.

The host sections also work while the VM is stopped or hung.

## Closer looks

Desktop VMs come with `perf`, `gdb` and `strace`; `vee debug setup` installs
them in VMs created before vee did that. To see where a game's busiest thread
spends its time, take the thread number from the trace:

```sh
vee ssh mydesk -- sudo perf record -g -t 9004 -- sleep 10
vee ssh mydesk -- sudo perf report --stdio
```

Code that FEX translated shows up as addresses without names.

## The QEMU log

QEMU and its render server write to `~/.vee/vms/<vm>/qemu.log`. MoltenVK can
repeat one warning for every draw, which fills gigabytes in a long session. When
a VM starts and its log is over 16 MiB, vee moves the log to `qemu.log.1`,
replacing the previous one.
