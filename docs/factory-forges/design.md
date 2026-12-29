# Factory forges: Gitea and Forgejo

Draft design, 12 December 2026.

The factory delivers through GitHub only. This design adds two forges, Gitea
and Forgejo, behind the factory's existing optional interfaces. Two rollouts
need them:

- **Marshal's own development** moves to the self-hosted Gitea, with CI
  runners on strix and a push mirror to GitHub.
- **The first outside rollout, NearArc,** runs a customized Forgejo.

## Order

| Plan | Milestone | Needs | State |
| --- | --- | --- | --- |
| 1. A forge-neutral factory | The factory asks a forge what it can do instead of requiring GitHub, and a shared behaviour suite says what every factory forge must do. | — | Done |
| 2. The Gitea factory forge | A Gitea repository runs the whole factory lifecycle: draft, CI with logs, ready, retarget, merge. | 1 | Implemented; live check (task 6) outstanding |
| 3. The Forgejo factory forge | Forgejo is its own forge kind, with a capability probe that adapts to the instance in front of it, customized ones included. | 2 | Done |
| 4. Live forge conformance | The behaviour suite runs against real Gitea and Forgejo servers in CI, and against a named instance on demand. | 2, 3 | Implemented; its two live runs are pre-rollout gates |
| 5. Gitea and Forgejo in the Studio | A person connects a Gitea or Forgejo repository to the factory from the Studio, and nothing there says GitHub when it means "the forge". | 1 | Done |

## Findings

1. **The factory's forge interfaces** are in `web/bridge/factory_forge.go`:
   - required: `FactoryForge` (observe CI, find a pull request, read one, set
     draft);
   - optional: description, base retarget, branch delete and merge
     (`FactoryPRMerger`, `factory_completion_types.go`).

   Only `githubForge` (`forge_github_factory.go`) implements them. A forge
   without one is refused, never simulated, and that rule stays.
2. **Places that require GitHub by name:**
   - the factory preflight, `factory_http.go` around line 719, refuses any
     repository whose `Forge` is not `github`, with the reasons "GitHub
     repository required", "GitHub credential unavailable" and "GitHub
     factory lifecycle unsupported";
   - the completion batch, `factory_completion_batch.go:123`, requires a
     GitHub GraphQL `NodeID` on every pull request it merges;
   - expected checks of kind `check_run` carry a GitHub App id
     (`factory_defaults.go:518`, `factory_store.go:690`).
3. **What the bridge already has for Gitea:**
   - `forge_gitea.go`: one `gitea` kind declared to serve Forgejo too, with
     pull requests, commit statuses and a `CheckLog` that returns only the
     status description and its link;
   - discovery and preview environment adapters (`discovery_forge.go`,
     `preview_environment_forge.go`).
4. **Gitea 1.26.4**, the user's instance at `git.home.alecpullen.dev`. Its
   published API description has:
   - Actions runs listable by `head_sha`, each run's jobs, and
     `GET …/actions/jobs/{job_id}/logs`;
   - commit statuses, single and combined;
   - pull requests with `draft` and `mergeable` read-only, and an edit that
     can change `title`, `body`, `state` and `base`;
   - merge with `do`, `head_commit_id` (a guard against a moved head),
     `delete_branch_after_merge` and `merge_when_checks_succeed`;
   - `GET /pulls/{base}/{head}` to find a pull request by its branches.

   There is no draft flag to write. Gitea derives `draft` from a
   work-in-progress title prefix, `WIP:` by default and configurable per
   instance.
5. **Marshal's Gitea repository today** is a public pull mirror of GitHub,
   synced every 8 hours, with pull requests and Actions turned off.
6. **Forgejo** forked from Gitea and keeps the `/api/v1` shape. It reports its
   own version at `/api/forgejo/v1/version`, and its API has diverged since the
   fork, most of all around Actions. NearArc's instance is customized. Its
   version, and what its customizations change, are not known yet: plan 3
   probes for them rather than assuming.

## Decisions

### F1. Capabilities, not forge names — done

Plan 1 implemented this decision.

- The factory decides what a repository can do from the interfaces its forge
  implements, and from a capability report the forge gives at preflight
  (`FactoryForgeCapabilities`, `FactoryCapabilities`).
- A missing required capability is refused with a reason that names the forge
  and the missing operation ("gitea: merge with head guard unsupported"). The
  required set is observe CI, find, read, draft, and merge with head guard.
