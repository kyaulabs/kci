// Package local runs the fixed Go checks in a trusted working directory.
package local

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"syscall"
	"time"

	"github.com/kyaulabs/kci/internal/plan"
)

type Result struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

// Keep draining the pipe after the diagnostic limit, without growing memory.
type capture struct {
	buf       bytes.Buffer
	truncated bool
}

func (c *capture) Write(p []byte) (int, error) {
	n := min(len(p), (64<<10)-c.buf.Len())
	c.buf.Write(p[:n])
	c.truncated = c.truncated || n < len(p)
	return len(p), nil
}

// Verify stops at the first failure. A blocked check never counts as a pass.
func Verify(ctx context.Context, p *plan.Plan, diagnostics io.Writer) ([]Result, string) {
	status := "passed"
	var results []Result
	for _, check := range p.Checks {
		state := "blocked"
		if status == "passed" {
			state = run(ctx, check, diagnostics)
			status = state
		}
		results = append(results, Result{check.ID, state})
	}
	return results, status
}

func run(ctx context.Context, check plan.Check, diagnostics io.Writer) string {
	cmd := exec.CommandContext(ctx, check.Command[0], check.Command[1:]...)
	// Avoid forwarding unrelated variables or fetching modules implicitly.
	// This reduces accidental exposure; it is not a sandbox.
	cmd.Env = []string{"GOENV=off", "GOWORK=off", "GOTOOLCHAIN=local", "GOPROXY=off",
		"GOOS=" + runtime.GOOS, "GOARCH=" + runtime.GOARCH}
	for _, key := range []string{"PATH", "HOME", "TMPDIR", "GOPATH", "GOCACHE", "GOMODCACHE", "GOMAXPROCS"} {
		if value, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	}
	// The Go driver may have started a test binary. Stop its group, not just go.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	var output capture
	cmd.Stdout, cmd.Stderr = &output, &output
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		fmt.Fprintln(diagnostics, "local verification timed out")
		return "timed_out"
	}
	if ctx.Err() != nil {
		return "cancelled"
	}
	if err != nil && cmd.ProcessState == nil {
		fmt.Fprintf(diagnostics, "%s: cannot start %s; check PATH and permissions\n", check.ID, check.Command[0])
		return "infra_error"
	}
	if err != nil && cmd.ProcessState.ExitCode() <= 0 {
		fmt.Fprintf(diagnostics, "%s: tool interrupted or output unavailable\n", check.ID)
		return "infra_error"
	}
	if check.ID == "go.unit" && err == nil {
		if output.truncated || !hasPassingTest(output.buf.Bytes()) {
			fmt.Fprintln(diagnostics, "go.unit: incomplete report or no passing test")
			return "infra_error"
		}
	}
	// gofmt -l exits zero even when it lists unformatted files.
	if err != nil || (check.ID == "go.fmt" && output.buf.Len() > 0) {
		for line := range bytes.Lines(output.buf.Bytes()) {
			var event struct{ Output string }
			if check.ID == "go.unit" && json.Unmarshal(line, &event) == nil {
				if event.Output == "" {
					continue
				}
				line = []byte(event.Output)
			}
			fmt.Fprintf(diagnostics, "%s: %q\n", check.ID, bytes.TrimSpace(line))
		}
		if output.truncated {
			fmt.Fprintln(diagnostics, "diagnostic output truncated")
		}
		return "failed"
	}
	return "passed"
}

// A successful package exit alone includes packages with no tests or only skips.
func hasPassingTest(data []byte) bool {
	passed := false
	for line := range bytes.Lines(data) {
		var event struct{ Action, Test string }
		if json.Unmarshal(line, &event) != nil || event.Action == "fail" {
			return false
		}
		if event.Action == "pass" && event.Test != "" {
			passed = true
		}
	}
	return passed
}
