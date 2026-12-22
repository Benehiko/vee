# Images and ISOs

`vee create` downloads the image its template needs. This page covers fetching
images ahead of time, building Windows ISOs, and installing from an ISO of your
own.

## Use your own ISO

vee has no `--iso` flag. Pass the ISO as the boot disk and add a blank disk to
install onto:

```sh
vee create mint --boot-disk ~/Downloads/linuxmint.iso --disk 60G \
  --memory 8G --cpus 4 --gpu-mode virtio
```

The VM starts with UEFI firmware and boots the ISO the way a PC boots a USB
stick. `--gpu-mode virtio` gives it a display.

- **The ISO must boot from a USB stick under UEFI.** Most Linux ISOs do.
  Windows ISOs do not boot this way; use [`--template windows`](#windows-isos).
- **The ISO must match the host's CPU.** Apple Silicon needs an arm64 ISO.
- **Install onto the blank disk.** The installer also sees the ISO as a disk,
  and vee attaches it writable, so keep a copy or pick the target with care.
- **Give an absolute path.** The path is saved in the VM's config.

### After the install

The ISO stays first in the boot order until you remove it. Shut the guest down,
then edit its config:

```sh
vee stop mint
vee config mint --export > mint.yaml
```

Delete the whole entry for the ISO under `disks:`. It is the one with
`image_file: true`:

```yaml
    - path: /home/you/Downloads/linuxmint.iso
      size: ""
      format: raw
      interface: virtio
      media: disk
      cache: none
      readonly: false
      image_file: true
      boot_index: 1
```

Import the result and start the installed system:

```sh
vee config mint --import mint.yaml
vee start mint
```

### SSH

vee does not set up a guest it did not provision. To use `vee ssh`, install an
SSH server in the guest, add `~/.vee/ssh/id_ed25519.pub` to your user's
`authorized_keys`, and forward a port:

```sh
vee config mint --ssh-port 2222
vee ssh mint --user you
```

### Disk images

If you already have an installed system as a qcow2 or raw image, boot it as it
is:

```sh
vee create old-box --boot-disk /path/to/ubuntu.qcow2 --no-auto-install
```

See [Booting a disk vee does not manage](configuration.md#booting-a-disk-vee-does-not-manage---boot-disk).

## Fetch images ahead of time

`vee pull` stores an image in `~/.vee/iso/`, and later VMs reuse it. Pulling a
cached image again does nothing.

```sh
vee pull ubuntu            # newest known Ubuntu cloud image
vee pull ubuntu 22.04      # a specific version
vee pull ubuntu-24.04      # same, as a single token
vee pull windows win10     # build the Windows 10 ISO
vee pull macos             # newest macOS restore image this host can install
vee pull --list            # every supported distro and version
```

| Distro | Notes |
|--------|-------|
| `ubuntu` | Cloud image: 24.04, 22.04, 20.04 |
| `fedora` | Cloud image: 45, 44, 43, 42, 41, for aarch64 and x86_64 |
| `arch` | Bootstrap image |
| `alpine` | Cloud image |
| `bazzite` | Fedora Atomic gaming ISO |
| `omarchy` | Omarchy desktop ISO |
| `truenas` | TrueNAS SCALE installer ISO |
| `windows` | Built on demand for the host's architecture: `win11`, `win10`, `server2025`, `server2022` on x86_64; `win11`, `win10` on arm64 |
| `macos` | Restore image (IPSW, 15-20 GB), Apple Silicon hosts only. An `https://…ipsw` URL from [ipsw.me](https://ipsw.me/product/Mac/) pins an older version |

To keep the cache or the VMs on another disk, set `iso_cache_path` and
`storage_path`. See [configuration.md](configuration.md).

## Windows ISOs

vee builds Windows install media itself. It finds the latest build through the
[UUP dump](https://uupdump.net/) API, downloads the packages from Microsoft's
servers, and assembles a bootable ISO in a throwaway container.

```sh
vee pull windows win11               # Windows 11 24H2
vee pull windows win10               # Windows 10 22H2
vee pull windows server2025          # Windows Server 2025
vee create winvm --template windows  # builds the ISO if it is not cached
```

The build needs `nerdctl` or `docker` on `PATH` and about 15 GB of free space
next to the image cache. The `windows` template also downloads the VirtIO driver
ISO, and WinFSP on x86_64.

vee never redistributes Windows. You need a valid license key to activate the
guest.

See [windows-guests.md](windows-guests.md) for how the ISO is built and what the
unattended install does.
