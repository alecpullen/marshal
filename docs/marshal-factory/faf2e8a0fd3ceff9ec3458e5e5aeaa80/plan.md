# One failed read does not take back a ready pull request — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Factory key** `factory-ready-read-failure`
**Needs:** nothing.
**Base commit:** `main` at `e014bd7ad` (#884). Anchors were checked there.
**Skill:** `marshal-writing-plans`

## Goal

An observation's failed `git ls-remote` carries git's own words, and a ready item waits out a failure the factory cannot sort (R1–R4).

## Non-goals

Clones, fetches, pushes and `factoryGit.remoteHead`; the length of the window; the *Check again* and *Retry* commands.

## Assumptions (verified at the base)

- `gitRunner.runCtx` (`web/bridge/git.go`) answers git's combined output beside an error that does not hold it. Its `exec` field is the
  tests' stand-in for git, and is given no context.
- An observation reads the remote in two places in `web/bridge/factory_effects.go`: the item's branch in `Observe`, and
  `Fleet.targetHead`. `targetHead` has other callers too.
- `classifyObservationFailure` and `factoryTransientFailure` (`web/bridge/factory_forge_errors.go`) sort a failure by its text when it
  has no better type. The text of a refused sign-in wins over the text of a network fault.
- `FactoryController.observeFor` (`web/bridge/factory_controller.go`) turns `observePermanent` into `observeTransient` for an item where
  `factoryNotStarted(i)` holds, unless `factoryForgeRefused(failure)`.
- `monitorReadyOnce` and the scheduler's tick both read a ready item through `observeFor`, and neither advances it on
  `observeTransient`. `transientObservation` raises `ci_unavailable` once `factoryTransientWindow` has passed.
- `web/bridge/factory_forge_resilience_test.go` has `newResilienceFixture`, `resilienceItem`, `x.tick`, `x.item`, `x.clock.advance` and
  `x.f.setScript`. `TestFactoryQueuedItemWaitsOutAnUnclearReadFailure` is the model for the tests of R2.

## Contracts

`web/bridge/git.go`:

```go
// gitFailureDetailLimit is the most of what git printed an error may carry.
const gitFailureDetailLimit = 400

// remoteRef reads the commit branch has at url, and "" when url has no such
// branch. A failure ends with what git printed, so a caller can tell a network
// fault from a refusal (factory-ready-read-failure R1).
func (g *gitRunner) remoteRef(ctx context.Context, cred Credential, url, branch string) (string, error)

// gitFailureDetail is the end of what git printed, on one line, at most
// gitFailureDetailLimit bytes, with the name and password removed from every
// address in it.
func gitFailureDetail(out []byte) string
```

`web/bridge/factory_controller.go`:

```go
// factoryWaitsOutUnclear reports whether a failed read this pass cannot sort is
// waited out for i: an item that has not started, which has nothing to lose,
// and a ready one, whose pull request must not go back to draft for a fault
// that says nothing about it (factory-ready-read-failure R2).
func factoryWaitsOutUnclear(i FactoryItem) bool
```

## Task 1: A failed read of the remote says why

**Goal:** R1.

**Files:** `web/bridge/git.go`, `web/bridge/git_remote_ref_test.go` (new), `web/bridge/factory_effects.go`.

**Steps:**
1. Add `remoteRef`. It runs `ls-remote <url> refs/heads/<branch>` through `runCtx` with an empty folder, and reads the answer as
   `targetHead` does now: two fields, the second the full ref. On an error it answers `fmt.Errorf("%w: %s", err, detail)`, or the error
   alone when there is no detail. The error of `runCtx` names the address as it was given; remove a name and password from that as well,
   and keep the error's chain, so `errors.Is` still finds a cancelled context.
2. When `ctx` has ended, answer an error that `errors.Is` matches to `ctx.Err()`: a killed git says only `signal: killed`.
3. `gitFailureDetail` joins lines with a space, keeps the end when it cuts, and never cuts inside a character.
4. Use `remoteRef` in `Observe` and in `targetHead`. What each does with an absent branch stays the same.

**Tests** (`git_remote_ref_test.go`, with the `exec` field):
- `TestRemoteRefReadsTheBranch`, `TestRemoteRefOfAnAbsentBranchIsEmpty`.
- `TestRemoteRefFailureIsSortedByItsWords`: git prints `fatal: unable to access 'https://x/': Could not resolve host: x`, and
  `classifyObservationFailure` answers `observeTransient`; it prints `fatal: Authentication failed for 'https://x/'`, and the answer is
  `observePermanent`.
- `TestRemoteRefHidesAPassword`: `https://name:word@host/r` in the output and in the address given; the error holds neither `name` nor
  `word`, and still names `host`.
- `TestGitFailureDetailIsShort`: 10,000 bytes with characters of more than one byte.

**Verify:** `go test ./web/bridge/ -run 'RemoteRef|GitFailureDetail|TargetHead' -count=1`

**Commit:** `factory-ready-read-failure: task 1 — a failed remote read says why`, trailer `Plan-step: 1`

## Task 2: A ready item waits it out

**Goal:** R2, R3, R4.

**Files:** `web/bridge/factory_controller.go`, `web/bridge/factory_forge_resilience_test.go`, `web/bridge/factory_forge_errors.go`.

**Steps:**
1. Add `factoryWaitsOutUnclear`: `factoryNotStarted(i) || i.State == "ready"`.
2. In `observeFor` use it in place of `factoryNotStarted(i)`. Keep the other two parts of the condition, `r.err == nil` and
   `!factoryForgeRefused(failure)`, and bring the comment up to date.
3. Leave `AdvanceFactory` as it is: a refusal still reaches it.
4. Correct the comment on `factoryTransientFailure`, which says an error it does not recognise raises a decision at once: name the items
   for which it does not.

**Tests** (`factory_forge_resilience_test.go`):
- `TestFactoryReadyItemWaitsOutAnUnclearReadFailure`: `git ls-remote: exit status 128` once, through the tick and through
  `monitorReadyOnce`; the item is `ready`, has no decision and no `set_draft`, and its version has not changed.
- `TestFactoryReadyItemAsksOnceAnUnclearFailurePersists`: after the window it asks `ci_unavailable`, with no `set_draft`; a read that
  succeeds clears it and the item is `ready` again.
- `TestFactoryReadyItemStillActsOnARefusal`: a `forgeAPIError` with status 404 derives `set_draft`, as before.
- `TestFactoryReadyItemStillActsOnChangedChecks`: a read that succeeds with failed checks derives `set_draft`, as before.

  An existing test that expects an unclear failure to revoke readiness through the controller now expects the wait; name it in the
  report. Tests that call `AdvanceFactory` directly do not change.

**Verify:** `go test ./web/bridge/ -run 'Factory.*(Ready|Readiness|Unclear|Transient|Unreadable)|ClassifyObservation' -count=1`

**Commit:** `factory-ready-read-failure: task 2 — a ready item waits out an unclear failure`, trailer `Plan-step: 2`

## Final verification

- `gofmt -l web` prints nothing; `go vet ./web/... ./cmd/webbridge`
- `go test ./web/... ./cmd/webbridge -count=1`

## Integration note

Nothing to set up. An item that already asks *The pull request's readiness was revoked* keeps its question; *Retry* reads its checks
again.
