package local_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/kyaulabs/kci/internal/local"
	"github.com/kyaulabs/kci/internal/plan"
)

func TestInterruptedToolIsNotAnAssertionFailure(t *testing.T) {
	p := &plan.Plan{Checks: []plan.Check{{ID: "go.vet", Command: []string{"/bin/sh", "-c", "kill -TERM $$"}}}}
	var diag bytes.Buffer
	if _, status := local.Verify(t.Context(), p, &diag); status != "infra_error" {
		t.Fatalf("lost tool reported as %s", status)
	}
}

func TestToolEnvironment(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("KCI_TEST_MARKER", "synthetic")
	t.Setenv("GOFLAGS", "-x")
	script := `#!/bin/sh
[ -z "$KCI_TEST_MARKER" ] && [ -z "$GOFLAGS" ] && [ "$GOPROXY" = off ] && [ "$GOWORK" = off ]
`
	if err := os.WriteFile(filepath.Join(dir, "go"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	p := &plan.Plan{Checks: []plan.Check{{ID: "go.mod", Command: []string{"go", "mod", "verify"}}}}
	var diag bytes.Buffer
	if _, status := local.Verify(t.Context(), p, &diag); status != "passed" {
		t.Fatalf("tool inherited unrelated environment or enabled module fetching: %s %s", status, &diag)
	}
}
