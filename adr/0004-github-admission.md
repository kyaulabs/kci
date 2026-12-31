# 0004: GitHub admission for simulations

**Scope:** M4 synthetic adapter. No live App, checkout, guest or release authority.

An enrolled repository must not inherit the local simulator's permission to
queue work on a certificate alone. A signed event proves who delivered the
body, not who may use compute. A ref observed by a poll proves neither.

* Keep one organization and selected App installation per database. Bind the
  operator's actor to a numeric GitHub user ID per repository. A team adds an
  active membership requirement; it never overrides a denial. A name is for
  display or lookup, not authority.
* Persist the minimum signed intent before acknowledgement. Deduplicate by
  delivery, body digest and logical work. Only an admitted human push can
  supply the principal for a separate bot-opened PR run. Pin both repositories,
  the PR number and base and head revisions. Do not infer trust from a fork,
  author, label, comment, check event or bot account.
* Query the provider outside database locks. Recheck the versioned operator
  decision after network calls. A configuration edit fences work even if
  someone restores the previous values. Revalidate before each simulated
  lease and transition. A denial cancels unfinished work; an outage grants
  nothing. The two-minute lease bounds acceptance of an abandoned attempt,
  not the time to stop a real guest.
* Use a separate repository-scoped token for reporting. Keep simulation names
  separate from required checks and always use `action_required`. Reserve a
  single create attempt durably. A missing response may mean the check already
  exists. Reconcile by external ID rather than blindly retrying a POST or
  re-running the plan. This trades automatic recovery of a lost request for
  avoiding duplicate writes.

The [outbound sandbox](../docs/outbound-sandbox.md) extends this decision for
controlled integration only. Pin one repository per process and keep sandbox
runs distinct from fixtures. Read a rotating, externally issued App JWT, never
the signing key. Routine ticks cannot publish. A separate invocation must name
the exact completed sandbox run. No inbound route or live worker is enabled.

See the [reproduction and remaining gates](../docs/github-admission.md). Real
GitHub semantics, worker termination and cleanup require separate evidence.
