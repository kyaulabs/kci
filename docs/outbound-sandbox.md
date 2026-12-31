# Outbound GitHub sandbox

This optional M4 path contacts GitHub.com for one enrolled repository. It
simulates checks without downloading source or launching a worker. It has
**only been tested offline**. The default controller needs no GitHub account.
Use the [synthetic suite](github-admission.md) unless the owner has explicitly
designated a disposable repository and authorized live access.

## Prepare the App

1. In a test organization, create a disposable repository with an internal
   branch. Register a private GitHub App for **Only on this account**. Disable
   webhooks. Do not configure a callback, required check or workflow trigger.
2. Use repository **Metadata: read** and **Contents: read**. Add organization
   **Members: read** only for team membership checks. Leave **Checks** off
   for the read-only exercise. Only the separate marker test needs **Checks:
   write**. Do not enable pull requests, administration, deployments or
   content writes.
3. Install on **Only select repositories**, selecting just the test repository.
   Record the numeric App ID (not client ID), installation ID, organization ID,
   repository ID, owner/name, exact branch ref and full head SHA. Confirm the
   test person's numeric user ID and current repository access separately.
4. Use a protected external signer to issue a [short-lived App JWT](https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/generating-a-json-web-token-jwt-for-a-github-app).
   Keep the App private key outside the controller. Have the signer atomically
   replace a regular file in a private directory outside the checkout before
   expiry. The service user must own it, with mode `0400` or `0600`. Supply
   one compact JWT, at most 8192 bytes including an optional final newline.
   Do not put credentials in chat, arguments, environment variables or SQL.

## Bind the repository

Use a fresh, paused [controller database](controller.md#setup) with migrations
001–003, a dedicated runtime account and its own mutual TLS identities. The
following replaces the offline example inserts. In `psql`, supply the named
variables from the reviewed test installation. `full_name` is `owner/repo`;
`branch_ref` includes `refs/heads/`. Use the same numeric ID for `repo_id`
and the sandbox flag. The example actor is `alice`, not a GitHub login.

```sql
BEGIN;
INSERT INTO kci.installation(name, github_installation, github_org)
VALUES ('example.test', :'installation_id', :'org_id');
INSERT INTO kci.repositories(id, instance, ref, revision, policy, config,
    github_installation, github_org, github_name, github_mode)
VALUES (:'repo_id', 'example.test', :'branch_ref', :'head_sha', 1,
    $config$schema = 1
profiles = ["go@1"]
project.name = "clockwork"$config$,
    :'installation_id', :'org_id', :'full_name', 'outbound');
INSERT INTO kci.grants(repository, actor, expires, github_id, github_login)
VALUES (:'repo_id', 'alice', now() + interval '1 hour', :'user_id', :'login');
COMMIT;
```

Only a database operator may change enrollment. For team mode, set
`github_team` to the organization team slug before starting. Keep the branch,
SHA and policy pinned. Use `UPDATE kci.installation SET paused = false;` only
when the owner has approved the exercise. Pause stops dispatch and publication,
not API intake; stop the API too before maintenance.

## Exercise outbound reads

In Bash, set the numeric IDs and file **paths** locally. Use the same socket
and database options for each process if they differ from the defaults.

```bash
sandbox=(-instance example.test -sandbox-app-id "$APP_ID"
  -sandbox-repository "$REPO_ID" -sandbox-jwt-file "$JWT_FILE")
./kci-server "${sandbox[@]}" -client-ca "$CLIENT_CA_FILE" \
  -cert "$SERVER_CERT_FILE" -key "$SERVER_KEY_FILE"
```

The listener stays on `127.0.0.1:8443` with mutual TLS. Outbound requests
use verified HTTPS to `api.github.com`, without redirects or environment
proxies. The controller exchanges the App JWT for installation tokens limited
to the named repository and the permissions needed for each operation.
GitHub authenticates the JWT. The local file format check is not authentication.

From a second shell with the same `sandbox` array, run:

```bash
./kci-server "${sandbox[@]}" -simulate-once
```

With an empty queue, expect a `kci.github_poll` row and zero runs. Polling
never grants execution. Use the [authenticated runs API](controller.md#api)
as `alice` with a new idempotency key and `Kci-Revision` equal to the pinned
SHA. A stale SHA must return `409` without a job. A valid request returns
`202` with a run ID. Repeat the tick once per check (five for `go@1`). Check
status by run ID: `simulated: true`, `status: passed`, `publication: pending`.
No sandbox tick requests Checks write permission. A tick can exit successfully
without finding eligible work; inspect status, not just its exit code.

## Optional marker

**This is a real GitHub write.** Require separate approval, enable Checks write
on the test installation and verify the target repository, run ID and SHA.
Use a completed sandbox run, never a fixture or production run.

```bash
./kci-server "${sandbox[@]}" -publish-simulation "$RUN_ID"
```

Expect one `k|CI / simulation / outbound` check with conclusion
`action_required`, never a passing or neutral result. `publication: simulated`
means GitHub acknowledged the simulation marker, not that the code was tested.
A wrong, cancelled, stale, paused or already delivered run cannot post. After
an ambiguous response, wait at least 30 seconds and repeat the same command
for reconciliation only. If the marker cannot be found, leave it pending;
never reset `attempted` or rerun the build to force a write.

Stop the server, pause the installation, revoke the test grant and remove the
sandbox App installation and signer access when finished. Record the tested
account plan, outcomes and omissions privately without tokens or raw payloads.
Do not infer branch protection, isolation or release readiness from this run.
