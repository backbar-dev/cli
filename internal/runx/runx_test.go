package runx

import (
	"bytes"
	"context"
	"testing"
	"time"
)

func TestRunOutputLimitIncludesSeparateStdoutAndStderr(t *testing.T) {
	var stdout bytes.Buffer
	r := Run(t.Context(), Opts{
		Stdout: &stdout, MaxOutputBytes: 6, Timeout: time.Second,
	}, "sh", "-c", "printf abcd; printf efgh >&2")
	if !r.Oversized || r.OK() || r.ExitCode != -1 {
		t.Fatalf("oversized command was not failed: %+v", r)
	}
	if got := stdout.Len() + len(r.Output); got > 6 {
		t.Fatalf("captured %d bytes with a 6-byte total limit", got)
	}
}

func TestRunOutputLimitCombinedOutput(t *testing.T) {
	r := Run(t.Context(), Opts{MaxOutputBytes: 5, Timeout: time.Second},
		"sh", "-c", "printf abc; printf def >&2")
	if !r.Oversized || r.OK() || r.ExitCode != -1 || len(r.Output) > 5 {
		t.Fatalf("unexpected combined-output result: %+v", r)
	}
}

func TestRunStopsPromptlyWhenOutputLimitExceeded(t *testing.T) {
	start := time.Now()
	r := Run(t.Context(), Opts{MaxOutputBytes: 1, Timeout: 3 * time.Second},
		"sh", "-c", "printf xx; exec sleep 2")
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("Run took %s to stop after exceeding its output limit", elapsed)
	}
	if !r.Oversized || r.OK() || r.ExitCode != -1 {
		t.Fatalf("oversized command was not failed: %+v", r)
	}
}

func TestRunUnboundedSeparateStdoutKeepsPriorBehavior(t *testing.T) {
	var stdout bytes.Buffer
	r := Run(t.Context(), Opts{Stdout: &stdout, Timeout: time.Second},
		"sh", "-c", "printf out; printf err >&2")
	if !r.OK() || r.Oversized || stdout.String() != "out" || r.Output != "err" {
		t.Fatalf("unexpected unbounded result: stdout=%q result=%+v", stdout.String(), r)
	}
}

func TestRunWaitDelayBoundsInheritedPipes(t *testing.T) {
	start := time.Now()
	r := Run(t.Context(), Opts{Timeout: 2 * time.Second, WaitDelay: 100 * time.Millisecond}, "sh", "-c", "sleep 1 &")
	if elapsed := time.Since(start); elapsed > 750*time.Millisecond {
		t.Fatalf("Run waited %s for an inherited pipe", elapsed)
	}
	if r.OK() {
		t.Fatal("Run treated an inherited-pipe wait as success")
	}
}

func TestRunDefaultWaitsForInheritedPipeOutput(t *testing.T) {
	r := Run(t.Context(), Opts{Timeout: 2 * time.Second}, "sh", "-c", "(sleep 0.35; printf late) & printf early")
	if !r.OK() || r.Oversized || r.Output != "earlylate" {
		t.Fatalf("default Run did not preserve inherited-pipe output: %+v", r)
	}
}

func TestOutputWaitDelayBoundsInheritedPipes(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	start := time.Now()
	out, ok := Output(ctx, "", "sh", "-c", "sleep 1 &")
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("Output waited %s for an inherited pipe", elapsed)
	}
	if ok || out != "" {
		t.Fatalf("unexpected output from inherited-pipe wait: %q, ok=%v", out, ok)
	}
}
