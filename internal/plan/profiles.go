package plan

import "errors"

// Each call constructs fresh check definitions. Repository edges never mutate
// a shared profile or its identity. Common lock and inventory rules depend on
// the language, so the resolved profile digest includes their exact arguments.
func (p *Plan) resolve(names []string) error {
	for _, name := range names {
		var checks []Check
		switch name {
		case "common@1":
			p.Prerequisites = append(p.Prerequisites, "git", "gpg", "betterleaks", ".git")
			lock := "go.sum"
			inventory := []string{"go", "list", "-mod=readonly", "-m", "all"}
			if p.Profile == "node@1" {
				lock = "package-lock.json"
				inventory = []string{"npm", "ls", "--offline", "--ignore-scripts", "--all", "--json"}
				p.Prerequisites = append(p.Prerequisites, "npm")
			}
			p.Prerequisites = append(p.Prerequisites, lock)
			checks = []Check{
				{"common.commit", "check the HEAD commit subject", []string{}, []string{"git", "log", "-1", "--format=%s", "--no-show-signature", "HEAD"}},
				{"common.signature", "verify the HEAD signature", []string{}, []string{"git", "verify-commit", "HEAD"}},
				{"common.format", "check tracked changes for whitespace errors", []string{}, []string{"git", "diff", "--check", "HEAD", "--"}},
				{"common.lock", "require the tracked dependency lock", []string{}, []string{"git", "ls-files", "--error-unmatch", "--", lock}},
				{"common.inventory", "list dependency versions", []string{"common.lock"}, inventory},
				{"common.secrets", "scan Git history with redaction", []string{}, []string{"betterleaks", "git", ".", "--redact", "--no-banner", "--jsonl", "--exit-code=10"}},
			}
		case "go@1":
			p.Manifest = "go.mod"
			p.Prerequisites = append(p.Prerequisites, "go", "gofmt", p.Manifest)
			checks = goChecks()
		case "node@1":
			p.Manifest = "package.json"
			p.Prerequisites = append(p.Prerequisites, "node", p.Manifest)
			checks = []Check{{"node.unit", "run Node tests", []string{}, []string{"node", "--test", "--test-reporter=junit"}}}
		default:
			return errors.New("unknown profile")
		}
		digest, err := identity(checks)
		if err != nil {
			return err
		}
		p.Profiles = append(p.Profiles, Resolution{Name: name, Digest: digest})
		p.Checks = append(p.Checks, checks...)
	}
	return nil
}
