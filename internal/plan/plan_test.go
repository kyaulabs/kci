package plan_test

import (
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
