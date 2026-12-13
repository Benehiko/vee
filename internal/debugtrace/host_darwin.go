package debugtrace

import (
	"context"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// readHost reads the counters with ioreg and ps, which need no privileges.
func readHost(ctx context.Context, qemuPID int) (hostReading, error) {
	accel, err := exec.CommandContext(ctx, "ioreg", "-r", "-c", "IOAccelerator", "-d", "1", "-w", "0").Output()
	if err != nil {
		return hostReading{}, err
	}
	list, err := exec.CommandContext(ctx, "ps", "-axo", "pid=,ppid=,time=,comm=").Output()
	if err != nil {
		return hostReading{}, err
	}
	r := hostReading{at: time.Now(), render: map[int][]time.Duration{}}
	r.gpu, r.resets = parseAccelerator(string(accel))
	procs := parseProcesses(string(list))
	byPID := make(map[int]hostProcess, len(procs))
	for _, p := range procs {
		byPID[p.pid] = p
		if filepath.Base(p.comm) == "MTLCompilerService" {
			r.compiler += p.cpu
		}
	}
	r.qemu = byPID[qemuPID].cpu
	for _, pid := range descendants(procs, qemuPID) {
		// Every guest Vulkan program has a worker, and most sit idle.
		if p := byPID[pid]; !strings.Contains(p.comm, "virgl_render_server") || p.cpu < time.Second {
			continue
		}
		threads, err := exec.CommandContext(ctx, "ps", "-M", "-p", strconv.Itoa(pid)).Output() //nolint:gosec // pid is a number from ps
		if err == nil {
			r.render[pid] = parseThreadTimes(string(threads))
		}
	}
	return r, nil
}
