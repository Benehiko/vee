//go:build linux

// Command vee-guest-probe records a program's frame times and CPU use inside a
// Linux guest. vee debug trace copies it into the guest and reads its output:
// one JSON guestprobe.Hello line, then one guestprobe.Trace line.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/Benehiko/vee/internal/guestprobe"
)

func main() {
	duration := flag.Duration("duration", 30*time.Second, "how long to record")
	match := flag.String("match", "", "follow a window or process whose name contains this")
	flag.Parse()

	out := json.NewEncoder(os.Stdout)
	trace, err := guestprobe.Record(*duration, *match, func(h guestprobe.Hello) error { return out.Encode(h) })
	if err == nil {
		err = out.Encode(trace)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "vee-guest-probe:", err)
		os.Exit(1)
	}
}
