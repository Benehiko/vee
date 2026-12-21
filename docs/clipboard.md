# Shared clipboard

A Linux desktop VM in a QEMU window on macOS shares its clipboard with the Mac:
text you copy on one side pastes on the other. It is on by default.

## Requirements

- **A vee QEMU bundle with `qemu-vdagent`.** vee checks the QEMU binary when a
  VM starts. If the device is missing, vee prints a warning and starts the VM
  without a shared clipboard.
- **`spice-vdagent` in the guest.** Desktop VMs that vee creates install it. In
  an older VM, install it once and log in again:

  ```sh
  sudo dnf install spice-vdagent    # Fedora
  sudo apt install spice-vdagent    # Ubuntu, Debian
  ```

## Turning it off

Every program in the guest can read what you copy on the Mac while the VM runs.
Turn sharing off for a VM you do not trust:

```sh
vee create mydesk --template desktop --clipboard=false
vee config mydesk --clipboard=false    # an existing VM
vee config mydesk --clipboard          # on again
```

QEMU fixes its devices at launch, so the change applies the next time the VM
starts. In the VM's config (`vee config <vm> --export`) the setting is
`no_clipboard: true`.

## How it works

vee adds a virtio-serial port named `com.redhat.spice.0`, backed by QEMU's
`qemu-vdagent` character device. The guest's `spice-vdagent` talks to that port,
and QEMU's Cocoa window passes the text to and from the macOS pasteboard.

## Limitations

- **Text only.** QEMU's Cocoa window handles no images or files. Use `vee cp`
  for files.
- VMs with a SPICE display share the clipboard through the SPICE client
  instead. Headless VMs, VMs with a passed-through GPU and VMs on the vz
  backend have no shared clipboard.
