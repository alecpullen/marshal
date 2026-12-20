# Factory git: detached abort cleanup and commit-SHA/mirror fallback in restack — plan

**Factory key** `factory-recovery-3-git-abort-and-fetch`
**Needs** None.
**Not alongside** None.
**Spec** `03-factory-git-abort-fetch-spec.md` (included as this submission's spec).
**Authored against** `origin/main` at `29ded43f3`.
**Executed as** one commit per task, `factory-recovery-3: task N — <title>`.

**Goal** Ensure `Restack`, `MergeTarget`, and `MakeIntegrationBase` always abort
cleanly even when `ctx` is cancelled mid-operation, and teach `restackHave` to
fall back to direct commit-SHA fetch and the local bridge mirror when `oldBase`
or `newBase` is no longer on `refs/heads/<factoryPRBase>`.

**Tech stack** Go (`web/bridge`, standard library only + real `git` in tests).

Read `AGENTS.md`, `web/bridge/factory_git.go` (lines 1170–1435 and 1500–1600),
and `web/bridge/factory_git_test.go` before editing.

## Global constraints

- `web/` is standard library only (`TestWebIsStdlibOnly`).
- Only pass full hex SHAs validated by `factoryCommitPattern` to `git fetch`.
- No wire contract or journal schema changes.

## Review focus

- A cancelled context during a conflicting or slow `Restack` / `MergeTarget`
  still executes `rebase --abort` / `merge --abort` via a bounded detached
  context, leaving the checkout clean with no `rebase-merge` or `MERGE_HEAD`
  residue, and returns the cancellation error rather than a conflict list.
- `restackHave` recovers an `oldBase` / `newBase` commit even when the parent
  branch was force-pushed or deleted on `origin`, using direct SHA fetch or the
  local bridge mirror.

## Task 1 — Detached abort cleanup on cancelled `Restack`, `MergeTarget`, and `MakeIntegrationBase`

**Files**
- `web/bridge/factory_git.go`
- `web/bridge/factory_git_test.go`

- [ ] Add failing tests in `web/bridge/factory_git_test.go`:
  - `TestRestackAbortsCleanlyWhenContextCancelled`: create a real temp repo
    where a rebase conflicts or runs under an already-cancelled / mid-flight
    cancelled context (or test via a small git-wrapper hook / pre-seeded
    conflict state); assert `.git/rebase-merge` does not exist after `Restack`
    returns, the tree is clean on `item.Branch`, and cancellation returns an
    error (not a conflict path list).
  - `TestMergeTargetAbortsCleanlyWhenContextCancelled`: same check for
    `MergeTarget`, verifying `MERGE_HEAD` does not remain on disk and the tree
    stays clean.
- [ ] Add `factoryGitAbortCtx(ctx)` (`context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)`)
  in `web/bridge/factory_git.go` and use it for the diff + `--abort` cleanup in
  `Restack` (`:1216-1217`), `MergeTarget` (`:1327-1328`), and
  `MakeIntegrationBase` (`:1557-1558`).
- [ ] In `Restack` and `MergeTarget`, if `ctx.Err() != nil` when rebase/merge
  exits, still run the detached `--abort` cleanup and return `err` (never
  interpreting a cancelled run as a clean conflict list).
- **Verify** `scripts/test.sh quick ./web/bridge -run 'TestRestack|TestMergeTarget|TestFactoryGit|TestWebIsStdlibOnly'`

## Task 2 — Commit-SHA and local-mirror fallback in `restackHave`

**Files**
- `web/bridge/factory_git.go`
- `web/bridge/factory_git_test.go`

- [ ] Add failing tests in `web/bridge/factory_git_test.go`:
  - `TestRestackHaveFallsBackToDirectSHAFetch`: create a bare `origin` repo
    where `oldBase` is reachable under another ref (or after the parent branch
    moved/was deleted) with `uploadpack.allowAnySHA1InWant=true` (and not on
    `refs/heads/main`); assert `restackHave` fetches `oldBase` into the
    checkout and returns `nil`.
  - `TestRestackHaveFallsBackToLocalMirror`: create a checkout whose `origin`
    no longer advertises `oldBase` (branch deleted and SHA fetch disabled),
    while the local bridge mirror (`mirrorDirForSource`) still holds `oldBase`;
    assert `restackHave` fetches `oldBase` from the local mirror and succeeds.
  - `TestRestackHaveRejectsInvalidSHA`: a non-SHA string never invokes
    direct-SHA `git fetch` and fails cleanly.
- [ ] Update `restackHave` (`web/bridge/factory_git.go:1412-1427`) to try:
  1. local `cat-file -e <sha>^{commit}`,
  2. existing `fetch origin refs/heads/<branch>` when `branch != ""`,
  3. direct `fetch origin <sha>` when `factoryCommitPattern.MatchString(sha)`,
  4. local mirror fetch under `g.fleet.git.mirrorMutex(mirror)`: when the
     mirror exists and holds `<sha>^{commit}`, create a temporary ref in the
     mirror (with `defer` cleanup) and `fetch --no-tags <mirror> <tempRef>`
     into `dir` so standard `git-upload-pack` transfers `<sha>` without needing
     `uploadpack.allowAnySHA1InWant` configured on the mirror,
  returning a descriptive error only if every path fails.
- **Verify** `scripts/test.sh quick ./web/bridge -run 'TestRestackHave|TestRestack|TestFactoryGit|TestWebIsStdlibOnly'`