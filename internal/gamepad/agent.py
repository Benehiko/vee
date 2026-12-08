# vee gamepad agent: runs inside a Linux guest as root, reads controller
# state lines from stdin (written by vee-gamepad-helper on the host) and
# replays them through a uinput device that looks like a wired Xbox Series
# controller, so Steam, SDL and Proton treat it as one. Force-feedback
# requests from the guest go back to the host as "R <strong> <weak> <ms>".
import fcntl
import os
import select
import struct
import sys

UI_SET_EVBIT = 0x40045564
UI_SET_KEYBIT = 0x40045565
UI_SET_ABSBIT = 0x40045567
UI_SET_FFBIT = 0x4004556B
UI_DEV_SETUP = 0x405C5503
UI_ABS_SETUP = 0x401C5504
UI_DEV_CREATE = 0x5501
UI_DEV_DESTROY = 0x5502
UI_BEGIN_FF_UPLOAD = 0xC06855C8
UI_END_FF_UPLOAD = 0x406855C9
UI_BEGIN_FF_ERASE = 0xC00C55CA
UI_END_FF_ERASE = 0x400C55CB

EV_SYN, EV_KEY, EV_ABS, EV_FF, EV_UINPUT = 0x00, 0x01, 0x03, 0x15, 0x0101
UI_FF_UPLOAD, UI_FF_ERASE = 1, 2
FF_RUMBLE, FF_GAIN = 0x50, 0x60
BUS_USB = 0x03

# Bit in the helper's button mask -> evdev key code, as the kernel's xpad
# driver reports a wired Xbox Series controller.
BUTTONS = [
    (0x001, 0x130),  # A -> BTN_A
    (0x002, 0x131),  # B -> BTN_B
    (0x004, 0x133),  # X -> BTN_X
    (0x008, 0x134),  # Y -> BTN_Y
    (0x010, 0x136),  # LB -> BTN_TL
    (0x020, 0x137),  # RB -> BTN_TR
    (0x040, 0x13A),  # View -> BTN_SELECT
    (0x080, 0x13B),  # Menu -> BTN_START
    (0x100, 0x13C),  # Xbox -> BTN_MODE
    (0x200, 0x13D),  # left stick click -> BTN_THUMBL
    (0x400, 0x13E),  # right stick click -> BTN_THUMBR
    (0x800, 167),    # Share -> KEY_RECORD
]
ABS_X, ABS_Y, ABS_Z, ABS_RX, ABS_RY, ABS_RZ, ABS_HAT0X, ABS_HAT0Y = 0, 1, 2, 3, 4, 5, 16, 17
AXES = [
    (ABS_X, -32768, 32767, 16, 128), (ABS_Y, -32768, 32767, 16, 128),
    (ABS_RX, -32768, 32767, 16, 128), (ABS_RY, -32768, 32767, 16, 128),
    (ABS_Z, 0, 1023, 0, 0), (ABS_RZ, 0, 1023, 0, 0),
    (ABS_HAT0X, -1, 1, 0, 0), (ABS_HAT0Y, -1, 1, 0, 0),
]
NAME = b"Microsoft Xbox Series S|X Controller"


def log(msg):
    sys.stderr.write("vee gamepad agent: " + msg + "\n")
    sys.stderr.flush()


def create():
    fd = os.open("/dev/uinput", os.O_RDWR | os.O_NONBLOCK)
    for ev in (EV_KEY, EV_ABS, EV_FF):
        fcntl.ioctl(fd, UI_SET_EVBIT, ev)
    for _, code in BUTTONS:
        fcntl.ioctl(fd, UI_SET_KEYBIT, code)
    for code, *_ in AXES:
        fcntl.ioctl(fd, UI_SET_ABSBIT, code)
    for code in (FF_RUMBLE, FF_GAIN):
        fcntl.ioctl(fd, UI_SET_FFBIT, code)
    for code, lo, hi, fuzz, flat in AXES:
        fcntl.ioctl(fd, UI_ABS_SETUP, struct.pack("HxxiiiiII", code, 0, lo, hi, fuzz, flat, 0))
    setup = struct.pack("HHHH80sI", BUS_USB, 0x045E, 0x0B12, 0x0509, NAME, 16)
    fcntl.ioctl(fd, UI_DEV_SETUP, setup)
    fcntl.ioctl(fd, UI_DEV_CREATE)
    return fd


