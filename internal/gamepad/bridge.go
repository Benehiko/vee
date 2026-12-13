package gamepad

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// LockFile and LogFile are the bridge's files inside a VM's directory.
const (
	LockFile = "gamepad.lock"
	LogFile  = "gamepad.log"
)

// ErrLocked is returned by TryLock when another process bridges a controller
// into the same VM.
var ErrLocked = errors.New("another process already bridges a controller into this VM")

// stopGrace is how long an interrupted helper or agent gets to exit before it
// is killed.
const stopGrace = 2 * time.Second

// maxRetryFactor caps the growing pause between agent starts, and an agent that
// ran for stableAfter resets it.
const (
	maxRetryFactor = 5
	stableAfter    = 30 * time.Second
)

// Bridge keeps a controller bridged into a guest. It watches for a controller
// and starts the guest agent when the first one connects, so the guest sees no
// controller until there is one. The agent then stays up when the controller
// goes away: wireless controllers sleep, and many games do not pick up a
// controller that was removed and added again.
type Bridge struct {
	// Helper returns the command that reads the controller on the host.
	Helper func(context.Context) (*exec.Cmd, error)
	// Agent returns the command that runs the agent in the guest.
	Agent func(context.Context) (*exec.Cmd, error)
	// Retry is the pause before a failed helper or agent is started again. It
	// doubles, up to maxRetryFactor times, while the agent keeps failing.
	Retry time.Duration
	// Logf reports progress and failures.
	Logf func(format string, args ...any)
}

// Run bridges until ctx ends. A failing helper or agent is started again: the
// guest may still be booting, or may be rebooting.
func (b *Bridge) Run(ctx context.Context) {
	last := ""
	for {
		err := b.runHelper(ctx)
		if ctx.Err() != nil {
			return
		}
		// A missing helper fails the same way on every pass; say so once.
		if msg := fmt.Sprintf("%s stopped: %v", HelperBinary, err); msg != last {
			b.Logf("%s", msg)
			last = msg
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(b.Retry):
		}
	}
}

// agentProc is a running guest agent.
type agentProc struct {
	stdin io.WriteCloser
	done  chan error
}

// runHelper runs one helper process, and the guest agents it needs, until the
// helper exits or ctx ends.
func (b *Bridge) runHelper(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	helper, err := b.Helper(ctx)
	if err != nil {
		return err
	}
	stopGently(helper)
	helper.Stderr = os.Stderr
	rumble, err := helper.StdinPipe()
	if err != nil {
		return err
	}
	out, err := helper.StdoutPipe()
	if err != nil {
		return err
	}
	if err := helper.Start(); err != nil {
		return err
	}
	wait := sync.OnceValue(helper.Wait)

	lines := make(chan string)
	go func() {
		defer close(lines)
		for s := bufio.NewScanner(out); s.Scan(); {
			select {
			case lines <- s.Text():
			case <-ctx.Done():
				return
			}
		}
	}()

	var (
		agent       *agentProc
		agentExited chan error
		retry       <-chan time.Time
		controller  string // last "C" line, empty with no controller connected
		state       string // last "S" line
		started     time.Time
		pause       = b.Retry
	)
	retryLater := func() {
		retry = time.After(pause)
		pause = min(pause*2, b.Retry*maxRetryFactor)
	}
	defer func() {
		cancel()
		if agent != nil {
			_ = agent.stdin.Close()
			<-agent.done //nolint:errcheck // an interrupted agent reports only the interrupt
		}
		_ = wait()
	}()

	start := func() {
		a, err := b.startAgent(ctx, rumble)
		if err != nil {
			b.Logf("guest agent: %v; trying again", err)
			retryLater()
			return
		}
		agent, agentExited, started = a, a.done, time.Now()
		a.send(controller)
		if state != "" {
			a.send(state)
		}
	}

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case line, ok := <-lines:
			if !ok {
				if err := wait(); err != nil {
					return err
				}
				return errors.New("it exited")
			}
			switch {
			case strings.HasPrefix(line, "C"):
				controller = line
				b.Logf("controller connected: %s", strings.TrimSpace(line[1:]))
			case line == "D":
				controller, state = "", ""
				b.Logf("controller disconnected")
			default:
				state = line
			}
			if agent != nil {
				agent.send(line)
			} else if controller != "" && retry == nil {
				start()
			}
		case err := <-agentExited:
			if ctx.Err() == nil {
				b.Logf("guest agent exited: %v", err)
			}
			agent, agentExited = nil, nil
			if time.Since(started) > stableAfter {
				pause = b.Retry
			}
			if controller != "" {
				retryLater()
			}
		case <-retry:
			retry = nil
			if controller != "" {
				start()
			}
		}
	}
}

// startAgent starts the guest agent, sending its rumble requests to rumble.
func (b *Bridge) startAgent(ctx context.Context, rumble io.Writer) (*agentProc, error) {
	cmd, err := b.Agent(ctx)
	if err != nil {
		return nil, err
	}
	stopGently(cmd)
	cmd.Stdout, cmd.Stderr = rumble, os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	a := &agentProc{stdin: stdin, done: make(chan error, 1)}
	go func() { a.done <- cmd.Wait() }()
	return a, nil
}

// send writes one line to the agent. A failed write means the agent is gone,
// which its done channel reports.
func (a *agentProc) send(line string) {
	_, _ = io.WriteString(a.stdin, line+"\n")
}

// stopGently makes cancelling cmd's context interrupt it before killing it.
func stopGently(cmd *exec.Cmd) {
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = stopGrace
}
