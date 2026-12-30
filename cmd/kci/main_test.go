package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var binary string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "kci-test-")
	if err != nil {
		panic(err)
	}
	binary = filepath.Join(dir, "kci")
	build := exec.Command("go", "build", "-mod=readonly", "-o", binary, ".")
	build.Stdout, build.Stderr = os.Stdout, os.Stderr
	if err := build.Run(); err != nil {
		os.RemoveAll(dir)
		panic(err)
	}
	code := m.Run()
	if err := os.RemoveAll(dir); err != nil {
		fmt.Fprintln(os.Stderr, err)
		code = 1
	}
	os.Exit(code)
}

func fixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../../testdata/clockwork")); err != nil {
		t.Fatal(err)
	}
	return dir
}

func invoke(t *testing.T, dir string, want int, args ...string) (string, string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), binary, args...)
	cmd.Dir = dir
	cmd.WaitDelay = 2 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != want {
		t.Fatalf("kci %v: want exit %d, got %v\nstdout: %s\nstderr: %s", args, want, err, &stdout, &stderr)
	}
	return stdout.String(), stderr.String()
}

type summary struct {
	Version int `json:"schema_version"`
	Status  string
	Checks  []struct{ ID, Status string }
}

func readSummary(t *testing.T, out, want string) summary {
	t.Helper()
	var doc summary
	if err := json.Unmarshal([]byte(out), &doc); err != nil || doc.Version != 1 || doc.Status != want {
		t.Fatalf("expected a single %s summary: %s", want, out)
	}
	return doc
}

func TestHelpOutsideCheckout(t *testing.T) {
	out, _ := invoke(t, t.TempDir(), 0, "--help")
	for _, text := range []string{"validate", "plan", "verify --local", "--json", "without isolation"} {
		if !strings.Contains(out, text) {
			t.Fatalf("missing %q: %s", text, out)
		}
	}
}

