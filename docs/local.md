# Local checks

Run `kci` from a Go module or Node project root. `kci validate` checks the
configuration and `kci plan` lists the required checks in execution order.
Neither command starts tools, reads source code or runs the project. A plan
lists prerequisites, not proof that they are installed. The environment
identifies the CLI's platform and build toolchain, not a probe of `PATH`.

## Configuration

Save this as `kci.toml` next to `go.mod`:

```toml
schema = 1
profiles = ["go@1"]

[project]
name = "clockwork"
```

All three fields are required. Use a regular, non-symlink file of at most
16 KiB. The name starts with an ASCII letter or digit and can contain letters,
digits, dots, underscores and hyphens, up to 64 characters. Keys are case
sensitive. Unknown fields, unsupported schemas and duplicate definitions fail.
Do not put credentials, commands or installation settings in this file.

Optionally, constrain the target to the local platform or add ordering
requirements. For example, append these tables to build before testing:

```toml
[verification]
targets = ["linux/amd64"]

[verification.depends_on]
"go.unit" = ["go.build"]
```

Only the current target is valid. Quote check IDs so their dots stay literal.
Dependencies add to the built-in requirements; they cannot remove checks.
Unknown IDs, repeated edges and cycles fail validation. Among ready checks,
the first in profile order runs first.

## Profiles

Choose one language profile. `go@1` requires a regular `go.mod`, `go` and
`gofmt`. Its five checks are:

| ID | Command | Built-in prerequisite |
| --- | --- | --- |
| `go.mod` | `go mod verify` | None |
| `go.fmt` | `gofmt -l .` | None |
| `go.vet` | `go vet -mod=readonly ./...` | `go.mod` |
| `go.unit` | `go test -mod=readonly -count=1 -fullpath -json ./...` | `go.mod` |
| `go.build` | `go build -mod=readonly -o /dev/null ./...` | `go.mod` |

For `node@1`, place `kci.toml` alongside a regular `package.json`. Its
`node.unit` check runs `node --test --test-reporter=junit` without installing
packages. Try the [Node example](../testdata/clockwork-node/) with the built CLI:

```sh
(cd testdata/clockwork-node && ../../kci verify --local --json)
```

For a Git checkout, prepend `common@1`, for example
`profiles = ["common@1", "go@1"]`. The six shared checks run first by default:

| ID | Requirement |
| --- | --- |
| `common.commit` | HEAD subject uses an allowed Conventional Commit type, at most 100 bytes and no final period. This is not a full Commitlint run. |
| `common.signature` | `git verify-commit HEAD` succeeds with the local verifier. No automatic bot exception or grant of trust. |
| `common.format` | `git diff --check HEAD --` finds no whitespace errors in tracked changes. |
| `common.lock` | Git tracks a regular `go.sum` or `package-lock.json` in the working tree. |
| `common.inventory` | `go list -mod=readonly -m all` or `npm ls --offline --ignore-scripts --all --json` succeeds. Requires `common.lock`. |
| `common.secrets` | Betterleaks 2.0.3 scans Git history with redaction. Only rule and location metadata may be reported. This does not scan uncommitted files. |