- Pull request identity is the forge's own stable id: GitHub's node id, or
  Gitea's and Forgejo's pull request `id`. It is never a GitHub-specific field.
  `contract.FactoryPR.ForgeID` carries it, the completion batch requires and
  de-duplicates on it, and a journal written before it existed reads its
  `nodeId` as the forge id.

### F2. Commit statuses are the evidence on Gitea and Forgejo — implemented for Gitea; live check pending

Plan 2 implemented this decision for Gitea
(`web/bridge/forge_gitea_factory.go`, `ObserveFactoryCI`).

- CI evidence is the head's commit statuses. Each context is a check of kind
  `commit_status`, newest report per context, which the Studio's expected
  checks already accept.
- Gitea Actions, Forgejo Actions and an outside CI all report this way.
- Where the forge's Actions API is present, a failed status is matched to its
  job, through the runs for that head and each run's jobs, and the job's log
  tail becomes the check's log. That is the same evidence a GitHub repair
  gets.
- Where it is absent, the check carries the status description and link, and
  the repair prompt says the log was unavailable.

Gitea has no check runs at all, so a forge's server now says which check kinds
it can hold (`factoryforgetest.CheckKinds`); the one behaviour suite therefore
exercises Gitea with commit statuses and GitHub with both. The commit status
context's exact form is still unconfirmed against a live run (finding 4, plan 2
task 6), so nothing here assumes one: the forge splits a context on `/`, drops
a trailing `(event)`, and matches a job whose own name equals a whole part of
it — never a job whose name is merely contained in the context, and never a job
that succeeded when the status reports a failure.

The live check (plan 2 task 6) has **not** been run: it needs a URL, a token
and a scratch repository on a Gitea 1.26 instance, and none was available. It
also settles two things the fixtures record from the published API description
rather than from an answer: that `POST …/merge` accepts `do` and
`head_commit_id`, and that the router matches `GET /pulls/{base}/{head}` with an
escaped slash. It should confirm the context form, then delete a factory branch
— a name with a slash — which nothing else exercises against the real router.
Until it runs, F2–F5 are implemented and tested against the recorded fake, and
the plan is not marked done.

### F3. Drafts are a title prefix — implemented for Gitea; live check pending

Plan 2 implemented this decision for Gitea (`SetFactoryDraft`).

- On Gitea and Forgejo, setting a draft adds the instance's work-in-progress
  prefix to the title, and marking ready removes it.
- The forge then reads the pull request back. If `draft` did not change, for
  example because the instance uses another prefix, the factory gets a
  refusal it can show, never a silent success.

The refusal names the setting the instance would have to change
(`repository.pull-request WORK_IN_PROGRESS_PREFIXES`). The read-back prefers
the server's own `draft` flag, so an instance that configured other prefixes
cannot read as a silent success; the title heuristic is only the fallback for
an instance too old to report the flag.

### F4. Conflicts are confirmed with git — implemented for Gitea; live check pending

Plan 2 implemented this decision for Gitea (`giteaMergeability`,
`factoryGit.ConfirmsConflict`).

- On Gitea and Forgejo, `mergeable` is a boolean that can read `false` while
  the server is still computing it.
- A `false` becomes "conflicting" only when the factory's own checkout
  confirms it, by a trial merge of the head into the target. Otherwise it is
  "unknown", and the factory waits, as it does for GitHub's null.

The trial merge is `git merge-tree --write-tree` in the repository's mirror: it
writes a tree into the object database and touches no working tree. Every way
it can fail answers "not confirmed", because waiting costs a round while a
wrong conflict costs a repair of a branch that was fine. The forge is given the
confirmation through `SetFactoryConflictConfirmation` when the factory builds
it, so a forge nobody asks keeps answering "unknown" rather than guessing.

### F5. Merges are guarded by head — implemented for Gitea; live check pending

Plan 2 implemented this decision for Gitea (`MergeFactoryPR`).

- A merge names the head it expects (`head_commit_id`), so a pull request
  someone else pushed to is refused, not merged.
- Squash, merge and rebase map to Gitea's `do` values.
- A merge the server answers ambiguously, such as a timeout or a 5xx, is
  "uncertain", and the forge is reconciled before anything else changes, as
  on GitHub.

