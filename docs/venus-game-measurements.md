# Game frame rates and latency on Venus

Frame rates, frame times and pipeline waits of two Windows games in a Linux guest
on a Mac, recorded on 22 and 23 December 2026. Runs 1 to 8 show what
`virglrenderer-pipeline-threads.patch` and guest Mesa release `1.vee3` change;
[Vulkan (Venus) on macOS](venus-macos.md) explains both. The
[session of 23 December](#a-session-with-temperatures-and-power) adds
temperatures, clock speeds and power.

## Setup

| | |
|---|---|
| Host | Apple M4 Max, 128 GB, on AC power; no temperatures recorded for runs 1 to 8 |
| Bundle | `qemu-11.1.4-vee7`; the runs with pipeline threads replace its render server with a test build |
| Guest | Fedora 45 aarch64, Linux 7.3.8, 8 CPUs, 32 GB |
| Translation | FEX 2612 with its Vulkan thunk, `veneer-proton`, Direct3D 12 |
| MoltenVK | `MVK_CONFIG_FAST_MATH_ENABLED=0` |
| Onimusha: Way of the Sword | 3024x1900, image quality 0.5, low settings |
| Control | 3024x1900 output, 1440x900 render resolution, no ray tracing |

Onimusha's settings file has `FrameGenerationMode=On`. Nobody checked whether that
takes effect here. If it does, its frame rates count generated frames.

## Frame rate and frame time

`vee debug trace` recorded these. Frame times are in milliseconds. A late frame is
one that the report lists as a hitch.

### Onimusha: Way of the Sword

| Run | Mesa | Pipeline threads | Scene | Length | Average fps | Median | p90 | p99 | Longest | Late frames |
|---|---|---|---|---|---|---|---|---|---|---|
| 1 | `1.vee2` | no | playing | 2 min | 31.7 | 24.0 | 35.0 | 71.0 | 6131 | 96 |
| 2 | `1.vee2` | no | playing | 1 min | 30.7 | 33.0 | 37.9 | 41.8 | 49 | 0 |
| 3 | `1.vee3` | no | playing | 1 min | 25.7 | 34.1 | 42.9 | 72.1 | 1438 | 16 |
| 4 | `1.vee3` | 4 | playing | 2 min | 19.1 | 54.1 | 66.1 | 77.3 | 349 | 6 |
| 5 | `1.vee3` | off | standing still | 1 min | 40.8 | 24.8 | 27.7 | 32.1 | 34 | 0 |
| 6 | `1.vee3` | 4 | standing still | 1 min | 40.1 | 25.0 | 28.6 | 32.9 | 36 | 0 |
| 7 | `1.vee3` | 4 | walking, new area | 2 min | 21.1 | 45.5 | 62.9 | 91.1 | 179 | 18 |

Runs 5 and 6 use the same render server, save and spot, so they are the fair
comparison of the frame rate. "Off" is `VEE_PIPELINE_THREADS=0`.

### Control

| Run | Mesa | Pipeline threads | Scene | Length | Average fps | Median | p90 | p99 | Longest | Late frames |
|---|---|---|---|---|---|---|---|---|---|---|
| 8 | `1.vee3` | 4 | playing | 1 min | 25.6 | 38.2 | 45.2 | 55.4 | 66 | 0 |

There is no Control run without the pipeline threads to compare it with.

### Load during each run

Percentages of one core, except for the GPU.

| Run | Mac GPU | Busiest render server thread | Metal shader compiler |
|---|---|---|---|
| 1 | 66% | 40% | 185% |
| 2 | 68% | 69% | 183% |
| 3 | 64% | 58% | 175% |
| 4 | 85% | 40% | 173% |
| 5 | 71% | 71% | 97% |
| 6 | 68% | 74% | 1% |
| 7 | 65% | 52% | 0% |
| 8 | 41% | 87% | 0% |

## Pipeline latency

### How long a game thread waits to create a pipeline

This is the time between vkd3d-proton's `PSO compatibility hash mismatch` and the
matching `already exists` in Onimusha's Proton log. It covers only pipelines that
log both lines. Each row is a whole session, loading included.

| Mesa | Pipeline threads | Pipelines | Median | p99 | Longest |
|---|---|---|---|---|---|
| `1.vee2` | no | 350 | 7 ms | 729 ms | 1092 ms |
| `1.vee3` | no | 516 | under 1 ms | 27 ms | 1022 ms |
| `1.vee3` | 4 | 553 | under 1 ms | 12 ms | 117 ms |
| `1.vee3` | off | 319 | under 1 ms | 13 ms | 324 ms |
| `1.vee3` | 4 | 321 | under 1 ms | 8 ms | 84 ms |

In the `1.vee2` session, the 111 pipelines created after the save had loaded took a
median of 331 ms.

### How long drawing waits for a pipeline

With the pipeline threads on, the render server logs every wait of 1 ms or more as
`bind waited` in `qemu.log`. These are whole sessions, loading included.

| Session | Waits of 1 ms or more | 10 ms or more | 100 ms or more | 500 ms or more | Longest |
|---|---|---|---|---|---|
| Onimusha, first (run 4) | 327 | 280 | 62 | 5 | 864 ms |
| Onimusha, second (runs 6 and 7) | 88 | 18 | 0 | 0 | 74 ms |
| Control (run 8) | 83 | 43 | 2 | 0 | 309 ms |

The longest waits are single pipelines that the game draws with 5 to 30 ms after it
creates them. More threads cannot shorten those.

## A session with temperatures and power

Onimusha on 23 December, recorded with [`play-log`](debugging.md#a-whole-play-session-play-log).
The setup differs from the runs above: 2560x1440, image quality 0.5, standard to
high settings, and a renderer and MoltenVK built with Nix, with 4 pipeline
threads. The Mac started at 37 °C (CPU) and 46 °C (GPU), on battery, and was plugged
into a 65 W charger during the session.

Each row is 30 seconds. GPU capacity is the share of what the GPU can do at its
highest clock. The first row is the start of the game and its menus.

| Time | fps | Median ms | Longest ms | GPU capacity | CPU / GPU °C | Performance cores | GPU clock | Whole Mac |
|---|---|---|---|---|---|---|---|---|
| 10:36:31 | 49.1 | 16.7 | 878 | 31% | 64 / 64 | 4.1 GHz | 0.66 GHz | 41 W |
| 10:37:03 | 32.5 | 28.5 | 617 | 87% | 92 / 86 | 4.1 GHz | 1.49 GHz | 76 W |
| 10:37:36 | 28.4 | 33.3 | 259 | 91% | 100 / 97 | 3.2 GHz | 1.56 GHz | 77 W |
| 10:38:08 | 38.1 | 25.5 | 138 | 91% | 99 / 97 | 3.6 GHz | 1.52 GHz | 75 W |
| 10:38:40 | 32.6 | 30.1 | 458 | 91% | 95 / 92 | 3.6 GHz | 1.51 GHz | 71 W |
| 10:39:12 | 26.6 | 36.9 | 392 | 87% | 84 / 83 | 2.6 GHz | 1.43 GHz | 55 W |
| 10:39:44 | 22.5 | 42.2 | 400 | 79% | 76 / 75 | 2.1 GHz | 1.32 GHz | 44 W |
| 10:40:16 | 22.5 | 39.6 | 1494 | 74% | 71 / 71 | 2.3 GHz | 1.25 GHz | 45 W |
| 10:40:48 | 25.9 | 39.0 | 58 | 87% | 73 / 72 | 2.4 GHz | 1.43 GHz | 49 W |
| 10:41:21 | 26.9 | 35.6 | 83 | 88% | 73 / 72 | 2.4 GHz | 1.45 GHz | 51 W |
| 10:41:53 | 29.4 | 33.6 | 56 | 90% | 74 / 72 | 2.7 GHz | 1.46 GHz | 52 W |
| 10:42:25 | 34.7 | 27.7 | 106 | 90% | 73 / 73 | 2.4 GHz | 1.45 GHz | 54 W |

The performance core clock averages all 12 cores and counts a sleeping core as 0,
so it can read low.

- **Heat costs frames.** The Mac reached 100 °C within about two minutes. macOS then
  cut its power from 77 W to 44 W, and the frame rate fell with it. The scene changed
  too, so not all of the drop is heat.
- **The GPU is the limit,** at 74 to 91% of its full capacity in the game. The VM's 8
  CPUs were 41% busy on average and 66% at most, and it used 12.1 of its 31.3 GB of
  memory. More of either would not help.
- **New shaders held up drawing only briefly.** It waited 1 ms or more for a
  pipeline 144 times, 100 ms or more 5 times, and at most 222 ms.
- **One freeze has another cause.** The 1.5 second freeze came while Metal compiled
  shaders, but no wait for a pipeline explains it.

`pmset -g therm` reported no thermal or performance warning on this Mac at any
time, including minutes after recordings that ran slow. Do not take its silence as
proof that the Mac is cool; `macmon` shows the temperatures and clocks without root.

## What the numbers do not show

- **Runs 1 to 8 have no temperatures,** so heat may have lowered some of their frame
  rates.
- **Runs 1 to 4 followed different routes,** and Metal's shader cache was warmer in
  each later run. Part of the drop in the longest freeze may come from the cache.
  Their frame rates do not compare the setups.
- **Run 7 compiled nothing.** The area was new to the player, but its shaders were
  already cached, so the run says nothing about uncached shaders.
- **The two Onimusha sessions with threads differ mostly by the cache.** The second
  one ran after the first had filled it.
- **Each run happened once,** so small differences mean nothing.
- **Input latency was not measured.** Frame time is the time between two frames on
  screen, not the time from a button press to its effect.
- **One recording is missing.** A two-minute trace on `1.vee3` without the threads
  captured no frame times.

## Record your own

```sh
vee debug trace mydesk --duration 2m --match Onimusha
grep 'bind waited' ~/.vee/vms/mydesk/qemu.log
```

The second command needs a bundle with `virglrenderer-pipeline-threads.patch`.
[debugging.md](debugging.md) explains the trace report, and how to record a whole
session with temperatures. For a fair comparison, start both runs with the Mac
equally cool, on the same charger, with nothing else running.
