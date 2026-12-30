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

const usage = "usage: kci {validate | plan | verify --local} [--json]"

type response struct {
	Version int            `json:"schema_version"`
	Status  string         `json:"status"`
	Error   string         `json:"error,omitempty"`
	Plan    *plan.Plan     `json:"plan,omitempty"`
	Checks  []local.Result `json:"checks,omitempty"`
}

func main() {
	args := os.Args[1:]
	if slices.Equal(args, []string{"--help"}) {
		fmt.Println(usage)
		fmt.Println("validate and plan read kci.toml without running project code.")
		fmt.Println("verify --local runs trusted Go projects without isolation.")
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
		for _, check := range result.Checks {
			fmt.Printf("%s: %s\n", check.ID, check.Status)
		}
		fmt.Println(result.Status)
	}
	os.Exit(code)
}

func run(args []string) (response, int) {
	verify := slices.Equal(args, []string{"verify", "--local"})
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
	if info, err := os.Lstat("go.mod"); err != nil || !info.Mode().IsRegular() {
		return response{Status: "invalid_input", Error: "run verify --local in a module root with a regular go.mod"}, 2
	}
	fmt.Fprintln(os.Stderr, "Warning: local verification runs checkout code without isolation. Use only trusted projects.")
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	checks, status := local.Verify(ctx, p, os.Stderr)
	result := response{Status: status, Checks: checks}
	switch status {
	case "passed":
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
	for _, check := range p.Checks {
		fmt.Printf("%s: %s", check.ID, check.Reason)
		if len(check.DependsOn) > 0 {
			fmt.Printf(" (after %s)", strings.Join(check.DependsOn, ", "))
		}
		fmt.Println()
	}
}
