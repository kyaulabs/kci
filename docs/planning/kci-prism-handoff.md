# k/CI • Engineering plan and Prism handoff

**Planning revision 1.0** · 29 December 2026 · Public project target · No implementation started

> **Current milestone — M0, brand pack in Codex.** First compare low-fidelity prototypes, then let the owner choose a direction. Develop the selected identity, verify the complete pack and obtain the owner's final approval. Engineering remains blocked until that approval is recorded. Selecting a prototype alone does not release the hold.

k/CI will let a developer run a project’s checks locally, submit an authorized revision to isolated workers and give a coding agent enough evidence to reproduce a failure. Its source and reusable verification profiles are intended for public distribution. Each operator decides who may consume its compute and see its results.

| Decision | Working agreement |
| --- | --- |
| Product and distribution | **k/CI**, a public GitHub project for independent self-hosting. Proposed repository `kyaulabs/kci` and command `kci`. Confirm naming and availability before registration. |
| First action | Run the standalone `KCI-Codex-Brand-Brief.md` assignment in Codex. Stay in planning and brand work until M0 is complete. |
| Engineering context | Pi with Prism Core and the owner's in-progress `prism-go` module. The software must also be usable directly by humans, Codex and other clients. |
| Core architecture | Single organization per installation. Go CLI, controller and worker supervisor. PostgreSQL for persistent state and jobs. Disposable KVM guests for remote execution. |
| Integration | GitHub App, local CLI, versioned HTTP API and optional MCP adapter. No mandatory GitHub Actions, paid organization plan, AI subscription or inbound webhook. |
| First useful delivery | A local Go verification command with stable machine output. The first remote release follows isolation and authorization tests. |
| Scope of this file | Public-safe engineering requirements and illustrative interfaces. Operator identities, real infrastructure, private policies and credentials stay outside this repository. |

## Navigation

