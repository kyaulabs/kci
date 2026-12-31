# GitHub admission simulation

The controller tests use real PostgreSQL transactions and an in-process
GitHub REST fixture. No GitHub account, App registration, secret or public
listener is needed. **`kci-server` defaults to offline simulation.** The
[opt-in outbound sandbox](outbound-sandbox.md) is separate from these fixtures.
Do not enroll a production repository or configure a required check.

With the [controller test prerequisites](controller.md#verification), run:

```sh
go test -mod=readonly -tags=integration -count=1 -v ./internal/controller
```

| Test | Expected result |
| --- | --- |
| `TestGrantPreview`, `TestOneOrganization` | Resolve the current owner of a login without granting access. Reject a different organization. |
| `TestEnrollmentRequiresGitHub`, `TestGitHubEligibility` | No fallback to a certificate alone. Reject a recycled name, missing rights, suspension, ambiguous response, stale ref or outage. |
| `TestDiscoveryIsNotAuthority`, `TestOutboundIdentity` | Resume a conditional poll after restart without scheduling. A scoped submission for a renamed user still requires the current ID and head. |
| `TestDeniedWebhook`, `TestDeniedPushCannotRevive` | Bad signatures, alternate triggers, unknown actors, stale heads and denied replays create no work. |
| `TestSignedPush`, `TestBotPullRequest` | One run survives redelivery and restart. An approved bot can open a fresh internal PR run only after the corresponding human push was admitted. Forks fail. A changed head cancels stale work. |
| `TestTeamRevocation` | Pending membership cannot dispatch. A lookup outage withholds completion. Revocation cancels active work at the next transition. |
| `TestSimulationCheckReconciliation` | After a lost reply, recover one synthetic check for the exact SHA without another POST or build. |

## Enrollment

The `enrolled` test helper starts from the local [simulation setup](controller.md#setup).
Migration 003 leaves the GitHub columns unset until a database operator binds
an installation and organization, repository ID, owner/name, mode and stable
user ID. The existing operator-selected branch, revision, policy and plan
remain authoritative. The runtime role cannot change grants. Never reuse an
actor for a different person.

`ResolveLogin` returns a numeric ID and display login for operator review.
Only a separate grant change enables that ID. A configured team also requires
active membership. Set `denied` on the grant by **stored ID**, not by the
current owner of the old username. Set the repository mode to `suspended`
to block access and cancel unfinished work. Do not clear enrollment as a
substitute for suspension: clearing it selects local simulation.

* **Outbound:** an idle tick polls one branch. The cursor stores its revision
  and ETag. Polls wait 60–75 seconds after success or 300–330 seconds after
  failure. Discovery cannot submit. An authenticated `POST` to the existing
  runs route rechecks current provider data without using the cursor.
* **Webhook:** the test adapter accepts `POST /v1/github/webhook` only from
  the installation's `github-relay` certificate identity. It limits the relay
  to 60 requests per minute per handler and verifies `X-Hub-Signature-256`
  over at most 1 MiB of unmodified JSON. It saves a digest for replay
  detection and queues only accepted intent metadata, not the body. A `202`
  acknowledges intake, not a run or a pass. A tick
  processes one pending intent, with a 30-second retry delay and a ten-minute
  intake lifetime. Only `push` and `pull_request` (`opened` by the configured
  bot) are eligible. Do not send an opening event before its push is admitted.

## Evidence limits

Status separates the simulated verdict from `publication`: `pending`,
`simulated` or `withheld` for cancellations. No simulation yields a successful
GitHub check. If the create response is lost, the fixture searches up to 100
matching checks by App, SHA and name for the stored external ID. An unresolved
write stays pending for operator reconciliation. Never clear `attempted`
just because the result is absent. After restoring a snapshot, reconcile
provider state and grants before resuming any adapter.

Public Free, private Free and paid private repositories are **untested**.
Do not assume private Free provides branch protection. On eligible plans,
verify the expected App, required check and actual bypass settings separately.
A check on a shared SHA is not PR-specific release evidence. A controlled
sandbox, live identity and permission checks, webhook attribution, token
rotation and provider retry behavior remain prerequisites for live use.
[ADR 0004](../adr/0004-github-admission.md) records the trust boundaries.
