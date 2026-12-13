package debugtrace

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Benehiko/vee/internal/vm"
)

// CrashReport gathers the traces a crash leaves in the guest and on the host.
type CrashReport struct {
	// CoreDumps is the guest's coredumpctl listing.
	CoreDumps []string `json:"core_dumps,omitempty"`
	// Kernel holds guest kernel messages about kills, faults and the GPU.
	Kernel []string `json:"kernel,omitempty"`
	// Proton holds the last exception in each recent Proton log.
	Proton []string `json:"proton,omitempty"`
	// GuestError says why the guest sections are empty, if it was unreachable.
	GuestError string `json:"guest_error,omitempty"`
	// QEMULog holds errors from QEMU and its render server since the VM's
	// latest boot, most frequent first.
	QEMULog []LogCount `json:"qemu_log,omitempty"`
	// HostReports lists macOS crash, hang and GPU reports.
	HostReports []string `json:"host_reports,omitempty"`
	// GPUResets counts GPU resets since the host booted.
	GPUResets int `json:"gpu_resets"`
}

// LogCount is a log line and how often it occurred, ignoring its numbers.
type LogCount struct {
	Line  string `json:"line"`
	Count int    `json:"count"`
}

// crashScript prints the guest sections. journalctl reads all boots, so the
// report covers a guest that went down with the crash.
const crashScript = `s="%s"; coredumpctl list --no-pager --no-legend --since="$s" 2>/dev/null | tail -n 40
echo ----
sudo -n journalctl -k --no-pager -o short-iso --since="$s" 2>/dev/null | grep -iE "out of memory|oom-kill|killed process|segfault|hung task|blocked for more than|virtio_gpu.*(error|fail|timeout)|drm.*error|kernel BUG|Oops|call trace" | tail -n 40
echo ----
find ~ -maxdepth 1 -name "steam-*.log" -newermt "$s" 2>/dev/null | while read -r f; do l=$(grep -aiE "unhandled exception|err:seh|device lost|VK_ERROR" "$f" | tail -n 1); [ -z "$l" ] || echo "$f: $l"; done`

// Crashes collects the evidence from the last `since`.
func Crashes(ctx context.Context, mgr *vm.Manager, name string, since time.Duration) (*CrashReport, error) {
	if _, err := mgr.LoadConfig(name); err != nil {
		return nil, fmt.Errorf("VM %q not found: %w", name, err)
	}
	from := time.Now().Add(-since)
	r := &CrashReport{QEMULog: summarizeLog(mgr.BootLog(name)), HostReports: hostReports(reportDirs(), from)}
	if reading, err := readHost(ctx, 0); err == nil {
		r.GPUResets = reading.resets
	}

	script := fmt.Sprintf(crashScript, fmt.Sprintf("%d seconds ago", int(since.Seconds())))
	cmd, err := mgr.GuestScript(ctx, name, script)
	if err != nil {
		r.GuestError = err.Error()
		return r, nil //nolint:nilerr // a stopped guest leaves the host sections, and GuestError says so
	}
	out, err := cmd.Output()
	if err != nil {
		r.GuestError = fmt.Sprintf("%v%s", err, exitDetail(err))
		return r, nil
	}
	sections := strings.Split(string(out), "----\n")
	for i, dst := range []*[]string{&r.CoreDumps, &r.Kernel, &r.Proton} {
		if i < len(sections) {
			*dst = nonEmptyLines(sections[i])
		}
	}
	return r, nil
}

func nonEmptyLines(s string) []string {
	var lines []string
	for line := range strings.Lines(s) {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

var (
	logTrouble = regexp.MustCompile(`(?i)error|fail|lost|timeout|timed out|abort|invalid|illegal|exceeded|assert|fatal`)
	logDebug   = regexp.MustCompile(`<(Debug|Info)>`)
	logStamp   = regexp.MustCompile(`^(\w{3} +\d+ )?[\d:.]+ +`)
	logNumber  = regexp.MustCompile(`0x[0-9a-fA-F]+|\d+`)
)

// summarizeLog counts the lines of a QEMU log that report trouble. Lines that
// differ only in numbers, such as handles and process IDs, count as one.
func summarizeLog(log string) []LogCount {
	counts := map[string]*LogCount{}
	for line := range strings.Lines(log) {
		line = logStamp.ReplaceAllString(strings.TrimSpace(line), "")
		if !logTrouble.MatchString(line) || logDebug.MatchString(line) {
			continue
		}
		key := logNumber.ReplaceAllString(line, "#")
		if c, ok := counts[key]; ok {
			c.Count++
			continue
		}
		counts[key] = &LogCount{Line: line, Count: 1}
	}
	out := make([]LogCount, 0, len(counts))
	for _, c := range counts {
		out = append(out, *c)
	}
	slices.SortFunc(out, func(a, b LogCount) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.Line, b.Line))
	})
	return out[:min(20, len(out))]
}

// reportDirs are where macOS keeps diagnostic reports. They do not exist on
// other hosts.
func reportDirs() []string {
	dirs := []string{"/Library/Logs/DiagnosticReports"}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, "Library", "Logs", "DiagnosticReports"))
	}
	return dirs
}

var reportName = regexp.MustCompile(`(?i)^(qemu-system|virgl_render_server|WindowServer|gpuEvent|MTLCompilerService|vee)`)

// hostReports lists reports about the processes behind a VM, newest first.
func hostReports(dirs []string, from time.Time) []string {
	type report struct {
		path string
		at   time.Time
	}
	var found []report
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			info, err := e.Info()
			if err == nil && !e.IsDir() && reportName.MatchString(e.Name()) && info.ModTime().After(from) {
				found = append(found, report{filepath.Join(dir, e.Name()), info.ModTime()})
			}
		}
	}
	slices.SortFunc(found, func(a, b report) int { return b.at.Compare(a.at) })
	paths := make([]string, len(found))
	for i, r := range found {
		paths[i] = r.path
	}
	return paths
}
