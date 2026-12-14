---
title: vee gamepad
weight: 105
---

Bridge a game controller connected to the Mac into a running Linux VM.

```
vee gamepad attach <vm>
```

## Subcommands

### vee gamepad attach

Reads the first controller macOS knows about (Xbox, PlayStation, Switch Pro,
over USB or Bluetooth) and replays it inside the VM as a wired Xbox Series
controller, which Steam, SDL and Proton recognise as one.

```sh
vee gamepad attach gamer
```

The bridge runs in the foreground; press Ctrl-C to stop it, which removes the
virtual controller from the guest. The guest needs `python3` and passwordless
`sudo`; the desktop template has both. macOS hosts only.

To have vee attach the controller whenever the VM runs, use
`vee config <vm> --gamepad` instead.

See [Game controllers]({{< relref "controllers" >}}) for setup,
[troubleshooting]({{< relref "controllers#troubleshooting" >}}) and limitations.
