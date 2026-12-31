# Controller simulation

`kci-server` accepts requests for an operator-selected revision, saves a plan
and schedules simulated checks. **A simulated pass is not verification.**
The controller never fetches source, executes a command from the plan or
creates a guest. The default is offline. Only the [outbound sandbox](outbound-sandbox.md)
can send a non-passing GitHub marker, by explicit run ID. It does not replace
`kci verify --local`.

## Verification

Use Linux/amd64, Go 1.27 and PostgreSQL 18. Put `initdb`, `pg_ctl`, `psql`,
`pg_dump` and `pg_restore` from the same PostgreSQL installation on `PATH`.
Run as a non-root user from the repository root:

```sh
go mod download
go test -mod=readonly -tags=integration -count=1 -v ./internal/controller
go test -mod=readonly -tags=integration -race -count=1 ./internal/controller
CGO_ENABLED=0 go build -mod=readonly -o ./kci-server ./cmd/kci-server
./kci-server -help
```

The tests create private clusters under `/tmp` with Unix sockets, peer
authentication and no TCP listener. They exercise the real database, an
in-process TLS server and the built simulator. No operator certificate,
existing database, account on an external service or checkout upload is needed.
The untagged suite does not run the PostgreSQL tests. The [GitHub admission
suite](github-admission.md) uses the same clusters with a synthetic GitHub API.

## Setup

For a separate local simulation, use a dedicated database named `kci`. A
migration owner applies SQL; the operating system account running the service
uses PostgreSQL peer authentication on a trusted local socket. Give its
matching database login membership in a `NOLOGIN` role named `kci_controller`.
Do not grant the service ownership, superuser rights or migration privileges.
Use a separate installation, database and client CA for each organization.

Apply each [migration](../internal/controller/migrations/) once in numeric order
as the migration owner. Stop the old controller and back up an existing
database first. Apply only missing migrations: 002 backfills one publication
intent per run; 003 adds GitHub enrollment and delivery state. Existing
repositories stay in local simulation mode. Do not restart an older binary
against 003: it cannot enforce enrollment.

```sh
psql -X -v ON_ERROR_STOP=1 -d kci -f internal/controller/migrations/001_runs.sql
psql -X -v ON_ERROR_STOP=1 -d kci -f internal/controller/migrations/002_publications.sql
psql -X -v ON_ERROR_STOP=1 -d kci -f internal/controller/migrations/003_github.sql
```

As the operator, select a synthetic subject. Never store credentials in the
configuration. This offline example does not contact GitHub or validate source.

```sql
BEGIN;
INSERT INTO kci.installation(name) VALUES ('example.test');
INSERT INTO kci.repositories(id, instance, ref, revision, policy, config)
VALUES (42, 'example.test', 'refs/heads/main',
        '1234567890123456789012345678901234567890', 1,
        $config$schema = 1
profiles = ["go@1"]
project.name = "clockwork"$config$);
INSERT INTO kci.grants(repository, actor, expires)
VALUES (42, 'alice', now() + interval '1 hour');
COMMIT;
```

A new installation starts paused. The API can accept requests, but the
scheduler cannot claim jobs or acknowledge publications. As the operator,
run `UPDATE kci.installation SET paused = false;` only when ready to simulate.
Use stable actor IDs; do not reassign an ID to a different person. A grant
update or deletion cancels unfinished work under that grant. A repository
update cancels its unfinished runs. Increment `policy` when changing policy.

## API

The server listens only on `127.0.0.1:8443` with mutual TLS 1.3. Use a server
certificate valid for the local endpoint. Trust only this installation's
client CA. Client certificates must be valid for at most 24 hours, have client
authentication usage and exactly one URI SAN such as
`spiffe://example.test/actor/alice`. Use a lowercase actor starting with a
letter, then lowercase letters, digits or hyphens (63 characters total).
Supply file paths outside the checkout; never put key contents in arguments.

```sh
./kci-server -instance example.test -client-ca "$CLIENT_CA_FILE" \
  -cert "$SERVER_CERT_FILE" -key "$SERVER_KEY_FILE"
```

Use `-socket` to change the default `/run/postgresql` directory and `-database`
to change `kci`. The port is 5432. Use the same options for the simulator.

Requests have no body or query string. Each route requires a current grant.
Only the submitting actor may read or cancel a run. For repository `42`:

| Request | Result |
| --- | --- |
| `GET /v1/repositories/42/plan` | Approved ref, revision, resolved plan and digest. |
| `POST /v1/repositories/42/runs` | `202` with run ID and current status. Supply `Kci-Revision` and `Idempotency-Key`. |
| `GET /v1/repositories/42/runs/1` | Current status, revision and plan digest for run 1. |
| `POST /v1/repositories/42/runs/1/cancel` | Cancel active work. Repeating this request preserves a terminal verdict. |

`Kci-Revision` must equal the full configured revision. Use a fresh key of
1–128 ASCII letters, digits, dots, underscores or hyphens per intent. Retry
with the same key after a lost response. A different revision or conflicting
key returns `409`. Malformed requests return `400`. Missing rights, another
actor's run and requests for logs or artifacts return the same `403`. An
unavailable controller returns `503`. A failed TLS handshake never reaches
HTTP. Successful JSON includes `schema_version: 1` and `simulated: true`.

Run `./kci-server -instance example.test -simulate-once` separately to advance
at most one check and acknowledge at most one completed run. Repeat for the
remaining checks. The simulator always supplies a synthetic pass; tests also
exercise failure, blocked work and interruption. Leases expire after two
minutes. A replacement increments the attempt number. `kci.audit` records
transitions and decisions; `kci.publications.sent` is a local receipt only.

## Recovery

Stop intake and simulator invocations. As the operator, run
`UPDATE kci.installation SET paused = true;` to fence active attempts before a
backup. Use `pg_dump -Fc` and keep the backup private. Restore with
`pg_restore --exit-on-error` into a fresh isolated database with the same roles.
Keep the old instance offline. Confirm the installation identity and pause,
inspect grants, pending runs, audit events and publication receipts, and
reconcile changes made after the snapshot. Only the operator should resume
simulation. To roll back, restore the pre-upgrade backup with the matching
older binary rather than dropping tables on a running database.

`TestPausedRestore` measures restore time, checks all three snapshot runs,
rejects the old lease and verifies no duplicate publication. It models a
quiescent snapshot, not production recovery or data written after the backup.
