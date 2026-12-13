package guestprobe

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

// X11 protocol constants, from the core protocol and the Present extension.
const (
	opGetProperty    = 20
	opInternAtom     = 16
	opQueryTree      = 15
	opQueryExtension = 98

	presentQueryVersion = 0
	presentSelectInput  = 3

	presentCompleteNotifyMask = 1 << 1
	presentCompleteNotify     = 1
	presentKindPixmap         = 0

	xError        = 0
	xReply        = 1
	xGenericEvent = 35

	xaCardinal = 6
	xaString   = 31
	xaWMClass  = 67
)

// FramePresent is one frame the X server finished presenting.
type FramePresent struct {
	Window uint32
	// UST is the server's completion time in microseconds (CLOCK_MONOTONIC).
	UST uint64
	// Skipped is set when a newer frame replaced this one before it reached
	// the screen, as mailbox presentation does above the refresh rate.
	Skipped bool
}

// presentSkipped is CompleteModeSkip.
const presentSkipped = 2

// XConn is an X11 connection that watches other clients' windows for
// presented frames. The Present extension reports a window's completions to
// every client that selects them, so the watched program needs no layer,
// overlay or preload.
type XConn struct {
	conn    net.Conn
	rd      *bufio.Reader
	root    uint32
	idBase  uint32
	idNext  uint32
	present byte
	seq     uint16
	atomPID uint32
	watched map[uint32]bool
	pending []FramePresent
}

// DialX connects to the X server on a display such as ":0", with the
// MIT-MAGIC-COOKIE-1 cookie from xauthority when the file has one.
func DialX(display, xauthority string) (*XConn, error) {
	num, ok := strings.CutPrefix(display, ":")
	if !ok {
		return nil, fmt.Errorf("display %q is not a local X display", display)
	}
	num, _, _ = strings.Cut(num, ".")
	if _, err := strconv.Atoi(num); err != nil {
		return nil, fmt.Errorf("display %q has no number", display)
	}
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: "/tmp/.X11-unix/X" + num, Net: "unix"})
	if err != nil {
		return nil, fmt.Errorf("connect to X display %s: %w", display, err)
	}
	x := &XConn{conn: conn, rd: bufio.NewReaderSize(conn, 1<<16), watched: map[uint32]bool{}}
	if err := x.setup(readCookie(xauthority)); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := x.initPresent(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return x, nil
}

// Close ends the connection.
func (x *XConn) Close() error { return x.conn.Close() }

func (x *XConn) setup(cookie []byte) error {
	name := ""
	if len(cookie) > 0 {
		name = "MIT-MAGIC-COOKIE-1"
	}
	req := []byte{'l', 0, 11, 0, 0, 0}
	req = binary.LittleEndian.AppendUint16(req, uint16(len(name)))   //nolint:gosec // constant length
	req = binary.LittleEndian.AppendUint16(req, uint16(len(cookie))) //nolint:gosec // cookies are 16 bytes
	req = append(req, 0, 0)
	req = append(req, pad4([]byte(name))...)
	req = append(req, pad4(cookie)...)
	if _, err := x.conn.Write(req); err != nil {
		return err
	}
	head := make([]byte, 8)
	if _, err := io.ReadFull(x.rd, head); err != nil {
		return fmt.Errorf("set up the X connection: %w", err)
	}
	body := make([]byte, 4*int(binary.LittleEndian.Uint16(head[6:])))
	if _, err := io.ReadFull(x.rd, body); err != nil {
		return fmt.Errorf("set up the X connection: %w", err)
	}
	if head[0] != 1 {
		return fmt.Errorf("the X server refused the connection: %s", strings.TrimRight(string(body[:min(int(head[1]), len(body))]), "\x00\n"))
	}
	if len(body) < 32 {
		return errors.New("short setup reply from the X server")
	}
	x.idBase = binary.LittleEndian.Uint32(body[4:])
	vendor := int(binary.LittleEndian.Uint16(body[16:]))
	formats := int(body[21])
	screen := 32 + (vendor+3)&^3 + 8*formats
	if len(body) < screen+4 {
		return errors.New("no screen in the X server setup reply")
	}
	x.root = binary.LittleEndian.Uint32(body[screen:])
	return nil
}

