package debugtrace

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/Benehiko/vee/internal/guestprobe"
)

// Recording is everything one trace captured, on both sides.
type Recording struct {
	VM      string            `json:"vm"`
	Started time.Time         `json:"started"`
	Hello   guestprobe.Hello  `json:"hello"`
	Guest   *guestprobe.Trace `json:"guest"`
	Host    []HostSample      `json:"host,omitempty"`
	// GPUResets counts how often macOS reset the GPU during the trace.
	GPUResets int `json:"gpu_resets"`
}

// Report is the analysis of a Recording. Times are in milliseconds.
type Report struct {
	FPS        float64 `json:"fps"`
	PresentFPS float64 `json:"present_fps"`
	P50        float64 `json:"p50_ms"`
	P90        float64 `json:"p90_ms"`
	P99        float64 `json:"p99_ms"`
	Max        float64 `json:"max_ms"`
	Hitches    []Hitch `json:"hitches,omitempty"`
	// HitchTotal counts every hitch; Hitches holds the longest.
	HitchTotal int `json:"hitch_total"`

	GPU       float64          `json:"gpu"`
	Render    float64          `json:"render_thread"`
	Compiler  float64          `json:"shader_compiler"`
	GuestBusy float64          `json:"guest_busy"`
	GuestSys  float64          `json:"guest_system"`
	TopThread guestprobe.Usage `json:"top_thread"`

	Verdict string `json:"verdict"`
}

// Hitch is a frame that took much longer than the typical one.
type Hitch struct {
	// AtS is when the frame arrived, in seconds from the trace's start.
	AtS float64 `json:"at_s"`
	MS  float64 `json:"ms"`
	// Cause names what stood out while the frame was late, if anything did.
	Cause string `json:"cause,omitempty"`
}

const (
	// saturated is the share of a core, or of the GPU, above which it bounds
	// the frame rate.
	saturated = 0.85
	// compiling is the shader compiler's CPU use, in cores, that explains a
	// hitch.
	compiling = 0.5
	// maxHitches is how many hitches a report lists.
	maxHitches = 10
)

// Analyze turns a recording into a report.
func Analyze(rec *Recording) Report {
	var r Report
	g := rec.Guest
	for _, h := range rec.Host {
		r.GPU += h.GPU / float64(len(rec.Host))
		r.Render += h.Render / float64(len(rec.Host))
		r.Compiler += h.Compiler / float64(len(rec.Host))
	}
	for _, s := range g.Samples {
		r.GuestBusy += s.Busy / float64(len(g.Samples))
		r.GuestSys += s.System / float64(len(g.Samples))
	}
	if len(g.Threads) > 0 {
		r.TopThread = g.Threads[0]
	}

	if len(g.FramesUS) > 1 {
		frames := make([]float64, 0, len(g.FramesUS)-1)
		for i := 1; i < len(g.FramesUS); i++ {
			frames = append(frames, float64(g.FramesUS[i]-g.FramesUS[i-1])/1000)
		}
		span := float64(g.FramesUS[len(g.FramesUS)-1]-g.FramesUS[0]) / 1e6
		r.FPS = float64(len(frames)) / span
		r.PresentFPS = float64(g.Presents-1) / span
		sorted := slices.Sorted(slices.Values(frames))
		r.P50, r.P90, r.P99, r.Max = percentile(sorted, 0.50), percentile(sorted, 0.90), percentile(sorted, 0.99), sorted[len(sorted)-1]
		r.Hitches = rec.hitches(frames, max(2*r.P50, 1.5*r.P90, r.P50+10))
		r.HitchTotal = len(r.Hitches)
		slices.SortFunc(r.Hitches, func(a, b Hitch) int { return cmp.Compare(b.MS, a.MS) })
		r.Hitches = r.Hitches[:min(maxHitches, len(r.Hitches))]
	}
	r.Verdict = verdict(rec, r)
	return r
}

// percentile returns the nearest-rank percentile of sorted values.
func percentile(sorted []float64, p float64) float64 {
	i := int(math.Ceil(p*float64(len(sorted)))) - 1
	return sorted[max(0, i)]
}

