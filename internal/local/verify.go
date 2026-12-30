// Package local runs the resolved checks in a trusted working directory.
package local

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/kyaulabs/kci/internal/plan"
)

type Reproduction struct {
	Target      string            `json:"target"`
	Args        []string          `json:"args"`
	Profiles    []plan.Resolution `json:"profiles"`
	PlanDigest  string            `json:"plan_digest"`
	Environment string            `json:"environment"`
}

type Log struct {
	Check string `json:"check"`
	Text  string `json:"text"`
}

type Evidence struct {
	Log          *Log         `json:"log,omitempty"`
	Partial      bool         `json:"partial"`
	Reproduction Reproduction `json:"reproduction"`
	Checks       []Result     `json:"checks"`
	Diagnostics  []Diagnostic `json:"diagnostics"`
	Truncated    bool         `json:"truncated"`
}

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
func Verify(ctx context.Context, p *plan.Plan, logID string, diagnostics io.Writer) (*Evidence, string) {
	status := "passed"
	results := &Evidence{Diagnostics: []Diagnostic{}, Partial: p.Target != ""}
	if logID != "" {
		results.Log = &Log{Check: logID}
	}
	target := p.Target
	for _, check := range p.Checks {
		state := "blocked"
		if status == "passed" {
			state = results.run(ctx, check, diagnostics)
			status = state
			if state != "passed" {
				target = check.ID
			}
		}
		results.Checks = append(results.Checks, Result{check.ID, state})
	}
	args := []string{"verify", "--local", "--expect-plan", p.Digest}
	if target != "" {
		args = append(args, "--check", target)
	}
	results.Reproduction = Reproduction{Target: target, Args: args, Profiles: p.Profiles, PlanDigest: p.Digest, Environment: p.Environment}
	if results.Partial && status == "passed" {
		status = "partial"
	}
	return results, status
}

var subject = regexp.MustCompile(`^(build|feat|patch|fix|docs|perf|refactor|revert|style|test|ci|chore|ignore)(\([^)]+\))?!?: \S.*$`)

func (e *Evidence) run(ctx context.Context, check plan.Check, diagnostics io.Writer) string {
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
	issue := func(status, kind, message string) string {
		fmt.Fprintln(diagnostics, check.ID+":", message)
		e.add(Diagnostic{Check: check.ID, Kind: kind, Message: message})
		return status
	}
	if ctx.Err() == context.DeadlineExceeded {
		return issue("timed_out", "timeout", "local verification timed out")
	}
	if ctx.Err() != nil {
		return issue("cancelled", "cancelled", "local verification cancelled")
	}
	if err != nil && cmd.ProcessState == nil {
		return issue("infra_error", "missing_tool", "cannot start "+check.Command[0]+"; check PATH and permissions")
	}
	if err != nil && cmd.ProcessState.ExitCode() <= 0 {
		return issue("infra_error", "tool_interrupted", "tool interrupted or output unavailable")
	}
	if output.truncated {
		e.Truncated = true
		return issue("infra_error", "truncated_log", "output exceeded 64 KiB; evidence incomplete")
	}
	log := output.buf.String()
	valid := true
	switch check.ID {
	case "common.lock":
		lock := check.Command[len(check.Command)-1]
		if info, statErr := os.Lstat(lock); err != nil || statErr != nil || !info.Mode().IsRegular() {
			return issue("failed", "missing_lock", "expected tracked regular file: "+lock)
		}
	case "common.secrets":
		if err != nil {
			if cmd.ProcessState.ExitCode() != 10 {
				return issue("infra_error", "scanner_error", "history scan unavailable")
			}
			e.findings(output.buf.Bytes())
			log = "secret finding; raw scanner output withheld"
		} else {
			log = "no findings"
		}
	case "common.commit":
		line := strings.TrimSuffix(log, "\n")
		if err != nil {
			return issue("infra_error", "missing_commit", "cannot read HEAD")
		}
		if len(line) > 100 || !subject.MatchString(line) || strings.HasSuffix(line, ".") {
			return issue("failed", "commit_subject", "HEAD must have a Conventional Commit subject")
		}
		log = "HEAD subject accepted"
	case "common.signature":
		if err != nil {
			return issue("failed", "signature", "HEAD signature not verified")
		}
		log = "HEAD signature verified"
	case "go.unit":
		log, valid = e.goReport(output.buf.Bytes(), err != nil)
	case "node.unit":
		log, valid = e.nodeReport(output.buf.Bytes(), err != nil)
	}
	if !valid {
		e.Diagnostics = nil
		return issue("infra_error", "malformed_report", "incomplete report or no passing test")
	}
	if e.Log != nil && e.Log.Check == check.ID {
		e.Log.Text = e.clip(redact(strings.TrimSpace(log)), 4096)
	}
	// gofmt -l exits zero even when it lists unformatted files.
	if err != nil || (check.ID == "go.fmt" && output.buf.Len() > 0) {
		if len(e.Diagnostics) == 0 {
			message := strings.TrimSpace(log)
			if message == "" {
				message = "check exited unsuccessfully"
			}
			e.add(Diagnostic{Check: check.ID, Kind: "check_failure", Message: message})
		}
		if e.Log == nil || e.Log.Check == check.ID {
			fmt.Fprintf(diagnostics, "%s: %q\n", check.ID, e.clip(redact(strings.TrimSpace(log)), 4096))
			if e.Truncated {
				fmt.Fprintln(diagnostics, "diagnostic output truncated")
			}
		}
		return "failed"
	}
	return "passed"
}
