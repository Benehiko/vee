---
title: Tested games
weight: 30
---

These games ran on an M4 Max with a Fedora 45 guest, under Proton and FEX-Emu.
Set up the VM with the [DirectX 12 guide]({{< relref "directx12" >}}) first; the
same VM runs older DirectX games too.

| Game | DirectX | Frame rate | State |
|------|---------|------------|-------|
| [Star Wars: The Force Unleashed 2](#star-wars-the-force-unleashed-2) | 9 | 30, the game's own cap | Playable on stock Proton |
| [Elden Ring](#elden-ring) | 12 | 34 to 43 | Playable with vee's Mesa patch |
| [Onimusha: Way of the Sword](#onimusha-way-of-the-sword) | 12 | 26 to 32 | Playable with freezes; a save sometimes does not load |

{{< hint type=important >}}
The Force Unleashed 2 on stock Proton and Onimusha need vee 0.12.0 or later,
which downloads the `qemu-11.1.4-vee6` bundle. vee 0.13.0 downloads
`qemu-11.1.4-vee7`, which keeps games running when Metal cannot compile one of
their shaders. Stop and start the VM after you update vee.
{{< /hint >}}

## Star Wars: The Force Unleashed 2

Steam app 32500, a 32-bit DirectX 9 game. It ran on unmodified **Proton
Experimental** (DXVK 3.2.1) at 2560x1440, at a steady 30 frames per second with
the Mac's GPU about 40% busy. The patched Proton from step 5 of the DirectX 12
guide is not needed.

Set the launch options so that DXVK picks the Mac's GPU:

```
DXVK_FILTER_DEVICE_NAME=Venus %command%
```

The test started the game with [Veneer](https://github.com/Benehiko/veneer),
not with Steam's **Play** button.

**Older bundles.** With `qemu-11.1.4-vee5` or earlier, stock Proton finds no
usable GPU, because DXVK 3.2 requires a Vulkan extension that MoltenVK did not
report. The patched Proton starts the game, but draws it greyscale and washed
out.

**The first load can fail.** Metal compiles the game's shaders on first use. If
that takes longer than five seconds, DXVK gives up: the screen goes black, and
the Proton log says `Timeout occured, GPU likely hung`. Start the game again.
The finished shaders are cached, and the second load succeeded in testing.

**Leave the 30 fps cap alone.** The game advances its world by a fixed step per
frame. With the cap raised to 60, the VM reached about 38 frames per second in
combat and the game played in slow motion. The game's `-variableTimesteps`
option corrects its clock, but the game then felt sped up, because parts of it
assume 30 frames per second.

**If the character keeps walking on its own,** see
[controller troubleshooting]({{< relref "controllers#troubleshooting" >}}).

## Elden Ring

Follow the [DirectX 12 guide]({{< relref "directx12" >}}). Stock Mesa holds the
game to 15 to 21 frames per second;
[vee's patched Mesa](https://github.com/Benehiko/vee/blob/main/docs/venus-macos.md#guest-mesa-with-vees-venus-patches)
raises that to 34 to 43. The game freezes for up to 0.7 seconds at a time while
Metal compiles shaders, and runs smoothly once they are cached.

## Onimusha: Way of the Sword

On vee 0.12.0 the game plays at 14 to 17 frames per second, and loading a save
can hang the Mac's GPU until you restart the Mac. Save your work on the Mac
first. Turn MoltenVK's fast math off before you start the game, as every test
here did:

```sh
vee config gamer --qemu-env MVK_CONFIG_FAST_MATH_ENABLED=0
vee stop gamer && vee start gamer
```

**vee 0.13.0** downloads `qemu-11.1.4-vee7`, which adds four MoltenVK patches
for this game. With that bundle it averaged 26 to 32 frames per second in three
recordings on an M4 Max, at 3024x1900 with low settings, and did not hang the GPU.
Expect these problems to remain:

- The game freezes while Metal compiles shaders, for up to 6 seconds at a time.
  Areas you have already visited should run more smoothly. The fix is in vee's
  source and needs a newer QEMU bundle than vee7, which is not released yet.
- Sometimes a save never finishes loading. If the loading screen is still there
  after about five minutes, close the game and start it again.
- The game heats a MacBook to 100 °C within minutes, and the frame rate drops when
  macOS slows the Mac down. Raise the back of the Mac for airflow, and try the
  game's own frame rate cap at 30.
- Shadows and lights can flash, water can look black, and some scenery can be
  missing.

[Why Onimusha hangs the GPU](https://github.com/Benehiko/vee/blob/main/docs/venus-macos.md#why-onimusha-hangs-the-gpu)
explains the cause, and
[Where a game's frame time goes](https://github.com/Benehiko/vee/blob/main/docs/venus-macos.md#where-a-games-frame-time-goes)
covers what limits the frame rate.
[Game frame rates and latency on Venus](https://github.com/Benehiko/vee/blob/main/docs/venus-game-measurements.md)
has every recording.
