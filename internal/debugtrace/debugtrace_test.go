package debugtrace

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Benehiko/vee/internal/guestprobe"
)

func recording(ms ...float64) *Recording {
	started := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	rec := &Recording{Started: started, Hello: guestprobe.Hello{MonoUS: 1e6}, Guest: &guestprobe.Trace{}}
	at := 1e6
	for i := 0; at < 11e6; i++ {
		rec.Guest.FramesUS = append(rec.Guest.FramesUS, uint64(at))
		at += 1000 * ms[i%len(ms)]
	}
	rec.Guest.Presents = len(rec.Guest.FramesUS)
	for i := 1; i <= 20; i++ {
		rec.Host = append(rec.Host, HostSample{At: started.Add(time.Duration(i) * 500 * time.Millisecond), GPU: 0.4})
	}
	return rec
}

func TestAnalyzeFrameTimes(t *testing.T) {
	r := Analyze(recording(slices.Concat(slices.Repeat([]float64{20}, 19), []float64{80})...))
	if r.FPS < 43 || r.FPS > 44 {
		t.Errorf("FPS = %.1f, want 1000/23", r.FPS)
	}
	if r.P50 != 20 || r.P99 != 80 || r.Max != 80 {
		t.Errorf("p50, p99, max = %v, %v, %v, want 20, 80, 80", r.P50, r.P99, r.Max)
	}
	if r.HitchTotal != 21 || len(r.Hitches) != maxHitches {
		t.Errorf("hitches = %d, listed %d, want 21 and %d", r.HitchTotal, len(r.Hitches), maxHitches)
	}
}

func TestMixedFrameTimes(t *testing.T) {
	if r := Analyze(recording(8, 8, 8, 33)); r.HitchTotal != 0 {
		t.Errorf("hitches = %d, want none", r.HitchTotal)
	}
}

func TestVerdict(t *testing.T) {
	tests := []struct {
		name string
		edit func(*Recording)
		ms   float64
		want string
	}{
		{"capped", func(*Recording) {}, 1000. / 60, "sets the pace"},
		{"mailbox presents", func(rec *Recording) { rec.Guest.Presents *= 6 }, 8.6, "sets the pace"},
		{"gpu", func(rec *Recording) {
			for i := range rec.Host {
				rec.Host[i].GPU = 0.97
			}
		}, 27, "GPU-bound"},
		{"render thread", func(rec *Recording) {
			for i := range rec.Host {
				rec.Host[i].Render = 0.95
			}
		}, 27, "render thread"},
		{"guest thread", func(rec *Recording) {
			rec.Guest.Threads = []guestprobe.Usage{{Name: "GameThread", CPU: 0.98}}
		}, 27, `"GameThread"`},
		{"latency", func(*Recording) {}, 27, "Nothing is saturated"},
		{"gpu reset", func(rec *Recording) { rec.GPUResets = 1 }, 1000. / 60, "reset the GPU"},
		{"no window", func(rec *Recording) { rec.Guest.FramesUS = nil }, 27, "No window"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := recording(tt.ms)
			tt.edit(rec)
			if got := Analyze(rec).Verdict; !strings.Contains(got, tt.want) {
				t.Errorf("verdict = %q, want it to mention %q", got, tt.want)
			}
		})
	}
}

func TestHitchCause(t *testing.T) {
	rec := recording(20)
	at := slices.Index(rec.Guest.FramesUS, 6e6)
	rec.Guest.FramesUS = slices.Delete(rec.Guest.FramesUS, at+1, at+10)
	rec.Host[10].Compiler = 2.5 // covers 5.0 s to 5.5 s of the trace

	r := Analyze(rec)
	if r.HitchTotal != 1 {
		t.Fatalf("hitches = %d, want 1", r.HitchTotal)
	}
	if h := r.Hitches[0]; h.MS != 200 || !strings.Contains(h.Cause, "shader compiler") {
		t.Errorf("hitch = %+v, want 200 ms caused by the shader compiler", h)
	}

	rec.Host[10].Compiler, rec.Host[12].Compiler = 0, 2.5
	if h := Analyze(rec).Hitches[0]; h.Cause != "" {
		t.Errorf("cause = %q, want none: the compiler was busy later", h.Cause)
	}
}

