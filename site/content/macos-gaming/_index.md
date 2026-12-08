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

## What to expect

This path is experimental. Elden Ring, a DirectX 12 game, reaches its world
and holds about 25 frames per second at the lowest graphics settings on an
M4 Max. The limit is the CPU: FEX translates every x86 instruction, and the
game keeps four guest cores busy. Expect lighter games to run better and the
heaviest to stay unplayable.

Known gaps:

- **Games with anti-cheat** that refuses Linux or VMs (Easy Anti-Cheat,
  BattlEye in their default setup) will not start their online modes.
- **Some effects are missing.** MoltenVK cannot draw indirectly with a
  geometry shader bound, so it skips those draws.
- **No controller rumble.** macOS does not let vee drive the controller's
  haptics.
