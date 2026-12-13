package debugtrace

import (
	"fmt"
	"io"
	"strings"

	"github.com/Benehiko/vee/internal/guestprobe"
)

// Print writes the report for people.
func (r Report) Print(w io.Writer, rec *Recording) {
	var b strings.Builder
	t := rec.Hello.Target
	fmt.Fprintf(&b, "%s (pid %d)", t.Name, t.PID)
	if t.Class != "" {
		fmt.Fprintf(&b, ", window %s", t.Class)
	}
	fmt.Fprintf(&b, "\n\n%s\n", r.Verdict)

	if r.FPS > 0 {
		fmt.Fprintf(&b, "\nFrames shown  %6.1f fps", r.FPS)
		if r.PresentFPS > 1.05*r.FPS {
			fmt.Fprintf(&b, "  (the program presented %.0f per second)", r.PresentFPS)
		}
		fmt.Fprintf(&b, "\nFrame time    %6.1f ms median, %.1f ms p99, %.1f ms max\n", r.P50, r.P99, r.Max)
	}
	b.WriteString("\nAverage load\n")
	if len(rec.Host) > 0 {
		fmt.Fprintf(&b, "  host GPU               %4.0f%%\n", 100*r.GPU)
		fmt.Fprintf(&b, "  render server thread   %4.0f%% of a core (busiest)\n", 100*r.Render)
		fmt.Fprintf(&b, "  Metal shader compiler  %4.0f%% of a core\n", 100*r.Compiler)
	}
	fmt.Fprintf(&b, "  guest CPUs             %4.0f%% of %d, %.0f%% in the kernel\n", 100*r.GuestBusy, rec.Hello.CPUs, 100*r.GuestSys)

	usage := func(title string, list []guestprobe.Usage) {
		if len(list) == 0 {
			return
		}
		fmt.Fprintf(&b, "\n%s (%% of a core, kernel share)\n", title)
		for _, u := range list[:min(6, len(list))] {
			fmt.Fprintf(&b, "  %5.0f%%  %3.0f%%  %s (%d)\n", 100*u.CPU, 100*u.System, u.Name, u.ID)
		}
	}
	usage("Busiest threads of "+t.Name, rec.Guest.Threads)
	usage("Busiest guest processes", rec.Guest.Processes)

	if r.HitchTotal > 0 {
		fmt.Fprintf(&b, "\nHitches: %d frames stood out as late\n", r.HitchTotal)
		for _, h := range r.Hitches {
			cause := h.Cause
			if cause == "" {
				cause = "nothing saturated"
			}
			fmt.Fprintf(&b, "  %6.1f s  %6.0f ms  %s\n", h.AtS, h.MS, cause)
		}
	}
	_, _ = io.WriteString(w, b.String())
}

// Print writes the crash report for people.
func (r *CrashReport) Print(w io.Writer) {
	var b strings.Builder
	section := func(title string, lines []string, none string) {
		fmt.Fprintf(&b, "%s\n", title)
		if len(lines) == 0 {
			lines = []string{none}
		}
		for _, l := range lines {
			fmt.Fprintf(&b, "  %s\n", l)
		}
		b.WriteByte('\n')
	}
	none := "none"
	if r.GuestError != "" {
		none = "not read: " + r.GuestError
	}
	section("Guest core dumps", r.CoreDumps, none)
	section("Guest kernel", r.Kernel, none)
	section("Proton logs (games started with PROTON_LOG=1)", r.Proton, none)
	var log []string
	for _, c := range r.QEMULog {
		log = append(log, fmt.Sprintf("%5dx  %s", c.Count, c.Line))
	}
	section("QEMU and render server errors since the latest boot", log, "none")
	section("Host reports", r.HostReports, "none")
	fmt.Fprintf(&b, "Host GPU resets since the host booted: %d\n", r.GPUResets)
	_, _ = io.WriteString(w, b.String())
}