// hitches returns the frames that took longer than late. The caller derives it
// from the median and the 90th percentile, because a program that mixes two
// frame times has many frames far above its median.
func (rec *Recording) hitches(frames []float64, late float64) []Hitch {
	var out []Hitch
	for i, ms := range frames {
		if ms <= late {
			continue
		}
		end := rec.Guest.FramesUS[i+1]
		out = append(out, Hitch{
			AtS:   (float64(end) - float64(rec.Hello.MonoUS)) / 1e6,
			MS:    ms,
			Cause: rec.cause(rec.Guest.FramesUS[i], end),
		})
	}
	return out
}

// cause looks for what was busy in the samples that overlap a late frame.
func (rec *Recording) cause(fromUS, toUS uint64) string {
	var gpu, render, compiler, top float64
	var name string
	prev := rec.Started
	for _, h := range rec.Host {
		if overlaps(prev, h.At, rec.hostTime(fromUS), rec.hostTime(toUS)) {
			gpu, render, compiler = max(gpu, h.GPU), max(render, h.Render), max(compiler, h.Compiler)
		}
		prev = h.At
	}
	start := rec.Hello.MonoUS
	for _, s := range rec.Guest.Samples {
		if start < toUS && s.MonoUS > fromUS && s.Top.CPU > top {
			top, name = s.Top.CPU, s.Top.Name
		}
		start = s.MonoUS
	}
	switch {
	case compiler >= compiling:
		return fmt.Sprintf("Metal shader compiler busy (%.1f cores)", compiler)
	case gpu >= saturated:
		return fmt.Sprintf("host GPU busy (%.0f%%)", 100*gpu)
	case render >= saturated:
		return fmt.Sprintf("render server thread busy (%.0f%% of a core)", 100*render)
	case top >= saturated:
		return fmt.Sprintf("guest thread %q busy (%.0f%% of a core)", name, 100*top)
	}
	return ""
}

func overlaps(aFrom, aTo, bFrom, bTo time.Time) bool {
	return aFrom.Before(bTo) && aTo.After(bFrom)
}

// hostTime converts guest monotonic time to host time. The host stamped
// Started when the probe's Hello arrived, so it is off by the network delay.
func (rec *Recording) hostTime(us uint64) time.Time {
	return rec.Started.Add(time.Duration(int64(us)-int64(rec.Hello.MonoUS)) * time.Microsecond) //nolint:gosec // times since boot
}

// verdict names what bounds the frame rate.
func verdict(rec *Recording, r Report) string {
	if rec.GPUResets > 0 {
		return fmt.Sprintf("macOS reset the GPU %d time(s) during the trace: a GPU command hung. Run vee debug crashes for the render server's errors.", rec.GPUResets)
	}
	switch {
	case r.FPS == 0:
		return "No window presented frames, so this trace has CPU figures only."
	case steady(r):
		return fmt.Sprintf("Steady at %.0f fps: a frame cap or vsync sets the pace, not the hardware.", r.FPS)
	case r.GPU >= saturated:
		return "GPU-bound: lower the resolution or the graphics settings."
	case r.Render >= saturated:
		return "Bound by the host's Venus render thread, which encodes the guest's Vulkan calls for Metal: fewer draw calls help, a lower resolution does not."
	case r.TopThread.CPU >= saturated:
		return fmt.Sprintf("CPU-bound in the guest on thread %q: one thread uses a full core.", r.TopThread.Name)
	case r.GuestBusy >= saturated:
		return "CPU-bound in the guest on all cores: give the VM more CPUs or stop other programs in it."
	case r.Compiler >= compiling:
		return "Waiting for Metal to compile shaders. Frame times improve once its cache is warm; trace again after a few minutes."
	case len(rec.Host) == 0:
		return "Nothing in the guest is saturated, and this host has no sampler for the GPU."
	}
	return "Nothing is saturated: threads wait on each other or on round trips to the host. Profile the top threads with perf in the guest."
}

// steady reports whether the display sets the pace: frames arrive evenly at a
// rate that caps use, or the program presents more than the display shows.
func steady(r Report) bool {
	if r.PresentFPS > 1.5*r.FPS {
		return true
	}
	if r.P99 > 1.5*r.P50 {
		return false
	}
	for _, fps := range []float64{30, 40, 50, 60, 72, 75, 90, 100, 120, 144} {
		if math.Abs(r.FPS-fps) <= 0.02*fps {
			return true
		}
	}
	return false
}
