package guestprobe

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestParseStat(t *testing.T) {
	got, ok := parseStat("6535 (Main (x) y) S 1 2 3 4 5 6 7 8 9 10 250 40 0 0 20 0")
	if want := (ticks{name: "Main (x) y", user: 250, system: 40}); !ok || got != want {
		t.Errorf("parseStat() = %+v, %v, want %+v", got, ok, want)
	}
	for _, bad := range []string{"", "1 (x", "1 (x) S 1 2", "1 (x) S 1 2 3 4 5 6 7 8 9 10 a b 0"} {
		if _, ok := parseStat(bad); ok {
			t.Errorf("parseStat(%q) succeeded", bad)
		}
	}
}

func TestBusiest(t *testing.T) {
	before := map[int]ticks{1: {"idle", 5, 5}, 2: {"busy", 100, 0}, 3: {"reused", 900, 0}}
	after := map[int]ticks{1: {"idle", 5, 5}, 2: {"busy", 250, 50}, 3: {"reused", 1, 0}, 4: {"new", 20, 0}}
	got := busiest(before, after, 2, 10)
	want := []Usage{{ID: 2, Name: "busy", CPU: 1, System: 0.25}, {ID: 4, Name: "new", CPU: 0.1}}
	if !slices.Equal(got, want) {
		t.Errorf("busiest() = %+v, want %+v", got, want)
	}
	if got := busiest(before, after, 2, 1); len(got) != 1 {
		t.Errorf("busiest() with limit 1 returned %d tasks", len(got))
	}
}

func TestCPUFractions(t *testing.T) {
	prev := parseCPUTimes("cpu  100 0 100 800 0 0 0 0 0 0\ncpu0 1\n")
	cur := parseCPUTimes("cpu  130 0 110 850 10 0 0 0 0 0\n")
	busy, system := cur.fractions(prev)
	if busy != 0.4 || system != 0.1 {
		t.Errorf("fractions() = %v, %v, want 0.4, 0.1", busy, system)
	}
	if busy, system := cur.fractions(cur); busy != 0 || system != 0 {
		t.Errorf("fractions() without time passing = %v, %v, want 0, 0", busy, system)
	}
}

func TestXServerArgs(t *testing.T) {
	display, auth := xServerArgs([]string{"/usr/bin/Xwayland", ":1", "-auth", "/run/user/1000/xauth_x", "-rootless"})
	if display != ":1" || auth != "/run/user/1000/xauth_x" {
		t.Errorf("xServerArgs() = %q, %q", display, auth)
	}
	if display, auth := xServerArgs([]string{"/usr/libexec/Xorg"}); display != ":0" || auth != "" {
		t.Errorf("xServerArgs() without arguments = %q, %q, want :0 and none", display, auth)
	}
}

func TestReadCookie(t *testing.T) {
	field := func(s string) []byte {
		return append(binary.BigEndian.AppendUint16(nil, uint16(len(s))), s...) //nolint:gosec // short test strings
	}
	entry := func(name, value string) []byte {
		return slices.Concat([]byte{1, 0}, field("host"), field("0"), field(name), field(value))
	}
	path := filepath.Join(t.TempDir(), "xauth")
	data := slices.Concat(entry("OTHER", "no"), entry("MIT-MAGIC-COOKIE-1", "0123456789abcdef"))
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := readCookie(path); string(got) != "0123456789abcdef" {
		t.Errorf("readCookie() = %q", got)
	}
	if err := os.WriteFile(path, data[:len(data)-4], 0o600); err != nil {
		t.Fatal(err)
	}
	if got := readCookie(path); got != nil {
		t.Errorf("readCookie() of a truncated file = %q, want none", got)
	}
}

func TestFrameEvents(t *testing.T) {
	const present = 148
	event := func(evtype uint16, kind, mode byte, window uint32, ust uint64) []byte {
		p := make([]byte, 40)
		p[0], p[1], p[10], p[11] = xGenericEvent, present, kind, mode
		binary.LittleEndian.PutUint32(p[4:], 2) // 8 bytes beyond the first 32
		binary.LittleEndian.PutUint16(p[8:], evtype)
		binary.LittleEndian.PutUint32(p[16:], window)
		binary.LittleEndian.PutUint64(p[24:], ust)
		return p
	}
	stream := slices.Concat(
		make([]byte, 32),                           // an error
		event(0, 0, 0, 7, 1),                       // a configure event
		event(presentCompleteNotify, 1, 0, 7, 2),   // a NotifyMSC completion
		event(presentCompleteNotify, 0, 1, 7, 100), // shown
		event(presentCompleteNotify, 0, presentSkipped, 8, 200),
	)
	x := &XConn{rd: bufio.NewReader(bytes.NewReader(stream)), present: present}
	for range 5 {
		pkt, err := x.readPacket()
		if err != nil {
			t.Fatal(err)
		}
		x.queue(pkt)
	}
	want := []FramePresent{{Window: 7, UST: 100}, {Window: 8, UST: 200, Skipped: true}}
	if !slices.Equal(x.pending, want) {
		t.Errorf("frames = %+v, want %+v", x.pending, want)
	}
}
