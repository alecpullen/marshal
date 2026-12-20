# Factory git: detached abort cleanup and commit-SHA/mirror fallback in restack

**Factory key** `factory-recovery-3-git-abort-and-fetch`
**Authored against** `origin/main` at `29ded43f3`.

## Problem

Two bugs in `web/bridge/factory_git.go` wedge worker checkouts and break stacked
restacks:

1. **Cancelled `ctx` prevents `rebase --abort` and `merge --abort`, wedging the
   checkout on disk.**
   In `Restack` (`web/bridge/factory_git.go:1217`), `MergeTarget` (`:1328`), and
   `MakeIntegrationBase` (`:1558`), failure cleanup runs `rebase --abort` /
   `merge --abort` using the caller's `ctx`. When a daemon shutdown, stop, or
   timeout cancels `ctx` while a rebase or merge is mid-flight, the abort command
   immediately fails with `context.Canceled`, leaving `.git/rebase-merge` or
   `MERGE_HEAD` on disk. Every subsequent `Restack`, `MergeTarget`, `Seed`, or
   `Publish` on that checkout then fails with a dirty/mid-operation checkout.
2. **`restackHave` only fetches `refs/heads/<factoryPRBase(item)>`, failing when
   `oldBase` or `newBase` is no longer on that branch tip.**
   In `restackHave` (`web/bridge/factory_git.go:1412-1427`):
   ```go
   if _, err := g.git(ctx, dir, "cat-file", "-e", sha+"^{commit}"); err == nil {
       return nil
   }
   branch := factoryPRBase(item)
   ...
   if _, err := g.fleet.git.runCtx(ctx, dir, cred, "fetch", "origin", "refs/heads/"+branch); err != nil { ... }
   ```
   When a stacked item's parent PR was force-pushed/restacked, or merged and its
   branch deleted (so `factoryPRBase(item)` moved to `main`), `oldBase` is no
   longer reachable from `refs/heads/<branch>`. `restackHave` then fails with
   `factory: base <sha> is not on <branch>`, stalling restack even when the
   commit is fetchable directly by SHA from `origin` or already cached in the
   local bridge mirror.

## Decisions

### D1 — Run abort cleanup with a bounded detached context

Add a small helper in `web/bridge/factory_git.go`:
```go
const factoryGitAbortTimeout = 15 * time.Second

func factoryGitAbortCtx(ctx context.Context) (context.Context, context.CancelFunc) {
    return context.WithTimeout(context.WithoutCancel(ctx), factoryGitAbortTimeout)
}
```
Use `factoryGitAbortCtx(ctx)` for:
- `git diff --name-only -z --diff-filter=U` and `git rebase --abort` in
  `Restack` (`:1216-1217`),
- `git diff --name-only -z --diff-filter=U` and `git merge --abort` in
  `MergeTarget` (`:1327-1328`),
- `git diff --name-only -z --diff-filter=U` and `git merge --abort` in
  `MakeIntegrationBase` (`:1557-1558`).

Also, if `ctx.Err() != nil` after aborting in `Restack` / `MergeTarget`, return
the original error (not a fake conflict list) so cancellation is never mistaken
for a merge conflict.

### D2 — Add exact-SHA and local-mirror fallback in `restackHave`

Extend `restackHave` (`web/bridge/factory_git.go:1412-1427`):
1. Fast path: `git cat-file -e <sha>^{commit}` succeeds → return `nil`.
2. Existing branch fetch: when `branch := factoryPRBase(item)` is non-empty,
   `fetch origin refs/heads/<branch>` and re-check `cat-file -e`. If the fetch
   fails or still lacks `sha`, continue to fallbacks rather than failing
   immediately.
3. Direct commit-SHA fetch: when `factoryCommitPattern.MatchString(sha)`, try
   `git fetch origin <sha>` (modern GitHub/Gitea/git servers support
   `uploadpack.allowReachableSHA1InWant` / `allowAnySHA1InWant`) and re-check
   `cat-file -e`.
4. Local mirror fallback: if `g.fleet.mirrorDirForSource(item.RepoID)` exists,
   acquire `g.fleet.git.mirrorMutex(mirror)` and verify `<sha>^{commit}` exists
   in the mirror; if so, create a short-lived temporary ref inside the mirror
   (e.g. `refs/marshal-fetch/<item.ID>-<short>` with `defer` deletion) and run
   `git fetch --no-tags <mirror> <tempRef>` into `dir` so standard `git-upload-pack`
   transfers `<sha>` without requiring `uploadpack.allowAnySHA1InWant` on the
   local mirror, then re-check `cat-file -e`.
5. Only if all strategies fail, return the clear error naming `sha` and `branch`.

## Constraints

- `web/` stays standard library only (`TestWebIsStdlibOnly`).
- Validate `sha` with `factoryCommitPattern` before passing it to `git fetch`
  so no arbitrary ref or flag can ever be injected.
- No wire contract or journal schema changes.
- All existing `web/bridge/factory_git_test.go` and `factory_restack*_test.go`
  tests remain green.