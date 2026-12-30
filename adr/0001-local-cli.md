# 0001: Local Go baseline

**Scope:** M1 implementation decision, pending owner acceptance.

Contributors need to inspect a project before running it and reproduce a
failed test without a service, account or agent. A local pass cannot authorize
a release.

* **Identity and licensing.** k|CI by KYAU Labs uses `kyaulabs/kci`, module
  `github.com/kyaulabs/kci` and executable `kci`. Use the publisher name to
  distinguish similarly named tools. Keep the existing [GNU AGPLv3](../LICENSE)
  rather than adopting a proposed replacement. Optional Horizon 0.1.0-rc.2
  graphics have [separate terms](../brand/LICENSE.md) effective only on first
  publication with the listed artwork by KYAU Labs. No art is linked into Go.
* **Support.** Start with Go 1.27 on Linux/amd64. The repository had no Go
  baseline. Linux process groups let cancellation reach the Go tool and its
  children. Other targets need native validation. The local `@kyaulabs/prism-go`
  1.4.0 package supplies four skills and the `/check-go` prompt, not a compiler,
  runtime or build wrapper. The [security policy](../SECURITY.md) covers fixes.
* **Configuration.** Keep one `go@1` check list in `internal/plan`. Use the
  pinned, pure-Go `github.com/BurntSushi/toml` decoder: Go has no standard
  TOML parser and a custom parser would need to handle quoting, duplicate keys
  and table semantics. It adds no transitive modules. Check exact keys and the
  dependency graph before returning a plan. Do not interpret shell commands.
* **Execution.** `cmd/kci` handles arguments, output and exit codes. Only
  `verify --local` calls `internal/local`. Run fixed argument vectors in order,
  stop on failure and keep later checks visible. Use text or a minimal JSON
  summary, not a reusable profile resolver or a normalized diagnostics API.
  See [configuration and exit codes](../docs/local.md).
* **Verification.** Retain repository policy CI. Use independent Go commands
  rather than making the CLI certify itself or adding a hosted project runner.
  `go test -count=1 ./...` exercises planning with tool traps, rejects unsafe
  configuration and demonstrates a failed assertion, repair and fresh pass
  using a temporary copy of the nested fixture.
