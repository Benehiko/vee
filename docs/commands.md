# Commands

Run `vee <command> --help` for a command's flags. The site has a page for most
commands: <https://vee.benehiko.com/commands/>.

## Lifecycle

| Command | Description |
|---------|-------------|
| `vee create <name>` | Create a VM and start it |
| `vee start <name>` | Boot a VM in the background. `--recovery` boots into recoveryOS or the Linux rescue target where the backend supports it |
| `vee stop <name>` | Shut the guest down, and kill the VM if it does not power off in time. `--force` kills it at once |
| `vee delete <name>...` | Delete VMs and their disks |
| `vee config <name>` | Edit a VM's configuration in a TUI or with flags such as `--ssh-port`, `--audio`, `--clipboard` and `--gamepad`. `--export` and `--import` handle the whole config as YAML |
| `vee autostart <name>` | Turn autostart on or off |
| `vee move <name> <target-dir>` | Move the boot disk to another directory |
| `vee resize <name> <size>` | Grow the boot disk, to `60G` or by `+40G` |
| `vee backup <name>` | Back up directories from a running VM |

## Access

| Command | Description |
|---------|-------------|
| `vee ssh <name>` | Open a shell |
| `vee cp <src> <dst>` | Copy files between the host and a running VM; write the VM's side as `<vm>:<path>` |
| `vee view <name>` | Open the VM's display: SPICE, GPU, or Screen Sharing for a macOS guest. `--native` opens the vz helper's own window |
| `vee screenshot <name> [file.png]` | Save the display as a PNG; works headless, QEMU only |
| `vee tunnel <name> [service]` | List a VM's services or connect to one. `--host` binds the LAN, `--background` hands the tunnel to the daemon, `--list` shows background tunnels |
| `vee ssh-share <name>` | Share the host's SSH agent with the VM over AF_VSOCK |
| `vee gamepad` | Connect a game controller on the Mac to a Linux VM |

## Inspect

| Command | Description |
|---------|-------------|
| `vee list` | List all VMs and their status |
| `vee status <name>` | Show one VM in detail |
| `vee wait <name>` | Wait until a VM answers over SSH. `--cloud-init` also waits for first-boot setup |
| `vee ip <name>` | Show a VM's IP addresses |
| `vee ports <name>` | List the TCP ports open in a VM, with process names |
| `vee network <name>` | Show a VM's firewall, VPN, DNS, routes and egress |
| `vee check <name>` | Run health checks in a VM |
| `vee logs <name>` | Follow QEMU's log, or the helper's for a macOS guest. `-n 200` shows the last 200 lines |
| `vee monitor <name>` | Show live CPU, memory, disk and network use |
| `vee debug` | Find what limits a game's frame rate and what a crash left behind |
| `vee qmp <name> <command>` | Send a QMP command to a running VM |

## Images

| Command | Description |
|---------|-------------|
| `vee pull <distro> [version]` | Download or build a base image. See [images.md](images.md) |
| `vee mirror start` | Start the host's pacman caching proxy (pacoloco) |
| `vee mirror status` | Show the proxy's state and cache size |
| `vee mirror stop` | Stop the proxy |
| `vee mirror purge` | Delete all cached packages |

## GPU

| Command | Description |
|---------|-------------|
| `vee gpu list` | List PCI GPUs and IOMMU groups |
| `vee gpu status <pci>` | Check whether a device is ready for passthrough |
| `vee gpu bind <pci>` | Bind a device to vfio-pci (needs root) |
| `vee gpu unbind <pci>` | Give a device back to its host driver (needs root) |
| `vee gpu rebar <pci>` | Show or set the BAR size applied at boot |
| `vee helios` | Check the experimental Helios driver in a Windows guest |

## Services

| Command | Description |
|---------|-------------|
| `vee daemon` | Run the daemon, which starts and watches autostart VMs. `vee daemon install` sets it up as a service |
| `vee dashboard` | Start a web dashboard for all VMs |
| `vee mcp` | Run an MCP server for coding agents. See [mcp.md](mcp.md) |
| `vee runner key <name>` | Print a GitHub runner's SSH public key |
| `vee runner snapshot <name>` | Save a runner's credentials to the host, encrypted |
| `vee version` | Print the version, commit and build date |

## macOS guests

`vee monitor`, `vee qmp` and the dashboard's live stats need QMP, and `vee check`
and `vee ports` need the QEMU guest agent. macOS guests have neither. See
[macOS guests](https://vee.benehiko.com/getting-started/macos-guests/) for what
they support.

## Shell completion

```sh
source <(vee completion bash)   # bash
source <(vee completion zsh)    # zsh
vee completion fish | source    # fish
```
