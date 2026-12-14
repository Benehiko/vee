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

### A game ignores the controller

Button presses pass through the Mac, the vee bridge, the guest and Proton
before they reach the game. Check them in that order; the first check that
fails names the culprit. Leave the game and the bridge running meanwhile.

**1. Does the Mac receive button presses?** Run vee's helper in a terminal on
the Mac, then press buttons and move the sticks:

```sh
~/.vee/bin/vee-gamepad-helper
#   C Controller
#   S 0 0 0 0 0 0 0 0 0
#   S 1 0 0 0 0 0 0 0 0     <- A pressed
```

Each change prints a new `S` line; press Ctrl-C to stop. The result tells you
where to go next:

- **No `C` line:** macOS does not see the controller. Connect it again.
- **A `C` line, but no new `S` lines when you press buttons:** macOS sees the
  controller but receives no input from it. Follow
  [The Mac sees the controller but gets no input](#the-mac-sees-the-controller-but-gets-no-input).
- **New `S` lines:** the Mac side works. Go on to step 2.

**2. Does the guest receive them?** Find the virtual controller's event device:

```sh
vee ssh gamer -- cat /proc/bus/input/devices | grep -A4 'Xbox'
#   N: Name="Microsoft Xbox Series S|X Controller"
#   ...
#   H: Handlers=kbd event5 js1
```

No output means that no bridge runs: attach the controller as described above.
Otherwise read that device, here `event5`, for ten seconds while you press
buttons:

```sh
vee ssh gamer -- sudo timeout 10 cat /dev/input/event5 | od -An -tx1
```

Rows of numbers mean that the guest receives the input. If nothing prints,
restart the bridge.

**3. Does Proton read the controller?** With the game running, list the
programs that have the device open:

```sh
vee ssh gamer -- sudo fuser -v /dev/input/event5
```

`winedevice.exe` in the list means that Proton has opened the controller,
whichever launcher started the game. Heroic also appears there while it runs,
which is normal. If `winedevice.exe` is missing, or it is there and
the game still ignores the controller, restart the game with the controller
attached.

### The Mac sees the controller but gets no input

An Xbox Series controller on USB can connect to the Mac without ever sending
its buttons. Everything after it looks healthy: macOS lists the controller, the
bridge runs, and the game finds an Xbox controller that never moves.

Unplug the controller, hold its Xbox button for about ten seconds to turn it
off, and plug it in again. Leave the bridge running: it picks the controller up,
and the guest keeps its virtual controller. If that does not help, try another
cable or port, or connect over Bluetooth.

To confirm the fault, put the controller down and run this a few times:

```sh
ioreg -r -c IOHIDDevice -l -w0 | grep -o '"InputReportCount"=[0-9]*'
```

When we saw this fault, the count rose by two every second with the controller
untouched. After reconnecting, it stood still.

### Other problems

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
