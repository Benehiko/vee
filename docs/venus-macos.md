# Vulkan (Venus) on macOS hosts

Venus carries Vulkan from a Linux guest to the host GPU over virtio-gpu. On an
Apple Silicon Mac the guest's Mesa Venus driver sends Vulkan commands to
virglrenderer in vee's QEMU bundle, which runs them on MoltenVK and Metal. In
the guest `vulkaninfo` reports a device such as
`Virtio-GPU Venus (Apple M4 Max)`.

Venus on macOS is experimental. OpenGL (virgl) remains the stable path for the
desktop itself.

## Requirements

- An Apple Silicon Mac on **macOS 26 or later**. Venus guests use 4K pages and
  map Vulkan memory at 4K offsets; Hypervisor.framework accepts a 4K
  stage-2 granule only from macOS 26 on.
- The vee-qemu bundle **`qemu-11.1.0-vee3` or later**, which vee downloads on
  its own. Earlier bundles ship no render server and cannot run Venus.
- An aarch64 Linux guest with a windowed display (`gpu.mode: virtio`, not
  headless, no SPICE) and a Mesa build that includes the Venus driver. Fedora
  ships it in `mesa-vulkan-drivers`; Ubuntu in `mesa-vulkan-drivers` as well.

vee checks the host and the bundle when you create or reconfigure a VM and
again when it starts one, and refuses Venus with an explanation when either
falls short, instead of booting a guest that hangs at firmware.

## Turn it on

```sh
vee create mydesk --template desktop --distro fedora --gpu-venus
# or, for an existing virtio-GPU VM (applies on the next start):
vee config mydesk --gpu-venus
vee stop mydesk && vee start mydesk
```

Then, in the guest:

```sh
vulkaninfo --summary          # deviceName = Virtio-GPU Venus (Apple ...)
vkcube --wsi wayland          # spinning cube in a desktop window
```

Turn it off again with `vee config mydesk --gpu-venus=false`; virgl OpenGL
keeps working.

## What vee sets up

For a Venus VM on macOS whose QEMU bundle ships
`libexec/virgl_render_server`, vee:

- passes `-accel hvf,ipa-granule=4k`, so the guest can map Vulkan memory at
  the 4K offsets its kernel picks;
- sets `RENDER_SERVER_EXEC_PATH` to the bundled render server, because
  virglrenderer otherwise looks for it at the path it was built with;
- sets `DYLD_FALLBACK_LIBRARY_PATH` to the bundle's `lib` directory, where
  `libvulkan.1.dylib` links to the bundled MoltenVK, so the render server
  finds a Vulkan implementation.

Variables you set yourself in the environment take precedence. A VM with its
own `qemu_binary` gets the same treatment when that binary sits in a bundle
with a render server; otherwise vee leaves it alone.

## The bundle

`scripts/build-qemu-macos.sh` builds the stack that makes this work:

| Component | Source | Why |
|-----------|--------|-----|
| virglrenderer | [utmapp/virglrenderer](https://github.com/utmapp/virglrenderer) `macos-next`, built with `-Dvenus=true -Drender-server-worker=thread` | Talks to the render server over a stream socket (macOS has no `AF_UNIX` `SOCK_SEQPACKET`), keeps kqueue descriptors blocking, emulates dma-buf export, and runs each Venus context in a thread so MoltenVK can reach Metal's shader compiler service |
| MoltenVK | [utmapp/MoltenVK](https://github.com/utmapp/MoltenVK) | Imports sync-file semaphores, which Venus needs to expose `VK_KHR_swapchain`, and adds geometry shaders and transform feedback |
| QEMU | 11.1.0 plus `scripts/patches/qemu-11.1.0-venus-blob-alignment.patch` | Maps Venus blobs whose offsets are not host-page aligned, and adds the HVF `ipa-granule` option |

The QEMU patch is a rebase of Lucas Amaral's series posted to qemu-devel in
March 2026. Both forks are pinned to the commits UTM ships.

## Known limitations

- **Presentation is slow.** `vkcube` with vsync (FIFO) reaches about 20 fps
  instead of the display rate, so presenting frames through the GNOME
  compositor costs more than rendering them: without vsync, `vkcube` renders
  more than 2,000 frames per second.
- **No immediate present mode.** `vkcube --present_mode 0` renders but exits
  with an error.
- **x86 programs under FEX** need the x86-64 Mesa Venus driver inside FEX's
  x86 root filesystem; the aarch64 driver serves native programs only.
- **Proton games** need DXVK or vkd3d-proton on top of Venus. Treat each game
  as untested until it runs.

## Troubleshooting

- `~/.vee/vms/<vm>/qemu.log` holds QEMU's and the render server's output.
  `failed to map(fixed) virgl resource: Invalid argument` means QEMU ran
  without `ipa-granule=4k`; `Unable to reach MTLCompilerService` means the
  render server forked its workers instead of running them in threads.
- `vulkaninfo` without a Venus device but with `llvmpipe` means the guest fell
  back to software Vulkan: check that `gpu.venus` is on and the VM was
  restarted after turning it on.
