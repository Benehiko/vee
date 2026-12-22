# GPU passthrough

VFIO hands a PCIe GPU to a VM, and the guest drives it with its normal driver.
Passthrough needs a Linux host. On a Mac, see
[Gaming on macOS](https://vee.benehiko.com/macos-gaming/) instead.

## Prepare the host

**1. Enable the IOMMU** with these kernel parameters, then reboot:

```
intel_iommu=on iommu=pt   # Intel
amd_iommu=on iommu=pt     # AMD
```

**2. Load the VFIO modules** from `/etc/modules-load.d/vfio.conf`:

```
vfio
vfio_iommu_type1
vfio_pci
```

**3. Join the `vfio` group:**

```sh
sudo usermod -aG vfio $USER
```

**4. Lift the locked-memory limit.** VFIO pins all of the guest's RAM:

```sh
sudo tee /etc/security/limits.d/vee-vfio.conf <<'EOF'
* - memlock unlimited
EOF
```

Log in again and check that `ulimit -l` prints `unlimited`.

The gaming templates use a bridge NIC (`br0`) by default. See
[Bridge networking](prerequisites.md#bridge-networking) to create one.

## Bind the GPU

```sh
vee gpu list                         # PCI addresses and IOMMU groups
sudo vee gpu bind 08:00.0            # hand the device to vfio-pci
vee gpu status 08:00.0 --memory 16G  # check everything before the first boot
```

Bind every device in the GPU's IOMMU group, including its audio function.
`vee gpu status` lists them with their current drivers. `vee gpu unbind` gives a
device back to the host.

## Create the VM

```sh
# A new Arch Linux gaming VM
vee create arch-gaming --template gaming-arch \
  --gpu-mode passthrough --gpu-pci 08:00.0

# Bazzite, through its own installer
vee create bazzite --template gaming-bazzite \
  --gpu-mode passthrough --gpu-pci 08:00.0

# An operating system already installed on an NVMe drive, Windows or Linux
vee create my-gaming --template passthrough \
  --nvme-dev /dev/disk/by-id/nvme-... \
  --ovmf-vars /path/to/OVMF_VARS.fd \
  --gpu-pci 08:00.0
```

The host must not have the NVMe drive mounted while the VM runs.

AMD Navi cards need extra settings, such as a VBIOS dump. See
[AMD Navi GPU: ROM BAR quirk](prerequisites.md#amd-navi-gpu--rom-bar-quirk).

## Play

- **Stream the desktop.** [gpu-passthrough-gaming.md](gpu-passthrough-gaming.md)
  sets up Sunshine in the guest and Moonlight on the device you play from.
- **Launch games.** Steam works as usual in a Linux guest.
  [Veneer](https://github.com/Benehiko/veneer) is an optional launcher for
  Steam, Heroic and other games, with gamescope and OptiScaler built in. It is
  pre-alpha; its
  [user guide](https://github.com/Benehiko/veneer/blob/main/docs/guides/using-veneer.md)
  covers installing it.

## Resizable BAR

A GPU bound to `vfio-pci` at boot keeps its firmware-default BAR, typically
256M, and the guest cannot change it. Games then lose ReBAR/SAM, and compute
stacks that map all VRAM, such as tinygrad, fail. `vee gpu rebar` resizes it at
boot, before any driver binds:

```sh
vee gpu rebar 08:00.0             # current and supported sizes
vee gpu rebar 08:00.0 --size 16G  # resize on every boot; reboot to apply
```

See [gpu-rebar.md](gpu-rebar.md) for how it works.

## Troubleshooting

```sh
vee gpu status 08:00.0 --memory 16G  # host checks
vee logs arch-gaming                 # QEMU's log; look for vfio errors
tail -f ~/.vee/logs/vee.log          # vee's own log
```

| Error | Cause | Fix |
|-------|-------|-----|
| `Permission denied /dev/vfio/N` | You are not in the `vfio` group | `sudo usermod -aG vfio $USER`, then log in again |
| `vfio_container_dma_map = -12 (ENOMEM)` | The memlock limit is too low | Set `memlock unlimited` in `limits.d/` |
| QEMU exits immediately | The driver is not bound, or the IOMMU group is shared | Run `vee gpu status` |
| The guest does not use the GPU | Wrong `pci_addr` in the VM's config | Check `gpu.pci_addr` in `vee config <name> --export`; fix it with `--import` |

The site lists more:
[passthrough troubleshooting](https://vee.benehiko.com/gpu-passthrough/troubleshooting/).
