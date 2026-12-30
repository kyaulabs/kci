# 0002: Local evidence and reusable profiles

**Scope:** M2 approved by the owner at `84ec8d1` in [PR #2](https://github.com/kyaulabs/kci/pull/2).

A reader must be able to locate a failed test and reproduce the failing check
without parsing terminal text, contacting a controller or trusting a command
printed by a project.

* Keep the existing JSON version 1 and add structured diagnostics, plan identity,
  reproduction arguments and explicit partial results. Publish the
  [schema](../schemas/local-v1.json) and [seven examples](../testdata/golden/).
  Consumers can ignore extra fields. Incompatible changes need a new version.
* Resolve reviewed profiles inside the binary, not from checkout scripts or a
  registry. Hash each resolved check list before project additions. Hash the full
  ordered plan, including the CLI environment, before narrowing a run. Comparing
  a separately retained digest detects changed checks, not changed source code.
* Use the Go tool's JSON events and Node's built-in JUnit reporter. The standard
  library handles both formats. No npm package, external parser or service is
  required. Missing or incomplete evidence cannot prove a pass.
* Keep `common@1` explicit: it requires Git history, a signature verifier,
  Betterleaks and a tracked lock file. A standalone fixture has none of that
  history. Requiring the reviewed plan digest prevents silent profile removal
  on a repeat run. Local results never confer authorization.
* Return bounded excerpts on the original invocation instead of adding a log
  store. Reproduction requires a new explicit local command. Fingerprints group
  the same failure location across runs; they are not attestations.

Run `go test -count=1 ./...` to exercise both languages, plan changes,
interrupted checks, untrusted output and the versioned examples. See the
[local contract](../docs/local.md) for limits and reproduction instructions.
