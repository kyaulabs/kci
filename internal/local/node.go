package local

import (
	"bytes"
	"encoding/xml"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Consume Node's JUnit output as data. Ignore stacks, paths outside the project
// and suite-level text. No custom entities or external references are resolved.
func (e *Evidence) nodeReport(data []byte, failed bool) (string, bool) {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	var log strings.Builder
	var current Diagnostic
	depth := 0
	seen, passed, sawFailure, skipped := false, false, false, false
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", false
		}
		switch t := token.(type) {
		case xml.CharData:
			if depth == 0 && len(bytes.TrimSpace(t)) != 0 {
				return "", false
			}
		case xml.Directive:
			return "", false
		case xml.StartElement:
			depth++
			if depth > 32 || depth == 1 && (seen || t.Name.Local != "testsuites") {
				return "", false
			}
			seen = true
			switch t.Name.Local {
			case "testcase":
				if current.Test != "" {
					return "", false
				}
				current, skipped = Diagnostic{Check: "node.unit"}, false
				for _, attr := range t.Attr {
					switch attr.Name.Local {
					case "name":
						current.Test = attr.Value
					case "file":
						file := attr.Value
						if root, err := os.Getwd(); err == nil && filepath.IsAbs(file) {
							file, _ = filepath.Rel(root, file)
						}
						if fs.ValidPath(file) {
							current.Path = file
						}
					}
				}
				if current.Test == "" {
					return "", false
				}
			case "failure", "error":
				if current.Test == "" {
					return "", false
				}
				current.Kind = "test_failure"
				for _, attr := range t.Attr {
					if attr.Name.Local == "message" {
						current.Message = attr.Value
					}
				}
			case "skipped":
				skipped = true
			}
		case xml.EndElement:
			depth--
			if t.Name.Local == "testcase" {
				log.WriteString(current.Test + "\n")
				if current.Kind != "" {
					sawFailure = true
					e.add(current)
					log.WriteString(current.Message + "\n")
				} else if !skipped {
					passed = true
				}
				current = Diagnostic{}
			}
		}
	}
	return log.String(), seen && depth == 0 && sawFailure == failed && (failed || passed)
}
