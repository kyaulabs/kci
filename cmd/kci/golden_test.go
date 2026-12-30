package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// These are complete CLI documents. Only the build environment and its
// dependent plan hash can differ across machines; validate those against plan.
func TestVerificationGoldens(t *testing.T) {
	for _, tc := range []struct {
		name  string
		exit  int
		flags []string
	}{
		{"failure", 1, nil},
		{"pass", 0, nil},
		{"timeout", 4, []string{"--timeout", "1ns"}},
		{"missing-tool", 4, nil},
		{"malformed-report", 4, []string{"--check", "go.unit"}},
		{"truncated-log", 4, nil},
		{"partial", 0, []string{"--check", "go.mod"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := fixture(t)
			switch tc.name {
			case "pass":
				if err := os.WriteFile(filepath.Join(dir, "label.go"), []byte("package clockwork\n\nfunc Label(s string) string { return s }\n"), 0600); err != nil {
					t.Fatal(err)
				}
			case "missing-tool":
				t.Setenv("PATH", t.TempDir())
			case "malformed-report", "truncated-log":
				bin := t.TempDir()
				script := "#!/bin/sh\necho invalid\n"
				if tc.name == "truncated-log" {
					script = "#!/bin/sh\nprintf '%65537s' x\n"
				}
				if err := os.WriteFile(filepath.Join(bin, "go"), []byte(script), 0700); err != nil {
					t.Fatal(err)
				}
				t.Setenv("PATH", bin)
			}
			planJSON, _ := invoke(t, dir, 0, "plan", "--json")
			var current struct {
				Plan struct{ Digest, Environment string }
			}
			if err := json.Unmarshal([]byte(planJSON), &current); err != nil {
				t.Fatal(err)
			}
			args := append([]string{"verify", "--local", "--json"}, tc.flags...)
			out, _ := invoke(t, dir, tc.exit, args...)
			var recorded struct {
				Reproduction struct {
					PlanDigest  string `json:"plan_digest"`
					Environment string
				}
			}
			want, err := os.ReadFile(filepath.Join("../../testdata/golden", tc.name+".json"))
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(want, &recorded); err != nil {
				t.Fatal(err)
			}
			want = bytes.ReplaceAll(want, []byte(recorded.Reproduction.PlanDigest), []byte(current.Plan.Digest))
			want = bytes.ReplaceAll(want, []byte(recorded.Reproduction.Environment), []byte(current.Plan.Environment))
			var got bytes.Buffer
			if err := json.Indent(&got, []byte(out), "", "  "); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got.Bytes(), want) {
				t.Fatalf("%s contract changed:\n%s", tc.name, &got)
			}
		})
	}
}
