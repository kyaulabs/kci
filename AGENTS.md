# Working in this repository

- Read [CONTRIBUTING.md](CONTRIBUTING.md) and the affected code before editing.
  Preserve unrelated work. Ask before changing scope, permissions or dependencies.
- Start from current `origin/develop` on `<type>/<user>-<six-hex-id>-<description>`.
  Never push directly to `main` or `develop`.
- For behavior changes, reproduce the problem with a focused test, make it pass,
  then refactor. Run the relevant checks and review the diff before handoff.
- Do not read or commit credentials. Use examples with placeholders. Keep the
  staged Betterleaks and commit-message hooks enabled; never bypass a failed check.
- Sign Conventional Commits with GPG. Explain what changed and why. Stage only
  intended files and report the tests run, failures and outstanding risks.
- Deliver each completed checkpoint without asking for routine confirmation.
  Push the signed work branch as `kyau`. As `kyaulabs-bot`, open a PR into
  `develop` using the [PR template](.github/PULL_REQUEST_TEMPLATE.md).
- After opening the PR, run and record the full Test Plan on its current head.
  Monitor CI, fix failures in scope and recheck changes. Obtain `kyau`'s
  independent review. Once CI passes and the head is approved, merge that
  exact revision as `kyaulabs-bot` and verify post-merge CI.
- Confirm `develop` contains the branch tip. Delete the remote branch as
  `kyaulabs-bot` and the local branch only if both are task-owned, merged and
  no longer needed. Keep protected, release and still-needed branches.
- Continue with the next authorized checkpoint. Releases require separate
  authorization and follow [the release procedure](docs/releasing.md).
