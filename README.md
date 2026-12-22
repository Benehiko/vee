# vee

**Documentation: <https://vee.benehiko.com/>**

vee creates and runs virtual machines from the command line. It drives QEMU on
Linux, macOS and Windows hosts, and Apple's Virtualization.framework for macOS
guests. Templates cover servers, desktops, gaming, Windows and home-server VMs.

## Quick start

[Install a release](https://vee.benehiko.com/getting-started/installation/), or
build from a checkout with `make install`. Then:

```sh
vee create myvm --template server   # create an Ubuntu VM and boot it
vee ssh myvm                        # open a shell
vee stop myvm                       # shut it down
vee start myvm                      # boot it again
```

`vee create myvm` without a template opens an interactive form.

| Host | Notes |
|------|-------|
| Linux | All features, including GPU passthrough. See [prerequisites](docs/prerequisites.md) |
| macOS (Apple Silicon) | arm64 guests, accelerated graphics, macOS guests. See [macOS](docs/macos.md) |
| Windows (x86-64) | x86-64 guests, fewer features. See [Windows](docs/windows.md) |

## Templates

| Template | What you get |
|----------|--------------|
| `ubuntu-server` | Ubuntu 24.04 from the server ISO (x86-64 hosts) |
| `server` | Ubuntu, Arch or Fedora with SSH, a firewall and fail2ban |
| `devbox` | Docker and zsh on Ubuntu, Arch, Fedora or Omarchy |
| `docker` | A Docker daemon on Alpine |
| `desktop` | GNOME on Fedora or Ubuntu, with accelerated graphics |
| `omarchy` | Omarchy: Arch with Hyprland |
| `windows` | Windows 10, 11 or Server, installed unattended |
| `macos` | macOS, on Apple Silicon hosts |
| `gaming-arch` | Arch, KDE Plasma and Steam |
| `gaming-bazzite` | Bazzite |
| `passthrough` | An OS already on an NVMe drive, with a passthrough GPU |
| `truenas` | TrueNAS SCALE |
| `jellyfin` | Jellyfin media server |
| `torrent` | qBittorrent, with an optional VPN kill-switch |
| `dns-sink` | AdGuard Home for the whole LAN |
| `bitmagnet` | bitmagnet DHT crawler behind a WireGuard kill-switch |
| `github-runner` | Self-hosted GitHub Actions runner |

[Templates](docs/templates.md) lists their defaults and options.

## Use your own ISO

Boot any Linux ISO that works from a USB stick, with a blank disk to install
onto:

```sh
vee create mint --boot-disk ~/Downloads/linuxmint.iso --disk 60G \
  --memory 8G --cpus 4 --gpu-mode virtio
```

When the install is done, remove the ISO from the VM's config so that it boots
from its disk. [Use your own ISO](docs/images.md#use-your-own-iso) shows how, and
lists what the ISO needs. On Apple Silicon, use an arm64 ISO. For Windows, use
`--template windows`.

## Gaming VMs

### Linux host: GPU passthrough

The VM gets a physical GPU to itself. [Prepare the host](docs/gpu-passthrough.md#prepare-the-host)
once, then:

```sh
vee gpu list                         # find the GPU's PCI address
sudo vee gpu bind 08:00.0            # repeat for each device in its IOMMU group
vee gpu status 08:00.0 --memory 16G  # check the setup
vee create arch-gaming --template gaming-arch \
  --gpu-mode passthrough --gpu-pci 08:00.0
```

To play from another device, [stream with Sunshine and Moonlight](docs/gpu-passthrough-gaming.md).

### Mac host: Venus and MoltenVK

A Linux VM runs Windows games through Proton and FEX-Emu. Venus and MoltenVK
carry their Vulkan calls to the Mac's GPU. This is experimental, and needs Apple
Silicon and macOS 26 or later:

```sh
vee create gamer --template desktop --distro fedora --distro-version 45 \
  --gpu-mode virtio --gpu-venus --cpus 8 --memory 32G
```

Then follow [Gaming on macOS](https://vee.benehiko.com/macos-gaming/) to install
FEX, Steam and Proton. It also lists the
[games tested so far](https://vee.benehiko.com/macos-gaming/games/).

### Launch games with Veneer

[Veneer](https://github.com/Benehiko/veneer) is a pre-alpha game launcher for
Linux, and works inside either VM. It starts Steam, Heroic and other games
through Proton or Wine, with gamescope and OptiScaler built in.

- [Install and use Veneer](https://github.com/Benehiko/veneer/blob/main/docs/guides/using-veneer.md)
- [Build its patched DXVK and vkd3d-proton](https://github.com/Benehiko/veneer/blob/main/docs/translators.md),
  which the macOS guide uses for DirectX 12 games

## More documentation

- [Commands](docs/commands.md)
- [Images and ISOs](docs/images.md)
- [Configuration](docs/configuration.md)
- [Networking](docs/networking.md)
- [MCP server](docs/mcp.md) and [Claude Code skill](docs/claude-skill.md) for coding agents
- [Development and releases](docs/development.md)
- [All docs](docs/README.md)

## License

MIT. See [LICENSE](LICENSE).