func TestHostReadingSince(t *testing.T) {
	at := time.Now()
	prev := hostReading{at: at, qemu: 10 * time.Second, render: map[int][]time.Duration{1: {0, time.Second}, 2: {0}}}
	cur := hostReading{
		at: at.Add(2 * time.Second), gpu: 0.5, qemu: 13 * time.Second,
		render: map[int][]time.Duration{1: {time.Second, 2500 * time.Millisecond}, 2: {0, 9 * time.Second}, 3: {time.Hour}},
	}
	got := cur.since(prev)
	if got.QEMU != 1.5 || got.Render != 0.75 || got.GPU != 0.5 {
		t.Errorf("since() = %+v, want QEMU 1.5, Render 0.75, GPU 0.5", got)
	}
}

func TestParseHost(t *testing.T) {
	gpu, resets := parseAccelerator(`"PerformanceStatistics" = {"recoveryCount"=3,"Renderer Utilization %"=52,"Device Utilization %"=54}`)
	if gpu != 0.54 || resets != 3 {
		t.Errorf("parseAccelerator() = %v, %v, want 0.54, 3", gpu, resets)
	}

	procs := parseProcesses("  10     1  60:41.29 /opt/qemu-system-aarch64\n  11    10   0:00.03 /opt/virgl render_server\n  12 11 1:00:01.50 x\nbad\n")
	if len(procs) != 3 || procs[1].comm != "/opt/virgl render_server" || procs[2].cpu != time.Hour+1500*time.Millisecond {
		t.Errorf("parseProcesses() = %+v", procs)
	}
	if got := descendants(procs, 10); !slices.Equal(got, []int{11, 12}) {
		t.Errorf("descendants() = %v, want [11 12]", got)
	}

	threads := parseThreadTimes(`USER       PID   TT   %CPU STAT PRI     STIME     UTIME COMMAND
user     48518   ??    4.9 S    31T   0:03.18   0:01.71 /x/virgl_render_server --worker
         48518        17.7 R    31T   0:08.22   0:09.11
`)
	if want := []time.Duration{4890 * time.Millisecond, 17330 * time.Millisecond}; !slices.Equal(threads, want) {
		t.Errorf("parseThreadTimes() = %v, want %v", threads, want)
	}
}

func TestSummarizeLog(t *testing.T) {
	got := summarizeLog(`=== boot on 2026-01-01 ===
Dec 13 00:10:37  virgl_render_server[46907] <Debug>: no error here
[mvk-error] Lost VkDevice 0x1234
[mvk-error] Lost VkDevice 0x99
[mvk-info] fine
error: one
`)
	want := []LogCount{{"[mvk-error] Lost VkDevice 0x1234", 2}, {"error: one", 1}}
	if !slices.Equal(got, want) {
		t.Errorf("summarizeLog() = %+v, want %+v", got, want)
	}
}

func TestHostReports(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	for name, age := range map[string]time.Duration{
		"qemu-system-aarch64-1.ips": time.Minute,
		"gpuEvent-x.ips":            time.Second,
		"qemu-system-old.ips":       48 * time.Hour,
		"Safari-1.ips":              time.Minute,
	} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, now, now.Add(-age)); err != nil {
			t.Fatal(err)
		}
	}
	got := hostReports([]string{dir, filepath.Join(dir, "absent")}, now.Add(-time.Hour))
	want := []string{filepath.Join(dir, "gpuEvent-x.ips"), filepath.Join(dir, "qemu-system-aarch64-1.ips")}
	if !slices.Equal(got, want) {
		t.Errorf("hostReports() = %v, want %v", got, want)
	}
}
