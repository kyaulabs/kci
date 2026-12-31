# 0003: Simulated controller and durable scheduling

**Scope:** M3. No project execution or external publication.

A controller restart must not turn duplicate deliveries into new work or let
an expired attempt overwrite a verdict. An in-memory queue would lose state;
a separate broker would need coordination with the run store.

* Use PostgreSQL as the source of truth for one installation. Use `database/sql`
  and the pure-Go `github.com/lib/pq` driver in `kci-server`. The standard
  library has no PostgreSQL driver. This one adds no transitive modules and
  is not linked into `kci`.
* Require a short-lived client certificate and a current repository grant.
  Only the operator supplies the ref, full revision, policy version and TOML.
  Resolve it without reading a checkout. Commit the run, complete ordered
  plan, jobs, audit event and publication intent in one transaction.
* Scope an idempotency key to a repository and actor. Reuse returns the same
  run for the same subject; conflicting inputs return 409. Process jobs in
  plan order. Lock the run before changing a job. Claimers skip locked runs,
  and a completion must match the current worker, attempt and unexpired lease.
  A pass requires every check in the stored plan to have passed.
* Keep publication separate from completion. The simulated destination is a
  database receipt, not an external check. Failed delivery leaves a pending
  intent. A future external destination must deduplicate by identity; this
  design does not guarantee exactly-once execution.
* A pause fences outstanding simulated attempts. No guest or disk exists to
  clean up. Real dispatch must remain disabled until source authorization,
  isolation and cleanup verification are available.

See [verification and recovery](../docs/controller.md) for the duplicate,
restart, upgrade, revocation and restore tests.
