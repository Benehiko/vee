# Prerequisites

System requirements to set up before creating your first VM.

## Required packages

| Package | Purpose |
|---------|---------|
| `qemu-system` | VM execution engine |
| `qemu-img` | Disk image creation |
| `ovmf` | UEFI firmware (OVMF_CODE / OVMF_VARS) |
| `openssh` | `vee ssh` and `vee tunnel` |
| `virtiofsd` | Host directory sharing into VMs (`--virtiofs-dir`) — optional, see below |
| `swtpm` | TPM 2.0 emulation (Windows template, x86_64 hosts — arm64 Windows guests attach no TPM) |

> **`virtiofsd` is optional.** If a system `virtiofsd` is not found the first time
> a VM requests a virtiofs share, vee builds a pinned, checksum-verified copy on
> demand and installs it at `~/.vee/bin/virtiofsd`. The build runs inside a host
> container (`nerdctl` or `docker`, whichever is present); if neither is
> available, vee falls back to compiling it inside a temporary Ubuntu VM. Both
> paths verify the source archive's SHA-256 before building, and the first build
> takes a few minutes. Installing the distro package above skips this entirely.

> **Managed QEMU.** vee ships a custom QEMU build (OpenGL/virgl enabled) that it
> downloads to `~/.vee/bin/` on demand when a published build exists for your
> platform. This bundle is built on a Debian-family host, so on Linux the binary
> records a dependency on the Debian 64-bit-`time_t` soname `libaio.so.1t64`. On
> distros that ship only the upstream `libaio.so.1` (Arch, Fedora, …), vee
> automatically creates an ABI-compatible `libaio.so.1t64 → libaio.so.1` compat
> symlink inside `~/.vee/bin/` and adds that directory to the QEMU loader path,
> so no manual step is required. The compat symlink is (re)created on every
> `vee start` if the host is missing the Debian soname.

### Arch Linux

```sh
sudo pacman -S qemu-desktop edk2-ovmf openssh virtiofsd swtpm
```

### Ubuntu / Debian

```sh
sudo apt install qemu-system-x86 ovmf openssh-client virtiofsd swtpm
```

### Fedora

```sh
sudo dnf install qemu-kvm edk2-ovmf openssh-clients virtiofsd swtpm
```

## KVM access

Your user must be in the `kvm` group for hardware-accelerated VMs:

```sh
sudo usermod -aG kvm $USER
```

Re-login (or `newgrp kvm`) for the change to take effect.

## Disk passthrough

To pass raw block devices into a VM (e.g. TrueNAS ZFS data drives), your user must be in the `disk` group:

```sh
sudo usermod -aG disk $USER
```

Re-login (or `newgrp disk`) for the change to take effect.

Without this, QEMU fails with `Permission denied` when opening devices under `/dev/disk/by-id/`.

## Bridge networking

Bridge-mode VMs (TrueNAS, gaming) require a host bridge interface. Default bridge name: `br0`.

### Create a persistent bridge (systemd-networkd)

**`/etc/systemd/network/20-br0.netdev`**

```ini
[NetDev]
Name=br0
Kind=bridge
```

**`/etc/systemd/network/21-br0-bind.network`** — replace `enp6s0` with your interface

```ini
[Match]
Name=enp6s0

[Network]
Bridge=br0
```

**`/etc/systemd/network/22-br0.network`**

```ini
[Match]
Name=br0

[Network]
DHCP=yes
```

Enable and start:

```sh
sudo systemctl enable --now systemd-networkd
sudo networkctl reload
```

### Allow QEMU bridge access

Add `br0` to `/etc/qemu/bridge.conf`:

```
allow br0
```

Ensure `/usr/lib/qemu/qemu-bridge-helper` is setuid:

```sh
sudo chmod u+s /usr/lib/qemu/qemu-bridge-helper
```

## GPU passthrough (VFIO)

Two system-level changes are required to pass a GPU through to a VM.

### VFIO group membership

```sh
sudo usermod -aG vfio $USER
```

Re-login (or `newgrp vfio`) for the change to take effect.

### Locked memory limit (memlock)

VFIO DMA-maps the entire guest RAM into the IOMMU. The default `memlock` limit (typically 32 MiB) is insufficient and causes QEMU to fail:

