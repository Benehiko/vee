# Vulkan (Venus) on macOS hosts

Venus carries Vulkan from a Linux guest to the host GPU over virtio-gpu. On an
Apple Silicon Mac the guest's Mesa Venus driver sends Vulkan commands to
virglrenderer in vee's QEMU bundle, which runs them on MoltenVK and Metal. In
the guest `vulkaninfo` reports a device such as
`Virtio-GPU Venus (Apple M4 Max)`.

Venus on macOS is experimental. OpenGL (virgl) remains the stable path for the
desktop itself.

To play Windows games this way (Steam and Proton under FEX-Emu, DirectX 12
through vkd3d-proton), follow the
[Gaming on macOS](https://vee.benehiko.com/macos-gaming/) guide.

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

To try a QEMU bundle other than the managed one, such as a CI test build,
unpack it anywhere and point the VM at its binary:

```sh
vee config mydesk --qemu-binary ~/.vee/qemu-test/bin/qemu-system-aarch64
vee stop mydesk && vee start mydesk
# back to the managed bundle:
vee config mydesk --qemu-binary=
```

To pass an environment variable to the VM's QEMU process, and so to the
render server and MoltenVK, use `--qemu-env`. Repeat it for several; a name
already set is replaced. For example, MoltenVK's debug mode names the Metal
encoder that failed when a GPU command times out:

```sh
vee config mydesk --qemu-env MVK_CONFIG_DEBUG=1
vee stop mydesk && vee start mydesk
# remove it again:
vee config mydesk --qemu-env-unset MVK_CONFIG_DEBUG
```

## The bundle

`scripts/build-qemu-macos.sh` builds the stack that makes this work:

| Component | Source | Why |
|-----------|--------|-----|
| virglrenderer | [utmapp/virglrenderer](https://github.com/utmapp/virglrenderer) `macos-next`, built with `-Dvenus=true -Drender-server-worker=process` | Talks to the render server over a stream socket (macOS has no `AF_UNIX` `SOCK_SEQPACKET`), keeps kqueue descriptors blocking, emulates dma-buf export, and spawns a fresh worker process for each Venus context (fork and exec), which keeps contexts isolated and lets MoltenVK reach Metal's shader compiler service |
| virglrenderer | `scripts/patches/virglrenderer-utm-resource-lookup-race.patch` | Reads a resource's table entry while still holding the resource lock. Without it, a ring thread can look up a resource while the context thread adds another and rehashes the table, and the context dies with `invalid res_id` or `failed to look up object`. Mesa's multi-ring Venus (24.2 and later) hits this often, because it creates and destroys a ring for each guest thread |
| virglrenderer | `scripts/patches/virglrenderer-keep-failed-pipelines.patch` | Keeps the guest alive when MoltenVK fails to build a pipeline, for example one whose shader uses a 64-bit atomic add on a buffer. Mesa creates most pipelines without waiting for the answer, so it never learns of the failure and binds the pipeline anyway. Without the patch, that bind names an object the host never registered, and the guest loses its device (`vkCmdBindPipeline resulted in CS error` in `qemu.log`). With it, the host registers an empty pipeline, logs `vkCreateGraphicsPipelines failed` or `vkCreateComputePipelines failed` once for it, ignores binds of it, and drops the draws and dispatches that would use it until the command buffer binds a working pipeline. The game runs on with those draws missing |
| virglrenderer | `scripts/patches/virglrenderer-qos-boost.patch` | Runs every thread of the render server and its context workers at user-interactive QoS, and spawns them as a UI application, as `taskpolicy -a` does. Under thermal pressure macOS moves lower-QoS threads to the efficiency cores and keeps them there; without the UI role the threads stay at priority 31. `VEE_QOS_BOOST=0` in QEMU's environment, which `vee config <vm> --qos-boost=false` sets, turns it off |
| virglrenderer | `scripts/patches/virglrenderer-pipeline-threads.patch` | Builds the pipelines that a guest creates without waiting for the answer on up to four threads of their own, so the ring that carries the game's drawing does not stop for Metal's compiler. Drawing waits only when it binds a pipeline that is not ready, and `qemu.log` records each wait of 1 ms or more (`bind waited`). `VEE_PIPELINE_THREADS` in QEMU's environment sets the number of threads, at most 16; `0` turns the patch off. The `qemu-11.1.4-vee7` bundle does not have this patch |
| virglrenderer | `scripts/patches/virglrenderer-ring-idle-recheck.patch` | Keeps a lost wake-up from freezing a program. The guest driver wakes a sleeping ring thread with a notify, sends at most one per ms, and sends none while it waits for space in the ring. Onimusha: Way of the Sword was found frozen with a full ring and every ring thread asleep. A sleeping ring thread now looks at the ring itself, after 2 ms at first and down to every 100 ms. The `qemu-11.1.4-vee7` bundle does not have this patch |
| MoltenVK | [utmapp/MoltenVK](https://github.com/utmapp/MoltenVK) | Imports sync-file semaphores, which Venus needs to expose `VK_KHR_swapchain`, and adds geometry shaders and transform feedback |
| QEMU | 11.1.4 plus `scripts/patches/qemu-11.1.4-venus-blob-alignment.patch` | Maps Venus blobs whose offsets are not host-page aligned, and adds the HVF `ipa-granule` option |
| QEMU | `scripts/patches/qemu-11.1.4-display-pacing.patch` | Polls for completed GL fences every 1 ms instead of 10 ms (macOS has no eventfd, so this poll is the only way a GL fence reaches the guest), and redraws the window at the screen's refresh rate |
| QEMU | `scripts/patches/qemu-11.1.4-cocoa-no-app-nap.patch` | Keeps App Nap from coalescing QEMU's timers once the window is in the background, which otherwise delays guest timer interrupts by up to 200 ms |
| QEMU | `scripts/patches/qemu-11.1.4-hvf-blob-subregion.patch` | Maps Venus blobs into guest memory as subregions under HVF; a blob mapped in place with `MAP_FIXED` stays invisible to an HVF guest |
| QEMU | `scripts/patches/qemu-11.1.4-qos-boost.patch` | Runs QEMU's main thread and every thread QEMU starts, the vCPUs and the main loop among them, at user-interactive QoS. The same switch as the render server's patch turns it off |
| QEMU | `scripts/patches/qemu-11.1.4-virtio-gpu-backing-entries.patch` | Accepts up to 262144 pieces of guest memory for one resource instead of 16384. With fragmented guest memory a large texture upload exceeded the old limit, and the program that sent it lost its GL context; KDE then showed no wallpaper or panel after login |
| SPIRV-Cross | [utmapp/SPIRV-Cross](https://github.com/utmapp/SPIRV-Cross) at the revision MoltenVK pins, plus `scripts/patches/spirv-cross-utm-msl-robust-access.patch` | Fixes MSL that Metal rejects when robust buffer access is on: struct zero values, bounds checks on buffer device addresses, descriptor arrays and variables that are not buffers, and a few casts. DXVK's fixed-function Direct3D 9 vertex shader needs it: without the last check fixed, Tomb Raider: Underworld crashed while loading |
| SPIRV-Cross | `scripts/patches/spirv-cross-msl-int64-atomic-min-max.patch` | Translates a 64-bit `OpAtomicUMax` or `OpAtomicUMin` on a buffer, when the shader ignores its result, to Metal's `atomic_max_explicit` or `atomic_min_explicit` on `device atomic_ulong`. Metal has no other 64-bit atomic, so every other one still fails with a clear error |
| SPIRV-Cross | `scripts/patches/spirv-cross-copy-object-access-chain.patch` | Keeps the access-chain flag on an `OpCopyObject` of an access-chain pointer; without it a store through the copy comes out as `*arr[i] = x`, which Metal rejects |
| SPIRV-Cross | `scripts/patches/spirv-cross-msl-color-depth-images.patch` | Declares an image that a shader samples both plainly and with a depth comparison as a color texture, and casts it to a depth texture for the comparisons only. SPIRV-Cross declared it as a depth texture, through which Metal returns red in all four components. DXVK 3 compiles Direct3D 9 shaders this way, so Direct3D 9 games rendered greyscale and washed out |
| SPIRV-Cross | `scripts/patches/spirv-cross-msl-workgroup-zero-init.patch` | Declares `gl_WorkGroupSize` when a compute shader zeroes a shared-memory array or struct, because the zeroing loop steps by it. DXVK zeroes shared memory in Direct3D 11 compute shaders, so Metal rejected them and Control in Direct3D 11 mode lost its device right after the main menu |
| SPIRV-Cross | `scripts/patches/spirv-cross-msl-single-exit-loops.patch` | Adds the option `single_exit_loops`, which emits every loop as `for (;;)` and sends a break from the middle of a loop through a check at its top. Without its optimizer, Metal can lose the threads that take such a break: they skip the rest of the shader, and the GPU reports no error. MoltenVK sets the option only when it rebuilds a compute pipeline with the optimizer off |
| SPIRV-Cross | `scripts/patches/spirv-cross-msl-draw-index.patch` | Translates the `DrawIndex` builtin (`gl_DrawID`), which SPIRV-Cross refused, into a read from a buffer that MoltenVK binds. MoltenVK reports `shaderDrawParameters`, so DXVK uses it: its HUD vertex shader reads `gl_DrawID`. Without the patch the pipeline failed to build, and Venus guests aborted when they bound it; Tomb Raider: Underworld died seconds after start with `DXVK_HUD` set |
| SPIRV-Cross | `scripts/patches/spirv-cross-msl-buffer-offset-wrap.patch` | Wraps buffer offsets at 32 bits, as Direct3D does. dxil-spirv turns a wrapped byte offset into an element index past 2^30, which Metal added to a 64-bit pointer, so the shader read 4 GB past the right address. Onimusha: Way of the Sword works out the group counts of its scenery and shadow dispatches that way. The `qemu-11.1.4-vee7` bundle does not have this patch |
| SPIRV-Cross | `scripts/patches/spirv-cross-msl-coherent-access.patch` | Declares a storage buffer `coherent` in Metal when a shader marks single loads or stores of it as coherent, as dxil-spirv does for `globallycoherent` buffers. SPIRV-Cross ignored those marks. The `qemu-11.1.4-vee7` bundle does not have this patch |
| MoltenVK | `scripts/patches/moltenvk-utm-deferred-release.patch` | Keeps a destroyed buffer, image, view, sampler or heap alive, and in the residency set, until the command buffers created before its destruction complete; vkd3d-proton leaves such resources in descriptors, and Metal aborts GPU work that references a resource outside the residency set |
| MoltenVK | `scripts/patches/moltenvk-int64-atomic-min-max.patch` | Reports `shaderBufferInt64Atomics` on Apple9 GPUs (and Apple8 GPUs with Mac2), which have 64-bit atomic min and max, so vkd3d-proton reports D3D12 `AtomicInt64OnDescriptorHeapResourceSupported`; recent Capcom RE Engine games refuse to start without it. A shader that uses any other 64-bit atomic fails to build its pipeline. `MVK_CONFIG_INT64_ATOMIC_MIN_MAX=0` turns the feature off |
| MoltenVK | `scripts/patches/moltenvk-draw-indirect-count.patch` | Implements `vkCmdDrawIndirectCount` and `vkCmdDrawIndexedIndirectCount`, which MoltenVK left empty, and reports `drawIndirectCount`. A compute kernel zeroes the draws past the count before MoltenVK encodes the maximum number of indirect draws. Without it vkd3d-proton drops every D3D12 `ExecuteIndirect` that takes a count buffer, and GPU-driven games render wrong or hang the GPU |
| MoltenVK | `scripts/patches/moltenvk-depth-clip-enable.patch` | Reports `VK_EXT_depth_clip_enable`, which MoltenVK implements but did not advertise. DXVK 3.2 and later refuses a device without it, so Direct3D 8 to 11 games did not start on stock Proton |
| MoltenVK | `scripts/patches/moltenvk-compile-as-msl30-first.patch` | Compiles each shader as MSL 3.0 first, and as the version MoltenVK picked (4.0 on macOS 26 and later) only if that fails. Metal took 62 ms instead of 231 ms on average over 120 Direct3D 9 shaders, so a game stalls for less time when it first draws with a new shader. `MVK_CONFIG_COMPILE_AS_MSL30_FIRST=0` turns it off |
| MoltenVK | `scripts/patches/moltenvk-indirect-count-before-render-pass.patch` | Runs the indirect-count kernels of a render pass in one compute pass before the render pass begins, so the draws no longer end and restart the Metal render pass. On a tile-based GPU each restart stores and reloads every attachment; Onimusha: Way of the Sword restarted its render passes about 470 times a frame without it |
| MoltenVK | `scripts/patches/moltenvk-rebind-descriptor-sets.patch` | Binds descriptor sets again after one of MoltenVK's own commands, such as `vkCmdFillBuffer`, replaces them. Without it the next dispatch reads that command's buffers |
| MoltenVK | `scripts/patches/moltenvk-dispatch-indirect-barrier.patch` | Makes `vkCmdDispatchIndirect` wait for a barrier on its arguments. MoltenVK applied the `DRAW_INDIRECT` stage to draws only |
| MoltenVK | `scripts/patches/moltenvk-dispatch-indirect-limit.patch` | Drops an indirect dispatch of more than 65535 groups in any dimension, and reports that limit. Without it a garbage group count can hang the Mac's GPU |
| MoltenVK | `scripts/patches/moltenvk-retry-compute-without-optimizer.patch` | Builds a compute pipeline again with Metal's optimizer off when Metal fails to compile it. A light-culling shader in Control crashes Metal's compiler, and the game crashed when it first used the pipeline. The shader can run many times slower this way, so only pipelines that failed use it, and MoltenVK logs a warning for each. The rebuild converts the shader with `single_exit_loops`, because without the optimizer Metal can drop the end marker of the light lists that Control's Direct3D 11 light culler writes |
| MoltenVK | `scripts/patches/moltenvk-pipeline-cache-format.patch` | Writes the shader options that vee and UTM add into the pipeline cache. Without them a cached shader never matched on Apple9 GPUs, so every run compiled each shader again and the cache grew by a copy. Folds a vee format number into `pipelineCacheUUID`, so MoltenVK ignores a cache that another vee build wrote |
| MoltenVK | `scripts/patches/moltenvk-draw-index.patch` | Binds the draw index buffer for vertex shaders that read `gl_DrawID`: 0 for a direct draw, and each draw's index in the draw loop that emulates a multi-draw `vkCmdDrawIndirect` or `vkCmdDrawIndexedIndirect`, including the count variants |
| MoltenVK | `scripts/patches/moltenvk-mipmapped-texture-atomics.patch` | Runs atomics on storage images that have mip levels. MoltenVK asked Metal for texture atomics only on images with one level, and on an M4 Max every atomic on an array image with mip levels was lost. The `qemu-11.1.4-vee7` bundle does not have this patch |

The QEMU patch is a rebase of Lucas Amaral's series posted to qemu-devel in
March 2026. Both forks are pinned to the commits UTM ships.

### Licenses

QEMU's GPLv2 text and source pointer are in `share/licenses/qemu/`. Every
other component in the bundle is separately licensed: MoltenVK, SPIRV-Cross,
SPIRV-Tools, cereal and Vulkan-Headers (Apache-2.0, BSD-3-Clause and MIT),
virglrenderer and libepoxy (MIT), ANGLE (BSD), and the Homebrew libraries QEMU
links, several of them LGPL (glib, gnutls, nettle, gmp, libunistring and
others). `scripts/bundle-licenses-macos.sh` copies each component's license
texts into `share/licenses/<component>/` and writes
`share/licenses/THIRD-PARTY.md`, which lists every component's version,
license, source and vee patch. MoltenVK and SPIRV-Cross carry vee patches;
the patch files ship in `share/licenses/MoltenVK/patches/` and on the release
page. The release also attaches `third-party-sources-darwin-arm64.tar`, the
exact source tarball of each Homebrew library, as recorded in its keg's SBOM.
ANGLE's Homebrew keg ships no license file, so vee keeps a copy in
`scripts/licenses/angle/`.

## Known limitations

- **Native Wayland Vulkan windows can stall.** A Vulkan client that talks
  to GNOME directly over Wayland (`vkcube --wsi wayland`) sometimes never
  reaches the screen: GNOME keeps the window off every output and paces it
  at a few frames per second. The same client through Xwayland
  (`vkcube --wsi xcb`) runs at the display's refresh rate, and Proton
  games use Xwayland by default.
- **No immediate present mode on Wayland.** Mesa's Wayland driver offers
  FIFO and mailbox only, so `vkcube --present_mode 0` exits with an error.
- **x86 programs under FEX** need the x86-64 Mesa Venus driver inside FEX's
  x86 root filesystem; the aarch64 driver serves native programs only.
- **Proton games** need DXVK or vkd3d-proton on top of Venus. Treat each game
  as untested until it runs.

## Frame rate

With the bundle's pacing and App Nap patches, a Fedora 42 guest presents at
the display's refresh rate (120 Hz in vee's default mode) whether or not its
window is in front: `vkcube --wsi xcb` reaches 110 to 119 frames per second
and `glxgears` 120. When measuring, close GNOME's Activities overview first;
GNOME opens it at login, and windows inside it receive frames at a few
per second.

### When the Mac gets hot

A game keeps the Mac busy enough to heat it within a few minutes. Once macOS
reports thermal pressure, it moves work to the efficiency cores, and the frame
rate drops. From `qemu-11.1.4-vee7` on, QEMU and the render server run at
user-interactive QoS, the highest scheduling class, so macOS moves them back to
the performance cores sooner.

Control at 3024x1900, Direct3D 12, on an M4 Max with Game Mode on:

| | Mac cool | First minutes of throttling | After that |
|---|---|---|---|
| AC power, vee7 | 30 fps | 17 fps, on the efficiency cores | 25 fps, back on the performance cores |
| Battery, vee7 | 29 fps | 18 fps | 20 fps, mostly on the efficiency cores |
| Battery, earlier test build with the same boost injected at run time | 32 fps | 17 fps | 20 fps, mostly on the efficiency cores |

The figures are medians from Wine's `+fps` log, one run of 12 to 15 minutes
each. On battery, macOS kept the work on the efficiency cores with or without
the boost. Plug the Mac in and choose **High Power** in System Settings >
Battery for both the battery and the power adapter; each has its own setting.

`vee config <vm> --qos-boost=false` turns the boost off, and the next start
runs QEMU without it.

## Guest Mesa with vee's Venus patches

vee carries one patch for the guest's Mesa 26.2.8. It removes a bottleneck in
descriptor set updates. Releases up to `1.vee2` had a second patch, which later
ones leave out; see [Pipelines the Mac cannot build](#pipelines-the-mac-cannot-build).

### Descriptor set updates

Stock Mesa limits Direct3D 12 games on Venus. Every Vulkan call that goes
to the host takes one mutex, the ring mutex in Mesa's
`src/virtio/vulkan/vn_ring.c`. vkd3d-proton and DXVK update descriptor sets
at a high rate from many threads, and each update was one trip through that
mutex. In Elden Ring, seven render threads queued on it, the host's ring
thread idled half the time, and the Mac's GPU was busy about a third of the
time at 20 frames per second.

`mesa-26.2.8-venus-batch-set-updates.patch` fixes this. Each thread collects its
descriptor set updates in its own buffer, and any other command bound for
the ring first sends every thread's buffer, so the host sees the calls in
the order the application made them. Elden Ring (x86-64 driver under FEX,
Apple M4 Max) went from 15 to 21 frames per second without the patch to 34
to 40 with it. `VN_PERF=no_set_update_batching` turns the batching off for
comparison.

Two earlier designs were measured and dropped. Making the ring mutex spin
before it sleeps (glibc's adaptive mutex) gained a few frames per second at
best, within run-to-run noise. Letting asynchronous commands skip the mutex,
each reserving its place in the ring with one atomic add, lowered Elden Ring
to 18.9 frames per second: a writer preempted between reserving and
publishing stalls every later writer. Both kept one ring command per
update; the patch cuts the number of trips through the mutex instead.

### Pipelines the Mac cannot build

Stock Venus creates a pipeline without waiting for the host when the
calling thread created the device, a command pool or a descriptor pool,
or submitted work to a queue. `vkCreateGraphicsPipelines` and
`vkCreateComputePipelines` then return success at once. When MoltenVK
cannot translate one of the pipeline's shaders to Metal, the host creates
nothing for that handle, and the application's next `vkCmdBindPipeline`
names an unknown object. The host then stops serving the application, which
hangs or aborts; Wine reports `EXCEPTION_WINE_ASSERTION`. The Mac's
`qemu.log` shows the sequence:

```text
[mvk-error] VK_ERROR_INITIALIZATION_FAILED: Vertex shader function could not be compiled into pipeline.
vkr: failed to look up object 12 of type 19
vkr: vkCmdBindPipeline resulted in CS error
vkr: ring_submit_cmd: vn_dispatch_command failed
```

From `qemu-11.1.4-vee7` on, the host handles this.
`virglrenderer-keep-failed-pipelines.patch` keeps an empty pipeline for the
handle and drops the draws that use it.

Mesa release `1.vee2` also carried `mesa-26.2.8-venus-sync-pipeline-create.patch`,
which made both calls wait for the host on every thread. In Onimusha: Way of the
Sword that held up one game thread for a median of 331 ms per pipeline once the
save had loaded. Release `1.vee3` leaves the patch out, and the median is under
1 ms. Use
`1.vee3` only with `qemu-11.1.4-vee7` or later: on an older bundle, a pipeline
the Mac cannot build ends the game.

`virglrenderer-pipeline-threads.patch` needs `1.vee3` or stock Mesa in the guest.
It takes only creates that do not wait, and `1.vee2` always waits.

### Building the packages

`scripts/build-mesa-rpm.sh` rebuilds Fedora 45's `mesa` 26.2.8 packages
with the patch, in a container, as release `1.vee3`. Build each
architecture the guest needs: `x86_64` for the driver inside FEX's x86 root
filesystem, which Proton games load, and `aarch64` for native programs and
for games that use FEX's Vulkan thunk.

```sh
sh scripts/build-mesa-rpm.sh x86_64    # writes ./mesa-rpms-x86_64
sh scripts/build-mesa-rpm.sh aarch64   # writes ./mesa-rpms-aarch64
```

The script runs with the first of docker, nerdctl and podman that works
(`ENGINE=podman` picks one) and caps the container at four CPUs (`CPUS=8`
changes that). On a Mac, the x86_64 build runs under emulation
and takes much longer than the aarch64 one.

FEX's root filesystem has no package database, so replace the x86_64
driver file there directly, and keep the original:

```sh
R=~/.fex-emu/RootFS/Fedora_45
mkdir -p /tmp/mesa-x86 && cd /tmp/mesa-x86
rpm2cpio ~/mesa-rpms-x86_64/mesa-vulkan-drivers-26.2.8-1.vee3.fc45.x86_64.rpm | cpio -idm ./usr/lib64/libvulkan_virtio.so
chmod u+w "$R/usr/lib64"
cp -p "$R/usr/lib64/libvulkan_virtio.so" "$R/usr/lib64/libvulkan_virtio.so.stock"
install -m 0555 usr/lib64/libvulkan_virtio.so "$R/usr/lib64/libvulkan_virtio.so"
chmod u-w "$R/usr/lib64"
```

Replace the file in place rather than selecting a driver with
`VK_DRIVER_FILES`. With that variable set, even to the stock driver,
vkd3d-proton rejects the device for Direct3D feature level 12_0 and Elden
Ring crashes at start.

Install the aarch64 packages in the guest. `mesa-vulkan-drivers` requires
the same release of `mesa-filesystem`, so upgrade the whole installed set:

```sh
sudo dnf upgrade ./mesa-rpms-aarch64/*.rpm
```

To undo, move `libvulkan_virtio.so.stock` back, and run
`sudo dnf downgrade mesa-vulkan-drivers mesa-filesystem` (and the other mesa
packages it names).

## Where a game's frame time goes

These measurements come from an Apple M4 Max host and a Fedora 45 guest,
with the descriptor set patch above in the x86-64 driver and Proton games running
under FEX.

**Elden Ring** runs at 34 to 43 frames per second with the GPU about 55%
busy; identical runs differ by up to 9 frames per second. Its main thread
now sets the pace. A `perf` profile of that thread spends 59% in the game's
own code, 17% in the guest kernel (waking other threads, about 4,000
`FUTEX_WAKE` calls a second), 10% in Wine's ntdll, 1.5% in the Venus
driver and 1% in vkd3d-proton. FEX translates the game's x86 code, so this
is emulation cost, and no Venus change removes it. Three changes were
measured and dropped: FEX's `HALFBARRIERTSOENABLED=0` and
`DYNAMICL1CACHE=1` stayed within the noise, and the guest kernel option
`nohlt` lowered the frame rate while QEMU used twice the host CPU. Elden
Ring also crashed at start with ntsync loaded. A missing
`VKD3D_FEATURE_LEVEL` causes the same crash and may be the real reason, but
ntsync has not been tested again, so leave the module unloaded.

**Onimusha: Way of the Sword** plays at 14 to 17 frames per second on vee
0.12.0. With the four MoltenVK patches that `qemu-11.1.4-vee7` adds
(`indirect-count-before-render-pass`, `rebind-descriptor-sets`,
`dispatch-indirect-barrier` and `dispatch-indirect-limit`), a test build with
extra diagnostics averaged 35 frames per second over a 92-second walk through a
cave, with the GPU about 62% busy. In that build a 30-second trace had a freeze
of 6.3 seconds.

- **Shader compiles.** Two ring threads spend about 90% of their time in
  `vkCreateGraphicsPipelines`, waiting for Metal's compiler. Venus also sends some
  compiles down the ring that carries the game's drawing, and those freeze the
  picture. Metal compiles faster when more threads ask: 64 test pipelines took
  9.7 seconds from two threads and 2.7 seconds from eight.
  `MVK_CONFIG_SHOULD_MAXIMIZE_CONCURRENT_COMPILATION` made no difference.

  These recordings use FEX's Vulkan thunk, the aarch64 driver and the vee7
  bundle. The last one replaces the bundle's render server with one that has
  `virglrenderer-pipeline-threads.patch`:

  | Guest Mesa | Pipeline threads | Longest freeze | Recorded |
  |---|---|---|---|
  | `1.vee2` | no | 6.1 s | 2 minutes |
  | `1.vee3` | no | 1.4 s | 1 minute |
  | `1.vee3` | yes | 0.35 s | 2 minutes |

  The routes differed and Metal's cache was warmer in each later recording, so
  part of the gain may come from the cache. In a one-minute sample of the second
  setup, the drawing ring spent 36% of its time building pipelines. With the
  threads, it spent 8.5% of a 30-second sample waiting for one. Standing still in
  one spot, the game ran at 40.8 frames per second without the threads and 40.1
  with them.

  Freezes of up to 0.9 seconds remain. They come from single pipelines that the
  game draws with 5 to 30 ms after it creates them.
  [Game frame rates and latency on Venus](venus-game-measurements.md) has every
  recording, with frame times and pipeline waits.
- **Submission.** The ring thread that carries the game's drawing spends half
  its time inside `vkQueueSubmit2`, where MoltenVK encodes the Metal commands.
  Moving that work to another thread with
  `MVK_CONFIG_SYNCHRONOUS_QUEUE_SUBMITS=0` gained nothing: 34.2 frames per
  second, against 35.4 without it.
- **Heat.** The game takes an M4 Max laptop to 100 °C within about two minutes.
  macOS then cuts its power, in one session from 77 W to 44 W, and the frame rate
  falls too. `pmset -g therm` showed no warning. After that the GPU runs at about
  90% of what it can do, while the VM's CPUs and memory have room to spare.

### When Onimusha never finishes loading

Sometimes a save never finishes loading. The loading screen keeps moving, but one
game thread uses a whole core and calls only `getrusage` and `sched_yield`. It
waited over 15 minutes once and did not recover. The shader compiler is idle
meanwhile, no pipeline is waited for, and the VM has memory to spare.

It happens with and without FEX's Vulkan thunk, and the cause is unknown. In one
case the graphics settings had been saved about 15 seconds earlier. Nothing is left
over once the game is closed, so close it and start it again. To tell this hang from
a slow load, find the busy thread with `top -H` in the guest and count its calls:

```sh
sudo perf trace -s -t <thread id> -- sleep 3
```

### Why Onimusha hangs the GPU

Onimusha draws small scenery, foliage and some shadows with compute shaders, and
another shader works out how many groups each of those dispatches needs. For half
of its 512 entries, that shader computes a buffer index just past 2^30 and relies
on the byte offset wrapping at 32 bits. SPIRV-Cross indexes a 64-bit pointer in
Metal, so the shader reads 4 GB past the right address. It finds one of two
things:

- **Zero,** where no memory is mapped. The game draws nothing for that entry, so
  scenery and shadows can be missing.
- **Garbage,** where other data is mapped. One dispatch asked for 2,943,766,798
  groups; normal ones stay near 13,000. Dispatches that large are the likely
  cause of the hangs.

`moltenvk-dispatch-indirect-limit.patch` drops the garbage dispatches, which
guards the GPU. `spirv-cross-msl-buffer-offset-wrap.patch` corrects the read
itself: it wraps the index, so the shader reads the right address. A Vulkan test
in the guest that reads 64 values through wrapped offsets got none right without
the patch and all 64 with it, for buffer device addresses and for descriptors.

An earlier version of this fix was left out because the one save load tried with
it had not finished after 17 minutes. Saves also stop loading without it, as
described above, and with this patch the save loaded in each of three starts. The
patch changes the Metal code of most shaders, so every game compiles its shaders
again once.

The patch does not cure the flashing shadows. While the camera moves, shadows
vanish and the area is fully lit; they return when the camera stops. The cause is
not known yet. These make no difference:

- the game's frame generation, anti-aliasing and contact shadow settings
- vkd3d-proton's `single_queue`
- a test build of MoltenVK in which every Metal encoder waits for all earlier ones
  and `indirect-count-before-render-pass` is off
- `moltenvk-mipmapped-texture-atomics.patch`

`ShadowCacheEnable=false` in the game's `config.ini` seemed to help a little.

Any patch that changes the generated Metal code must also change MoltenVK's
`pipelineCacheUUID`. MoltenVK derives it from its Git commit, which vee's patches
leave alone, so a game would keep the old code in its own cache.

Turning MoltenVK's fast math off does not prevent the hang, but every measurement
above ran with it off:

```sh
vee config mydesk --qemu-env MVK_CONFIG_FAST_MATH_ENABLED=0
```

To find the limit in another game, compare three views at once:

- Host GPU: `ioreg -r -c IOAccelerator -d 1 | grep 'Device Utilization'`.
- Host render server: `sample <pid> 5` on the busiest
  `virgl_render_server --worker` process. Each `vkr-ring` thread serves one
  guest thread; a ring thread that is rarely idle limits the game.
- Guest threads: `top -H` and `sudo perf trace -s -p <pid>`. For a `perf`
  profile of x86 code under FEX, start the game with
  `FEX_BLOCKJITNAMING=1 FEX_DISKCACHE=0`. FEX then writes
  `/tmp/perf-<pid>.map`, which names each translated block after its x86
  address; match that address to a module in `/proc/<pid>/maps`.

## Troubleshooting

- `~/.vee/vms/<vm>/qemu.log` holds QEMU's and the render server's output.
  `failed to map(fixed) virgl resource: Invalid argument` means QEMU ran
  without `ipa-granule=4k`; `Unable to reach MTLCompilerService` means the
  render server forked its workers without exec (an upstream virglrenderer build rather than UTM's).
- `vulkaninfo` without a Venus device but with `llvmpipe` means the guest fell
  back to software Vulkan: check that `gpu.venus` is on and the VM was
  restarted after turning it on.
