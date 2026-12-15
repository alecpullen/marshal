# Factory forges 2: the Gitea factory forge

Factory: `key: factory-forges-2`, `needs: [factory-forges-1]`, `notAlongside: []`.

A repository declared `gitea` runs the factory's whole lifecycle:
- a draft pull request;
- CI evidence from commit statuses, with Actions job logs for failures;
- ready;
- description;
- retarget;
- branch delete;
- a merge guarded by head.

It passes plan 1's behaviour suite against a recorded fake of Gitea 1.26.

- **Design:** [design.md](../design.md), F2–F5.
- **Authored against:** `main` at `144ce73e5`.
- **Executed as:** one commit per task, `factory-forges-2: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move. Plan
1 has merged before this one. Read its capability report, `ForgeID` and suite.

## Findings

1. **The existing Gitea forge.** `web/bridge/forge_gitea.go`:
   - `apiBase` requires `repo.APIBase`;
   - the auth header is `token <pat>`;
   - pull request create, list, read and review, plus commit statuses;
   - `CheckLog` returns only the status description and link.

   The forge has no factory interfaces.
2. **Gitea 1.26.4's API** (the user's instance, `swagger.v1.json`):
   - **Pull requests.** `PullRequest` has `id`, `number`, `draft`,
     `mergeable`, `merged`, `merge_base`, `head` and `base`.
     `EditPullRequestOption` can change `title`, `body`, `state` and `base`.
     `GET /repos/{owner}/{repo}/pulls/{base}/{head}` finds a pull request by
     branches.
   - **Merging.** `POST …/pulls/{index}/merge` takes `do` (merge, rebase,
     rebase-merge, squash, fast-forward-only, manually-merged),
     `head_commit_id`, `delete_branch_after_merge` and
     `merge_when_checks_succeed`. `GET` on the same path says whether the pull
     request is merged.
   - **Statuses.** `GET …/commits/{ref}/statuses` and `…/status` (combined).
   - **Actions.** `GET …/actions/runs` takes a `head_sha` filter,
     `…/actions/runs/{run}/jobs` lists a run's jobs, and
     `…/actions/jobs/{job_id}/logs` returns a job's log. Jobs carry `name`,
     `head_sha`, `status`, `conclusion` and `html_url`.
3. **Drafts.** Gitea has no writable draft flag. A title that starts with one
   of the instance's work-in-progress prefixes (`WIP:` and `[WIP]` by
   default) makes `draft` read true.
4. **Commit status contexts.** Gitea Actions reports each job as a commit
   status whose context names the workflow, the job and the event. Confirm
   the exact form on a live run in task 6 before writing it into any fixture.
5. **The factory's checkout** is available to the forge's caller for
   confirming a conflict. Find where the factory reads mergeability today
   (search for `mergeability()` and its callers) and where it holds the item's
   checkout.

## Decisions

1. **The factory interfaces on `giteaForge`.** Implement them all: observe
   CI, find, read, set draft, description, retarget, delete branch, merge,
   and the capability report from plan 1.
2. **CI evidence (F2).**
   - Read every status for the head, following pagination. Keep the newest
     report per context, by creation time, then id.
   - Each becomes a `commit_status` check. Map `pending` to waiting,
     `success` and `warning` to success, and `failure` and `error` to
     failure.
   - Evidence is complete only when every page was read.
   - **Failure logs.** For each failed context, list the Actions runs for the
     head, then their jobs. Match the job whose status the context reports,
     and take its log tail through the same `tailString` rule GitHub's logs
     use.
   - **No match, or no Actions API:** the check carries the description and
     link, and says the log was unavailable.
3. **Drafts (F3).**
   - Setting a draft prefixes the title with `WIP: `, and clearing it removes
     any recognised work-in-progress prefix.
   - Then read the pull request back. If `draft` is not what was asked for,
     return a refusal naming the instance's prefix setting.
   - Creating a factory pull request as a draft uses the same prefix.
4. **Mergeability (F4).**
   - `mergeable: true` is "clean".
   - `mergeable: false` is "conflicting" only after a trial merge in the
     factory's checkout confirms a conflict. Otherwise it is "unknown".
   - The confirmation is git's own, without touching the working tree.
5. **Merging (F5).**
   - Always send `head_commit_id`, mapping the factory's strategies to
     `do`.
   - A 405 or 409, or a message naming a moved head, is "rejected".
   - A timeout or 5xx is "uncertain". Reconcile it by reading the pull
     request's merged state and merge commit before reporting.
6. **Identity.** `ForgeID` is the pull request's `id`, and `Number` is its
   `number`.

## Non-goals

- Forgejo, which is plan 3. Keep the code paths Forgejo will share in one
  place, so plan 3 can split by capability without copying.
- Gitea's `merge_when_checks_succeed`. The factory decides when to merge.

## Contracts

The factory interfaces on `giteaForge`. A recorded Gitea 1.26 fake under
`web/bridge/testdata/gitea-1.26/` holds the API shapes, taken from the
instance's own responses, with no personal data in them.

## Tasks

1. **The fake.** Record the shapes of each endpoint in Findings 2 from the
   instance's API description, and serve them from an `httptest` fake that
   holds pull requests, statuses, runs, jobs and logs in memory.
2. **CI evidence.** Implement Decision 2.
   - Tests: `TestGiteaCIKeepsNewestStatusPerContext`,
     `TestGiteaCIIsIncompleteWhenAPageFails`,
     `TestGiteaFailedStatusCarriesItsJobLog`,
     `TestGiteaFailedStatusWithoutActionsSaysTheLogIsUnavailable`.
3. **Drafts, find, read and description.** Implement Decisions 3 and 6.
   - Tests: `TestGiteaDraftIsATitlePrefix`,
     `TestGiteaDraftThatDoesNotTakeIsRefused`,
     `TestGiteaFindsAPullRequestByBranches`.
4. **Mergeability and merge.** Implement Decisions 4 and 5, plus retarget
   and branch delete.
   - Tests: `TestGiteaUnconfirmedConflictIsUnknown`,
     `TestGiteaConfirmedConflictIsConflicting`,
     `TestGiteaMergeSendsTheHeadGuard`,
     `TestGiteaMovedHeadMergeIsRejected`,
     `TestGiteaTimeoutMergeIsReconciled`.
5. **The behaviour suite.** Run plan 1's suite against the fake. Every
   behaviour passes, or is recorded as a known gap with its reason.
6. **A live check.** Against a scratch repository on a Gitea 1.26 instance,
   run by hand with a URL, token and repository from the environment, and
   never in the default suite:
   - open a draft;
   - run a workflow that fails one job;
   - read the evidence and log;
   - mark ready;
   - merge.

   Record the commit status context form (Finding 4) and the results in the
   PR description.
7. **Documentation.** Mark F2–F5 done for Gitea in
   `docs/factory-forges/design.md`.

## Verification

`CGO_ENABLED=1 go test ./web/...`, `go vet ./web/...`, `gofmt -l web`,
`TestWebIsStdlibOnly`, and task 6's live check.