def emit(fd, events):
    buf = b"".join(struct.pack("llHHi", 0, 0, t, c, v) for t, c, v in events)
    os.write(fd, buf + struct.pack("llHHi", 0, 0, EV_SYN, 0, 0))


def clamp(v, lo, hi):
    return max(lo, min(hi, v))


def apply_state(fd, prev, fields):
    buttons = int(fields[0], 16)
    lx, ly, rx, ry, lt, rt, hx, hy = (int(f) for f in fields[1:9])
    state = {code: 1 if buttons & bit else 0 for bit, code in BUTTONS}
    # The helper reports up as positive; xpad reports up as negative.
    state.update({
        ("a", ABS_X): clamp(lx, -32768, 32767), ("a", ABS_Y): clamp(-ly, -32768, 32767),
        ("a", ABS_RX): clamp(rx, -32768, 32767), ("a", ABS_RY): clamp(-ry, -32768, 32767),
        ("a", ABS_Z): clamp(lt, 0, 1023), ("a", ABS_RZ): clamp(rt, 0, 1023),
        ("a", ABS_HAT0X): clamp(hx, -1, 1), ("a", ABS_HAT0Y): clamp(-hy, -1, 1),
    })
    events = []
    for key, value in state.items():
        if prev.get(key) == value:
            continue
        if isinstance(key, tuple):
            events.append((EV_ABS, key[1], value))
        else:
            events.append((EV_KEY, key, value))
    if events:
        emit(fd, events)
    prev.update(state)


def handle_uinput(fd, code, request, effects):
    if code == UI_FF_UPLOAD:
        buf = bytearray(104)
        struct.pack_into("I", buf, 0, request)
        fcntl.ioctl(fd, UI_BEGIN_FF_UPLOAD, buf)
        etype, eid = struct.unpack_from("Hh", buf, 8)
        length = struct.unpack_from("H", buf, 8 + 10)[0]
        if etype == FF_RUMBLE:
            strong, weak = struct.unpack_from("HH", buf, 8 + 16)
            effects[eid] = (strong, weak, length)
        struct.pack_into("i", buf, 4, 0)
        fcntl.ioctl(fd, UI_END_FF_UPLOAD, bytes(buf))
    elif code == UI_FF_ERASE:
        buf = bytearray(12)
        struct.pack_into("I", buf, 0, request)
        fcntl.ioctl(fd, UI_BEGIN_FF_ERASE, buf)
        effects.pop(struct.unpack_from("I", buf, 8)[0], None)
        struct.pack_into("i", buf, 4, 0)
        fcntl.ioctl(fd, UI_END_FF_ERASE, bytes(buf))


def main():
    fd = create()
    log("virtual Xbox Series controller created")
    prev, effects, pending = {}, {}, b""
    stdin = sys.stdin.fileno()
    try:
        while True:
            ready, _, _ = select.select([stdin, fd], [], [])
            if fd in ready:
                while True:
                    try:
                        data = os.read(fd, 24 * 16)
                    except BlockingIOError:
                        break
                    for off in range(0, len(data) - 23, 24):
                        _, _, t, c, v = struct.unpack_from("llHHi", data, off)
                        if t == EV_UINPUT:
                            handle_uinput(fd, c, v, effects)
                        elif t == EV_FF and c in effects:
                            strong, weak, length = effects[c] if v else (0, 0, 0)
                            sys.stdout.write("R %d %d %d\n" % (strong, weak, length))
                            sys.stdout.flush()
            if stdin in ready:
                chunk = os.read(stdin, 4096)
                if not chunk:
                    break
                pending += chunk
                *lines, pending = pending.split(b"\n")
                for line in lines:
                    fields = line.decode(errors="replace").split()
                    if not fields:
                        continue
                    if fields[0] == "S" and len(fields) == 10:
                        apply_state(fd, prev, fields[1:])
                    elif fields[0] == "C":
                        log("host controller connected: " + " ".join(fields[1:]))
                    elif fields[0] == "D":
                        log("host controller disconnected")
                        apply_state(fd, prev, ["0", "0", "0", "0", "0", "0", "0", "0", "0"])
    finally:
        fcntl.ioctl(fd, UI_DEV_DESTROY)
        os.close(fd)
        log("virtual controller removed")


main()