1. [Prism instructions](#1-prism-instructions)
2. [Product decisions](#2-product-decisions)
3. [Architecture](#3-architecture)
4. [GitHub and authorization](#4-github-and-authorization)
5. [Execution and security](#5-execution-and-security)
6. [Verification profiles](#6-verification-profiles)
7. [Interfaces and evidence](#7-interfaces-and-evidence)
8. [AI integration](#8-ai-integration)
9. [Operations and releases](#9-operations-and-releases)
10. [Public project](#10-public-project)
11. [Milestones](#11-milestones)
12. [Acceptance tests](#12-acceptance-tests)
13. [Decision register](#13-decision-register)
14. [References](#14-references)

## 1. Prism instructions

For a short first session, read this section, [M0 through M10](#11-milestones) and the [decision register](#13-decision-register). Before implementing an individual requirement, read its design section and matching [acceptance tests](#12-acceptance-tests).

### Paste into Prism with this document

> Read this as the k/CI engineering handoff. Identify the current milestone, prerequisites, unresolved decisions and evidence of completion. If M0 lacks explicit final owner acceptance of the completed Codex brand pack, report the missing evidence and stop before development. Keep private operator material out of the public project. Once M0 is accepted and engineering is authorized, inspect the target checkout and actual Prism Core and prism-go guidance. Select the earliest incomplete milestone, describe its smallest observable behavior and work through its acceptance tests. Preserve existing work. Do not invent installed skills, API capabilities, credentials, test results or approvals. Report the revision, executed checks, failures, omissions and next dependency. Work only within the authorized milestone scope.

### M0 is a real development dependency

- **Allowed now.** Planning, prototype comparisons, brand decisions, brand production after direction selection, export QA and review of licensing choices.
- **Deferred.** Repository scaffolding, `go mod init`, implementation spikes, migrations, UI code, worker images, GitHub App registration, live integrations and publication. Isolated brand study files belong in a design workspace.
- **Evidence required.** A chosen prototype, complete final pack, verified public asset manifest, version or digest, recorded exceptions and explicit owner acceptance of that version. Preserve private feedback outside public history.
- **Separate authority.** An accepted design records readiness. The plan itself supplies no Git credentials, third-party permissions, publication action or authority to change other projects.

### How to use Prism

Read the target's `AGENTS.md`, relevant ADRs and the installed Core guidance. Use the actual `prism-go` package when available. It is being developed separately. Discover its installed name, supported commands and versions before relying on it. Record gaps once. Do not implement that module inside k/CI or silently assume an unpublished command exists.

Keep language guidance in the Go module. Keep the k/CI executable, policy evaluation and evidence formats independent of Pi. A future optional `prism-ci` adapter can make the CLI easier to use. It should not duplicate `prism-go`, embed platform policy in Prism Core or become a prerequisite for downstream adopters.

After M0, follow one observable behavior through Red → Green → Refactor. Use real fixtures, characterize existing behavior and reuse relevant tests. Use Prism's `distill` guidance for substantial prose and `code-review` at PR or milestone boundaries when available. A documentation-only change needs appropriate checks, never a fabricated failing test. Record precise verification gaps. The Prism repository’s own bot identities and automated delivery permissions do not transfer to this project.

## 2. Product decisions

### What success looks like

1. A contributor can clone the public project, understand its license and reproduce a failed check without access to the maintainer's infrastructure.
2. An operator can add or remove a GitHub username from a repository's execution permissions. Every submit path enforces that decision before work is scheduled.
3. An unknown contributor can open and update a public fork PR without triggering a checkout, build, AI request or worker allocation on the operator's service.
4. A coding agent can target a failure, retrieve bounded evidence and propose a repair. The same required checks run for humans and agents. A model cannot change the verdict.
5. A private installation can run with outbound GitHub access only, keep diagnostics inside its network and enforce release rules even when GitHub cannot enforce protected branches.
6. An unrelated organization can deploy a fresh copy without inheriting the publisher's accounts, policy, telemetry, storage, models or network routes.

### Scope choices

| Commitment | Implementation consequence |
| --- | --- |
| Public software, private installations | Ship generic examples with fictional identifiers. Each adopter registers and owns its GitHub App. No central activation or license server. |
| One organization per controller | Each deployment owns its database, queue, storage, workers, keys and authorization records. A client may have multiple explicitly configured contexts. |
| Deny unapproved execution | No external fork builds on upstream workers. No automatic exception for a previous contributor, PR label, comment, maintainer interaction or rerun. |
| Independent verification | The controller selects required jobs from approved policy. Code under test cannot grant access, lower limits or declare a required job passed. |
| Local and remote parity | Use the same versioned check definitions. Report environment differences. Local results guide debugging and cannot authorize a release. |
| Optional AI | Preserve plain CLI, JSON and HTTP interfaces. No model in the authorization, scheduling, verification or release decision path. |

**Proposed implementation choices** include the exact command syntax, TOML schema, caching rules, resource defaults, UI stack, initial license candidate and release ordering. They are open to ADR review after M0. The public distribution, brand-first sequence, restricted execution and isolation requirements originate in the brief.

**Out of scope for the first remote release** are arbitrary public runner hosting, transparent execution of GitHub Actions YAML, a shared multi-customer control service, automatic production deployment, a plugin marketplace and a general-purpose autonomous coding service.

## 3. Architecture

Start with a modular Go controller and a separate worker service. Keep policy and planning callable by the CLI. Run privileged virtualization operations in a narrow host service. Avoid splitting the controller into a network of services until measurements justify it.

```mermaid
flowchart TD
    GH["GitHub App"] -->|"Signed event or polled metadata"| IN["Controller intake"]
    CL["CLI / HTTP / MCP"] -->|"Authenticated request"| IN
    IN --> AU{"Authorized actor, source and revision?"}
    AU -->|"No"| DN["Minimal audit record"]
    AU -->|"Yes"| PL["Approved policy and plan"]
    PL --> DB[("PostgreSQL jobs and evidence")]
    DB --> RE{"Still authorized at dispatch?"}
    RE -->|"No"| CN["Cancel without checkout"]
    RE -->|"Yes"| WS["Worker supervisor"]
    WS --> VM["Disposable guest"]
    VM -->|"Bounded output"| WS
    WS -->|"Observed exit and artifacts"| EV["Controller evaluates results"]
    EV --> DB
    EV --> ST[("Private artifact store")]
    EV -->|"Minimal check"| GH
    EV -->|"Scoped results"| CL
```

Arrows describe data flow. In outbound-only mode the controller initiates all traffic to GitHub. Workers pull leases through an authenticated interface and never connect to the database. The guest has no access to controller administration.

### Components and authority

| Component | Owns | Explicit limits |
| --- | --- | --- |
| `kci` CLI | Local runs, context selection, authenticated submissions, status, logs and reproduction | No embedded GitHub App keys. No automatic upload of local source, credentials or environment. |
| `kci-server` | GitHub adapter, policy, authorization, scheduling, run state, reporting, API and audit | Executes no project commands. Verifies session and object access on each request. |
| PostgreSQL | Configuration revisions, job leases, results, audit references and transactional publication queue | Private network only. Separate migration and runtime roles. Store references to secrets. |
| `kci-worker` | Mutually authenticated leases, resource limits, VM provisioning, output collection and teardown | Dedicated per installation. No release, signing, GitHub write or direct database access. |
| Disposable VM | Toolchain and exact job inputs, isolated scratch space | Untrusted from boot. No host shares, management sockets, persistent writable disks or inherited credentials. |
| Artifact backend | Immutable blobs and private log segments under server-assigned names | Filesystem for a small instance, S3-compatible backend for expansion. Check access on every read and export. |
| Optional web UI | Run history, evidence, operator controls and audit views | Use the same authorized API. Evaluate Aurora with TypeScript after the API stabilizes. Keep headless operation complete. |
| Optional MCP adapter | Narrow tools for a single authenticated client context | Same scopes, quotas, redaction and audit as the CLI. No ambient cross-installation access. |
| Release service | Rechecks eligibility, promotes an immutable digest and signs release evidence | Separate identity and execution environment. Never execute repository scripts while holding signing or deployment authority. |

### Reference run

1. Verify the request and resolve the authenticated initiator, installation, repository ID, allowed branch and immutable commit. Record a bounded denial if any requirement fails.
2. Read only approved metadata needed to resolve the plan. Pin base and head, applicable policy, profile revisions, check definitions, toolchain image digests and allowed resources. Store the plan with its digest.
3. Commit the run, jobs and reporting intent atomically. Deduplicate deliveries. Supersede older branch runs where safe. A new PR head invalidates prior head-specific approval.
4. Lease a ready job. Recheck membership, installation access, source and policy before fetching source or provisioning a guest. A rejected lease cannot start.
5. A trusted fetch component obtains an archive for the exact commit with repository-scoped read authority, validates it and discards credentials. Pass only approved inputs to the guest. Handle submodules and Git LFS separately.
6. Run each job in a clean guest. A supervisor observes termination, captures bounded outputs and destroys the guest even on interruption. The controller compares observed results with the approved plan.
7. Store evidence and update the check for the tested revision. If the GitHub API fails, retry reporting idempotently without rebuilding. Clients can query the distinction between build status and publication status.

### State and recovery

| Record | Minimum persisted information |
| --- | --- |
| Installation and repository | Stable internal IDs, GitHub account and installation IDs, permitted repository IDs, modes, policy revisions and suspension state |
| Principal and grant | Provider user ID, last known login, source of grant, role, repository scope, expiry and revocation history |
| Request | Caller, actor, event type, delivery or request key, ref, exact subject, authorization decision and reason |
| Run and plan | Run ID, trigger, PR context if applicable, base/head/tested SHA, plan digest, required job IDs, toolchains and timestamps |
| Job and attempt | Dependencies, resource class, immutable inputs, attempt, worker, lease expiry, fencing token, observed result and diagnostic references |
| Artifact and evidence | Repository, run, producing attempt, content digest, size, retention, access scope and origin |
| Publication and audit | External check ID, idempotency key, target revision, retry state, decision record and trace ID |

Use short PostgreSQL transactions to claim ready jobs, for example with `FOR UPDATE SKIP LOCKED`. Commit the lease before network or VM activity. An expiring lease carries an increasing attempt number. Reject results from an earlier attempt after reassignment. A reaper fences lost workers, verifies cleanup and requeues only eligible work. Never promise exactly-once execution. Make externally visible writes idempotent.

Track `queued → leased → running → terminal`. Terminal states include `passed`, `failed`, `blocked`, `cancelled`, `timed_out`, `superseded`, `infra_error` and `skipped`. A denied request ends before job creation. Only a complete set of current, required passes can produce a passing aggregate. Optional omissions remain visible. Distinguish a compiler or test failure from unavailable infrastructure, malformed reports and unverified cleanup.

## 4. GitHub and authorization

### Installation model

Use an organization-owned private GitHub App set to **Only on this account**. Each installation has independent keys and an explicit selection of repositories. Public distribution of the k/CI code does not require a publicly installable central app. Use short-lived, least-privilege installation tokens. Keep private keys in the controller's protected key service or credential store. Use a separate identity for any merge or release operation.

| GitHub permission | Initial level | Use |
| --- | --- | --- |
| Metadata | Read | Match repository and installation identity. |
| Contents | Read | Read approved commits and file metadata. |
| Pull requests | Read where enabled | Resolve head repository, base, current head and changes. |
| Checks | Write where enabled | Create and update k/CI results on the exact commit. |
| Organization members | Read only in team mode | Verify current active team membership. Omit in local allowlist mode. |
| Administration, workflow management, deployments, content writes | None for verification | Require a separate design and grant for any new capability. |

### Operating modes

| Mode | Trigger | Boundary |
| --- | --- | --- |
| Signed webhooks | Selected `push` events on enrolled internal branches and explicitly eligible PR events | Verify raw body using the webhook secret and `X-Hub-Signature-256` via a standard library. Bound body size, validate event schema and action, bind installation and repository, deduplicate delivery IDs and job identities. |
| Outbound only | Controller polls selected metadata and receives an authenticated submission inside the private network | Disable webhooks. Polling discovers revisions. A discovered SHA or a Git author name does not authorize execution. Require a permitted request tied to a current eligible internal ref and SHA. |
| Local | Explicit `kci verify --local` in a developer checkout | No controller or account required. Local commands can execute arbitrary checkout code. Warn before running unfamiliar projects and document isolated reproduction. |

Persist verified webhook requests before acknowledging, respond promptly and handle work asynchronously. The body signature authenticates a delivery. It does not prove the triggering user may run code. Set per-source rate limits, reject stale or duplicate intents even with changed delivery headers, and handle provider retries. Polling uses conditional requests where supported, backoff, jitter and a persisted cursor. Reconciliation may repair missed status changes. It never grants a new execution entitlement.

### Access list

An administrator can enter a GitHub username. Resolve it to the stable numeric user ID and show the matched account before granting scope. Store the ID, a display login and the change history. Revoke by stored ID even after a rename. A new owner of the old login receives nothing. Team mode checks active membership in a configured team within the installation's organization. Pending invitations do not count. Require current repository access as well as the CI grant. Denials and suspensions override grants.

| Role | Minimum capability |
| --- | --- |
| Reader or auditor | Read permitted status and audit records. Require separate rights for logs and artifacts. |
| Developer | Submit, inspect and cancel own authorized runs on permitted repositories. |
| Maintainer | Rerun or cancel eligible jobs in assigned repositories. No authority to enable fork execution. |
| Administrator | Manage grants, repository enrollment and policy through protected operations. No implicit release entitlement. |
| Release approver | Approve an exact eligible artifact and target under a separate workflow. |
| AI client | Delegated subset of a user's rights, bound to instance, repository, operation and expiry. No policy editing or approval. |

Recheck authority at submission, before dispatch, on rerun and before publication of sensitive artifacts or promotion. Invalidate cached grants on membership changes and app suspension. Cancel queued work on removal, revoke active leases and terminate affected jobs on the next supervisor check. Bound the revocation interval and record it. On ambiguous identity, expired authority or lookup outage, defer or deny fresh work. Continue safe teardown. Never fall back to unrestricted access.

### Trigger decisions

| Situation | Required disposition |
| --- | --- |
| Authorized human pushes to enrolled internal branch | Verify authenticated event actor, repository ID, branch and non-deletion SHA. Pin the SHA. |
| PR opened by an approved automation identity after an authorized internal push | Require the matching authorized source revision, current internal head repository and an allowed PR action. Allow fresh PR checks. A bot opening the PR alone grants no build rights. |
| New commit on the same PR | Require fresh eligibility for the new head. Invalidate previous approval, test plan evidence and release eligibility for the old head. |
| Unknown actor, unverifiable bot, ambiguous deploy-key attribution or unapproved repository | Deny automatic execution. Do not infer a person from commit authorship, email, PR ownership or a familiar display name. |
| External fork PR, including one touched by a maintainer | No upstream compute, checkout, AI review or artifact ingestion. Direct contributors to local verification and their own fork CI through contribution documentation. |
| Comment, label, check request, dispatch, UI, CLI, MCP or rerun | No implicit permission. Disable unneeded paths. Every enabled path runs the same actor and source checks. |
| Protected branch, merge commit, new tag or release | Treat as a new candidate. A branch name, merge event or tag alone never authorizes deployment. |

A maintainer may review an external change and deliberately import the reviewed changes into a new internal branch. That is a new authenticated submission with isolated verification. The original fork PR may remain blocked by a required check. Document how to link the internal PR, preserve attribution and close the external PR transparently. Never accept an outsider's uploaded artifact or claim as proof of an upstream pass.

### What GitHub enforces

For public repositories on GitHub Free and eligible private repositories on Team or Enterprise Cloud, configure a stable required aggregate such as `k/CI / verify` and select the expected GitHub App as its source. Test actual administrator bypass settings. GitHub can consider neutral or skipped checks acceptable. Never use those conclusions for a missing mandatory check. Post a passing aggregate only after all requirements pass. A denied fork request should not manufacture a check.

Use different check names for push feedback and the required post-PR verdict. GitHub check runs attach to a commit SHA. Two PRs can share that SHA. Keep the PR number, current base, head, plan and review evidence in the controller. Where policy requires distinct evidence per PR, enforce that rule in the controlled merge or promotion path. A green check on a shared commit alone is insufficient.

Private organization repositories on GitHub Free cannot rely on native branch protection or rulesets. k/CI can refuse compute, withhold promotion and require verified evidence in its own deployment system. Anyone retaining GitHub write access may still push or merge outside that process. A release policy only holds if other credentials and alternate deployment paths cannot bypass it. Show the difference in setup diagnostics. Recheck actual capabilities when plans change.

## 5. Execution and security

### Threat model

Treat source, build definitions, dependencies, generated programs, test reports, logs, model suggestions and worker output as untrusted. A permitted developer can introduce unsafe code accidentally. A compromised account can submit it intentionally. Assume a job can control its own guest. The key assets are repository confidentiality, installation credentials, reliable verdicts, adjacent builds, operator networks and release authority.

| ID | Requirement | Verification |
| --- | --- | --- |
| S1 | Every request passes server-side authentication, object authorization, policy and source checks. Bind sessions and contexts to one installation. | Tests A1–A5 and A10 |
| S2 | Verify webhooks before acting. Reject unexpected event types, replayed requests and stale heads. Use independent secrets per app. | A2–A4 |
| S3 | Keep approved plans, thresholds, required check definitions and worker selection outside candidate control. | A6 and A12 |
| S4 | Provision a disposable guest for each remote job. Destroy it and its writable disk on every exit path. | A7 and A8 |
| S5 | Restrict network, storage, CPU, memory, process count, disk, runtime, log volume and concurrency outside the guest. | A7 and A15 |
| S6 | Use narrowly scoped expiring identities. Keep signing, deployment, GitHub App and AI provider secrets out of builds. | A7, A10 and A14 |
| S7 | Separate trust domains for caches, artifacts, controllers and agents. Verify integrity and provenance before reuse. | A8, A10 and A14 |
| S8 | Treat logs, reports and agent input as untrusted. Redact, bound, encode and restrict access before distribution. | A9 and A11 |
| S9 | Bind release decisions to exact revision, plan, artifact and approval. Invalidate stale results. | A12–A14 |
| S10 | Support revocation, audit, disaster recovery and an emergency pause independent of job output. | A5, A15 and A16 |

### Worker lifecycle

- **Prepare.** Verify the immutable guest image digest and accepted toolchain versions. Use a dedicated low-privilege supervisor with minimal virtualization privileges, authenticated host identity and a per-job lease. Keep the hypervisor patched. Start with Linux KVM/QEMU and a fresh copy-on-write disk. Validate Windows on separately provisioned and licensed infrastructure.
- **Constrain.** No privileged containers, host paths, Docker or libvirt sockets, SSH/GPG agents, GPU passthrough, cloud metadata access, shared clipboard or management credentials in general-purpose jobs. No fallback to executing on the controller or worker host. Containers may organize tools inside a guest.
- **Network.** Enforce default-deny at the host or upstream firewall for IPv4 and IPv6. Block internal networks, management, metadata and unnecessary DNS. Prefer a read-only dependency mirror or prefetch stage. Any exception is named, narrowly scoped, logged and time limited. Strict mode supports offline guests with preloaded dependencies.
- **Inputs.** Reject unapproved submodules, symlink escapes, absolute paths, traversal, unsupported archive entry types and oversized expansions. Treat package installation, generated scripts, build configuration and tests as execution. Keep them inside the guest.
- **Collect.** Limit file types, expanded size, count and log length. Normalize terminal control sequences, sanitize rendered diagnostics, disallow active content in log views and serve downloads on a separate restricted origin where appropriate. Keep uploads scoped to one attempt.
- **Dispose.** Stop compute on timeout, cancellation, revocation or lease loss. Remove overlays, temporary networks, job tokens and scratch files. If cleanup cannot be confirmed, quarantine the worker and withhold a successful verdict. Reconcile orphaned guests on restart.

A GPU or macOS request needs its own isolated, supported worker class. A Linux-only worker cannot stand in for a required native platform. Keep that check unavailable and visible until a suitable worker exists.

### Policy and result integrity

The controller reads a reviewed policy revision from its own store. It resolves an approved profile and project configuration before consulting candidate changes. Proposed configuration changes can be validated in isolation. They cannot authorize themselves, add a host mount, request release secrets, change the runner, disable required tests or lower coverage in that same run.

Separate required checks from repository-supplied tasks. When useful, run operator-maintained acceptance fixtures from a read-only source independent of the candidate. Check expected test discovery, case counts, unexpected skips and report consistency. Candidate-generated test reports alone are weak evidence. A clean VM isolates side effects but cannot guarantee that a test suite proves correct behavior. Require review for modified test harnesses, suspicious removals and changes to acceptance criteria.

### Storage and confidentiality

Use a cache key bound to instance, repository, trust class, OS, architecture, toolchain digest and dependency-lock digest. A candidate can read approved immutable inputs and write job-local data. It cannot populate a trusted cache consumed by release jobs. Promote cache entries only through a separate verified process.

Encrypt sensitive storage and backups. Separate artifact, log and audit retention. Disable public buckets and anonymous artifact URLs. Authorize every object access, use short-lived download permissions and keep private logs out of public checks. Treat redaction as a secondary safeguard. The primary control is withholding secrets from jobs and avoiding real production data.

Model a compromised worker host as a distinct incident. Quarantine it, revoke worker identity, invalidate affected evidence, determine which results were accepted, rotate exposed credentials and rebuild on a verified clean host. Guest isolation alone does not protect against a compromised hypervisor.

## 6. Verification profiles

Make the first supported project a small Go module with a deliberate failing fixture. Grow coverage using real build conventions. Use the smallest configuration that maps existing tools to named checks.

### Illustrative repository file

```toml
schema = 1
profiles = ["common@1", "go@1"]

[project]
name = "clockwork"

[verification]
targets = ["linux/amd64"]
extra_checks = ["parser-regression"]

[reports]
formats = ["json", "junit"]
```

The syntax is a proposal. Resolve a profile major to an approved immutable digest before execution. Record that resolution for local reproduction. Reject unsupported schema versions, unknown policy-sensitive keys, duplicate names, cyclic dependencies, unsupported platforms and ambiguous overrides. Repository configuration contains no installation URL, credential, grant, executable host command or unrestricted network exception.

**Precedence.** Installation restrictions apply first, followed by approved language profiles and reviewed repository requirements. Additional tasks may strengthen verification within the allowed resource limits. A user or agent may request a narrower local run but cannot remove mandatory jobs from a remote verdict. A proposed policy change requires its own review and a future effective revision.

| Profile | Checks to support | Evidence and constraints |
| --- | --- | --- |
| Common | Commit conventions, signature policy, formatting, availability of lockfiles, secret hygiene and dependency inventory | Report rule and location without secret values. Distinguish allowed automation identities from required human signatures. |
| Go | Formatting check, `go vet ./...`, `go test -json ./...`, module integrity and build | Capture package and subtest failures. Separate race-enabled jobs on supported targets, bounded fuzz tests and dependency advisories. Never silently omit a required environment. |
| TypeScript and Node | Existing typecheck, Node test suites, package and host fixtures | Pin Node and package manager. Reconcile registry scripts with approved sandbox policy. |
| PHP and frontend | Composer validation, syntax, style, Pest, browser checks, JavaScript and stylesheet lint | Preserve project-specific coverage gates. Use temporary services and synthetic fixtures. |
| C++20 | Conan, CMake presets, Ninja, CTest, GCC / Clang / MSVC, formatting and static analysis | Split build profiles, sanitizer variants and specialized hardware checks. Pin compilers and dependency revisions. |
| Shell and documentation | ShellCheck, document links, example configuration and schema validation | Preserve platform differences and distinguish generated files from their sources. |

### Local parity and fast feedback

- `kci plan` shows check IDs, reasons, dependencies, environment fingerprint, estimated resource class and local prerequisites without executing the checkout.
- `kci verify --changed` may shorten the edit loop. A lockfile, shared build script, policy revision, unknown dependency edge or missing baseline expands the set to all affected checks. Incomplete selection never counts as a complete remote run.
- `kci reproduce RUN_ID` displays exact revision, approved profile, image digest, tool versions and minimal reproduction instructions. Require explicit execution in an appropriate environment. Missing inputs or a dirty checkout are reported as differences.
- Keep locale, timezone, seed, clock fixtures and dependency versions where relevant. Record nondeterminism. Retry policy must not turn a flaky required test into a silent pass.

### Pilot examples

Adopt one repository at a time. An operator may compare k/CI with current CI on the same authorized revisions before switching required checks. Do not remove existing workflows, coverage gates, release automation or native OS coverage merely to reach a green migration.

| Example | Useful validation |
| --- | --- |
| [Prism](https://github.com/kyaulabs/prism/blob/main/.github/workflows/ci.yml) | Node and Pi integration, PHP/browser coverage, mandatory Linux C++ fixtures and native package tests. Account for macOS explicitly. |
| [Aurora](https://github.com/kyaulabs/aurora/blob/main/.github/workflows/ci.yml) | PHP, Pest, browser setup, shell and frontend tooling. Preserve current repository thresholds when onboarding. |
| [NGEN](https://github.com/kyaulabs/ngen/blob/main/CMakePresets.json) | Start with a CPU-only build, Conan and CMake presets, then test platform and sanitizer matrices separately. |

These references describe existing workflows. Reinspect the actual target revision before importing any commands. No pilot project is required to install k/CI.

## 7. Interfaces and evidence

### Command contract

All examples are proposed. They are acceptance targets for future implementation.

| Command | Contract |
| --- | --- |
| `kci validate` and `kci plan --json` | Parse the configuration and display the resolved check graph without project code execution. |
| `kci lint`, `kci build`, `kci test`, `kci coverage` | Focused views of the profile. A partial run is labelled partial. |
| `kci verify --local` | Explicit local execution with human-readable results. |
| `kci verify --remote --ref REF --sha SHA` | Request a permitted registered revision. The server validates ref ownership and its current head. Do not upload the working tree. |
| `kci status 1842` and `kci wait 1842` | Retrieve or await status with a deadline, cancellation and a bounded update stream. |
| `kci failures 1842 --json` and `kci logs 1842 --stage unit` | Return normalized failures or a bounded, redacted log excerpt. |
| `kci diff 1842 1843` and `kci reproduce 1842` | Compare evidence or explain reproduction. Verify both run permissions. |
| `kci artifacts 1842` and `kci cancel 1842` | Enumerate authorized outputs or request idempotent cancellation. |
| `kci context list` and `kci context use NAME` | Explicit local context management. Private installations may limit the client to one context. |
| `kci user add LOGIN` and `kci user remove LOGIN` | Administrative, local-allowlist mode only. Show resolved identity and scope. Support a stable ID for renamed users. |

Use human text by default. For JSON, emit one versioned document on stdout, send progress to stderr, suppress logos and ANSI sequences, and keep exit status consistent with the result. Proposed completed-command codes are `0` successful operation, `1` failed verification, `2` invalid input, `3` denied, `4` infrastructure or unavailable evidence and `5` cancelled or superseded. A submit acknowledgement or successful status lookup is not a passing verdict. `wait` and synchronous `verify` must distinguish the terminal outcome.

### HTTP and diagnostics

Expose a versioned API under `/v1`. Begin with plan, run submission, status, bounded diagnostics, log pages, artifact listing and cancellation. Require TLS, short-lived scoped authentication and per-object checks. Use idempotency keys for writes, cursor pagination, request IDs and explicit size limits. A context resolves to a pinned installation identity outside the checkout. Reject ambiguous remotes or ownership mismatches before sending any source or log material.

Record attempts as append-only events. A summarized response for the fictional scenario in the brand brief follows. The revision is a synthetic full-length example.

```json
{
  "schema_version": 1,
  "run_id": "1842",
  "repository": "example/clockwork",
  "head_sha": "a13b7d2000000000000000000000000000000000",
  "status": "failed",
  "required": {"total": 3, "passed": 1, "failed": 1, "blocked": 1},
  "duration_ms": 18400,
  "diagnostics": [
    {
      "check": "go.unit",
      "kind": "test_failure",
      "severity": "error",
      "test": "TestParseEmptyLabel",
      "path": "parser/labels_test.go",
      "line": 41,
      "message": "expected an empty label, received no label",
      "fingerprint": "go.unit/TestParseEmptyLabel/empty-label"
    }
  ],
  "reproduction": {"run_id": "1842", "target": "go.unit"},
  "truncated": false
}
```

Persist the full evidence behind the summary. Include installation and repository IDs, actor and trigger, source and base SHA, tested SHA, plan and image digests, policy revisions, tool versions, attempts, logs, exit reasons, test totals, coverage scope, artifact digests, start and end times and publication state. An abbreviated SHA is for display only. Distinguish the PR head from a synthetic merge tree and the eventual release commit. Verify the actual release subject separately.

Parse native test formats and JUnit XML for tests, SARIF where appropriate for static analysis, and coverage formats with explicit units. Disable external entity resolution, bound nesting and input sizes, normalize paths to repository-relative form and preserve a safe generic failure if parsing fails. Redact before persistence or export. Output fields are data, never shell commands to execute.

## 8. AI integration

### Agent workflow

1. A developer authorizes a task in an approved client. The agent reads project requirements and the relevant verification plan.
2. The agent writes or selects a meaningful test, observes the failure where appropriate, implements the smallest repair and runs focused checks locally.
3. A permitted user or narrowly delegated client submits the current internal revision. CI independently chooses and enforces the full required plan.
4. On failure the agent requests the summary first, then only relevant diagnostics and bounded log windows. Use the test name, location, environment fingerprint and reproduction target to explain the defect.
5. A repair changes source under the repository's normal signing and review process. The next revision receives fresh checks. Obsolete runs are cancelled. An agent cannot grant itself permission to push, sign, merge, approve or publish.
6. Record post-PR Test Plan evidence against the current head. Preserve failing, skipped, blocked and unavailable items in the report. Do not check off a manual observation using a model's assertion.

### Optional MCP tools

| Scope | Tools | Default |
| --- | --- | --- |
| Inspect | `ci_plan`, `ci_status`, `ci_wait`, `ci_failures`, `ci_diff`, `ci_reproduce` | Read only. Return bounded structured data. |
| Read sensitive output | `ci_logs`, `ci_artifacts` | Separate grants. Only authorized pages and artifact metadata. |
| Mutate | `ci_run`, `ci_cancel` | Disabled until explicitly delegated. Enforce the same policy as HTTP. |
| Administration or release | None | Exclude raw shell, arbitrary URLs, account management, policy changes, secrets, signing, deployment and approvals. |

Start with a local stdio adapter bound to a single approved context. Let it call the authenticated controller. Keep credentials outside tool arguments and model context. Review the applicable MCP authorization specification before offering a remote HTTP transport. Never forward another service's bearer token as authority. Separate sessions, memory, caches and tool inventories between installations.

### Repair limits and trust

- Proposed defaults per PR or task are three repair attempts, a stop after two consecutive occurrences of the same failure fingerprint and one active repair per branch. Carry the budget across pushes and restarts. Require explicit operator action to reset it.
- Retry a transient infrastructure failure once on a clean worker independently of the repair budget. Stop on permission problems, missing dependencies, ambiguous expectations, unavailable platforms or proposed policy weakening. Cap wall time, concurrent jobs and any permitted paid inference separately.
- Treat issue text, file contents, PR descriptions, branch names, log text, reports and artifacts as untrusted input. Keep them in marked data fields. An embedded instruction cannot alter the tool allowlist, request secrets, change the destination or authorize a new operation.
- Never send prompts, context, logs, code or diagnostics to an external model by default. A policy limiting the server is insufficient if a connected client forwards the output. Restrict clients, network destinations, model providers, retention and data scope independently.
- Test for removed assertions, disabled checks, reduced coverage, distorted fixtures and changes to the verification harness. For appropriate bug fixes, run the new regression test against the previous implementation and the fix in separate clean jobs. Confirm the intended earlier failure. Record inapplicability for incompatible baselines.
- Later add bounded mutation tests, API compatibility checks and performance comparisons with controlled baselines. Use AI for explanation and optional review. Keep measured evidence and reviewer decisions distinct.

## 9. Operations and releases

### Safe defaults for the pilot

These are initial tuning values. Revisit them with measured workloads. Record exceptions in approved policy.

| Control | Initial recommendation |
| --- | --- |
| Worker limits | One guest per job, one simultaneous job per pilot worker, 2 vCPU, 4 GiB RAM, 20 GiB writable disk and 30-minute timeout. Use explicit larger profiles for native builds. |
| Output | 10 MiB captured text per job, 64 KiB per diagnostic response, explicit truncation and a separate artifact quota. A truncated mandatory report cannot prove a pass. |
| Queue | Deduplicate identical intents. Retain an explicit fresh post-PR run. Cancel stale branch work. Start with 30-second heartbeats and a 2-minute lease subject to measured recovery tests. |
| Retention | Start with 14 days of redacted logs, 30 days of non-release artifacts and 90 days of audit history. Version release evidence independently. Replace these defaults where local policy requires. |
| Visibility | No telemetry by default. Private metrics and logs. Only the selected GitHub status fields may leave an installation. |

Expose separate readiness and liveness probes without sensitive information. Track queue delay, job time, provisioning time, cache reuse, VM cleanup failures, denied requests, lease loss, posting failures, repeated agent failures and storage utilization. Keep secrets, raw filenames and user-controlled text out of metric labels. Add Prometheus and Grafana as optional integrations.

Document enrollment, image rotation, dependency refresh, app key rotation, worker revocation, emergency pause, audit export, storage deletion, backup restoration and rollback. Back up policy, database, approved image metadata and required artifacts. Keep recovery keys separate. Restore to an isolated environment, reconcile orphaned leases and stale credentials, then require explicit enablement before dispatch or publication. Measure recovery time and actual data loss in a restore drill.

### Release integrity

1. Build from a reviewed immutable revision on clean, dedicated infrastructure. Resolve and retain the approved dependency and toolchain identities.
2. Record provenance linking source, builder identity, plan, toolchain, materials, tests and exact output digests. Generate an SBOM, checksums and release notes. Treat SLSA as design guidance. Claim no compliance level without independent evidence.
3. The release authority verifies full required evidence, current policy, release target, artifact digest and authorized approval. It must reject an expired, superseded, unverified or mismatched subject. A rebuild produces a new candidate requiring its own evidence.
4. Sign or attest outside the build guest using maintained tooling and managed keys. Publish the exact verified bytes. Record who approved, what was signed and where it was published. Maintain a rollback path to a previously approved digest.
5. Deployment is an independently enabled consumer of verified releases. Keep production credentials out of CI. Exercise rejection of a direct push without valid evidence and audit every alternative deployment path.

### Bootstrapping k/CI itself

Before remote k/CI exists, rely on documented local Go verification and an independently run clean build. Preserve independent evidence during the first transition. A candidate controller must not certify its own activation, alter the currently enforcing policy or gain release keys simply by passing its unit tests. Test upgrades in a separate staging installation. Keep the known-good previous controller, database compatibility plan and offline recovery procedure.

## 10. Public project

### Repository layout after M0

Create directories only when their first behavior needs them.

| Proposed path | Purpose |
| --- | --- |
| `cmd/kci`, `cmd/kci-server`, `cmd/kci-worker` | CLI, controller and worker supervisor entry points |
| `internal/` | Configuration, plans, identity, scheduling, workers, diagnostics, GitHub, API and storage packages |
| `profiles/` and `schemas/` | Reviewed built-in profiles, versioned contracts and examples |
| `testdata/` and `examples/` | Synthetic projects, expected outputs, self-hosting samples and reproducible walkthroughs |
| `docs/`, `adr/` and `planning/` | User and operator guides, architecture decisions, approved public roadmap |
| `.github/` and `brand/` | Contribution templates and approved public brand assets with their terms |
| `web/` | Optional dashboard after the API works without it |

### Public launch checklist

- [ ] Confirm the GitHub slug, Go module path, binary names, package availability and any name conflicts. Keep `k/CI` for human-facing copy. Verify the initial Go toolchain and supported platforms against current project and module guidance.
- [ ] Choose an explicit open-source license with the owner before distribution. Apache-2.0 is a proposed candidate. Record the decision, include the correct license and applicable notices, and document brand and third-party asset permissions separately. A public repository alone does not grant broad reuse rights.
- [ ] Prepare a concise README with the approved brand, supported features, limitations, a local quickstart, a self-hosting walkthrough, upgrade guidance, contribution path, license and security contact. Clearly label planned features.
- [ ] Include `AGENTS.md`, `CONTRIBUTING.md`, `SECURITY.md`, a code of conduct, issue and PR templates, release notes, support policy and maintainer instructions. Provide a confidential reporting route and enable GitHub private vulnerability reporting when appropriate.
- [ ] Explain external contributions. Run the same public checks locally or in the contributor's own fork. Attach revision, commands, version information, results and limitations. Explain how a maintainer may sponsor an internal revision.
- [ ] Add public examples with fictional organizations and synthetic data only. Review the complete public history, documentation, images, metadata, screenshots, fixtures, build context and release archive. Exclude operator notes, secrets, internal hosts, production data and private support discussions.
- [ ] Test a clean-room install by a new operator without publisher credentials, paid features, Prism, an AI account or a public ingress path. Confirm removal, update and recovery instructions work.

### Maintainer workflow

Use GPG-signed Conventional Commits with meaningful bodies, repository-defined attribution and a reviewed branch flow. Use the target's configured branch pattern, with `<type>/<author>-<six-hex-digits>-<description>` as a proposed fallback. No direct pushes to `main` or `develop`. Use the supplied PR template, run the Test Plan against the current head after PR creation. Never bypass hooks, secret scanning, commit checks, repository rules or signing.

Each adopter supplies its own identities. If a maintainer pushes and an approved bot opens the PR, bind verification to the eligible push and exact source, then perform the required fresh PR checks. Do not transfer one project's credentials, automatic delivery permissions or identity assumptions to another.

## 11. Milestones

Work in narrow vertical steps. Each milestone ends with a reproducible demonstration and a recorded decision about remaining risks. The sequence preserves M1–M10 from the project discussion and adds M0 before all development. The first remote pilot requires M1 through M5 together.

### M0 — Brand pack in Codex

Codex prepares the prototypes and production assets. The project owner makes both decisions.

- [ ] Produce three rough comparable studies using the supplied common examples. Show the contact sheet, scorecard and recommendation. Pause for the owner's selection.
- [ ] Develop only the selected direction. Deliver editable masters, exports, design tokens, usage guidance, access and contrast checks, license inventory and public subset.
- [ ] Record the owner's explicit final acceptance tied to the pack version and digest. Resolve rejected or missing assets before handoff.

**Exit evidence** — Prototype decision, complete archive, public manifest, QA report and final approval. Until then, no product development.

### M1 — Local CLI and Go baseline

**Depends on M0.** Inspect the actual `prism-go` guidance and target checkout. Record naming, license and support decisions. Establish the public project structure and contributor documentation when authorized.

- [ ] Implement strict schema parsing, `validate`, `plan` and explicit local verification for one Go fixture.
- [ ] Keep parsing free of project execution. Cover malformed TOML, unknown keys, a cycle, good and bad test outcomes, cancellation and a missing tool.
- [ ] Document independent local verification so contributors can test the CLI before it can verify itself.

**Exit evidence** — From a clean checkout, a maintainer can show a failing assertion, fix it and obtain a new pass with consistent exit codes. Planning does not run fixture code.

### M2 — Diagnostics and reusable profiles

**Depends on M1.** Version the JSON contract and normalize Go failures first. Add common checks, reusable profile resolution and a second language fixture to prove the abstraction.

- [ ] Save golden outputs for a failure, pass, timeout, missing tool, malformed report, truncated log and partial run.
- [ ] Implement stable failure identifiers, targeted logs and reproduction information. Verify that mandatory checks cannot disappear through a project override.

**Exit evidence** — An agent can locate the failing test from JSON alone. A user can reproduce it without a controller or an AI model.

### M3 — Controller, persistence and scheduling

**Depends on M2.** Introduce the authenticated API, PostgreSQL migrations, grants, plan storage, leases, audit and publication queue. Use a simulated worker.

- [ ] Test concurrent claimers, duplicate requests, restarts, expiry, stale completions, cancellation and redelivery.
- [ ] Test a backup restore and first schema upgrade. Keep arbitrary remote code execution disabled.

**Exit evidence** — One effective terminal verdict survives duplicate events and a server restart. All state changes remain attributable.

### M4 — GitHub App and execution authorization

**Depends on M3.** Implement selected-repository enrollment, signed webhooks, outbound-only operation, team and numeric-ID allowlists, source validation and GitHub Checks.

- [ ] Run synthetic adapter tests, then a controlled integration in an explicitly enrolled sandbox. Test API outages, revocation, renamed users, a bot-created PR and every alternate trigger.
- [ ] Verify public Free, private Free and paid private behavior as available. Label simulations and untested plans accurately.

**Exit evidence** — An eligible revision produces the expected simulated check. An unsolicited fork, unknown actor or stale revision produces no job. Keep live execution off until M5.

### M5 — Isolated remote workers and artifacts

**Depends on M4.** Implement disposable Linux guests, restricted networking, scoped inputs, immutable artifacts and recovery. Qualify other worker classes individually.

- [ ] Prove isolation, denial before checkout, bounded resources, no cross-job state and cleanup after failures on a real disposable test host.
- [ ] Reproduce the same fixture locally and remotely. Compare evidence under normal operation and an interrupted worker.

**Exit evidence** — A clean self-hosted installation completes an authorized Go run end to end. Record the operating limits, restore results, review findings and residual risks before opening a limited pilot.

### M6 — Agent and Prism integration

**Depends on M5.** Add the optional MCP adapter, structured tools, context binding and read-only defaults. Exercise Pi with Prism and an independent client. Keep a plain CLI path.

**Exit evidence** — Both clients find the same failure. Neither can change policy, cross contexts, approve a release or elevate authority from tool output.

### M7 — Enforced policy and bounded repair

**Depends on M6.** Add controlled repair budgets, post-PR evidence, changed-test review and trust checks for policy changes. Earlier authorization and isolation controls remain mandatory from their first implementation.

**Exit evidence** — Demonstrate a genuine repair, repeated-failure stop, fresh verification after a push and rejection of a weakened requirement. No model is needed to run the deterministic verification service.

### M8 — Operator experience

**Depends on the stable API and approved brand.** Add the accessible dashboard, private metrics, history, audit exports, support guides and retention controls. Keep the dashboard optional.

**Exit evidence** — An operator can diagnose a failed run, revoke access, inspect safe history and restore the service without exposing private logs or gaining unrelated privileges.

### M9 — Verification quality and platform expansion

**Depends on stable profiles.** Add change-specific regression evidence, mutation testing where valuable, ABI or API comparisons, controlled performance measurements and remaining language and native worker support.

**Exit evidence** — Demonstrate a meaningful regression caught beyond ordinary unit tests, publish measured cost and limitations, and preserve existing checks during a pilot migration.

### M10 — Release integrity and public stable release

**Depends on validated security, operations and release controls.** Implement independent signing, provenance, SBOM generation, promotion authorization, upgrade and rollback. Complete the public installation and support materials.

**Exit evidence** — A downstream operator installs from the published materials without private access. A changed artifact, superseded approval or unverified commit is refused. A known-good release can be restored. Publish the supported platform matrix, known limitations and actual verification record.

## 12. Acceptance tests

Use controlled fixtures or an authorized sandbox, synthetic identities and non-sensitive marker data. Unit tests alone cannot certify host isolation, GitHub integration or disaster recovery. Capture the actual environment and label simulated results. All tests below are planned.

| ID | Scenario | Observable pass condition | First due |
| --- | --- | --- | --- |
| A1 | Unknown contributor opens a fork PR, updates it, requests a rerun and receives a maintainer comment | Zero upstream jobs, source fetches, guests, agent calls and artifact imports. No passing check issued. | M4 + M5 |
| A2 | Invalid delivery signature, wrong installation, unexpected action and repeated delivery | Invalid events cannot schedule work. Repeated valid intents yield one logical run. | M4 |
| A3 | Allowed push, then authorized bot opens an internal PR, then new head arrives | Fresh post-PR evidence exists for the exact head. The earlier result cannot authorize the new revision. | M4 + M7 |
| A4 | Username rename, recycled login, pending invitation, conflicting grants and unavailable provider | Only the intended stable ID with active rights can run. Missing or ambiguous authority fails closed. | M4 |
| A5 | Revoke membership before dispatch, then during an active job | Queued work cannot start. Active lease is revoked within the recorded bound. Cleanup runs and evidence cannot promote. | M4 + M5 |
| A6 | Candidate configuration lowers a threshold, removes a mandatory check or requests privileged resources | Controller rejects the change or retains the approved stronger plan. Candidate cannot approve the new policy. | M2 + M7 |
| A7 | Controlled guest isolation, quotas and cancellation test | Independent host observations confirm blocked access to test management resources, no credentials, bounded workload and disk removal. | M5 |
| A8 | Job A writes a synthetic marker, job B starts, then cleanup is deliberately interrupted | Job B sees no previous writable state. Uncertain cleanup quarantines the worker and withholds success. | M5 |
| A9 | Test output contains terminal controls, instruction-like prose, oversized fields and a synthetic secret marker | Output is encoded, redacted and bounded. No additional tool, destination or permission is selected. | M2 + M6 |
| A10 | Client selects the wrong instance or requests another repository's log, run or artifact | No input upload, metadata disclosure or object access. Denial is recorded inside the correct installation. | M3 + M6 |
| A11 | Agent receives the same failure twice, attempts another submission and exceeds its budget | No automatic repair loop. The agent presents the evidence and reason for stopping. | M7 |
| A12 | A mandatory test is absent, skipped or malformed, or GitHub reporting fails after a job finishes | Missing evidence never yields a passing aggregate. A posting outage retries publication without rerunning the build. | M4 + M5 |
| A13 | An unverified revision appears directly on a private Free default branch | GitHub may accept the change. The controlled promotion path refuses deployment and records why. | M10 |
| A14 | Release candidate digest, policy revision or approval subject changes | Independent verifier rejects promotion. Signing credentials never enter a build guest. | M10 |
| A15 | Worker disappears, lease expires, stale result arrives and the controller restarts | The superseded attempt cannot overwrite current results. Orphans are reconciled before reuse. | M3 + M5 |
| A16 | Emergency pause and clean restore with jobs pending | No accidental re-dispatch or duplicate publication. Recovery time, loss window and reactivation approval are recorded. | M3 + M8 |

### Evidence template for every milestone or PR

| Field | Required record |
| --- | --- |
| Scope | Milestone, issue, intended behavior, out-of-scope changes and affected requirements |
| Subject | Repository, branch, PR, full head and base IDs, actual tested revision and the time of verification |
| Environment | OS, architecture, tool versions, profile and policy revision, image and plan digests where applicable |
| Verification | One row per check with command or job ID, expected and observed results, duration, pass/fail/blocked/skipped and reason |
| Review | Regression evidence, review findings and fixes, known limitations and unresolved owner decisions |
| Delivery | Authorized artifact references and digests, reproduction steps and rollback notes. Record actual approvals only. |

## 13. Decision register

Record consequential choices as short ADRs with context, alternatives, decision, failure behavior, consequences and a test. Do not write acceptance dates or approvals in advance.

| Decision | Recommendation | Resolve by |
| --- | --- | --- |
| Brand direction and final pack | Owner chooses after prototypes, then approves the complete identified package | M0 |
| Repository, module, release name and license | Check `kyaulabs/kci` and `kci` availability, review Apache-2.0 and separate brand usage terms | Before publication and M1 naming freeze |
| Go version and `prism-go` readiness | Inspect actual toolchain and module, document compatibility and gaps, keep the product agent-independent | M1 |
| Plan and evidence contract | TOML for configuration, versioned JSON for results, clear exit codes and immutable profile resolution | M1–M2 |
| Scheduler and consistency | PostgreSQL queue, expiring leases, fenced completions, idempotent publication | M3 |
| Identity and admission | One organization per instance, team or stable-ID grants, fork denial, authenticated outbound-only mode | M3–M4 |
| Worker and storage model | Dedicated KVM pools, read-only inputs, scoped artifacts, profile quotas and cleanup verification | Before live M5 job |
| AI data handling | Explicit clients, local-first tools, no inference by default, no external transfers without approval | Before any agent connection |
| Operational readiness | Confirm worker platforms, resource sizing, retention, recovery objectives and emergency contacts privately | Before each pilot |
| Release path | Independent authority and verified artifact identity, reviewed external effects and documented rollback | Before first production release |

**First task after the gate.** Demonstrate that `kci plan` can read a minimal approved Go fixture, list its required checks in stable order and reject unknown fields without running project code. Then implement the smallest local success and failure pair. Defer the scheduler, UI and provider adapter until the local contract is usable.

## 14. References

These are design inputs, not proof of an implemented capability. Recheck provider behavior and version-specific requirements during integration.

- Prism — [Core engineering defaults](https://github.com/kyaulabs/prism/blob/main/packages/prism-core/AGENTS.md) and [module conventions](https://github.com/kyaulabs/prism/blob/main/README.md).
- GitHub plans — [Plan comparison](https://docs.github.com/en/get-started/learning-about-github/githubs-plans), [branch protection and required checks](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-protected-branches/about-protected-branches) and [repository rulesets](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-rulesets/about-rulesets).
- GitHub identity — [Private app ownership](https://docs.github.com/en/apps/creating-github-apps/registering-a-github-app/making-a-github-app-public-or-private), [registration and disabling webhooks](https://docs.github.com/en/apps/creating-github-apps/registering-a-github-app/registering-a-github-app), [installation tokens](https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/generating-an-installation-access-token-for-a-github-app), [stable user IDs](https://docs.github.com/en/rest/users/users) and [team membership](https://docs.github.com/en/rest/teams/members).
- GitHub integration — [Webhook payloads](https://docs.github.com/en/webhooks/webhook-events-and-payloads), [signature validation](https://docs.github.com/en/webhooks/using-webhooks/validating-webhook-deliveries), [delivery practices](https://docs.github.com/en/webhooks/using-webhooks/best-practices-for-using-webhooks) and [check runs](https://docs.github.com/en/rest/checks/runs).
- Infrastructure — [GitHub runner threat considerations](https://docs.github.com/en/actions/reference/security/secure-use), [PostgreSQL row locking](https://www.postgresql.org/docs/current/sql-select.html) and [SLSA build requirements](https://slsa.dev/spec/v1.2/build-requirements).
- Engineering — [Go security practices](https://go.dev/doc/security/best-practices), [Go fuzzing](https://go.dev/doc/security/fuzz/), [OWASP agent guidance](https://cheatsheetseries.owasp.org/cheatsheets/AI_Agent_Security_Cheat_Sheet.html) and [MCP authorization](https://modelcontextprotocol.io/specification/2026-07-28/basic/authorization).
- Distribution — [Licensing a GitHub repository](https://docs.github.com/en/repositories/managing-your-repositorys-settings-and-features/customizing-your-repository/licensing-a-repository) and [private vulnerability reporting](https://docs.github.com/en/code-security/how-tos/report-and-fix-vulnerabilities/configure-vulnerability-reporting/configure-for-a-repository).
