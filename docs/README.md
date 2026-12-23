# vee documentation

The documentation site is <https://vee.benehiko.com/>. These pages go deeper on
single topics.

## Start here

- [prerequisites.md](prerequisites.md): packages, groups, bridge networking and firmware
- [templates.md](templates.md): every VM template
- [images.md](images.md): base images, Windows ISOs, and using your own ISO
- [commands.md](commands.md): every command
- [configuration.md](configuration.md): global settings, disk locations, and editing a VM's config

## Gaming and graphics

- [gpu-passthrough.md](gpu-passthrough.md): give a VM a physical GPU on a Linux host
- [gpu-passthrough-gaming.md](gpu-passthrough-gaming.md): stream a passthrough VM with Sunshine and Moonlight
- [gpu-rebar.md](gpu-rebar.md): Resizable BAR for passthrough GPUs
- [venus-macos.md](venus-macos.md): Vulkan in Linux guests on a Mac, through Venus and MoltenVK
- [venus-game-measurements.md](venus-game-measurements.md): frame rates, frame times and pipeline waits of games on Venus
- [gamepad.md](gamepad.md): use a game controller on the Mac in a Linux VM
- [audio.md](audio.md): guest sound through the host
- [debugging.md](debugging.md): find what limits a game's frame rate, and what a crash left behind

## Hosts and guests

- [macos.md](macos.md): Apple Silicon hosts, and macOS guests
- [linux-vz.md](linux-vz.md): Linux guests on Virtualization.framework
- [windows.md](windows.md): Windows hosts
- [windows-guests.md](windows-guests.md): Windows guests and how their ISO is built
- [windows-24h2-install.md](windows-24h2-install.md): the Windows 11 24H2 install problems and fixes
- [windows-helios.md](windows-helios.md): experimental DirectX in Windows guests
- [windows-directx-evaluation.md](windows-directx-evaluation.md): what was tested with Helios, and the alternatives

## Networking and storage

- [networking.md](networking.md): NIC modes, and IPv6 in user mode
- [tunnels.md](tunnels.md): background tunnels, LAN binding and routing by name
- [media-sources.md](media-sources.md): NFS, SMB, host-directory, block and USB media
- [pacman-mirror.md](pacman-mirror.md): a pacman cache for Arch VMs
- [clipboard.md](clipboard.md): the clipboard shared between a Mac and a Linux desktop VM

## Automation and operation

- [mcp.md](mcp.md): the MCP server for coding agents
- [claude-skill.md](claude-skill.md): the Claude Code skill
- [github-runner.md](github-runner.md): self-hosted GitHub Actions runners
- [qmp.md](qmp.md): `vee qmp`, `vee screenshot`, and how the daemon routes QMP
- [host-shutdown.md](host-shutdown.md): how VMs stop when the host shuts down
- [install-iso-lifecycle.md](install-iso-lifecycle.md): how vee attaches and removes installer ISOs

## Contributing

- [development.md](development.md): build, test and release vee
- [docs-site.md](docs-site.md): preview and deploy the site
