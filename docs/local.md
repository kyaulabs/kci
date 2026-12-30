# Local Go checks

Run `kci` from the root of a single Go module. `kci validate` checks the
configuration and `kci plan` lists the required checks in execution order.
Neither command starts tools, reads Go source or runs the project. A plan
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
the first in the following table runs first.

| ID | Command | Built-in prerequisite |
| --- | --- | --- |
| `go.mod` | `go mod verify` | None |
| `go.fmt` | `gofmt -l .` | None |
| `go.vet` | `go vet -mod=readonly ./...` | `go.mod` |
| `go.unit` | `go test -mod=readonly -count=1 -json ./...` | `go.mod` |
| `go.build` | `go build -mod=readonly -o /dev/null ./...` | `go.mod` |

## Execution

**`kci verify --local` runs code with your account's access.** Review the
checkout and dependencies first. Use a disposable VM without secrets, host
shares or access to private networks for unfamiliar code. The CLI does not
provide isolation. Tools can use the network and caches and tests can modify
files. Treat diagnostic text as untrusted and potentially private.

Use a trusted `PATH`. Checks inherit only `PATH`, `HOME`, `TMPDIR`, `GOPATH`,
`GOCACHE`, `GOMODCACHE` and `GOMAXPROCS`. They use the native target and local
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
the CLI to cancel the current process group. The run limit is 30 minutes.

## Results

Use `--json` after a command for one JSON document on stdout. The M1 summary
has `schema_version: 1` and `status`. Planning adds `plan` with the graph and
prerequisites. Verification adds `checks` with each `id` and `status`. Invalid
input adds `error`. Warnings and diagnostic excerpts go to stderr. No command
uploads results to a controller. A valid plan is not a passing run.

| Exit | Meaning |
| --- | --- |
| 0 | `valid`, `planned`, `passed` or help |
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
