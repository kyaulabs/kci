package plan_test

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/kyaulabs/kci/internal/plan"
)

const minimal = `schema = 1
profiles = ["go@1"]
[project]
name = "clockwork"
`

func configFile(t *testing.T, contents string) {
	t.Helper()
	t.Chdir(t.TempDir())
	if err := os.WriteFile("kci.toml", []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestSharedChecksCannotBeOverridden(t *testing.T) {
	for _, lang := range []string{"go@1", "node@1"} {
		t.Run(lang, func(t *testing.T) {
			base := strings.Replace(minimal, `"go@1"`, `"common@1", "`+lang+`"`, 1)
			configFile(t, base)
			p, err := plan.Load()
			if err != nil {
				t.Fatal(err)
			}
			if len(p.Profiles) != 2 || p.Profiles[0].Name != "common@1" || p.Profiles[1].Name != lang {
				t.Fatalf("wrong resolution: %+v", p.Profiles)
			}
			for _, id := range []string{"common.commit", "common.signature", "common.format", "common.lock", "common.inventory", "common.secrets", strings.TrimSuffix(lang, "@1") + ".unit"} {
				if !slices.ContainsFunc(p.Checks, func(c plan.Check) bool { return c.ID == id }) {
					t.Errorf("missing %s", id)
				}
			}
			for _, attempt := range []string{`required = []`, `skip = ["common.secrets"]`, `coverage = 0`, `privileged = true`, `command = "other"`} {
				if err := os.WriteFile("kci.toml", []byte(base+"[verification]\n"+attempt), 0600); err != nil {
					t.Fatal(err)
				}
				if _, err := plan.Load(); err == nil {
					t.Errorf("accepted override %s", attempt)
				}
			}
		})
	}
}

func TestResolvedProfile(t *testing.T) {
	t.Chdir(t.TempDir())
	load := func(tail string) (string, string) {
		t.Helper()
		if err := os.WriteFile("kci.toml", []byte(minimal+tail), 0600); err != nil {
			t.Fatal(err)
		}
		p, err := plan.Load()
		if err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Profiles []struct{ Name, Digest string }
			Digest   string
		}
		if err := json.Unmarshal(data, &doc); err != nil || len(doc.Profiles) != 1 || doc.Profiles[0].Name != "go@1" || len(doc.Profiles[0].Digest) != 71 || len(doc.Digest) != 71 {
			t.Fatalf("missing resolved identity: %s", data)
		}
		return doc.Profiles[0].Digest, doc.Digest
	}
	profile, digest := load("")
	other, changed := load("[verification.depends_on]\n\"go.unit\" = [\"go.fmt\"]")
	if profile != other || digest == changed {
		t.Fatal("configuration must only change the plan identity")
	}
}

func TestInvalidDependencies(t *testing.T) {
	for name, edges := range map[string]string{
		"cycle": `"go.fmt" = ["go.unit"]
"go.unit" = ["go.fmt"]`,
		"cycle with built-in":  `"go.mod" = ["go.vet"]`,
		"unknown check":        `"other" = ["go.fmt"]`,
		"unknown prerequisite": `"go.vet" = ["other"]`,
		"duplicate":            `"go.vet" = ["go.fmt", "go.fmt"]`,
		"duplicate built-in":   `"go.vet" = ["go.mod"]`,
	} {
		t.Run(name, func(t *testing.T) {
			configFile(t, minimal+"[verification.depends_on]\n"+edges)
			if _, err := plan.Load(); err == nil {
				t.Fatal("accepted invalid dependencies")
			}
		})
	}
}

func TestAdditionalDependencies(t *testing.T) {
	configFile(t, minimal+`[verification.depends_on]
"go.unit" = ["go.build"]
`)
	p, err := plan.Load()
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, check := range p.Checks {
		ids = append(ids, check.ID)
		if check.ID == "go.unit" && !slices.Equal(check.DependsOn, []string{"go.mod", "go.build"}) {
			t.Fatalf("lost requirements: %v", check.DependsOn)
		}
	}
	if !slices.Equal(ids, []string{"go.mod", "go.fmt", "go.vet", "go.build", "go.unit"}) {
		t.Fatalf("unexpected order: %v", ids)
	}
}

func TestConfigBoundary(t *testing.T) {
	t.Run("oversized", func(t *testing.T) {
		configFile(t, minimal+strings.Repeat(" ", 16<<10))
		if _, err := plan.Load(); err == nil {
			t.Fatal("accepted a config over 16 KiB")
		}
	})
	t.Run("link", func(t *testing.T) {
		configFile(t, minimal)
		if err := os.Rename("kci.toml", "outside"); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("outside", "kci.toml"); err != nil {
			t.Fatal(err)
		}
		if _, err := plan.Load(); err == nil {
			t.Fatal("followed a config symlink")
		}
	})
}

func TestStrictSchema(t *testing.T) {
	for name, input := range map[string]string{
		"malformed":          minimal + "[broken\n",
		"duplicate":          minimal + `name = "second"`,
		"unknown":            `command = "do-not-print"` + "\n" + minimal,
		"nested":             minimal + `command = "do-not-print"`,
		"unknown table":      minimal + `[network]`,
		"case alias":         minimal + `Name = "second"`,
		"missing schema":     strings.TrimPrefix(minimal, "schema = 1\n"),
		"wrong schema":       strings.Replace(minimal, "schema = 1", "schema = 2", 1),
		"wrong type":         strings.Replace(minimal, "schema = 1", `schema = "1"`, 1),
		"unknown profile":    strings.Replace(minimal, "go@1", "go@2", 1),
		"duplicate profile":  strings.Replace(minimal, `"go@1"`, `"go@1", "go@1"`, 1),
		"no project":         strings.Split(minimal, "[project]")[0],
		"unsafe display":     strings.Replace(minimal, "clockwork", `bad\u001b[31m`, 1),
		"unsupported target": minimal + "[verification]\ntargets = ['other/os']",
	} {
		t.Run(name, func(t *testing.T) {
			configFile(t, input)
			p, err := plan.Load()
			if err == nil || p != nil || strings.Contains(err.Error(), "do-not-print") {
				t.Fatalf("expected safe rejection, got plan %v, error %v", p != nil, err)
			}
		})
	}
}
