<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/media/readme-dark.svg">
  <source media="(prefers-color-scheme: light)" srcset=".github/media/readme-light.svg">
  <img src=".github/media/readme-light@2x.png" width="760" alt="k|CI">
</picture>

[https://kyaulabs.com/](https://kyaulabs.com/)

[![Contributor Covenant](https://img.shields.io/badge/contributor%20covenant-2.1-4baaaa.svg?logo=open-source-initiative&logoColor=4baaaa)](CODE_OF_CONDUCT.md) &nbsp; [![Conventional Commits](https://img.shields.io/badge/conventional%20commits-1.0.0-fe5196?style=flat&logo=conventionalcommits)](https://www.conventionalcommits.org/en/v1.0.0/) &nbsp; [![GitHub](https://img.shields.io/github/license/kyaulabs/kci?logo=creativecommons)](LICENSE) &nbsp; [![Betterleaks](https://img.shields.io/badge/protected%20by-betterleaks-blue?logo=git&logoColor=seagreen&color=seagreen)](https://github.com/betterleaks/betterleaks)\
[![Semantic Versioning](https://img.shields.io/github/v/release/kyaulabs/kci?include_prereleases&logo=semver&sort=semver)](https://semver.org) &nbsp; [![Discord](https://img.shields.io/discord/88713030895943680?logo=discord&color=blue&logoColor=white)](https://discord.gg/DSvUNYm)

## About

Inspect a project's checks without running its code. When you trust the
checkout, run those checks locally and get a text or JSON result. On Linux/amd64,
choose one Go module or Node project, optionally with shared Git checks.
The optional [controller](docs/controller.md) simulates scheduling and recovery.
Its [GitHub admission tests](docs/github-admission.md) use synthetic events.
It never fetches source or runs remote checks. Only an explicitly configured
[outbound sandbox](docs/outbound-sandbox.md) can post a non-passing simulation marker.

* [Quick Start](#quick-start)
* [Included Files](#included-files)
* [Prerequisites](#prerequisites)
* [Local Verification](#local-verification)
* [Documentation](#documentation)
* [Attribution](#attribution)

## Quick Start

From the repository root with Go 1.27 installed, build the CLI and inspect
an isolated copy of the example files:

```sh
work=$(mktemp -d)
go build -mod=readonly -o "$work/kci" ./cmd/kci
cp -R testdata/clockwork "$work/clockwork"
cd "$work/clockwork"
../kci validate
../kci plan --json
```

**Local execution is not sandboxed.** Review the project first. In the copy,
run `../kci verify --local`. Expect `TestEmptyLabel` to fail (exit 1). In
`label.go`, replace `return "untitled"` with `return ""` and run
`../kci verify --local --json` again. All five checks should pass (exit 0).
Keep the original fixture failing. When finished, leave the temporary directory
and remove the copy and binary.

## Included Files

* `cmd/kci/` and `internal/` contain the CLI, planner, local runner and report readers.
* `cmd/kci-server/` and `internal/controller/` contain the simulation API,
  scheduler and PostgreSQL migrations.
* `testdata/` contains the failing Go and passing Node examples and seven
  [JSON results](testdata/golden/) for the [v1 contract](schemas/local-v1.json).
* `.editorconfig`, `.gitattributes` and `.gitignore` set portable editor and Git defaults.
* `.github/hooks/`, `commitlint.config.cjs` and `cliff.toml` handle local checks and changelogs.
* `.github/` includes ownership, funding, issue, PR and release templates,
  repository policy CI and Dependabot updates for Actions.
* `AGENTS.md`, `CONTRIBUTING.md`, `SECURITY.md` and `CODE_OF_CONDUCT.md`
  describe how to work on the project and report concerns.

## Prerequisites

Building requires Go 1.27 and access to the pinned TOML module or a populated
module cache. Go verification needs `go` and `gofmt`; Node verification uses
`node` and its built-in test runner. See [profile prerequisites](docs/local.md#profiles)
for the optional Git checks. No account, agent, artwork or server is required.

For contributions, use Git with GPG signing, Bash, [Betterleaks](https://github.com/betterleaks/betterleaks),
Node.js and Commitlint. Maintainers also use GitHub CLI and git-cliff.
See [tool installation](docs/setup.md#tools) for versions and commands.

## Local Verification

Put [a `kci.toml` file](docs/local.md) beside `go.mod`. Run `kci validate`
to check its schema or `kci plan` to see the required checks and dependencies.
Only `kci verify --local` runs them. To locate the failing assertion and get
rerun arguments, use `kci verify --local --json`. To focus on Go tests, use
`kci verify --local --check go.unit --log go.unit`. A focused result is partial.
Local results are for debugging, not release authorization. To check the CLI itself, use the
[independent Go commands](CONTRIBUTING.md#local-checks).

## Documentation

* [Local configuration and exit codes](docs/local.md)
* [Naming, support and CLI decisions](adr/0001-local-cli.md)
* [Local evidence and profile decisions](adr/0002-local-evidence.md)
* [Controller simulation](docs/controller.md) and [scheduling decisions](adr/0003-controller.md)
* [Repository setup and GitHub settings](docs/setup.md)
* [Issues, commits and pull requests](CONTRIBUTING.md)
* [Releases and back-merges](docs/releasing.md)
* [Security policy](SECURITY.md) and [Code of Conduct](CODE_OF_CONDUCT.md)

## Attribution

Software: [GNU AGPLv3](LICENSE). See [software dependency notices](THIRD-PARTY-NOTICES.md).
The optional Horizon artwork is © KYAU Labs. See the [artwork list](brand/ASSETS.json),
[terms](brand/LICENSE.md), [name and logo guidance](brand/TRADEMARKS.md),
[third-party notices](brand/THIRD-PARTY-NOTICES.md) and [usage notes](brand/README.md).
For brand permissions, contact [git@kyaulabs.com](mailto:git@kyaulabs.com).

* [Commitlint](https://github.com/conventional-changelog/commitlint)
* [git-cliff](https://github.com/orhun/git-cliff)
* [Betterleaks](https://github.com/betterleaks/betterleaks)