func (x *XConn) initPresent() error {
	ext := []byte("Present")
	body := binary.LittleEndian.AppendUint16(nil, uint16(len(ext))) //nolint:gosec // constant length
	body = append(body, 0, 0)
	rep, err := x.call(opQueryExtension, 0, append(body, pad4(ext)...))
	if err != nil {
		return err
	}
	if rep[8] == 0 {
		return errors.New("the X server has no Present extension")
	}
	x.present = rep[9]
	version := binary.LittleEndian.AppendUint32(nil, 1)
	version = binary.LittleEndian.AppendUint32(version, 2)
	if _, err := x.call(x.present, presentQueryVersion, version); err != nil {
		return err
	}
	atom := []byte("_NET_WM_PID")
	body = binary.LittleEndian.AppendUint16(nil, uint16(len(atom))) //nolint:gosec // constant length
	body = append(body, 0, 0)
	rep, err = x.call(opInternAtom, 0, append(body, pad4(atom)...))
	if err != nil {
		return err
	}
	x.atomPID = binary.LittleEndian.Uint32(rep[8:])
	return nil
}

// send writes one request. data is the byte after the opcode.
func (x *XConn) send(opcode, data byte, body []byte) error {
	req := []byte{opcode, data}
	req = binary.LittleEndian.AppendUint16(req, uint16(1+len(body)/4)) //nolint:gosec // requests here are tens of bytes
	x.seq++
	_, err := x.conn.Write(append(req, body...))
	return err
}

// errX is an X protocol error reply, e.g. for a window that just closed.
type errX struct{ code byte }

func (e errX) Error() string { return fmt.Sprintf("X error %d", e.code) }

// call sends a request and returns its reply, queueing events that arrive
// first.
func (x *XConn) call(opcode, data byte, body []byte) ([]byte, error) {
	if err := x.send(opcode, data, body); err != nil {
		return nil, err
	}
	for {
		pkt, err := x.readPacket()
		if err != nil {
			return nil, err
		}
		seq := binary.LittleEndian.Uint16(pkt[2:])
		switch {
		case pkt[0] == xReply && seq == x.seq:
			return pkt, nil
		case pkt[0] == xError && seq == x.seq:
			return nil, errX{pkt[1]}
		}
		x.queue(pkt)
	}
}

// readPacket reads one reply, event or error.
func (x *XConn) readPacket() ([]byte, error) {
	pkt := make([]byte, 32)
	if _, err := io.ReadFull(x.rd, pkt); err != nil {
		return nil, err
	}
	if kind := pkt[0] & 0x7f; kind == xReply || kind == xGenericEvent {
		extra := 4 * int64(binary.LittleEndian.Uint32(pkt[4:]))
		if extra > 1<<24 {
			return nil, fmt.Errorf("oversized X packet: %d bytes", extra)
		}
		rest := make([]byte, extra)
		if _, err := io.ReadFull(x.rd, rest); err != nil {
			return nil, err
		}
		pkt = append(pkt, rest...)
	}
	return pkt, nil
}

// queue keeps a packet if it is a frame completion.
func (x *XConn) queue(pkt []byte) {
	if pkt[0]&0x7f != xGenericEvent || pkt[1] != x.present || len(pkt) < 40 ||
		binary.LittleEndian.Uint16(pkt[8:]) != presentCompleteNotify || pkt[10] != presentKindPixmap {
		return
	}
	x.pending = append(x.pending, FramePresent{
		Window:  binary.LittleEndian.Uint32(pkt[16:]),
		UST:     binary.LittleEndian.Uint64(pkt[24:]),
		Skipped: pkt[11] == presentSkipped,
	})
}

