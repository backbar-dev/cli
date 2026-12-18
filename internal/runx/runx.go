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
	"time"
)

// Result is what one command did.
type Result struct {
	Command  []string
	ExitCode int // -1 when the command could not start or was killed
	Output   string
	Duration time.Duration
	StartErr error // set when the program was not found or could not start
}

// OK says whether the command ran and exited 0.
func (r Result) OK() bool { return r.StartErr == nil && r.ExitCode == 0 }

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
	Stdout  io.Writer // optional separate destination for structured output
	Dir     string
	Env     []string // added to the current environment
	Timeout time.Duration
	Stdin   string // fed to the command; empty means /dev/null
}

// Run combines stdout and stderr unless the caller supplies a stdout writer.
func Run(ctx context.Context, o Opts, name string, args ...string) Result {
	if o.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, o.Timeout)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = o.Dir
	cmd.Env = append(os.Environ(), o.Env...)
	if o.Stdin != "" {
		cmd.Stdin = strings.NewReader(o.Stdin)
	} // a nil Stdin is /dev/null
	var buf bytes.Buffer
	cmd.Stdout = o.Stdout
	if cmd.Stdout == nil {
		cmd.Stdout = &buf
	}
	cmd.Stderr = &buf
	start := time.Now()
	err := cmd.Run()
	res := Result{Command: append([]string{name}, args...), Output: buf.String(), Duration: time.Since(start)}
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
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err == nil
}

// GitArgs keeps the CLI's own repository queries from running a configured
// filesystem monitor or Git hooks. Project commands keep their environment.
func GitArgs(args ...string) []string {
	return append([]string{"-c", "core.fsmonitor=false", "-c", "core.hooksPath=" + os.DevNull}, args...)
}

// Look reports whether a program is on PATH.
func Look(name string) (string, bool) {
	p, err := exec.LookPath(name)
	return p, err == nil
}
