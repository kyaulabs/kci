package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/kyaulabs/kci/internal/local"
	"github.com/kyaulabs/kci/internal/plan"
)

const usage = "usage: kci {validate | plan | verify --local [--check ID] [--log ID] [--expect-plan DIGEST] [--timeout DURATION]} [--json]"

type response struct {
	Version int        `json:"schema_version"`
	Status  string     `json:"status"`
	Error   string     `json:"error,omitempty"`
	Plan    *plan.Plan `json:"plan,omitempty"`
	*local.Evidence
}

func main() {
	args := os.Args[1:]
	if slices.Equal(args, []string{"--help"}) {
		fmt.Println(usage)
		fmt.Println("validate and plan read kci.toml without running project code.")
		fmt.Println("verify --local runs trusted projects without isolation.")
		return
	}
	jsonIndex := slices.Index(args, "--json")
	if jsonIndex > 0 {
		args = slices.Delete(args, jsonIndex, jsonIndex+1)
	}
	result, code := run(args)
	if jsonIndex >= 0 {
		result.Version = 1
		if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
			fmt.Fprintln(os.Stderr, "cannot write JSON result")
			os.Exit(4)
		}
	} else if result.Error != "" {
		fmt.Fprintln(os.Stderr, result.Error)
	} else if result.Plan != nil {
		printPlan(result.Plan)
	} else {
		if result.Evidence != nil {
			if result.Log != nil {
				fmt.Printf("%s log: %q\n", result.Log.Check, result.Log.Text)
			}
			for _, check := range result.Checks {
				fmt.Printf("%s: %s\n", check.ID, check.Status)
			}
		}
		if result.Evidence != nil && result.Partial && result.Status != "partial" {
			fmt.Print("partial: ")
		}
		fmt.Println(result.Status)
	}
	os.Exit(code)
}

func run(args []string) (response, int) {
	verify := len(args) >= 2 && args[0] == "verify" && args[1] == "--local"
	if !verify && (len(args) != 1 || (args[0] != "plan" && args[0] != "validate")) {
		return response{Status: "invalid_input", Error: usage}, 2
	}
	p, err := plan.Load()
	if err != nil {
		return response{Status: "invalid_input", Error: err.Error()}, 2
	}
	if args[0] == "validate" {
		return response{Status: "valid"}, 0
	}
	if !verify {
		return response{Status: "planned", Plan: p}, 0
	}
	var target, expected, logID string
	var timeout time.Duration
	for rest := args[2:]; len(rest) > 0; rest = rest[2:] {
		if len(rest) < 2 || rest[1] == "" {
			return response{Status: "invalid_input", Error: usage}, 2
		}
		switch {
		case rest[0] == "--timeout" && timeout == 0:
			timeout, err = time.ParseDuration(rest[1])
			if err != nil || timeout <= 0 || timeout > 30*time.Minute {
				return response{Status: "invalid_input", Error: "timeout must be positive and at most 30m"}, 2
			}
		case rest[0] == "--check" && target == "":
			target = rest[1]
		case rest[0] == "--log" && logID == "":
			logID = rest[1]
		case rest[0] == "--expect-plan" && expected == "":
			expected = rest[1]
		default:
			return response{Status: "invalid_input", Error: usage}, 2
		}
	}
	if expected != "" && expected != p.Digest {
		return response{Status: "invalid_input", Error: "plan digest differs from the expected plan"}, 2
	}
	if target != "" && !p.Focus(target) {
		return response{Status: "invalid_input", Error: "unknown check"}, 2
	}
	if logID != "" && !slices.ContainsFunc(p.Checks, func(c plan.Check) bool { return c.ID == logID }) {
		return response{Status: "invalid_input", Error: "log check outside selected plan"}, 2
	}
	if slices.Contains(p.Prerequisites, ".git") {
		if info, err := os.Lstat(".git"); err != nil || !(info.IsDir() || info.Mode().IsRegular()) {
			return response{Status: "invalid_input", Error: "common@1 requires a Git checkout root"}, 2
		}
	}
	if info, err := os.Lstat(p.Manifest); err != nil || !info.Mode().IsRegular() {
		return response{Status: "invalid_input", Error: "run verify --local in a project root with a regular " + p.Manifest}, 2
	}
	fmt.Fprintln(os.Stderr, "Warning: local verification runs checkout code without isolation. Use only trusted projects.")
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if timeout == 0 {
		timeout = 30 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	evidence, status := local.Verify(ctx, p, logID, os.Stderr)
	if timeout != 30*time.Minute {
		evidence.Reproduction.Args = append(evidence.Reproduction.Args, "--timeout", timeout.String())
	}
	result := response{Status: status, Evidence: evidence}
	switch status {
	case "passed", "partial":
		return result, 0
	case "failed":
		return result, 1
	case "cancelled":
		return result, 5
	default:
		return result, 4
	}
}

func printPlan(p *plan.Plan) {
	fmt.Printf("%s: %s (%s, %s)\n", p.Project, p.Profile, p.Environment, p.ResourceClass)
	fmt.Println("Requires:", strings.Join(p.Prerequisites, ", "))
	fmt.Println("Plan:", p.Digest)
	for _, check := range p.Checks {
		fmt.Printf("%s: %s", check.ID, check.Reason)
		if len(check.DependsOn) > 0 {
			fmt.Printf(" (after %s)", strings.Join(check.DependsOn, ", "))
		}
		fmt.Println()
	}
}