// WatchAll selects frame completions on every window that exists now and is
// not watched yet. Call it again to pick up new windows.
func (x *XConn) WatchAll() error {
	todo := []uint32{x.root}
	for len(todo) > 0 {
		win := todo[0]
		todo = todo[1:]
		rep, err := x.call(opQueryTree, 0, binary.LittleEndian.AppendUint32(nil, win))
		if errors.As(err, &errX{}) {
			continue
		} else if err != nil {
			return err
		}
		for off := 32; off+4 <= len(rep); off += 4 {
			todo = append(todo, binary.LittleEndian.Uint32(rep[off:]))
		}
		if win == x.root || x.watched[win] {
			continue
		}
		x.watched[win] = true
		x.idNext++
		body := binary.LittleEndian.AppendUint32(nil, x.idBase|x.idNext)
		body = binary.LittleEndian.AppendUint32(body, win)
		body = binary.LittleEndian.AppendUint32(body, presentCompleteNotifyMask)
		if err := x.send(x.present, presentSelectInput, body); err != nil {
			return err
		}
	}
	return nil
}

// Frames returns the frames presented until the deadline, or sooner once some
// arrived.
func (x *XConn) Frames(deadline time.Time) ([]FramePresent, error) {
	for len(x.pending) == 0 {
		if err := x.conn.SetReadDeadline(deadline); err != nil {
			return nil, err
		}
		// Peek so a timeout never splits a packet.
		_, err := x.rd.Peek(32)
		if errR := x.conn.SetReadDeadline(time.Time{}); errR != nil {
			return nil, errR
		}
		if errors.Is(err, os.ErrDeadlineExceeded) {
			return nil, nil
		} else if err != nil {
			return nil, err
		}
		pkt, err := x.readPacket()
		if err != nil {
			return nil, err
		}
		x.queue(pkt)
	}
	frames := x.pending
	x.pending = nil
	return frames, nil
}

// WindowOwner returns the WM_CLASS and process ID of the window, taken from
// the window or its closest ancestor that has them. Games present to a child
// of the window that carries the properties.
func (x *XConn) WindowOwner(win uint32) (class string, pid int) {
	for win != 0 && win != x.root && (class == "" || pid == 0) {
		if class == "" {
			if v := x.property(win, xaWMClass, xaString); len(v) > 0 {
				parts := strings.Split(strings.TrimRight(string(v), "\x00"), "\x00")
				class = parts[len(parts)-1]
			}
		}
		if pid == 0 {
			if v := x.property(win, x.atomPID, xaCardinal); len(v) >= 4 {
				pid = int(binary.LittleEndian.Uint32(v))
			}
		}
		rep, err := x.call(opQueryTree, 0, binary.LittleEndian.AppendUint32(nil, win))
		if err != nil {
			return class, pid
		}
		win = binary.LittleEndian.Uint32(rep[12:])
	}
	return class, pid
}

func (x *XConn) property(win, prop, typ uint32) []byte {
	var body []byte
	for _, v := range []uint32{win, prop, typ, 0, 64} {
		body = binary.LittleEndian.AppendUint32(body, v)
	}
	rep, err := x.call(opGetProperty, 0, body)
	if err != nil {
		return nil
	}
	size := int(binary.LittleEndian.Uint32(rep[16:])) * int(rep[1]) / 8
	if size < 0 || 32+size > len(rep) {
		return nil
	}
	return rep[32 : 32+size]
}

// readCookie returns the first MIT-MAGIC-COOKIE-1 in an Xauthority file, or
// nil. A compositor writes one file per Xwayland, so the first entry fits.
func readCookie(path string) []byte {
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path) //nolint:gosec // path comes from the session's own Xwayland command line.
	if err != nil {
		return nil
	}
	next := func() []byte {
		if len(data) < 2 {
			data = nil
			return nil
		}
		n := int(binary.BigEndian.Uint16(data))
		if len(data) < 2+n {
			data = nil
			return nil
		}
		field := data[2 : 2+n]
		data = data[2+n:]
		return field
	}
	for len(data) > 2 {
		data = data[2:] // family
		next()          // address
		next()          // display
		name, value := next(), next()
		if string(name) == "MIT-MAGIC-COOKIE-1" {
			return value
		}
	}
	return nil
}

func pad4(b []byte) []byte {
	return append(b[:len(b):len(b)], make([]byte, -len(b)&3)...)
}
