package debugtrace

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// HostSample is what the host spent on the VM over one sampling interval.
// CPU figures are in cores.
type HostSample struct {
	At time.Time `json:"at"`
	// GPU is the host GPU's utilization, from 0 to 1.
	GPU float64 `json:"gpu"`
	// Render is the busiest thread of any of the VM's Venus render workers.
	Render float64 `json:"render"`
	// Compiler is Metal's shader compiler, over all its processes.
	Compiler float64 `json:"compiler"`
	// QEMU is the whole QEMU process, guest CPU time included.
	QEMU float64 `json:"qemu"`
}

// hostReading is one set of cumulative counters; two make a HostSample.
type hostReading struct {
	at       time.Time
	gpu      float64
	resets   int
	qemu     time.Duration
	compiler time.Duration
	// render holds each worker's thread times, in the order ps lists them.
	render map[int][]time.Duration
}

// hostReader reads the counters for the VM whose QEMU is pid.
type hostReader func(ctx context.Context, pid int) (hostReading, error)

// sampleHost calls read on every tick until ctx ends. It returns the samples
// and how many times the GPU was reset meanwhile.
func sampleHost(ctx context.Context, read hostReader, pid int, every time.Duration) ([]HostSample, int) {
	var samples []HostSample
	resets := 0
	prev, err := read(ctx, pid)
	if err != nil {
		return nil, 0
	}
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return samples, resets
		case <-ticker.C:
			cur, err := read(ctx, pid)
			if err != nil {
				continue
			}
			samples = append(samples, cur.since(prev))
			resets += max(0, cur.resets-prev.resets)
			prev = cur
		}
	}
}

func (r hostReading) since(prev hostReading) HostSample {
	elapsed := r.at.Sub(prev.at).Seconds()
	if elapsed <= 0 {
		return HostSample{At: r.at, GPU: r.gpu}
	}
	cores := func(cur, old time.Duration) float64 { return max(0, (cur-old).Seconds()/elapsed) }
	s := HostSample{At: r.at, GPU: r.gpu, QEMU: cores(r.qemu, prev.qemu), Compiler: cores(r.compiler, prev.compiler)}
	for pid, threads := range r.render {
		old := prev.render[pid]
		// ps gives threads no ID, so a worker whose thread count changed
		// cannot be compared in this interval.
		if len(old) != len(threads) {
			continue
		}
		for i, t := range threads {
			s.Render = max(s.Render, cores(t, old[i]))
		}
	}
	return s
}

var (
	gpuUtilization = regexp.MustCompile(`"Device Utilization %"=(\d+)`)
	gpuRecoveries  = regexp.MustCompile(`"recoveryCount"=(\d+)`)
)

// parseAccelerator reads the GPU's utilization and reset count from
// `ioreg -c IOAccelerator`.
func parseAccelerator(out string) (gpu float64, resets int) {
	if m := gpuUtilization.FindStringSubmatch(out); m != nil {
		pct, _ := strconv.Atoi(m[1])
		gpu = float64(pct) / 100
	}
	if m := gpuRecoveries.FindStringSubmatch(out); m != nil {
		resets, _ = strconv.Atoi(m[1])
	}
	return gpu, resets
}

// hostProcess is one line of `ps -axo pid=,ppid=,time=,comm=`.
type hostProcess struct {
	pid, ppid int
	cpu       time.Duration
	comm      string
}

func parseProcesses(out string) []hostProcess {
	var procs []hostProcess
	for line := range strings.Lines(out) {
		f := strings.Fields(line)
		if len(f) < 4 {
			continue
		}
		pid, err1 := strconv.Atoi(f[0])
		ppid, err2 := strconv.Atoi(f[1])
		if err1 != nil || err2 != nil {
			continue
		}
		procs = append(procs, hostProcess{pid: pid, ppid: ppid, cpu: parseCPUTime(f[2]), comm: strings.Join(f[3:], " ")})
	}
	return procs
}

// descendants returns the process IDs below root.
func descendants(procs []hostProcess, root int) []int {
	tree := []int{root}
	for i := 0; i < len(tree); i++ {
		for _, p := range procs {
			if p.ppid == tree[i] && !slices.Contains(tree, p.pid) {
				tree = append(tree, p.pid)
			}
		}
	}
	return tree[1:]
}

// parseThreadTimes reads each thread's CPU time from `ps -M -p <pid>`, whose
// lines hold the system and user times after the thread's priority.
func parseThreadTimes(out string) []time.Duration {
	var threads []time.Duration
	for line := range strings.Lines(out) {
		var times []time.Duration
		for _, f := range strings.Fields(line) {
			if strings.Contains(f, ":") && strings.Trim(f, "0123456789:.") == "" {
				times = append(times, parseCPUTime(f))
			}
		}
		if len(times) >= 2 {
			threads = append(threads, times[0]+times[1])
		}
	}
	return threads
}

// parseCPUTime parses ps's [hours:]minutes:seconds.hundredths.
func parseCPUTime(s string) time.Duration {
	var total float64
	for part := range strings.SplitSeq(s, ":") {
		v, err := strconv.ParseFloat(part, 64)
		if err != nil {
			return 0
		}
		total = total*60 + v
	}
	return time.Duration(total * float64(time.Second))
}
