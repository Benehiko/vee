# Templates

A template sets a VM's memory, CPUs, disks, network and first-boot setup. Pass
one with `--template`:

```sh
vee create dev --template devbox
vee create big --template devbox --distro fedora --memory 16G --cpus 8
```

`vee create <name>` without `--template` opens an interactive form. `vee create`
also starts the VM; pass `--no-start` to only save it.

## General purpose

| Template | Description |
|----------|-------------|
| `ubuntu-server` | Ubuntu 24.04 LTS from the live-server ISO, UEFI, user-mode NIC. x86_64 hosts only; on Apple Silicon use `server` |
| `server` | openssh, ufw and fail2ban via cloud-init. `--distro` ubuntu (default), arch, fedora |
| `devbox` | Docker and zsh via cloud-init. `--distro` ubuntu (default), arch, fedora, omarchy |
| `docker` | Alpine Linux with the Docker daemon on `tcp://localhost:2375` |
| `github-runner` | Self-hosted GitHub Actions runner over outbound HTTPS. See [github-runner.md](github-runner.md) |

## Desktops

| Template | Description |
|----------|-------------|
| `desktop` | GNOME and Mesa on accelerated virtio-gpu. `--distro` fedora (default), ubuntu, omarchy. Runs on Apple Silicon |
| `omarchy` | [Omarchy](https://omarchy.org/) (Arch and Hyprland), 8G / 4 CPUs, unattended ISO install with a seeded user and SSH keys |
| `windows` | Windows, unattended install. Secure Boot and TPM 2.0 on x86_64; NVMe and a 2D ramfb display on arm64. See [windows-guests.md](windows-guests.md), and [windows-helios.md](windows-helios.md) for experimental DirectX |
| `macos` | macOS on Apple's Virtualization.framework, 8G / 4 CPUs, Apple Silicon hosts only. Restores from an IPSW or imports a [macosvm](https://github.com/s-u/macosvm) bundle. See [macos.md](macos.md#macos-guests-virtualizationframework) |

## Gaming

| Template | Description |
|----------|-------------|
| `gaming-arch` | Arch Linux, KDE Plasma and Steam, 16G / 8 CPUs, virtio-gpu or GPU passthrough |
| `gaming-bazzite` | Bazzite (Fedora Atomic) ISO, 16G / 8 CPUs, KDE Plasma, virtio-gpu or GPU passthrough |
| `passthrough` | Boots an existing NVMe drive with GPU passthrough, 8G / 6 CPUs, SPICE, virtiofs |
| `gaming` | Legacy alias for `gaming-arch` with passthrough |

See [gpu-passthrough.md](gpu-passthrough.md) for the host setup.

## Home server

| Template | Description |
|----------|-------------|
| `truenas` | TrueNAS SCALE, 6G / 2 CPUs, AHCI OS disk, an iothread per data drive, bridge NIC, SPICE |
| `jellyfin` | Jellyfin with NFS, SMB, host-directory, block or USB media, and mDNS. See [media-sources.md](media-sources.md) |
| `torrent` | qbittorrent-nox, 2G / 1 CPU, optional VPN kill-switch. `--distro` ubuntu (default), alpine |
| `dns-sink` | AdGuard Home on Alpine, 512M / 1 CPU, blocks ads and malware for the LAN, bridge NIC |
| `bitmagnet` | bitmagnet DHT crawler and PostgreSQL on Alpine, 2G / 2 CPUs, WireGuard kill-switch. The web UI is reachable over `vee tunnel` only. `--pg-data-dir` keeps the index on the host; `--nordvpn-token` fetches a NordLynx config |

TrueNAS takes its data drives as `--data-disk path[:serial]`:

```sh
vee create mynas --template truenas \
  --data-disk /dev/disk/by-id/ata-ST22000NM000C_ZXA0S3H6:EXOS22TB-A \
  --data-disk /dev/disk/by-id/ata-ST22000NM000C_ZXA0WD9J:EXOS22TB-B
```

## Notes

- Some images exist for x86_64 only. See
  [Guest images on Apple Silicon](macos.md#guest-images-on-apple-silicon).
- To put one VM's boot disk on another drive, pass `--boot-disk-path`. See
  [configuration.md](configuration.md#per-vm-boot-disk-location).
- To install an operating system that has no template, see
  [Use your own ISO](images.md#use-your-own-iso).
- The site has a page for most templates, with defaults and flags:
  <https://vee.benehiko.com/templates/>.
