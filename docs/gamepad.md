# Game controllers (`vee gamepad`)

vee makes a game controller connected to your Mac appear inside a running Linux
VM as a wired Xbox Series controller. Steam, SDL and Proton recognise it as one,
so games show Xbox button prompts and Steam picks its Xbox controller template.

## Attach it automatically

Turn on the VM's `gamepad` option once, and vee attaches the controller
whenever the VM runs:

```sh
vee config mydesk --gamepad          # on; a running VM gets it at once
vee config mydesk --gamepad=false    # off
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

`vee gamepad attach` bridges the controller for as long as you leave it open:

```sh
vee gamepad attach mydesk
# bridging the controller into mydesk; press Ctrl-C to stop
```

Press Ctrl-C to stop it; the virtual controller disappears from the guest. A VM
takes one bridge at a time, so the command refuses a VM whose `gamepad` option
already runs one.

## How it works

USB passthrough does not work for most controllers on macOS: macOS's own
driver holds the controller, and taking it away needs root or an entitlement
only Apple grants. `vee gamepad` leaves the controller with macOS instead:

1. `vee-gamepad-helper` on the Mac reads the controller through Apple's
   GameController framework. This works for any controller macOS supports
   (Xbox, PlayStation, Switch Pro and others), over USB or Bluetooth.
2. vee sends the controller's state over the VM's SSH connection.
3. A small agent in the guest creates a virtual controller through `uinput`
   with the identity the kernel's `xpad` driver gives a wired Xbox Series
   controller: USB bus, vendor `045e`, product `0b12`, version `0509`, and
   the same buttons, sticks, triggers and D-pad.

The guest sees `/dev/input/js*` and `/dev/input/event*` nodes tagged as a
joystick, which the logged-in user can read.

## Requirements

- A macOS host with `vee-gamepad-helper` next to `vee` or in `~/.vee/bin`.
  Release tarballs for `darwin-arm64` ship it; from a checkout,
  `make gamepad-helper` builds and installs it. `VEE_GAMEPAD_HELPER` points
  vee at another copy.
- A running Linux guest with `python3` and passwordless `sudo` for the SSH
  user. The desktop template has both. The agent needs root to open
  `/dev/uinput`.

## Limitations

- **No rumble.** The virtual controller accepts force-feedback requests, but
  macOS refuses controller haptics to the helper, so the controller does not
  vibrate.
- **One controller.** The bridge follows the first controller macOS reports.
- **Xbox identity only.** A PlayStation or Switch controller also appears as
  an Xbox Series controller inside the guest.
- **Linux guests only.** Windows guests have no `uinput`.

## Troubleshooting

When a game ignores the controller, follow
[the controller troubleshooting guide](../site/content/macos-gaming/controllers.md#troubleshooting).
It checks the Mac, the guest and Proton in turn to find where the input stops.