At most one merge is sent and it is never retried. A 4xx — the 405 and 409 the
guard answers with, and a message naming a moved head — is a refusal; a 5xx or
a dropped connection is settled by reading the pull request's merged state, and
nothing else counts as proof.

### F6. Forgejo is its own kind — done

Plan 3 implemented this decision.

- Repositories declare `forgejo` or `gitea`.
- The two share one implementation of the API they have in common, and
  diverge where they differ.
- An existing `gitea` repository that is actually a Forgejo server keeps
  working for what it did before. The factory's preflight tells the person to
  declare it `forgejo` once it detects that.

What shipped: `forgejo` is accepted wherever `gitea` is — registration,
`ForgeFor`, the discovery probe and the preview probe. One Gitea-family
implementation serves both (`web/bridge/forge_gitea.go`), and the endpoints the
two products shape differently live in the Forgejo part
(`web/bridge/forge_forgejo.go`): a run names its head `commit_sha` rather than
`head_sha`, a run's jobs are a bare array rather than a counted wrapper, and a
job reports `status` rather than `conclusion`. The shared code reads neither of
those as a guess — each product's own reader normalises into one shape.

The mismatch is a notice, never a refusal: the probe records the product the
instance reports, and when that disagrees with the declaration the record (and
the preflight's log line) says which kind to declare. The declaration itself is
left alone for the person to correct.

The Studio's connection sheet offers GitHub, Gitea and Forgejo, and requires
the API base for the latter two (pre-filled as `https://<host>/api/v1` from
the repository URL). Plan 5 added the `forgejo` kind to the bridge's
`ForgeFor`, `DiscoveryForgeFor` and `PreviewForgeFor` as the shared Gitea
implementation, so the kind a person chooses registers and is what refusals
and capability reports name; plan 3 added the instance probe that fills the
report's product and version.

### F7. Probing the instance — done

Plan 3 implemented this decision.

- At preflight, and again when a repository is registered or edited, the
  forge reads the instance's version and API description (`swagger.v1.json`).
- It records which optional capabilities exist:
  - Actions job listing;
  - job logs;
  - base retarget;
  - branch delete;
  - merge with head guard.
- The factory uses what is there, and refuses what a required capability
  lacks.
- This is how a customized instance, NearArc's included, is met: the factory
  adapts to its API without an allowlist of versions.

What shipped (`web/bridge/forge_probe.go`): the probe reads
`/api/forgejo/v1/version` to learn the product — Forgejo answers it and Gitea
answers 404 — and `/swagger.v1.json` for what the instance offers. **The
description decides, not the version**: an operation it lists is present, an
operation it does not list is absent with the description's own reason, and a
version number is reported only because a person wants to see it.

Only that 404 names a product. Any other answer on the version endpoint — a
401, a 500, a proxy's page, a body with no version in it — leaves the product
unrecorded rather than calling the instance Gitea, and the declared kind decides
which shapes to read. That keeps a Forgejo whose version endpoint is briefly
broken from being read with Gitea's Actions shapes or told to declare itself
`gitea`.

An instance that serves no description is probed by trying the read-only
endpoints instead: an endpoint that answers is present and a 404 is absent.
Only reads are tried, so a write — a merge, a branch delete, a retarget —
cannot be probed without changing something; the probe therefore never reports
absent what it did not observe absent, and a refusal is never made on a guess.
That rule covers a read the instance refused as well: a 401 or a 403 on the
Actions endpoints leaves CI logs claimed and records no reason, so an expired
token degrades one check at use instead of stripping a capability from the
record.

The answer is cached for ten minutes per repository, credential and api base,
and recorded on the repository as product, version and the operations present,
which is read-only on the wire. The capability report plan 1 asks for *is* this
probe's result, so a required operation the instance lacks is refused at
preflight naming it, and the reason is the instance's own words. The record is
written on its own (`Workspace.PutRepoProbe`), so a probe that answers long
after its caller read the repository cannot revert the poller's bookkeeping on
the same record.

A probe whose reads all failed is an error, not an answer: it is not cached, the
repository keeps the previous record in place, and the family's capabilities
stay claimed. An instance whose description cannot be read keeps the same
behaviour: the probe refines what a forge may do, and it never turns a temporary
outage into a refusal — or into a repository whose recorded forge changed under
it because a proxy was in the way.

### F8. One behaviour suite for every factory forge — done

Plans 1 and 4 implemented this decision.

- One suite of behaviours applies to every factory forge: drafts, CI
  evidence, mergeability, retarget, merge guards, pagination and refusals.
- It runs:
  - against each forge's recorded fake in the ordinary Go tests;
  - against real Gitea and Forgejo containers in a CI job;
  - against a named live instance when a person asks, with a URL, a token and
    a scratch repository.

  The suite is `web/bridge/factoryforgetest`. It takes the forge, a way to
  drive the server behind it, and the repository, so it speaks no forge's wire
  format. Plan 1 runs it over GitHub's forge against a recorded fake.

  Plan 4 added the other two settings: the live driver behind the `forgelive`
  build tag (`web/bridge/factoryforgetest/live.go`, entered by
  `web/bridge/forge_live_test.go`), the **Forge conformance** job in
  `.github/workflows/go-checks.yml`, and `scripts/forge-conformance.sh` for a
  named instance. A live server cannot be given four of the suite's states —
  truncated evidence, a pagination cycle, a lost merge answer and an uncomputed
  mergeability — so the driver declares them through the suite's optional
  `Unarranged` interface, and the run reports each with its reason rather than
  failing a forge that was never given it.

  How to run the suite and how to read its report is
  [`conformance.md`](conformance.md). The CI job is not a required check: a
  forge change is not blocked on a container, and the job is where an
  instance-shaped change shows up first. That document's pre-rollout gate
  records where the two runs needing a token and a push happen: by hand,
  before a rollout, not in the pull request that lands the code.

## Non-goals

- GitLab or Bitbucket.
- Webhooks instead of polling. The factory keeps reading the forge on its own
  cadence.
- Moving Marshal's development. That is the rollout below, done by hand after
  plans 1, 2 and 5 merge.

## Rollout: Marshal on the home Gitea

This is a runbook for a person, not factory plans. Do it after plans 1, 2 and
5 merge:

1. **Convert the repository** in Gitea from a pull mirror to a regular
   repository, and turn on pull requests and Actions.
2. **Mirror to GitHub.** Add a push mirror to GitHub, synced on every push,
   with a fine-grained GitHub token that can write only this repository's
   contents. Protect GitHub's `main` so only that token pushes. A pull
   request opened on GitHub is then carried over by hand.
3. **Runners on strix.**
   - Register `act_runner` on strix, under its own user, with jobs in
     rootless podman containers.
   - Size its concurrency for the factory's lanes.
   - Keep Go's module and build caches and Flutter's cache on the host,
     mounted into jobs.
4. **The workflow.**
   - Gitea Actions reads `.github/workflows`. Check the workflow for actions
     Gitea does not support.
   - The artifact upload and download actions at v4 are the likely ones. If
     needed, give Gitea a workflow of its own under `.gitea/workflows`.
   - Keep the release workflow on GitHub. A tag mirrored there still
     triggers it, so releases, Homebrew and `install.sh` do not change.
5. **The factory.**
   - Register the Gitea repository with `forge: gitea`, its API base and a
     Gitea token credential.
   - Set expected checks to the commit status contexts Gitea Actions reports
     for the four required jobs.
   - Point the drafts' configuration at it.
   - Let items already on GitHub finish there first.

The ci-speed plans (draft PR #357) still apply. Plans 1 and 2 change the
workflow wherever it runs. Plans 3 and 4 are forge-neutral.

## Open questions

- **NearArc's Forgejo:** its version, its customizations, and whether its
  Actions API exposes jobs and logs. Plan 4's live run against it answers
  these before the rollout.

## GitHub's hourly allowance

- Unchanged GitHub API answers are free: the bridge asks for them with
  `If-None-Match` and serves the remembered answer from memory when GitHub
  answers 304. The scheduler's poll interval is unchanged; only calls that
  would repeat the same answer stop counting against the allowance.
- A rate limit met by the factory, during a restart's recovery as during an
  ordinary pass, is waited out rather than turned into a question for a person.
  Items waiting on it show `waitingOn: forge` and when Marshal checks again; a
  person's *Check again* during the limit answers 409 with that time and
  changes nothing.
- After a rate limit is live, `gh api rate_limit` does not show the factory's
  own use when the two sign in as different accounts. Read the daemon's log for
  `forge rate limit` instead.
- Decisions an older build left in `recovering` for a rate limit or outage
  clear themselves once the forge answers, at most once in five minutes per
  item and never while a pause is in force.
