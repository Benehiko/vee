package guestprobe

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
)

// clockTicks is USER_HZ, the unit of /proc CPU times. Linux fixes it at 100
// on arm64 and x86.
const clockTicks = 100

// ticks is the CPU time of one task.
type ticks struct {
	name         string
	user, system uint64
}

// parseStat reads the name, utime and stime from a /proc stat line. The name
// may itself hold spaces and parentheses, so it ends at the last one.
func parseStat(line string) (ticks, bool) {
	open, end := strings.IndexByte(line, '('), strings.LastIndexByte(line, ')')
	if open < 0 || end < open {
		return ticks{}, false
	}
	fields := strings.Fields(line[end+1:])
	if len(fields) < 13 {
		return ticks{}, false
	}
	user, err1 := strconv.ParseUint(fields[11], 10, 64)
	system, err2 := strconv.ParseUint(fields[12], 10, 64)
	return ticks{name: line[open+1 : end], user: user, system: system}, err1 == nil && err2 == nil
}

// busiest returns the tasks that used most CPU between two readings, at most
// limit of them.
func busiest(before, after map[int]ticks, seconds float64, limit int) []Usage {
	var out []Usage
	for id, b := range after {
		a := before[id] // zero for a task that started in between
		if b.user < a.user || b.system < a.system || seconds <= 0 {
			continue
		}
		user, system := float64(b.user-a.user), float64(b.system-a.system)
		if user+system == 0 {
			continue
		}
		scale := 1 / (clockTicks * seconds)
		out = append(out, Usage{ID: id, Name: b.name, CPU: (user + system) * scale, System: system * scale})
	}
	slices.SortFunc(out, func(a, b Usage) int {
		return cmp.Or(cmp.Compare(b.CPU, a.CPU), cmp.Compare(a.ID, b.ID))
	})
	return out[:min(limit, len(out))]
}

// cpuTimes is the first line of /proc/stat, in ticks over all CPUs.
type cpuTimes struct{ busy, system, total uint64 }

func parseCPUTimes(stat string) cpuTimes {
	line, _, _ := strings.Cut(stat, "\n")
	fields := strings.Fields(line)
	if len(fields) < 8 || fields[0] != "cpu" {
		return cpuTimes{}
	}
	// user nice system idle iowait irq softirq steal; guest time repeats user.
	var v [8]uint64
	for i := range min(len(v), len(fields)-1) {
		v[i], _ = strconv.ParseUint(fields[i+1], 10, 64)
	}
	var t cpuTimes
	for _, n := range v {
		t.total += n
	}
	t.busy = t.total - v[3] - v[4]
	t.system = v[2] + v[5] + v[6]
	return t
}

// fractions returns the busy and system shares of all CPU time since prev.
func (t cpuTimes) fractions(prev cpuTimes) (busy, system float64) {
	if t.total <= prev.total {
		return 0, 0
	}
	total := float64(t.total - prev.total)
	return float64(t.busy-min(prev.busy, t.busy)) / total, float64(t.system-min(prev.system, t.system)) / total
}

// xServerArgs finds the display and authority file in an X server's command
// line. The display defaults to :0, which Xorg also assumes.
func xServerArgs(argv []string) (display, auth string) {
	display = ":0"
	for i, arg := range argv {
		switch {
		case i > 0 && strings.HasPrefix(arg, ":"):
			display = arg
		case arg == "-auth" && i+1 < len(argv):
			auth = argv[i+1]
		}
	}
	return display, auth
}