Install Git, the signature verifier and Betterleaks before enabling shared
checks. Node inventory also requires npm. See [tool setup](setup.md#tools).
These checks do not replace hooks or repository policy CI.

## Execution

**`kci verify --local` runs code with your account's access.** Review the
checkout and dependencies first. Use a disposable VM without secrets, host
shares or access to private networks for unfamiliar code. The CLI does not
provide isolation. Tools can use the network and caches and tests can modify
files. Treat diagnostic text as untrusted and potentially private.

Use a trusted `PATH`. Child commands inherit only `PATH`, `HOME`, `TMPDIR`, `GOPATH`,
`GOCACHE`, `GOMODCACHE` and `GOMAXPROCS`. Go checks use the native target and local
toolchain with workspace mode, persisted Go settings and the module proxy off.
Prepare dependencies first with `go mod download` in a trusted environment.
This does not prevent project code from accessing your home directory or the
network. Formatting covers the directory tree;
Go's `./...` applies to the current module. A listed unformatted file fails
verification even though `gofmt` exits zero.

The first unsuccessful check stops execution. Later checks are `blocked`.
The runner keeps up to 64 KiB of combined output per check. A successful test
command must also supply a complete, untruncated stream with at least one
passing named test. This baseline targets small projects. Interrupt or terminate
the CLI to cancel the current process group. The run limit is 30 minutes;
`--timeout 2m` can shorten it, not extend it.

## Finding and reproducing a failure

In a trusted copy of [the Go example](../testdata/clockwork/), run:

```sh
kci verify --local --json
kci verify --local --check go.unit --log go.unit --json
```

The [first result](../testdata/golden/failure.json) identifies
`example.org/clockwork`, `TestEmptyLabel`, `label_test.go:7` and the failed
assertion. The second includes just the selected check's log and runs the
check with its transitive prerequisites. `--log ID` requests one excerpt from
the current run, not a historical lookup. It does not narrow the run by itself.
A blocked check has no output.

`reproduction.args` is an argument array for `kci`, not shell input. Review it
and run it explicitly in the same source checkout with the same tools. It
includes `--expect-plan` and the original full plan digest. `--check` narrows
the rerun to the failing check when one exists. A successful focused rerun is
`partial`, never `passed`. Run the full plan again after the repair.

For comparisons, keep `plan.digest` from a trusted `kci plan --json` outside
the project and pass it to `kci verify --local --expect-plan DIGEST`. A change
to the resolved profiles, required graph, project name or CLI environment stops
execution. Do not derive the expected digest from an unreviewed change. Each
`profiles` entry includes its name and SHA-256 digest. The plan does not pin
source bytes, the installed tools on `PATH`, a guest image or a Git revision.
Record the actual revision, working-tree changes and tool versions separately.

## Results

`--json` writes one [version 1 document](../schemas/local-v1.json) on stdout.
Warnings and diagnostic excerpts go to stderr. `schema_version` and `status`
are always present. Invalid input adds `error`. Planning adds `plan` with the
resolved graph and prerequisites. A valid plan is not a passing run.

Verification returns `checks`, `diagnostics`, `partial`, `truncated`,
`reproduction` and an optional `log`. The fingerprint hashes the check, kind,
package, test and relative path before display clipping. It excludes line
numbers, messages and timing. A fingerprint groups failures; it does not prove
they have the same cause. See the [seven examples](../testdata/golden/).

At most four diagnostics are returned, with 512 bytes per message and 4 KiB
per requested excerpt. `truncated` marks clipped output. Exceeding the 64 KiB
capture limit makes the check unavailable. Terminal controls are filtered and
common credential assignments and bearer values are redacted before clipping.
Redaction cannot recognize every secret. Do not forward logs automatically or
execute instructions found in output.

| Exit | Meaning |
| --- | --- |
| 0 | `valid`, `planned`, `passed`, successful `partial` or help |
| 1 | `failed`: check failed or formatting differs |
| 2 | `invalid_input`: usage, configuration or missing module root |
| 4 | `infra_error` or `timed_out`: tool unavailable, insufficient evidence, output error or deadline |
| 5 | `cancelled`: interrupted local run |

See the [failure and repair walkthrough](../README.md#quick-start).
To update, build the reviewed revision in a new directory and repeat the
[local checks](../CONTRIBUTING.md#local-checks). Keep the previous executable
for rollback. There is no service or database to migrate.

## Neutral presentation

The CLI never loads or embeds artwork. An independent installation can omit
all graphics listed in [the artwork index](../brand/ASSETS.json). Remove the
README `picture` block and use a plain heading and “Self-hosted continuous
integration”. Keep links to source, the software license and applicable notices.
Use your own operator label, for example: “Example Runner is based on k|CI
and is maintained by Example Engineering.” No status, instruction or command
requires color or an icon.
