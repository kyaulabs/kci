// Package plan reads the local check graph without invoking project tools.
package plan

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"runtime"
	"slices"
	"syscall"

	"github.com/BurntSushi/toml"
)

type Check struct {
	ID        string   `json:"id"`
	Reason    string   `json:"reason"`
	DependsOn []string `json:"depends_on"`
	Command   []string `json:"command"`
}

type Resolution struct {
	Name   string `json:"name"`
	Digest string `json:"digest"`
}

type Plan struct {
	// Target scopes an explicit local rerun; Digest always binds the full graph.
	Target        string       `json:"-"`
	Profiles      []Resolution `json:"profiles"`
	Digest        string       `json:"digest,omitempty"`
	Project       string       `json:"project"`
	Profile       string       `json:"profile"`
	Manifest      string       `json:"manifest"`
	Environment   string       `json:"environment"`
	ResourceClass string       `json:"resource_class"`
	Prerequisites []string     `json:"prerequisites"`
	Checks        []Check      `json:"checks"`
}

func goChecks() []Check {
	return []Check{
		{"go.mod", "verify downloaded modules", []string{}, []string{"go", "mod", "verify"}},
		{"go.fmt", "check formatting", []string{}, []string{"gofmt", "-l", "."}},
		{"go.vet", "inspect packages", []string{"go.mod"}, []string{"go", "vet", "-mod=readonly", "./..."}},
		{"go.unit", "run uncached tests", []string{"go.mod"}, []string{"go", "test", "-mod=readonly", "-count=1", "-fullpath", "-json", "./..."}},
		{"go.build", "compile packages", []string{"go.mod"}, []string{"go", "build", "-mod=readonly", "-o", os.DevNull, "./..."}},
	}
}

type config struct {
	Schema   int      `toml:"schema"`
	Profiles []string `toml:"profiles"`
	Project  struct {
		Name string `toml:"name"`
	} `toml:"project"`
	Verification struct {
		Targets   []string            `toml:"targets"`
		DependsOn map[string][]string `toml:"depends_on"`
	} `toml:"verification"`
}

var projectName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

func (cfg config) validate(md toml.MetaData) error {
	// The decoder also accepts case-insensitive field matches. Require exact keys.
	for _, key := range md.Keys() {
		if len(key) == 3 && key[0] == "verification" && key[1] == "depends_on" {
			continue
		}
		switch key.String() {
		case "schema", "profiles", "project", "project.name", "verification", "verification.targets", "verification.depends_on":
		default:
			return errors.New("unknown configuration key")
		}
	}
	names := cfg.Profiles
	if len(names) > 0 && names[0] == "common@1" {
		names = names[1:]
	}
	if cfg.Schema != 1 || len(names) != 1 || names[0] == "common@1" {
		return errors.New("expected schema 1 and one language profile, optionally preceded by common@1")
	}
	if !projectName.MatchString(cfg.Project.Name) {
		return errors.New("invalid or missing project.name")
	}
	if md.IsDefined("verification", "targets") && !slices.Equal(cfg.Verification.Targets, []string{runtime.GOOS + "/" + runtime.GOARCH}) {
		return errors.New("verification.targets must contain only the local platform")
	}
	return nil
}

// Order ready checks by profile order, never by map iteration order.
func order(pending []Check, extra map[string][]string) ([]Check, error) {
	for id, deps := range extra {
		i := slices.IndexFunc(pending, func(check Check) bool { return check.ID == id })
		if i < 0 {
			return nil, errors.New("unknown check in verification.depends_on")
		}
		for _, dep := range deps {
			if slices.Contains(pending[i].DependsOn, dep) {
				return nil, errors.New("duplicate dependency")
			}
			pending[i].DependsOn = append(pending[i].DependsOn, dep)
		}
	}
	var ordered []Check
	done := make(map[string]bool)
	for len(pending) > 0 {
		i := slices.IndexFunc(pending, func(check Check) bool {
			return !slices.ContainsFunc(check.DependsOn, func(id string) bool { return !done[id] })
		})
		if i < 0 {
			return nil, errors.New("dependency cycle or unknown check")
		}
		ordered = append(ordered, pending[i])
		done[pending[i].ID] = true
		pending = slices.Delete(pending, i, i+1)
	}
	return ordered, nil
}

const configLimit = 16 << 10

func Load() (*Plan, error) {
	f, err := os.OpenFile("kci.toml", os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, errors.New("cannot open kci.toml in the current directory")
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("kci.toml must be a regular file")
	}
	data, err := io.ReadAll(io.LimitReader(f, configLimit+1))
	if err != nil {
		return nil, errors.New("cannot read kci.toml within the 16 KiB limit")
	}
	return Parse(data)
}

// Parse resolves a bounded configuration without consulting a checkout.
func Parse(data []byte) (*Plan, error) {
	if len(data) > configLimit {
		return nil, errors.New("cannot read kci.toml within the 16 KiB limit")
	}
	var cfg config
	md, err := toml.Decode(string(data), &cfg)
	if err != nil {
		var parse toml.ParseError
		if errors.As(err, &parse) {
			return nil, fmt.Errorf("invalid TOML at line %d", parse.Position.Line)
		}
		return nil, errors.New("invalid TOML field type")
	}
	if err := cfg.validate(md); err != nil {
		return nil, err
	}
	p := &Plan{
		Project:       cfg.Project.Name,
		Profile:       cfg.Profiles[len(cfg.Profiles)-1],
		Environment:   fmt.Sprintf("%s/%s %s", runtime.GOOS, runtime.GOARCH, runtime.Version()),
		ResourceClass: "local",
	}
	if err := p.resolve(cfg.Profiles); err != nil {
		return nil, err
	}
	p.Checks, err = order(p.Checks, cfg.Verification.DependsOn)
	if err != nil {
		return nil, err
	}
	p.Digest, err = identity(p)
	if err != nil {
		return nil, err
	}
	return p, nil
}

// Focus retains the target's transitive prerequisites in plan order.
func (p *Plan) Focus(id string) bool {
	needed := map[string]bool{id: true}
	for _, check := range slices.Backward(p.Checks) {
		if needed[check.ID] {
			for _, dep := range check.DependsOn {
				needed[dep] = true
			}
		}
	}
	var selected []Check
	for _, check := range p.Checks {
		if needed[check.ID] {
			selected = append(selected, check)
		}
	}
	if len(selected) == 0 {
		return false
	}
	p.Target, p.Checks = id, selected
	return true
}

func identity(value any) (string, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("sha256:%x", sha256.Sum256(data)), nil
}
