# Global configuration

Vee reads a single global configuration file at `~/.vee/config.yaml`. The file
is created empty on first run, and every key is optional — anything you omit
falls back to a built-in default. Edit the file, then run any `vee` command; the
new values take effect on the next invocation (there is no daemon to restart for
config to apply).

## Relocating the data directories

The two directories that grow large are the VM storage directory (which holds
each VM's `qcow2` disk images and per-VM state) and the image cache (which holds
downloaded ISOs and cloud base images). Both can live on a different disk or
directory of your choosing.

```yaml
# ~/.vee/config.yaml
storage_path: /mnt/bigdisk/vee/vms     # qcow2 disks + per-VM state
iso_cache_path: /mnt/bigdisk/vee/iso   # downloaded ISOs / cloud images
```

- **`storage_path`** — parent directory for every VM. Each VM gets its own
  subdirectory (`<storage_path>/<name>/`) containing its `qcow2` disk(s), logs,
  and cloud-init `cidata.iso`. Default: `~/.vee/vms`. VM configs live in vee's
  database, `~/.vee/vee.db`, whatever `storage_path` says; edit them with
  `vee config` (see [Editing a VM's config](#editing-a-vms-config)).
- **`iso_cache_path`** — where `vee pull` downloads and caches installer ISOs and
  cloud base images so later VMs reuse them instead of re-downloading. Default:
  `~/.vee/iso`.

Vee creates these directories on demand — point them at a path that does not
exist yet and it will be created the first time a VM is built or an image is
pulled. Make sure the target filesystem has enough free space and that your user
can write to it.

### Absolute vs. relative paths

- An **absolute** path (starting with `/`) is used exactly as written, so it can
  point anywhere — another disk, an NFS mount, a dedicated volume.
- A **relative** path is resolved against `~/.vee`, never against the directory
  you happened to run `vee` from. For example `storage_path: vms` resolves to
  `~/.vee/vms`. This keeps VM disks from accidentally landing in an arbitrary
  working directory.

### Moving existing data

Changing `storage_path` or `iso_cache_path` does **not** move data that is
already on disk. To relocate an existing setup:

1. Stop any running VMs (`vee stop <name>`).
2. Move the existing directory to the new location, e.g.
   `mv ~/.vee/vms /mnt/bigdisk/vee/vms`.
3. Set the matching key in `~/.vee/config.yaml` to the new absolute path.
4. Start a VM again to confirm it reads from the new location.

The image cache (`iso_cache_path`) can also simply be re-downloaded with
`vee pull` if you would rather not move it.

## Editing a VM's config

vee keeps every VM's configuration in its database, `~/.vee/vee.db`, not in a
file in the VM's directory. `vee config <name>` changes the common settings,
with a TUI or options such as `--memory`. For any other field, export the config
as YAML, edit it, and import it again:

```sh
vee config myvm --export > myvm.yaml
vee config myvm --import myvm.yaml      # or: ... | vee config myvm --import -
```

The change takes effect the next time the VM starts. `--import` replaces the
whole config, and refuses a file with an unknown key, another VM's `name`, or a
different `backend`. The export can hold secrets such as a TrueNAS API key, so
keep the file private. The
[VM config reference](https://vee.benehiko.com/advanced/vm-yaml/) lists every
field.

## Per-VM boot disk location

`storage_path` moves *every* VM. To place just one VM's boot disk elsewhere — for
example a single Windows VM's disk on a fast NVMe while the rest stay on the
default disk — pass `--boot-disk-path` to `vee create`:

```sh
vee create win --template windows --boot-disk-path /mnt/nvme
```

- The value is a **directory**. Vee keeps its generated disk filename inside it,
  so the boot disk lands at `/mnt/nvme/disk-win-<size>.qcow2`. The directory is
  created on demand.
- Only the **boot disk image** moves. The rest of the VM directory (logs,
  control sockets, UEFI `OVMF_VARS.fd`, the cloud-init `cidata.iso`) stays under
  `<storage_path>/<name>/`. This is the same split that already applies to
  raw-device passthrough VMs.
- The resolved path is saved in the VM's config, so restarts, backups, and QMP
  all use the new location.

This is different from `--boot-disk`, which boots from a disk vee does not
manage. If you pass `--boot-disk` there is no managed qcow2 image to relocate, so
`--boot-disk-path` has no effect.

## Growing a boot disk

`vee resize` grows a VM's managed boot disk. The size is absolute (`100G`) or
relative (`+40G`); shrinking is refused.

```sh
vee resize mydesk 100G
vee resize mydesk +40G --yes    # stop, resize and start without prompts
```

The VM must be stopped while its image grows, so vee stops a running VM first
and starts it again afterwards, also when the resize fails.

The guest must then claim the new space. cloud-init does not do this: vee
detaches its seed after the first boot, which switches cloud-init off. Run
these steps inside a Linux guest, with the resize command that matches its
filesystem:

```sh
findmnt -no SOURCE,FSTYPE /          # root partition, e.g. /dev/vda3 btrfs
sudo growpart /dev/vda 3             # disk and partition number from above
sudo btrfs filesystem resize max /   # btrfs
sudo resize2fs /dev/vda3             # ext4
sudo xfs_growfs /                    # xfs
```

For Windows, see [Disk size](windows-guests.md#disk-size).

## Booting a disk vee does not manage (`--boot-disk`)

`--boot-disk` boots from storage that already exists, instead of from a fresh
image vee creates. It accepts either kind of source and detects which is which:

```sh
# A host block device, passed through raw.
vee create nas --boot-disk /dev/disk/by-id/ata-ST22000NM000C_ZXA0S3H6

# An existing disk image, adopted in place.
vee create old-box --boot-disk ubuntu.qcow2 --no-auto-install
```

- The **image format is detected** with `qemu-img info`, never assumed. This
  matters: attaching a qcow2 as if it were raw exposes the qcow2 container header
  to the guest where the partition table should be, so the firmware finds nothing
  bootable and drops to the UEFI shell.
- Relative paths are **resolved when the VM is created**, so a disk named as
  `ubuntu.qcow2` keeps working regardless of the directory QEMU is later started
  from.
- An adopted image is **yours, not vee's**. Vee never creates, grows, relocates,
  or deletes it — so `vee resize` and `--boot-disk-path` skip it, and deleting the
  VM leaves the image alone.
- Pair it with `--no-auto-install` when the disk already holds an installed OS;
  otherwise vee runs its install flow on top of it.
- A path that is neither a block device nor a regular file is rejected at create
  time rather than producing a VM that cannot boot.

## Other configurable paths

These default to locations under `~/.vee` and rarely need changing, but the same
absolute/relative rules apply:

| Key | Purpose | Default |
| --- | --- | --- |
| `log_path` | Directory for the structured `vee.log` | `~/.vee/logs` |
| `qemu_binary_path` | QEMU system binary (bare name resolves via `$PATH`) | vee-managed binary if present, else `$PATH` |
| `virtiofsd_path` | `virtiofsd` binary for shared-folder mounts | `~/.vee/bin/virtiofsd` or `/usr/bin/virtiofsd` |
| `bridge_helper_path` | setuid `qemu-bridge-helper` (Linux bridge networking) | probed per distro |
| `ovmf_code_path` | UEFI firmware code image | probed per distro / vee-managed bundle |
| `ovmf_vars_path` | UEFI firmware writable vars template | probed per distro / vee-managed bundle |
| `ovmf_secboot_code_path` | UEFI Secure Boot firmware code image | probed per distro / vee-managed bundle |

## VM defaults

The global config also sets the defaults applied to new VMs when you do not pass
an explicit flag to `vee create`:

```yaml
default_memory: 8G           # RAM
default_cpus: 2              # vCPUs
default_disk_size: 20G       # primary disk size
default_cpu_model: host      # QEMU -cpu model
default_machine_type: q35    # QEMU machine type (host-arch derived)
recreate_disks: false        # recreate disks on every create
```

## Mirror settings

See [Host-side pacman caching proxy](pacman-mirror.md) for `mirror_mode` and
`mirror_address`.

## Full example

```yaml
# ~/.vee/config.yaml

# Store bulk data on a separate disk.
storage_path: /mnt/bigdisk/vee/vms
iso_cache_path: /mnt/bigdisk/vee/iso

# Larger default VMs.
default_memory: 16G
default_cpus: 8
default_disk_size: 60G
```
