---
title: DirectX 12 games
weight: 10
---

This page sets up a Fedora desktop VM that runs Windows DirectX 12 games from
Steam on the Mac's GPU. Proton translates DirectX 12 to Vulkan with
vkd3d-proton, FEX-Emu runs the x86-64 game on the arm64 guest, and the guest's
Venus driver hands the Vulkan calls to MoltenVK on the Mac, which turns them
into Metal. See [Vulkan (Venus) on macOS](https://github.com/Benehiko/vee/blob/main/docs/venus-macos.md)
for how the Venus path itself works.

## Requirements

- An Apple Silicon Mac on **macOS 26 or later**. Venus maps guest memory at 4K
  granularity, which Hypervisor.framework allows only from macOS 26.
- vee's QEMU bundle **`qemu-11.1.4-vee5` or later**. vee downloads it on its
  own. Earlier bundles lose the Vulkan context partway through a game
  (vee4), abort DirectX 12 games with an `Invalid Resource` error (vee3), or
  ship no Venus render server at all (vee2 and older). `qemu-11.1.4-vee7`,
  which vee 0.13.0 downloads, keeps a game running when Metal cannot compile
  one of its shaders.
- Disk space: Steam, Proton and the x86-64 root filesystem take about 15 GB
  before any game; Elden Ring takes another 70 GB.

## 1. Create the VM

Games want memory and cores. Give the VM most of what the Mac can spare:

```sh
vee create gamer --template desktop --distro fedora --distro-version 45 \
  --gpu-mode virtio --gpu-venus --cpus 8 --memory 32G
vee wait gamer --cloud-init
vee stop gamer && vee start gamer        # boot into the desktop
vee resize gamer 200G --yes              # room for Steam games
```

Check that the guest sees the Mac's GPU:

```sh
vee ssh gamer -- vulkaninfo --summary | grep deviceName
#   deviceName = Virtio-GPU Venus (Apple M4 Max)
```

If it reports only `llvmpipe`, the guest fell back to software Vulkan; see
[Troubleshooting](#troubleshooting).

## 2. Install FEX-Emu

Fedora packages FEX and an x86-64 Fedora root filesystem for it, but only up
to FEX 2604. This guide was tested with FEX 2612, which also fixes bugs in
FEX's Vulkan thunk, so rebuild Fedora's package at 2612 with vee's script.
The script also patches FEX to support Syscall User Dispatch, which Wine uses
to catch copy protection that calls the Windows kernel directly; without it,
such games crash seconds after they start. It builds in a container of the
guest's Fedora release and takes about 15 minutes. Run these in the guest
(`vee ssh gamer`):

```sh
sudo dnf install -y podman fex-emu-rootfs-fedora erofs-utils
curl -fsSLO https://raw.githubusercontent.com/Benehiko/vee/main/scripts/build-fex-rpm.sh
sh build-fex-rpm.sh
sudo dnf install -y ./fex-rpms/fex-emu-2612*.rpm ./fex-rpms/fex-emu-filesystem-2612*.rpm \
  ./fex-rpms/fex-emu-utils-2612*.rpm ./fex-rpms/fex-emu-thunks-2612*.rpm
rpm -q fex-emu                                 # fex-emu-2612-0.vee2.fc45.aarch64
```

If `qemu-user-static` is installed, its handlers claim x86 binaries before
FEX does. Turn them off so FEX runs every x86 program:

```sh
for f in qemu-x86_64-static qemu-i386-static; do
  sudo ln -sf /dev/null /etc/binfmt.d/$f.conf
done
sudo systemctl restart systemd-binfmt
ls /proc/sys/fs/binfmt_misc/ | grep FEX       # FEX-x86 and FEX-x86_64
```

## 3. Bring the x86-64 Mesa up to date

Games inside FEX load the **x86-64** Venus driver from FEX's root filesystem,
not the guest's own aarch64 one. The packaged root filesystem carries an older
Mesa whose Venus driver lacks extensions vkd3d-proton needs. Unpack the root
filesystem into your home directory and install the x86-64 Mesa that matches
the guest's:

```sh
R=~/.fex-emu/RootFS/Fedora_45
mkdir -p ~/.fex-emu/RootFS
fsck.erofs --extract=$R --no-preserve /usr/share/fex-emu/RootFS/default.erofs
echo '{"Config": {"RootFS": "Fedora_45"}}' > ~/.fex-emu/Config.json

mkdir -p /tmp/mesa-x86 && cd /tmp/mesa-x86
dnf download --forcearch=x86_64 --arch=x86_64 \
  mesa-vulkan-drivers mesa-filesystem libdrm \
  libwayland-client libwayland-server libwayland-cursor libwayland-egl
chmod -R u+w $R
rmdir $R/home
for p in *.rpm; do (cd $R && rpm2cpio /tmp/mesa-x86/$p | cpio -idmu --quiet); done
chmod -R a-w $R
```

The image unpacks read-only, so the copy needs write access, and the last
line takes it away again. FEX overlays the root filesystem on the guest's own
files, so remove the empty `/home` the image ships: with it in place, Steam's
container creates its folders inside the copy instead of your home directory,
and Steam and games then see empty copies of their own folders and fail to
find installed games.

Confirm that an x86-64 program sees Venus:

```sh
dnf download --forcearch=x86_64 --arch=x86_64 vulkan-tools
mkdir vt && (cd vt && rpm2cpio ../vulkan-tools-*.rpm | cpio -idm --quiet)
FEXInterpreter vt/usr/bin/vulkaninfo --summary | grep -E 'deviceName|driverInfo'
#   deviceName = Virtio-GPU Venus (Apple M4 Max)
#   driverInfo = Mesa 26.2.8                   (same as: rpm -q mesa-vulkan-drivers)
```

## 4. Install Steam

Valve's Steam launcher is x86-only. Install it into `~/.local`:

```sh
mkdir -p ~/steam-launcher && cd ~/steam-launcher
curl -fsSL -o steam_latest.tar.gz https://repo.steampowered.com/steam/archive/stable/steam_latest.tar.gz
tar xzf steam_latest.tar.gz
make -C steam-launcher install-bin install-icons install-bootstrap install-desktop PREFIX=$HOME/.local
```

Steam's web helper runs inside Valve's pressure-vessel container, which must
reach FEX's server process. Save this wrapper as `~/.local/bin/steam-fex` and
make it executable (`chmod +x ~/.local/bin/steam-fex`):

```sh
#!/bin/sh
# Run Valve's x86 Steam launcher under FEX-Emu.
# FEX reserves a huge address space; a core dump of a crashed Steam
# process would take minutes and tens of GB to write.
ulimit -c 0
: "${XDG_RUNTIME_DIR:=/run/user/$(id -u)}"
# FEXServer stays in the foreground without a terminal, so background it.
FEXServer -p 300 >/dev/null 2>&1 &
sock="$XDG_RUNTIME_DIR/$(id -u).FEXServer.Socket"
i=0; while [ ! -S "$sock" ] && [ $i -lt 50 ]; do sleep 0.1; i=$((i+1)); done
# Share the server's socket into Steam's container.
export PRESSURE_VESSEL_FILESYSTEMS_RW="$sock${PRESSURE_VESSEL_FILESYSTEMS_RW:+:$PRESSURE_VESSEL_FILESYSTEMS_RW}"
exec FEXBash -c 'exec "$HOME/.local/bin/steam" "$@"' steam "$@"
```

Start Steam from a terminal **in the VM's desktop** (open it with
`vee view gamer`), not over SSH, so it inherits the session's display:

```sh
steam-fex
```

The first start downloads Steam's runtime and takes several minutes under
emulation. Sign in when the window appears.

## 5. Install Proton with Venus support

Stock Proton's vkd3d-proton and DXVK expect a few Vulkan features MoltenVK
does not provide, and stop before the game renders. A Proton build for Venus
on macOS needs these changes:

| Component | Change |
|-----------|--------|
| DXVK | Accepts a device without `depthClipEnable` and falls back to depth clamp |
| vkd3d-proton | Treats transform feedback queries as optional |
| vkd3d-proton | Relaxes the single-texel buffer alignment check when descriptor buffers are absent |
| vkd3d-proton | Query resolve and decompression shaders read plain `uint` words, which MoltenVK's shader translation handles |

[Veneer](https://github.com/Benehiko/veneer) keeps these changes as patches
and builds them (see its
[translators guide](https://github.com/Benehiko/veneer/blob/main/docs/translators.md)):

```sh
git clone https://github.com/Benehiko/veneer && cd veneer
nix develop .#translators      # x86_64 Linux; the MinGW toolchain comes from Nix's cache
make translators               # dist/translators/dxvk-*-venus.tar.gz, vkd3d-proton-*-venus.tar.zst
```

In the VM, install **Proton Experimental** from Steam's library, copy it
into a tool of its own, then swap in the patched DLLs:

```sh
C=~/.local/share/Steam/compatibilitytools.d/Proton-venus
cp -a ~/.local/share/Steam/steamapps/common/"Proton - Experimental" "$C"
cat > "$C/compatibilitytool.vdf" <<'VDF'
"compatibilitytools"
{
  "compat_tools"
  {
    "Proton-venus"
    {
      "install_path" "."
      "display_name" "Proton Experimental (Venus)"
      "from_oslist"  "windows"
      "to_oslist"    "linux"
    }
  }
}
VDF
```

Extract the two archives, then copy `x64/*.dll` over
`$C/files/lib/wine/dxvk/x86_64-windows/` and
`$C/files/lib/wine/vkd3d-proton/x86_64-windows/`, and `x32/*.dll` (DXVK) or
`x86/*.dll` (vkd3d-proton) over the matching `i386-windows/` directories.
Restart Steam, open the game's **Properties → Compatibility**, and pick
**Proton Experimental (Venus)**.

## 6. Launch the game

In the game's **Properties → General → Launch options**, steer DXVK and
vkd3d-proton to the Venus device, and pin vkd3d-proton's feature level:

```
VKD3D_FILTER_DEVICE_NAME=Venus DXVK_FILTER_DEVICE_NAME=Venus VKD3D_FEATURE_LEVEL=12_0 %command%
```

Without the two filters, DXVK and vkd3d-proton can pick the software
`llvmpipe` device that Mesa also offers. Without `VKD3D_FEATURE_LEVEL`,
vkd3d-proton under FEX now and then reports that the device lacks feature
level 12_0, and a game that requires it crashes during startup.

Start the game from Steam. The first launch compiles every shader through
MoltenVK and takes minutes; later launches reuse the cache. The CPU, not the
GPU, limits the frame rate under FEX: most of each frame goes to translating
the game's Vulkan calls, so the amount of scenery drawn matters far more than
the resolution. In Elden Ring on an M4 Max, 1920x1080 at the **Low** preset
runs at about 17 fps, and 1280x720 at half render scale gains less than a
frame per second. Cutting draw distance and grass density below what the Low
preset allows, which takes a mod, raises the same scene to about 25 fps. The
guest desktop costs a little too: a full-resolution 120 Hz desktop on a
Retina display runs the game about 1.5 fps slower than a 2048x1152 desktop
at 60 Hz.

To play with a controller, see [Game controllers]({{< relref "controllers" >}}).

## Full screen and sound

Open the VM window in full screen with **Cmd+F** (or **View → Enter
Fullscreen**), or have vee do it at every start:

```sh
vee config gamer --full-screen
vee stop gamer && vee start gamer
```

The guest desktop then takes the screen's full resolution. In the game, pick
**Fullscreen** at a resolution such as 1920x1080 rather than **Borderless**:
Proton scales a full-screen game up to the screen, so the game renders the
pixels you chose, while borderless renders at the desktop's resolution.

The desktop template gives the VM a sound card that plays through the Mac.
If a game is silent, check that the VM has one (`vee config gamer --audio`,
then restart the VM) and that the game was not launched muted.

### Game Mode

macOS Game Mode gives a full-screen game first claim on the CPU and GPU and
holds back background work. macOS grants it only to apps that declare
themselves games, and QEMU is a bare executable, so turn it on for the VM:

```sh
vee config gamer --game-mode
vee stop gamer && vee start gamer
```

vee then runs QEMU from a copy inside an app bundle marked as a game
(`gamemode/vee.app` next to the QEMU bundle), signed ad hoc with the same
entitlements as QEMU itself. With the VM window in full screen and in front,
the Game Mode icon appears in the menu bar.

### Heat and power

A game heats the Mac within a few minutes, and macOS then moves work to the
efficiency cores: in Control the frame rate fell from about 30 to about 17.
From `qemu-11.1.4-vee7` on, vee runs QEMU and its render server at the highest
scheduling class, so on AC power macOS moves them back to the performance cores
within a few minutes, and Control recovered to about 25. On battery it stayed
near 20. For the best frame rate:

- Plug the Mac in.
- In System Settings > Battery, choose **High Power** under both
  **On battery** and **On power adapter**. Each has its own setting.

`vee config gamer --qos-boost=false` turns the scheduling boost off; see
[Vulkan (Venus) on macOS](https://github.com/Benehiko/vee/blob/main/docs/venus-macos.md#when-the-mac-gets-hot).

## Troubleshooting

`vee debug trace <vm>` names what limits a running game's frame rate, and
`vee debug crashes <vm>` collects what a crash left behind; see
[vee debug]({{< relref "/commands/debug" >}}).

`~/.vee/vms/<vm>/qemu.log` on the Mac holds QEMU's, the render server's and
MoltenVK's output; start there.

- **The game runs on `llvmpipe` or reports no Vulkan device.** Check the
  launch options above, then run step 3's `FEXInterpreter vulkaninfo` check.
  An x86-64 Mesa older than the guest's aarch64 Mesa can fail to talk to
  the render server.
- **`Invalid Resource` in `qemu.log`, then the game exits.** The QEMU bundle
  predates `qemu-11.1.4-vee4`. Update vee, then stop and start the VM.
- **`failed to look up object` or `failed to set reply stream: invalid
  res_id` in `qemu.log`, then the game loses its device.** The QEMU bundle
  predates `qemu-11.1.4-vee5`. Update vee, then stop and start the VM. On an
  older bundle, `VN_PERF=no_multi_ring` in the launch options avoids it.
- **The game slows down the longer you play.** Check the guest for Windows
  processes left over from earlier sessions (`ps -eo pcpu,comm | grep
  '\.exe'` while no game runs). A `winedevice.exe` that outlives its game can
  spin at full speed on a core; end them before you start the game again.
- **`Shader library compile failed` in `qemu.log`.** MoltenVK could not turn
  one of the game's shaders into Metal. With `qemu-11.1.4-vee7` or later the
  game keeps running, `qemu.log` shows `vkCreateGraphicsPipelines failed` or
  `vkCreateComputePipelines failed`, and whatever that shader draws is missing.
  On older bundles the game loses its device. Report the shader in an issue
  with the log lines around the error (`vee logs gamer -n 300`).
- **`XPC_ERROR_CONNECTION_INTERRUPTED` in `qemu.log`.** Metal's shader
  compiler service stopped answering, and the shaders it was compiling fail
  as above. Starting the game again retries them.
- **"Unable to open connection to X" when starting Steam.** Steam was
  started outside the desktop session. Start it from a terminal in the VM
  window, or pass the session's `DISPLAY`, `WAYLAND_DISPLAY` and
  `XAUTHORITY`: Xwayland's `-auth` argument (`ps -o args= -C Xwayland`) names
  the right `XAUTHORITY` file.
- **`CmdDrawIndirect with geometry shader is not yet supported` in
  `qemu.log`.** MoltenVK skips those draws, so some effects are missing. The
  game keeps running.
- **The game crashes within seconds, and the Proton log (`PROTON_LOG=1`)
  shows `could not enable syscall user dispatch`.** FEX lacks vee's Syscall
  User Dispatch patch, so copy protection that calls the Windows kernel
  directly breaks. Rebuild FEX with step 2's script and check that
  `rpm -q fex-emu` reports `0.vee2` or later.
- **"Unsupported graphics card" naming
  `AtomicInt64OnDescriptorHeapResourceSupported`.** The game needs 64-bit
  atomic operations in shaders, which MoltenVK does not report in
  `qemu-11.1.4-vee5` and earlier. Later bundles report them on an M2 or
  newer. Recent Capcom RE Engine games, such as
  [Onimusha: Way of the Sword]({{< relref "games" >}}), stop here without them.
