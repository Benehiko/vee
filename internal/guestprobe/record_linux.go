package guestprobe

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const (
	// settle is how long the probe watches every window before it picks the
	// one that presents most.
	settle = 1500 * time.Millisecond
	// sampleEvery is the CPU sampling interval.
	sampleEvery = 250 * time.Millisecond
)

// Record finds the program to follow, passes it to hello, then records it for
// the given time. match, when set, limits the choice to windows whose class or
// process name contains it. With no X display or no window that presents,
// Record follows the busiest process and returns a trace without frames.
func Record(duration time.Duration, match string, hello func(Hello) error) (*Trace, error) {
	x, xErr := dialSession()
	if x != nil {
		defer func() { _ = x.Close() }()
	}
	target, err := findTarget(x, match)
	if err != nil {
		return nil, err
	}
	if target.Window == 0 && xErr != nil {
		fmt.Fprintf(os.Stderr, "no frame times: %v\n", xErr)
	}
	if err := hello(Hello{MonoUS: monoUS(), CPUs: runtime.NumCPU(), Target: target}); err != nil {
		return nil, err
	}

	tr := &Trace{}
	taskDir := filepath.Join("/proc", strconv.Itoa(target.PID), "task")
	start, startUS := time.Now(), monoUS()
	firstProcs, firstThreads := readTasks("/proc"), readTasks(taskDir)
	threads, cpu, last := firstThreads, readCPUTimes(), start
	for end := start.Add(duration); time.Now().Before(end); {
		tick := last.Add(sampleEvery)
		if err := collectFrames(x, target.Window, startUS, tick, tr); err != nil {
			return nil, err
		}
		now := time.Now()
		nextThreads, nextCPU := readTasks(taskDir), readCPUTimes()
		s := Sample{MonoUS: monoUS()}
		s.Busy, s.System = nextCPU.fractions(cpu)
		if top := busiest(threads, nextThreads, now.Sub(last).Seconds(), 1); len(top) > 0 {
			s.Top = top[0]
		}
		tr.Samples = append(tr.Samples, s)
		threads, cpu, last = nextThreads, nextCPU, now
	}
	elapsed := time.Since(start).Seconds()
	tr.Processes = busiest(firstProcs, readTasks("/proc"), elapsed, 10)
	tr.Threads = busiest(firstThreads, threads, elapsed, 10)
	return tr, nil
}

// collectFrames adds the window's frames to tr until the deadline. It skips
// frames from before fromUS, which were queued while the probe chose a target.
func collectFrames(x *XConn, window uint32, fromUS uint64, deadline time.Time, tr *Trace) error {
	if window == 0 {
		time.Sleep(time.Until(deadline))
		return nil
	}
	for time.Now().Before(deadline) {
		frames, err := x.Frames(deadline)
		if err != nil {
			return fmt.Errorf("read frame events: %w", err)
		}
		for _, f := range frames {
			if f.Window == window && f.UST >= fromUS {
				tr.add(f)
			}
		}
	}
	return nil
}

// add records one present. Frames completed at the same instant shared one
// refresh, and only the last of them was seen.
func (tr *Trace) add(f FramePresent) {
	tr.Presents++
	if n := len(tr.FramesUS); f.Skipped || (n > 0 && f.UST <= tr.FramesUS[n-1]) {
		return
	}
	tr.FramesUS = append(tr.FramesUS, f.UST)
}

func findTarget(x *XConn, match string) (Target, error) {
	match = strings.ToLower(match)
	matches := func(t Target) bool {
		return strings.Contains(strings.ToLower(t.Class), match) || strings.Contains(strings.ToLower(t.Name), match)
	}
	before, start := readTasks("/proc"), time.Now()
	counts := map[uint32]int{}
	if x != nil {
		if err := x.WatchAll(); err != nil {
			return Target{}, fmt.Errorf("list X windows: %w", err)
		}
		for end := start.Add(settle); time.Now().Before(end); {
			frames, err := x.Frames(end)
			if err != nil {
				return Target{}, fmt.Errorf("read frame events: %w", err)
			}
			for _, f := range frames {
				counts[f.Window]++
			}
		}
	} else {
		time.Sleep(settle)
	}

	var best Target
	for win, n := range counts {
		t := Target{Window: win}
		t.Class, t.PID = x.WindowOwner(win)
		t.Name = processName(t.PID)
		if matches(t) && (best.Window == 0 || n > counts[best.Window]) {
			best = t
		}
	}
	if best.Window != 0 {
		return best, nil
	}
	for _, p := range busiest(before, readTasks("/proc"), time.Since(start).Seconds(), 1000) {
		if t := (Target{PID: p.ID, Name: p.Name}); p.ID != os.Getpid() && matches(t) {
			return t, nil
		}
	}
	return Target{}, fmt.Errorf("no window or busy process matches %q", match)
}

func processName(pid int) string {
	if pid <= 0 {
		return ""
	}
	data, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "comm"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// dialSession connects to the desktop's X server. An SSH session has no
// DISPLAY, so the probe reads the display and cookie file from the command
// line of the running X server.
func dialSession() (*XConn, error) {
	if d := os.Getenv("DISPLAY"); d != "" {
		return DialX(d, os.Getenv("XAUTHORITY"))
	}
	for pid, t := range readTasks("/proc") {
		if t.name != "Xwayland" && t.name != "Xorg" {
			continue
		}
		data, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "cmdline"))
		if err != nil {
			continue
		}
		display, auth := xServerArgs(strings.Split(strings.TrimRight(string(data), "\x00"), "\x00"))
		return DialX(display, auth)
	}
	return nil, fmt.Errorf("no Xwayland or Xorg is running")
}

func readCPUTimes() cpuTimes {
	data, err := os.ReadFile("/proc/stat")
	if err != nil {
		return cpuTimes{}
	}
	return parseCPUTimes(string(data))
}

// monoUS returns CLOCK_MONOTONIC, the clock Xwayland stamps frames with.
func monoUS() uint64 {
	var ts unix.Timespec
	_ = unix.ClockGettime(unix.CLOCK_MONOTONIC, &ts)
	return uint64(ts.Nano() / 1000) //nolint:gosec // time since boot is positive
}

// readTasks reads <dir>/<id>/stat for every numeric id: the processes for
// /proc, or one process's threads for /proc/<pid>/task.
func readTasks(dir string) map[int]ticks {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	tasks := make(map[int]ticks, len(entries))
	for _, e := range entries {
		id, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name(), "stat")) //nolint:gosec // paths under /proc
		if err != nil {
			continue // the task exited
		}
		if t, ok := parseStat(string(data)); ok {
			tasks[id] = t
		}
	}
	return tasks
}
