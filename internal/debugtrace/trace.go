// Package debugtrace records why a program in a Linux guest runs slowly or
// crashed, combining what the guest and the host each know.
package debugtrace

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/Benehiko/vee/internal/guestprobe"
	"github.com/Benehiko/vee/internal/vm"
)

// probePrefix names the guest probe binaries: vee-guest-probe-linux-<arch>.
const probePrefix = "vee-guest-probe-linux-"

// hostInterval is how often the host is sampled.
const hostInterval = 500 * time.Millisecond

// Options selects what Trace records.
type Options struct {
	Duration time.Duration
	// Match, when set, picks the window or process whose name contains it.
	Match string
}

var validMatch = regexp.MustCompile(`^[A-Za-z0-9 ._+-]*$`)

// Trace records the program that presents most frames in the guest, or the one
// opts.Match names. It saves the recording under the VM's traces directory and
// returns it with the file's path.
func Trace(ctx context.Context, mgr *vm.Manager, name string, opts Options) (*Recording, string, error) {
	if !validMatch.MatchString(opts.Match) {
		return nil, "", fmt.Errorf("name %q may hold only letters, digits, spaces and . _ + -", opts.Match)
	}
	if opts.Duration < time.Second || opts.Duration > 10*time.Minute {
		return nil, "", fmt.Errorf("duration %s is outside 1s to 10m", opts.Duration)
	}
	state, err := mgr.LoadState(name)
	if err != nil {
		return nil, "", err
	}
	arch, err := guestArch(ctx, mgr, name)
	if err != nil {
		return nil, "", err
	}
	path, err := findProbe(arch)
	if err != nil {
		return nil, "", err
	}
	probe, err := os.Open(path) //nolint:gosec // vee's own helper
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = probe.Close() }()

	// The probe travels on stdin and removes itself, so the guest keeps no
	// copy that could go stale.
	ctx, cancel := context.WithTimeout(ctx, opts.Duration+time.Minute)
	defer cancel()
	cmd, err := mgr.GuestScript(ctx, name, fmt.Sprintf(
		`p=$(mktemp /tmp/vee-guest-probe.XXXXXX) && cat >"$p" && chmod 700 "$p" && "$p" -duration %s -match "%s"; rc=$?; rm -f "$p"; exit $rc`,
		opts.Duration, opts.Match))
	if err != nil {
		return nil, "", err
	}
	var stderr bytes.Buffer
	cmd.Stdin, cmd.Stderr = probe, &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, "", err
	}
	if err := cmd.Start(); err != nil {
		return nil, "", err
	}
	rec := &Recording{VM: name}
	readErr := rec.read(ctx, json.NewDecoder(bufio.NewReader(stdout)), state.PID)
	if err := cmd.Wait(); err != nil {
		return nil, "", fmt.Errorf("guest probe: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	if readErr != nil {
		return nil, "", fmt.Errorf("read the guest probe: %w", readErr)
	}
	file, err := rec.save(mgr.TraceDir(name))
	return rec, file, err
}

// read decodes the probe's two records and samples the host in between.
func (rec *Recording) read(ctx context.Context, in *json.Decoder, qemuPID int) error {
	if err := in.Decode(&rec.Hello); err != nil {
		return err
	}
	rec.Started = time.Now()
	ctx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		rec.Host, rec.GPUResets = sampleHost(ctx, readHost, qemuPID, hostInterval)
	}()
	rec.Guest = &guestprobe.Trace{}
	err := in.Decode(rec.Guest)
	stop()
	<-done
	return err
}

func (rec *Recording) save(dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, rec.Started.Format("20060102-150405")+".json")
	return path, os.WriteFile(path, data, 0o600)
}

// Load reads a recording that Trace saved.
func Load(path string) (*Recording, error) {
	data, err := os.ReadFile(path) //nolint:gosec // the user names the file
	if err != nil {
		return nil, err
	}
	rec := &Recording{}
	if err := json.Unmarshal(data, rec); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if rec.Guest == nil {
		return nil, fmt.Errorf("%s is not a vee trace", path)
	}
	return rec, nil
}

// guestArch returns the guest's architecture in Go's naming.
func guestArch(ctx context.Context, mgr *vm.Manager, name string) (string, error) {
	cmd, err := mgr.GuestScript(ctx, name, "uname -m")
	if err != nil {
		return "", err
	}
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("reach the guest over SSH: %w%s", err, exitDetail(err))
	}
	switch arch := strings.TrimSpace(string(out)); arch {
	case "aarch64":
		return "arm64", nil
	case "x86_64":
		return "amd64", nil
	default:
		return "", fmt.Errorf("no guest probe for architecture %q", arch)
	}
}

func exitDetail(err error) string {
	var ee *exec.ExitError
	if errors.As(err, &ee) && len(ee.Stderr) > 0 {
		return ": " + strings.TrimSpace(string(ee.Stderr))
	}
	return ""
}

// findProbe locates the probe for a guest architecture: in $VEE_GUEST_PROBE_DIR,
// next to the vee binary, or in ~/.vee/bin.
func findProbe(arch string) (string, error) {
	var dirs []string
	if d := os.Getenv("VEE_GUEST_PROBE_DIR"); d != "" {
		dirs = append(dirs, d)
	}
	if exe, err := os.Executable(); err == nil {
		dirs = append(dirs, filepath.Dir(exe))
	}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, ".vee", "bin"))
	}
	for _, d := range dirs {
		p := filepath.Join(d, probePrefix+arch)
		if _, err := os.Stat(p); err == nil { //nolint:gosec // fixed names in vee's own directories
			return p, nil
		}
	}
	return "", fmt.Errorf("%s%s not found (looked in %s); build it with `make guest-probe`", probePrefix, arch, strings.Join(dirs, ", "))
}