```
vfio_container_dma_map(...) = -12 (Cannot allocate memory)
```

Set it to unlimited:

```sh
sudo tee /etc/security/limits.d/vee-vfio.conf <<'EOF'
* - memlock unlimited
EOF
```

Re-login for PAM to apply. Verify with `ulimit -l` — should print `unlimited`.

> **Note:** `vee` attempts to raise the memlock limit on the QEMU child process automatically. If the system hard limit is still capped, it logs a warning and uses the maximum available — which may be insufficient for large VMs.

---

### AMD Navi GPU — ROM BAR quirk

AMD Navi GPUs (RX 6000 / 7000 series) return an invalid ROM signature (`0xffff` instead of `0xaa55`) when the ROM BAR is probed through `vfio-pci` without a real VBIOS image. This causes a 65-second PCIe bus reset hang:

```
vfio-pci 0000:08:00.0: Invalid PCI ROM header signature: expecting 0xaa55, got 0xffff
error getting device from group 22: No such device
```

> **Do not use `rombar=1` without also supplying a VBIOS dump via `rom_file`.**  
> `vee` defaults to `rombar=0` for passthrough devices to avoid this hang.

#### Obtaining the VBIOS

If `vfio-pci` owns the device at boot, `amdgpu` never loads and the sysfs ROM interface is unavailable. Get the VBIOS from your GPU vendor's support page or the [TechPowerUp GPU-Z BIOS collection](https://www.techpowerup.com/vgabios/). Save the ROM somewhere stable — e.g. `~/.vee/gpu.rom`.

If you have a second GPU driving the host display, dump directly from sysfs:

```sh
echo 1 | sudo tee /sys/bus/pci/devices/0000:08:00.0/rom
sudo cat /sys/bus/pci/devices/0000:08:00.0/rom > ~/.vee/gpu.rom
echo 0 | sudo tee /sys/bus/pci/devices/0000:08:00.0/rom
```

Reference the dump in the VM's config. Export it with
`vee config <vm> --export > <vm>.yaml`, add the field, and import it with
`vee config <vm> --import <vm>.yaml`:

```yaml
gpu:
  mode: passthrough
  pci_addr: "0000:08:00.0"
  rom_file: "/home/youruser/.vee/gpu.rom"
```

With `rom_file` set, QEMU serves the VBIOS from the file — `rombar=1` is then safe.

---

### Multiple VFIO devices (GPU + audio peer)

GPUs with an integrated audio function (`08:00.0` GPU + `08:00.1` HDMI audio) share an IOMMU reset domain. Both must be passed through together or QEMU cannot take ownership of the group.

List peer addresses under `extra_vfio_addrs` in the VM's config, the same way:

```yaml
gpu:
  mode: passthrough
  pci_addr: "0000:08:00.0"
  extra_vfio_addrs:
    - "0000:08:00.1"
```

`vee` assigns PCIe root port chassis slots automatically — slot collisions (`Can't add chassis slot, error -16`) should not occur.

---

### D3cold recovery after unclean exit

If a passthrough VM exits uncleanly (crash, force-kill), the GPU may be left in the `D3cold` power state. `vee` automatically attempts a PCI function-level reset before each start and logs the outcome. If the device cannot be reset via sysfs, a cold reboot of the host is required.

## Hostname registration (`/etc/hosts`)

When a VM is started with a `--hostname`, vee registers a `hostname → IP` entry in
`/etc/hosts` so the guest is reachable by name. Writing that file needs root, so
vee uses `sudo -n` (non-interactive). If the host has no passwordless sudo rule
and `/etc/hosts` is not writable by your user, vee **skips** registration and logs
an informational line — it no longer fails or warns on every boot. The VM is still
reachable by IP; use `vee ls` to see it.

To enable name-based access, grant a passwordless sudo rule for `tee`:

```sh
# /etc/sudoers.d/vee  (edit with visudo)
%kvm ALL=(root) NOPASSWD: /usr/bin/tee -a /etc/hosts, /usr/bin/tee /etc/hosts
```

## Shell completion

```sh
# bash — add to ~/.bashrc
source <(vee completion bash)

# zsh — add to ~/.zshrc
source <(vee completion zsh)

# fish — add to ~/.config/fish/config.fish
vee completion fish | source
```
