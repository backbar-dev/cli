// Package runx runs the external commands backbar wraps.
//
// Every command runs with its standard input on /dev/null, so a script that
// would otherwise ask a question reads end-of-file and stops instead of
// waiting for a person who is not there. backbar never prompts and never lets
// a wrapped script prompt.
package runx

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// PipeWaitDelay bounds the extra wait for inherited pipes after a command
// exits or its context expires. Reserve it inside a shared wall-clock budget.
const PipeWaitDelay = 250 * time.Millisecond

var errOutputLimitExceeded = errors.New("command output exceeded its limit")

// Result is what one command did.
type Result struct {
	Command   []string
	ExitCode  int // -1 when the command could not start or was killed
	Output    string
	Duration  time.Duration
	StartErr  error // command setup or pipe error, including exec.ErrWaitDelay
	Oversized bool  // true when stdout and stderr together exceeded the configured limit
}

// OK says whether the command ran and exited 0.
func (r Result) OK() bool { return r.StartErr == nil && r.ExitCode == 0 && !r.Oversized }

// Tail returns the last n lines of the output.
func (r Result) Tail(n int) []string {
	lines := strings.Split(strings.TrimRight(r.Output, "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return []string{}
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines
}

// Opts adjusts one run.
type Opts struct {
	Stdout         io.Writer // optional separate destination for structured output
	Dir            string
	Env            []string // added to the current environment
	Timeout        time.Duration
	WaitDelay      time.Duration // optional bound on inherited pipes after exit or cancellation
	Stdin          string        // fed to the command; empty means /dev/null
	MaxOutputBytes int           // combined stdout/stderr cap; zero leaves output unbounded
}

type outputLimit struct {
	mu        sync.Mutex
	remaining int
	oversize  bool
	cancel    context.CancelFunc
}

type limitedWriter struct {
	limit *outputLimit
	dest  io.Writer
}

// stdout and stderr may be copied concurrently. Reserve each chunk before
// forwarding it and cancel the command on the first byte beyond the cap.
func (w limitedWriter) Write(p []byte) (int, error) {
	l := w.limit
	l.mu.Lock()
	n := min(len(p), l.remaining)
	l.remaining -= n
	overflow := n != len(p)
	if overflow {
		l.oversize = true
	}
	l.mu.Unlock()
	if overflow {
		l.cancel()
	}
	written, err := w.dest.Write(p[:n])
	if overflow && err == nil {
		err = errOutputLimitExceeded
	}
	return written, err
}

// Run combines stdout and stderr unless the caller supplies a stdout writer.
func Run(ctx context.Context, o Opts, name string, args ...string) Result {
	if o.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, o.Timeout)
		defer cancel()
	}
	var limiter *outputLimit
	if o.MaxOutputBytes > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		defer cancel()
		limiter = &outputLimit{remaining: o.MaxOutputBytes, cancel: cancel}
	}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = o.Dir
	cmd.Env = append(os.Environ(), o.Env...)
	cmd.WaitDelay = o.WaitDelay
	if o.Stdin != "" {
		cmd.Stdin = strings.NewReader(o.Stdin)
	} // a nil Stdin is /dev/null
	var buf bytes.Buffer
	cmd.Stderr = &buf
	if limiter != nil {
		cmd.Stderr = limitedWriter{limiter, &buf}
	}
	cmd.Stdout = cmd.Stderr
	if o.Stdout != nil {
		cmd.Stdout = o.Stdout
		if limiter != nil {
			cmd.Stdout = limitedWriter{limiter, o.Stdout}
		}
	}
	start := time.Now()
	err := cmd.Run()
	res := Result{Command: append([]string{name}, args...), Output: buf.String(), Duration: time.Since(start)}
	// Run has joined both copy goroutines.
	if limiter != nil && limiter.oversize {
		res.Oversized = true
		res.ExitCode = -1
		return res
	}
	var ee *exec.ExitError
	switch {
	case err == nil:
		res.ExitCode = 0
	case errors.As(err, &ee):
		res.ExitCode = ee.ExitCode()
	default:
		res.ExitCode = -1
		res.StartErr = err
	}
	return res
}

// Output runs a command and returns its trimmed standard output, and whether
// it exited 0. Standard error is discarded.
func Output(ctx context.Context, dir, name string, args ...string) (string, bool) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.WaitDelay = PipeWaitDelay
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err == nil
}

// Look reports whether a program is on PATH.
func Look(name string) (string, bool) {
	p, err := exec.LookPath(name)
	return p, err == nil
}
