---
title: Gaming on macOS
weight: 45
---

Play Windows games in a Linux VM on an Apple Silicon Mac, rendered on the
Mac's GPU. The guest runs Steam and Proton under FEX-Emu, an x86-64 emulator,
and its Vulkan calls reach Metal through Venus and MoltenVK:

```
game (x86-64, DirectX 12)
  └─ Proton: vkd3d-proton (DX12 → Vulkan), DXVK (DX9-11 → Vulkan)
       └─ FEX-Emu: x86-64 → arm64, inside the aarch64 Linux guest
            └─ Mesa Venus driver: Vulkan → virtio-gpu
                 └─ vee's QEMU bundle: virglrenderer → MoltenVK → Metal
```

| Page | Description |
|------|-------------|
| [DirectX 12 games]({{< relref "directx12" >}}) | Set up the VM, FEX, Steam and Proton, and launch a game |
| [Game controllers]({{< relref "controllers" >}}) | Use an Xbox (or other) controller connected to the Mac |
| [Tested games]({{< relref "games" >}}) | Frame rates, settings and known problems for each game |

## What to expect

This path is experimental. On an M4 Max, Star Wars: The Force Unleashed 2
(DirectX 9) holds its own cap of 30 frames per second, and Elden Ring
(DirectX 12) runs at 34 to 43 with vee's patched Mesa. The limit is the CPU:
FEX translates every x86 instruction. Expect lighter games to run better and
the heaviest to stay unplayable. [Tested games]({{< relref "games" >}}) has the
details.

Known gaps:

- **Games with anti-cheat** that refuses Linux or VMs (Easy Anti-Cheat,
  BattlEye in their default setup) will not start their online modes.
- **Some effects are missing.** MoltenVK cannot draw indirectly with a
  geometry shader bound, so it skips those draws.
- **No controller rumble.** macOS does not let vee drive the controller's
  haptics.
