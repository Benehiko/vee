# Guest audio

vee can give a QEMU guest a sound card that plays through the host. It is off by default.

## Turning it on

For a new VM:

```sh
vee create mydesk --template desktop --audio
```

For an existing VM:

```sh
vee config mydesk --audio          # on
vee config mydesk --audio=false    # off
```

QEMU fixes its devices at launch, so the change applies the next time the VM starts (`vee stop mydesk && vee start mydesk`).

## What vee attaches

vee adds an `-audiodev` backend for the host's sound API and a sound card the guest has a driver for:

| Host | Backend |
|------|---------|
| macOS | `coreaudio` |
| Linux | `pa` (PulseAudio protocol; PipeWire serves it through pipewire-pulse) |
| Windows | `dsound` |

| Guest | Sound card | Guest driver |
|-------|------------|--------------|
| Linux | `virtio-sound-pci` | `virtio_snd` (in the Fedora, Ubuntu and Debian kernels) |
| Windows | `ich9-intel-hda` + `hda-output` | Windows inbox HD Audio driver |

Inside a Linux desktop guest, PipeWire picks up the card on its own; it shows up as the default sink in place of "Dummy Output".

## Limitations

- **Output only.** The card has no capture stream. On macOS, a capture stream would open the host microphone and ask for microphone permission on the process that runs QEMU.
- **QEMU backend only.** VMs on the vz (Virtualization.framework) backend refuse `--audio`.
- On Fedora cloud images, `virtio_snd` lives in the `kernel-modules` package. Install it if the guest only has `kernel-modules-core`.
