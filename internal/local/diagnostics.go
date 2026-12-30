package local

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Diagnostic struct {
	Check       string `json:"check"`
	Kind        string `json:"kind"`
	Severity    string `json:"severity"`
	Package     string `json:"package,omitempty"`
	Test        string `json:"test,omitempty"`
	Path        string `json:"path,omitempty"`
	Line        int    `json:"line,omitempty"`
	Message     string `json:"message"`
	Fingerprint string `json:"fingerprint"`
}

var (
	ansi    = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]`)
	private = regexp.MustCompile(`(?i)\b(?:bearer\s+\S+|[\w.-]*(?:password|secret|token|api[_-]?key)[\w.-]*["']?\s*[:=]\s*(?:"[^"\n]*"|'[^'\n]*'|\S+)|kci_secret_marker\w*)`)
)

// Redact before clipping so a cut through a value cannot reveal its prefix.
func redact(text string) string {
	text = ansi.ReplaceAllString(text, "")
	text = strings.Map(func(r rune) rune {
		if r != '\n' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r)) {
			return ' '
		}
		return r
	}, text)
	return private.ReplaceAllString(text, "[REDACTED]")
}

func (e *Evidence) clip(text string, limit int) string {
	if len(text) > limit {
		e.Truncated = true
		for !utf8.RuneStart(text[limit]) {
			limit--
		}
		text = text[:limit]
	}
	return text
}

func (e *Evidence) add(d Diagnostic) {
	if len(e.Diagnostics) >= 4 {
		e.Truncated = true
		return
	}
	d.Severity = "error"
	d.Package, d.Test, d.Path = redact(d.Package), redact(d.Test), redact(d.Path)
	// Exclude volatile assertion text and line numbers. Hash before display clipping.
	identity := strings.Join([]string{d.Check, d.Kind, d.Package, d.Test, d.Path}, "\x00")
	d.Fingerprint = fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(identity)))
	d.Package = e.clip(d.Package, 192)
	d.Test = e.clip(d.Test, 256)
	d.Path = e.clip(d.Path, 192)
	d.Message = e.clip(redact(d.Message), 512)
	e.Diagnostics = append(e.Diagnostics, d)
}

// Only export rule and repository location. Never relay raw scanner output,
// including in a requested log window or when parsing a report fails.
func (e *Evidence) findings(data []byte) {
	for line := range bytes.Lines(data) {
		var f struct {
			Rule     string `json:"rule_id"`
			Location struct {
				Path string `json:"path"`
				Line int    `json:"start_line"`
			} `json:"location"`
		}
		if json.Unmarshal(line, &f) != nil || f.Rule == "" || !fs.ValidPath(f.Location.Path) {
			continue
		}
		e.add(Diagnostic{Check: "common.secrets", Kind: "secret_finding", Message: "matched rule: " + f.Rule, Path: f.Location.Path, Line: f.Location.Line})
	}
}

var goLocation = regexp.MustCompile(`^([a-zA-Z0-9_./-]+\.go):(\d+):\s*(.*)$`)

// Go interleaves events from different packages and parallel subtests. A
// successful process exit is insufficient without completed test evidence.
func (e *Evidence) goReport(data []byte, failed bool) (string, bool) {
	type key struct{ pkg, test string }
	root, err := os.Getwd()
	if err != nil {
		return "", false
	}
	active := make(map[key]Diagnostic)
	failedTests := make(map[string]bool)
	var log strings.Builder
	passed, sawFailure := false, false
	for line := range bytes.Lines(data) {
		var event struct{ Action, Package, Test, Output string }
		if json.Unmarshal(line, &event) != nil {
			return "", false
		}
		event.Output = strings.ReplaceAll(event.Output, root+"/", "")
		if event.Action == "build-output" || event.Action == "build-fail" {
			log.WriteString(event.Output)
			sawFailure = sawFailure || event.Action == "build-fail"
			continue
		}
		k := key{event.Package, event.Test}
		if k.pkg == "" {
			return "", false
		}
		d, running := active[k]
		switch event.Action {
		case "start", "run":
			if running || (event.Action == "start") != (k.test == "") {
				return "", false
			}
			if _, ok := active[key{k.pkg, ""}]; k.test != "" && !ok {
				return "", false
			}
			active[k] = Diagnostic{Check: "go.unit", Package: k.pkg, Test: k.test}
		case "output":
			log.WriteString(event.Output)
			match := goLocation.FindStringSubmatch(strings.TrimSpace(event.Output))
			if running && match != nil && fs.ValidPath(match[1]) {
				d.Path, d.Message = match[1], match[3]
				d.Line, _ = strconv.Atoi(match[2])
				active[k] = d
			}
		case "pass", "skip", "fail":
			if !running {
				return "", false
			}
			delete(active, k)
			passed = passed || event.Action == "pass" && k.test != ""
			if event.Action == "fail" {
				sawFailure = true
				if k.test != "" {
					failedTests[k.pkg] = true
					d.Kind = "test_failure"
				} else if !failedTests[k.pkg] {
					d.Kind = "package_failure"
				} else {
					continue // Don't count a failed test again as a failed package.
				}
				if d.Message == "" {
					d.Message = "Go test failed"
				}
				e.add(d)
			}
		case "pause", "cont", "bench":
		default:
			return "", false
		}
	}
	return log.String(), len(active) == 0 && sawFailure == failed && (passed || failed)
}
