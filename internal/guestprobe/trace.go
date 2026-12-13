// Package guestprobe records how a program inside a Linux guest spends its
// frames. cmd/vee-guest-probe runs it in the guest; the host side reads its
// output (see internal/debugtrace).
package guestprobe

// Hello is the first line the probe prints, once it knows what to record. The
// host pairs MonoUS with its own clock to line up the two sides.
type Hello struct {
	MonoUS uint64 `json:"mono_us"`
	CPUs   int    `json:"cpus"`
	Target Target `json:"target"`
}

// Target is the program the trace follows.
type Target struct {
	// Window is the X window that presents the frames, or 0 when no window
	// presented any and the trace covers CPU time only.
	Window uint32 `json:"window,omitempty"`
	Class  string `json:"class,omitempty"`
	PID    int    `json:"pid,omitempty"`
	Name   string `json:"name,omitempty"`
}

// Trace is the probe's second and last line.
type Trace struct {
	// FramesUS holds the completion time of every frame that reached the
	// screen, in guest monotonic microseconds.
	FramesUS []uint64 `json:"frames_us"`
	// Presents counts every frame the program presented, including those the
	// display replaced before showing.
	Presents int      `json:"presents"`
	Samples  []Sample `json:"samples"`
	// Processes lists the busiest processes over the whole trace.
	Processes []Usage `json:"processes"`
	// Threads lists the target's busiest threads over the whole trace.
	Threads []Usage `json:"threads"`
}

// Sample is guest CPU use over one sampling interval, ending at MonoUS.
type Sample struct {
	MonoUS uint64 `json:"mono_us"`
	// Busy and System are fractions of all guest CPUs.
	Busy   float64 `json:"busy"`
	System float64 `json:"system"`
	// Top is the target's busiest thread in this interval.
	Top Usage `json:"top"`
}

// Usage is the CPU time of one thread or process, where 1 is one full core.
type Usage struct {
	ID     int     `json:"id"`
	Name   string  `json:"name"`
	CPU    float64 `json:"cpu"`
	System float64 `json:"system"`
}
