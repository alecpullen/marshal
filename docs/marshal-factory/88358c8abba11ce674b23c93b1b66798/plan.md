# The factory's git commands do not trip each other: plan

**Goal:** the daemon's read-only git commands stop taking the index lock, and an aborted rebase or merge is finished even when the lock is briefly held.
**Spec:** `docs/factory-git-lock-collision/feature-spec.md`
**Factory key:** `factory-git-lock-collision`
**Needs:** none
**Base commit:** `b0cc1b2114f1583ef85fe31c6ddade0d3a23d572`
**Non-goals:** never remove a lock file; no change to what a failed restack derives, to recovery, or to any message, contract field or screen.

**Assumptions, verified at the base:**

- Every factory git command goes through `gitRunner.runCtx` or `runCtxStderr`, whose environment is `gitEnv` (`web/bridge/git.go`). `gitEnv` sets no `GIT_OPTIONAL_LOCKS`.
- `GIT_OPTIONAL_LOCKS=0` makes git skip only the locks it can do without, such as the index refresh of `git status`. `rebase`, `merge`, `commit` and `reset` still lock.
- `factoryGitAbortCtx` gives an abort its own context with `factoryGitAbortTimeout`. In `web/bridge/factory_git.go` one site runs `rebase --abort` (in `Restack`) and others run `merge --abort`. Each discards the result.
- `runCtx` returns git's output with its error, and `g.raw` passes both on.
- `newRestackFixture`, `restackImplementer` and `onNeedBranch` in `web/bridge/factory_git_test.go` build a real dependent checkout and its need; `TestRestackAbortsCleanlyWhenContextCancelled` shows a conflicting restack and wraps `runner.exec` to act between commands.

Commit each task with the subject `factory-git-lock-collision: task N — <title>` and the trailer `Plan-step: N`.

## Contracts

```go
// web/bridge/factory_git.go

// factoryGitAbortRetry is how long an abort waits before it tries again while
// another git command holds the index lock.
const factoryGitAbortRetry = 200 * time.Millisecond

// abort runs `git <operation> --abort` in dir, trying again while the index
// lock is held and until ctx ends. It logs an abort that did not happen.
// Operation is "rebase" or "merge".
func (g *factoryGit) abort(ctx context.Context, dir, operation string)

// factoryIndexLocked reports whether git's output says the index lock is held.
func factoryIndexLocked(out []byte) bool
```

## Task 1: Take no optional lock

**Goal:** reading a checkout cannot fail a write in it.
**Files:** `web/bridge/git.go`, and the test file beside it that covers `gitEnv` or `runCtx`

**Steps:**

1. Add `"GIT_OPTIONAL_LOCKS=0"` to the fixed variables `gitEnv` starts with, with a comment that says why.
2. Update a test that compares the whole environment, if one does.

**Tests:**

- `TestGitEnvTakesNoOptionalLocks`: the environment holds the variable for no credential, a token and an SSH key.
- `TestGitStatusLeavesTheIndexAlone`: in a temporary repository, after a tracked file's modification time changes and its content does not, `git status` through `runCtx` leaves the bytes of `.git/index` unchanged.

**Verify:** `go test ./web/bridge -run 'GitEnv|GitStatus'`

## Task 2: Finish an abort that meets the lock

**Goal:** a checkout is not left in the middle of a rebase or merge.
**Files:** `web/bridge/factory_git.go`, `web/bridge/factory_git_test.go`

**Steps:**

1. Add `factoryIndexLocked`: true when the output holds `index.lock` and `File exists`.
2. Add `abort`. It runs the command through `g.raw`. On an error whose output `factoryIndexLocked` accepts, it waits `factoryGitAbortRetry` and tries again until `ctx` ends. Any other error ends it at once. Log a failure as a warning with the directory's base name, the operation, and the output passed through `factoryMaskError`.
3. Use it at every site in this file that runs `rebase --abort` or `merge --abort`, with the same abort context.

**Tests** (in `factory_git_test.go`):

- `TestAbortWaitsForTheIndexLock`: a conflicting restack whose first `rebase --abort` meets a real `.git/index.lock`, which the test removes after that attempt. The checkout ends clean on the item's branch at its old head, with no `.git/rebase-merge`.
- `TestAbortGivesUpWhenTheLockStays`: with a short context and a lock that stays, `abort` returns and the lock file is still there.
- `TestAbortDoesNotRepeatAnotherFailure`: an abort with nothing to abort runs git once.

**Verify:** `go test ./web/bridge -run 'Abort|Restack|MergeTarget'`

## Final verification

- `gofmt -l web` prints nothing; `go vet ./web/...` is clean.
- `go test ./web/bridge/...`

## Integration note

Live at the next restart of the daemon. An item already stopped this way still needs its rebase aborted by hand.
