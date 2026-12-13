---
title: Game controllers
weight: 20
---

vee makes a controller connected to your Mac appear inside a
running Linux VM as a wired Xbox Series controller. Steam, SDL and Proton
recognise it as one, so games show Xbox button prompts and Steam applies its
Xbox controller template.

## Connect the controller to the Mac

Pair or plug in the controller on the Mac as usual:

- **USB:** plug it in.
- **Bluetooth:** hold the controller's pairing button (on an Xbox controller,
  the small button on top) until the Xbox button flashes, then pick it in
  **System Settings → Bluetooth**.

macOS supports Xbox One and Series, PlayStation 4 and 5, and Switch Pro
controllers. Any of them works; the VM always sees an Xbox Series controller.

## Attach it automatically

Turn on the VM's `gamepad` option once, and vee attaches the controller
whenever the VM runs:

```sh
vee config gamer --gamepad          # on; a running VM gets it at once
vee config gamer --gamepad=false    # off
```

`vee create --gamepad` sets it on a new VM. From then on:

- **The VM starts** with the controller already connected to the Mac: the
  virtual controller appears once the guest accepts SSH.
- **You connect a controller** while the VM runs: the virtual controller
  appears within a few seconds.
- **The controller disconnects or goes to sleep:** the virtual controller
  stays in the guest with nothing pressed, and works again when the real one
  returns. Many games do not find a controller that was removed and added
  again.
- **The guest reboots:** vee attaches the controller again.

vee runs one background process per VM for this. It ends when the VM stops or
you turn the option off. The vee daemon, if installed, starts the process
again should it die. It logs to `~/.vee/vms/<name>/gamepad.log`; look there
when the controller does not appear.

## Attach it by hand

To attach the controller for one session only, with the VM running:

```sh
vee gamepad attach gamer
# bridging the controller into gamer; press Ctrl-C to stop
```

The bridge runs in the foreground; leave it open while you play, in its own
terminal tab. Press Ctrl-C to stop it, which removes the virtual controller
from the guest.

Check that the guest sees it:

```sh
vee ssh gamer -- cat /proc/bus/input/devices | grep -A1 'Xbox'
#   N: Name="Microsoft Xbox Series S|X Controller"
```

In Steam, **Settings → Controller** lists it as an Xbox controller. Steam
Input applies its Xbox layout to games, and Proton passes the controller to
Windows games as an XInput device.

## How it works

macOS's own driver holds the controller, and taking it away from macOS for
USB passthrough needs root or an entitlement only Apple grants. vee leaves
the controller with macOS instead:

1. `vee-gamepad-helper` on the Mac reads the controller through Apple's
   GameController framework, over USB or Bluetooth.
2. vee streams the controller's state over the VM's SSH connection.
3. A small agent in the guest creates a virtual controller through `uinput`,
   with the USB identity the kernel's `xpad` driver gives a wired Xbox
   Series controller (vendor `045e`, product `0b12`).

## Requirements

- `vee-gamepad-helper` next to `vee` or in `~/.vee/bin`. Release tarballs for
  `darwin-arm64` include it; from a checkout, `make gamepad-helper` builds
  and installs it.
- A Linux guest with `python3` and passwordless `sudo` for the SSH user. The
  desktop template has both.

## Troubleshooting

- **The controller does not appear.** Read `~/.vee/vms/<name>/gamepad.log`. It
  says whether the Mac reported a controller and whether the guest agent started.
- **The character keeps walking, or a button stays held.** If it goes on after
  you let go of the controller, the thread that reads controllers inside the
  game has died, and the game keeps the last input it saw. Attaching the
  controller again does not help: restart the game. The Proton log
  (`PROTON_LOG=1`) then shows `hid_update_thread_proc wait failed`. This
  happened once, in Star Wars: The Force Unleashed 2, and the cause is unknown.

## Limitations

- **No rumble.** The virtual controller accepts force-feedback requests, but
  macOS refuses controller haptics to the helper.
- **One controller.** The bridge follows the first controller macOS reports.
- **Linux guests only.** Windows guests have no `uinput`.