func TestLocalExecutionBoundary(t *testing.T) {
	dir := fixture(t)
	tool := []byte("#!/bin/sh\necho invoked > marker\n")
	if err := os.WriteFile(filepath.Join(dir, "go"), tool, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	for _, args := range [][]string{{"verify"}, {"verify", "--remote"}, {"verify", "--local", "--force"}, {"validate", "--local"}, {"plan", "--local"}} {
		invoke(t, dir, 2, args...)
	}
	if err := os.Remove(filepath.Join(dir, "go.mod")); err != nil {
		t.Fatal(err)
	}
	invoke(t, dir, 2, "verify", "--local")
	if _, err := os.Stat(filepath.Join(dir, "marker")); !os.IsNotExist(err) {
		t.Fatal("started a tool without explicit local scope and a module root")
	}
}

func TestNoTestsCannotPass(t *testing.T) {
	dir := fixture(t)
	if err := os.Remove(filepath.Join(dir, "label_test.go")); err != nil {
		t.Fatal(err)
	}
	out, diag := invoke(t, dir, 4, "verify", "--local")
	if !strings.Contains(out, "go.unit: infra_error") || !strings.Contains(diag, "no passing test") {
		t.Fatalf("missing test evidence: %s %s", out, diag)
	}
}

func TestCancelRunningTool(t *testing.T) {
	dir := fixture(t)
	// Signal only once verification actually starts the tool. The sleep bounds
	// the fixture even if cancellation is broken.
	tool := "#!/bin/sh\nkill -INT \"$PPID\"\nexec /bin/sleep 1\n"
	if err := os.WriteFile(filepath.Join(dir, "go"), []byte(tool), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	out, _ := invoke(t, dir, 5, "verify", "--local", "--json")
	doc := readSummary(t, out, "cancelled")
	if len(doc.Checks) != 5 || doc.Checks[0].Status != "cancelled" || doc.Checks[1].Status != "blocked" {
		t.Fatalf("missing cancellation: %s", out)
	}
}

func TestMissingTool(t *testing.T) {
	dir := fixture(t)
	t.Setenv("PATH", t.TempDir())
	out, diag := invoke(t, dir, 4, "verify", "--local", "--json")
	doc := readSummary(t, out, "infra_error")
	if len(doc.Checks) != 5 || doc.Checks[0].ID != "go.mod" || doc.Checks[0].Status != "infra_error" || !strings.Contains(diag, "cannot start go") {
		t.Fatalf("missing tool not identified: %s %s", out, diag)
	}
}

func TestFormattingMismatch(t *testing.T) {
	dir := fixture(t)
	if err := os.WriteFile(filepath.Join(dir, "extra.go"), []byte("package clockwork\nvar   x = 1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	out, diagnostic := invoke(t, dir, 1, "verify", "--local")
	if !strings.Contains(out, "go.fmt: failed") || !strings.Contains(out, "go.unit: blocked") || !strings.Contains(diagnostic, "extra.go") {
		t.Fatalf("formatting mismatch not reported: %s %s", out, diagnostic)
	}
}

func TestFocusedSuccessIsNotFullPass(t *testing.T) {
	out, _ := invoke(t, fixture(t), 0, "verify", "--local", "--check", "go.mod", "--json")
	doc := readSummary(t, out, "partial")
	if len(doc.Checks) != 1 || doc.Checks[0].Status != "passed" {
		t.Fatalf("bad focused result: %s", out)
	}
}

func TestShorterDeadline(t *testing.T) {
	dir := fixture(t)
	out, _ := invoke(t, dir, 4, "verify", "--local", "--timeout", "1ns", "--json")
	readSummary(t, out, "timed_out")
	for _, value := range []string{"0", "later", "31m"} {
		invoke(t, dir, 2, "verify", "--local", "--timeout", value)
	}
}

func TestPinnedPlanRejectsRemovedProfile(t *testing.T) {
	dir := fixture(t)
	path := filepath.Join(dir, "kci.toml")
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	withCommon := bytes.Replace(original, []byte(`"go@1"`), []byte(`"common@1", "go@1"`), 1)
	if err := os.WriteFile(path, withCommon, 0600); err != nil {
		t.Fatal(err)
	}
	out, _ := invoke(t, dir, 0, "plan", "--json")
	var pin struct{ Plan struct{ Digest string } }
	if err := json.Unmarshal([]byte(out), &pin); err != nil || pin.Plan.Digest == "" {
		t.Fatal("missing trusted pin")
	}
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	_, diag := invoke(t, dir, 2, "verify", "--local", "--expect-plan", pin.Plan.Digest)
	if !strings.Contains(diag, "plan digest differs") {
		t.Fatalf("wrong rejection: %s", diag)
	}
}

func TestCommonRequiresOwnGitRoot(t *testing.T) {
	dir := fixture(t)
	if err := os.WriteFile(filepath.Join(dir, "kci.toml"), []byte("schema=1\nprofiles=['common@1','go@1']\nproject.name='example'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	invoke(t, dir, 0, "plan")
	t.Setenv("PATH", t.TempDir())
	invoke(t, dir, 2, "verify", "--local")
}

func TestNodeProfile(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../../testdata/clockwork-node")); err != nil {
		t.Fatal(err)
	}
	out, _ := invoke(t, dir, 0, "verify", "--local", "--json")
	result := readSummary(t, out, "passed")
	if len(result.Checks) != 1 || result.Checks[0].ID != "node.unit" {
		t.Fatalf("wrong profile: %s", out)
	}
	if err := os.WriteFile(filepath.Join(dir, "broken.test.js"), []byte(`import test from 'node:test'; test('broken label', () => { throw Error('wrong label') })`), 0600); err != nil {
		t.Fatal(err)
	}
	out, _ = invoke(t, dir, 1, "verify", "--local", "--json")
	readSummary(t, out, "failed")
	if !strings.Contains(out, `"test":"broken label"`) {
		t.Fatalf("missing failing Node case: %s", out)
	}
}

func TestSelectedLog(t *testing.T) {
	dir := fixture(t)
	out, _ := invoke(t, dir, 1, "verify", "--local", "--log", "go.unit", "--json")
	var doc struct{ Log struct{ Check, Text string } }
	if err := json.Unmarshal([]byte(out), &doc); err != nil || doc.Log.Check != "go.unit" || !strings.Contains(doc.Log.Text, "TestEmptyLabel") || strings.Contains(doc.Log.Text, "all modules verified") {
		t.Fatalf("wrong log window: %s", out)
	}
	out, diag := invoke(t, dir, 1, "verify", "--local", "--log", "go.mod", "--json")
	if strings.Contains(diag, "TestEmptyLabel") || !strings.Contains(out, "all modules verified") {
		t.Fatal("requested module log leaked an unrelated test log or was missing")
	}
	invoke(t, dir, 2, "verify", "--local", "--log", "unknown")
	invoke(t, dir, 2, "verify", "--local", "--check", "go.mod", "--log", "go.unit")
}

func TestReproduceLocally(t *testing.T) {
	dir := fixture(t)
	out, _ := invoke(t, dir, 1, "verify", "--local", "--json")
	var doc struct {
		Reproduction struct {
			Target   string
			Args     []string
			Profiles []struct{ Name, Digest string }
		}
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil || doc.Reproduction.Target != "go.unit" || len(doc.Reproduction.Profiles) != 1 || doc.Reproduction.Profiles[0].Name != "go@1" || len(doc.Reproduction.Args) == 0 {
		t.Fatalf("missing reproduction information: %s", out)
	}
	args := append(doc.Reproduction.Args, "--json")
	out, _ = invoke(t, dir, 1, args...)
	var focused struct {
		Partial bool
		Checks  []struct{ ID string }
	}
	if err := json.Unmarshal([]byte(out), &focused); err != nil || !focused.Partial || len(focused.Checks) != 2 || focused.Checks[0].ID != "go.mod" || focused.Checks[1].ID != "go.unit" {
		t.Fatalf("not a focused rerun: %s", out)
	}
	f, err := os.OpenFile(filepath.Join(dir, "kci.toml"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("[verification.depends_on]\n\"go.unit\" = [\"go.fmt\"]\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	out, _ = invoke(t, dir, 2, args...)
	readSummary(t, out, "invalid_input")
}

func TestNestedGoLocation(t *testing.T) {
	dir := fixture(t)
	pkg := filepath.Join(dir, "labels")
	if err := os.Mkdir(pkg, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"label.go", "label_test.go"} {
		if err := os.Rename(filepath.Join(dir, name), filepath.Join(pkg, name)); err != nil {
			t.Fatal(err)
		}
	}
	out, diag := invoke(t, dir, 1, "verify", "--local", "--log", "go.unit", "--json")
	if !strings.Contains(out, `"path":"labels/label_test.go"`) || strings.Contains(out+diag, dir) {
		t.Fatalf("not repository-relative: %s", out)
	}
}

func TestJSONLocatesGoFailure(t *testing.T) {
	dir := fixture(t)
	readFailure := func() string {
		out, _ := invoke(t, dir, 1, "verify", "--local", "--json")
		var doc struct {
			Diagnostics []struct {
				Check, Kind, Severity, Package, Test, Path, Message, Fingerprint string
				Line                                                             int
			}
		}
		if err := json.Unmarshal([]byte(out), &doc); err != nil || len(doc.Diagnostics) != 1 {
			t.Fatalf("missing failure: %s", out)
		}
		d := doc.Diagnostics[0]
		if d.Check != "go.unit" || d.Kind != "test_failure" || d.Severity != "error" || d.Package != "example.org/clockwork" || d.Test != "TestEmptyLabel" || d.Path != "label_test.go" || d.Line < 7 || !strings.Contains(d.Message, "expected an empty label") || d.Fingerprint == "" {
			t.Fatalf("incomplete diagnostic: %+v", d)
		}
		return d.Fingerprint
	}
	first := readFailure()
	path := filepath.Join(dir, "label_test.go")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append([]byte("// moved\n"), data...), 0600); err != nil {
		t.Fatal(err)
	}
	if again := readFailure(); first != again {
		t.Fatalf("moving a line changed the failure identity: %s != %s", first, again)
	}
}

func TestLocalRepair(t *testing.T) {
	dir := fixture(t)
	out, diag := invoke(t, dir, 1, "verify", "--local")
	if !strings.Contains(out, "go.unit: failed") || !strings.Contains(diag, "expected an empty label") {
		t.Fatalf("missing failed assertion: %s %s", out, diag)
	}
	path := filepath.Join(dir, "label.go")
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, bytes.Replace(src, []byte(`"untitled"`), []byte(`""`), 1), 0600); err != nil {
		t.Fatal(err)
	}
	out, _ = invoke(t, dir, 0, "verify", "--local", "--json")
	result := readSummary(t, out, "passed")
	if len(result.Checks) != 5 {
		t.Fatalf("expected one complete pass: %s", out)
	}
	for _, check := range result.Checks {
		if check.Status != "passed" {
			t.Errorf("missing pass for %s: %s", check.ID, out)
		}
	}
}

func TestPlanJSON(t *testing.T) {
	dir := fixture(t)
	out, _ := invoke(t, dir, 0, "plan", "--json")
	var doc struct {
		Version int `json:"schema_version"`
		Status  string
		Plan    struct {
			Project string
			Checks  []struct{ ID string }
		}
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil || doc.Version != 1 || doc.Status != "planned" || doc.Plan.Project != "clockwork" || len(doc.Plan.Checks) != 5 || doc.Plan.Checks[3].ID != "go.unit" {
		t.Fatalf("invalid plan: %s", out)
	}
	if err := os.WriteFile(filepath.Join(dir, "kci.toml"), []byte("extra = true"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"validate", "plan"} {
		out, _ := invoke(t, dir, 2, cmd, "--json")
		if doc := readSummary(t, out, "invalid_input"); len(doc.Checks) > 0 {
			t.Fatalf("invalid error: %s", out)
		}
	}
}

func TestValidate(t *testing.T) {
	dir := fixture(t)
	t.Setenv("PATH", t.TempDir())
	if out, _ := invoke(t, dir, 0, "validate"); !strings.Contains(out, "valid") {
		t.Fatalf("missing validation result: %q", out)
	}
	if err := os.WriteFile(filepath.Join(dir, "kci.toml"), []byte("schema = ["), 0600); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"validate", "plan"} {
		out, diagnostic := invoke(t, dir, 2, cmd)
		if out != "" || !strings.Contains(diagnostic, "TOML") {
			t.Fatalf("%s: stdout %q, stderr %q", cmd, out, diagnostic)
		}
	}
}

func TestPlanWithoutExecution(t *testing.T) {
	dir := fixture(t)
	for _, name := range []string{"go", "gofmt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\necho executed > marker\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	out, _ := invoke(t, dir, 0, "plan")
	if again, _ := invoke(t, dir, 0, "plan"); again != out {
		t.Fatal("plan changed between calls")
	}
	remaining := out
	for _, id := range []string{"clockwork:", "go.mod:", "go.fmt:", "go.vet:", "go.unit:", "go.build:"} {
		var found bool
		_, remaining, found = strings.Cut(remaining, id)
		if !found {
			t.Fatalf("missing or out of order %s in %q", id, out)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "marker")); !os.IsNotExist(err) {
		t.Fatal("planning invoked a project tool")
	}
}
