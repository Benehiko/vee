---
title: macOS host
weight: 40
---

vee runs on Apple Silicon Macs using Hypervisor.framework (**HVF**) with aarch64 guests and accelerated virtio-gpu.

For **macOS guests**, vee uses Apple's Virtualization.framework instead of QEMU — see [macOS guests](../macos-guests/).

## Requirements

- Apple Silicon (arm64). Intel Macs may work under TCG but are untested.
- QEMU. vee downloads its own bundle on first use; Homebrew's QEMU works for basic use without accelerated graphics.

## Guest architecture

HVF only accelerates guests whose architecture matches the host, so guests must be **aarch64**. x86 guests fall back to slow TCG software emulation.

vee uses the `virt` machine type, edk2 ARM (AAVMF) firmware, and a windowed `cocoa` display.

## What works vs what degrades

| Feature | Status on macOS |
|---------|-----------------|
| Boot / lifecycle / cloud-init | Works (built-in ISO writer, or `hdiutil` fallback — no `xorriso` needed) |
| OpenGL on virtio-gpu (virgl) | Works with vee's QEMU bundle; software (llvmpipe) with Homebrew's QEMU |
| Vulkan on virtio-gpu (Venus) | Experimental; needs macOS 26 or later and vee's QEMU bundle |
| Networking | User-mode NAT only |
| VFIO GPU passthrough | Unavailable (Linux-only) — warns and degrades |
| virtiofs shares | Unavailable |
| vsock SSH-agent sharing | Unavailable |
| swtpm TPM | Unavailable |
| Bridge networking | Unavailable |

vee warns and falls back rather than emitting broken QEMU arguments.

## Guest images

Ubuntu and Fedora cloud images ship arm64 builds and work out of the box, and the `windows` template builds Windows 11 / Windows 10 arm64 install media on demand (2D ramfb display — use RDP for a desktop). The `ubuntu-server` live ISO, Arch/`gaming-arch`, Bazzite, Alpine/`docker`, and TrueNAS templates are x86-only and not wired for arm64.

## Nested virtualization

Linux guests can run their own VMs (Docker Desktop for Linux, KubeVirt, `qemu -accel kvm`) with `vee create <name> --nested`, or `nested: true` in the VM's config ([VM config reference]({{< relref "/advanced/vm-yaml" >}})). Under HVF this needs an M3-or-later Mac on macOS 15+, and the guest kernel needs ARM nested-virt support (Fedora 41+); vee's pinned QEMU bundle (11.1.4) carries the required HVF EL2 support. macOS guests can never nest — Apple's frameworks do not work inside a VM.

## Accelerated graphics

vee downloads its own QEMU bundle, which renders Linux guests on the Mac's GPU:

- **OpenGL (virgl)** is the stable path, and what the [`desktop` template]({{< relref "/templates/desktop" >}}) uses.
- **Vulkan (Venus)** is experimental. Turn it on with `--gpu-venus`. It needs macOS 26 or later and the `qemu-11.1.0-vee3` bundle or later; vee refuses the flag when either is missing. [Gaming on macOS]({{< relref "/macos-gaming" >}}) uses it to run Windows games, and [docs/venus-macos.md](https://github.com/Benehiko/vee/blob/main/docs/venus-macos.md) explains how it works.

Homebrew's QEMU has no virglrenderer, so guests render in software (llvmpipe) with it.

QEMU's own macOS-guest path (`apple-gfx` + `vmapple`) is unusable upstream — macOS guests run on the [`vz` backend](../macos-guests/) instead.

The QEMU binary vee uses is code-signed with the `com.apple.security.hypervisor` entitlement (vee applies an ad-hoc signature automatically).

See [docs/macos.md](https://github.com/Benehiko/vee/blob/main/docs/macos.md) for the full per-guest GPU matrix and setup details.
