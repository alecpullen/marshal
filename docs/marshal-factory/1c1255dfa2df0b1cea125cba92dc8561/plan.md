# Factory publish never rewinds a branch — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md)
**Factory key** `factory-publish-no-rewind`
**Needs** None.
**Not alongside** None.
**Authored against** `main` at `f58a6a932`. Re-find the anchors on your base.
**Skill:** `marshal-writing-plans`

## Goal

A publish never moves the delivery branch backwards, and an implementer's
checkout is brought onto an adopted head before its next round.

## Assumptions

- In `web/bridge/factory_git.go`:
  - `publish(ctx, item, worker, expectedRemote, lease)` checks the checkout is
    clean and on its own branch, then calls
    `pushAt` → `pushRefAt(ctx, dir, "HEAD", …)`;
  - `pushResult` and `pushHostResult` also end in `pushRefAt`;
  - `pushRefAt` reads `remote := g.remoteHead(…)` and returns early when
    `remote == head`. It errors when `remote != expectedRemote`, then sets
    `lease = true` when `!g.descends(ctx, dir, expectedRemote, head)`, and
    pushes;
  - `g.descends(ctx, dir, ancestor, head)` wraps
    `merge-base --is-ancestor` (around line 956).
- `factory_publish_recovery.go`'s `pushPublishTarget` already requires the
  target to descend from the expected head; leave it.
- In `web/bridge/factory_adopt_head.go`: `factoryHeadAdopted`,
  `factoryRoundAdoptsHead` and `factoryRealignAdoptedRound`.
- The publish effect's error path journals an outcome with `Error`. Find how
  the controller maps a publish error to a decision:
  `grep -n 'Kind == "publish"' web/bridge/factory_controller.go`.
- Prompt sections are built in `buildFactoryPrompt` (`factory_workers.go`).

## Task 1: refuse a rewind

**Files:**
- `web/bridge/factory_git.go`
- `web/bridge/factory_git_rewind_test.go` (new)

**Steps:**
1. Add `var errFactoryPublishRewind = errors.New("factory: publish would
   rewind the delivery branch")`.
2. In `pushRefAt`, after the `remote == head` early return and before the
   `expectedRemote` comparison: if `remote != ""` and
   `g.descends(ctx, dir, head, remote)` (the head is an ancestor of the
   remote), return
   `fmt.Errorf("%w: the checkout stands on %s, an ancestor of %s; publishing it would discard %d commits", errFactoryPublishRewind, short(head), short(remote), n)`.
   `n` comes from `rev-list --count head..remote`; if that fails, say
   "commits" without the number.
3. Make sure `descends` fetches or reads `remote` locally first: `remoteHead`
   reads it via `ls-remote`, and the object may be missing. Run
   `fetch --no-tags origin <branch>` before the check when
   `cat-file -e remote^{commit}` fails. If the object still can't be read,
   don't assume a rewind; fall through to today's behaviour.

**Tests** (with real git repos in `t.TempDir()`; follow the existing
`factory_git` test helpers):
- `TestPublishRefusesAncestorHead`: the remote is A→B→C and the checkout is
  at A. The error wraps `errFactoryPublishRewind`, and the remote is still at
  C.
- `TestPublishDivergedStillLeased`: the checkout is at A→D, and the leased
  push replaces C.
- `TestPublishDescendantFastForwards`.

**Verify:** `go test ./web/bridge -run 'Publish' -count=1` passes.

## Task 2: a refused rewind goes back to the implementer

**Files:**
- `web/bridge/factory_controller.go`, the publish outcome handling
- `web/bridge/factory_workers.go` (prompt section)
- tests next to the existing publish outcome tests

**Steps:**
1. When a publish effect's error wraps `errFactoryPublishRewind`:
   - record the outcome as confirmed failed (no uncertainty);
   - append `publish_rewind_refused`, with the message;
   - derive the next step as the implementer's resume, the same as a
     `worker_failed` publish repair, without raising a person decision;
   - don't count it towards `not_converging`: mark the round's cause
     `publish_rewind`, or whatever the convergence counter skips (find it with
     `grep -n not_converging`).
2. Add a prompt section when the last publish was refused this way: "The
   delivery branch is at <remote>, ahead of your checkout at <head>. Run
   `git fetch origin && git merge --ff-only origin/<branch>`, or merge it if
   you have commits of your own, then finish."

**Tests:**
- `TestPublishRewindRefusedResumesImplementer`
- `TestPublishRewindNotCountedForConvergence`

**Verify:** `go test ./web/bridge -run 'PublishRewind' -count=1` passes.

## Task 3: fast-forward the checkout onto an adopted head

**Files:**
- `web/bridge/factory_git.go` (a new `syncAdoptedHead`)
- the resume or implement dispatch path in `factory_workers.go`, wherever a
  worker's turn prompt is sent
- tests

**Steps:**
1. Add
   `func (g *factoryGit) syncAdoptedHead(ctx, item, worker) (moved bool, err error)`:
   - read the checkout state;
   - if the branch is `item.Branch`, the tree is clean, `head !=
     adopted` (`adopted` is the last PR's `HeadSHA`), and `head` is an
     ancestor of `adopted`: fetch, then `merge --ff-only adopted`, and return
     `moved`;
   - otherwise return `false, nil`.
2. Call it before sending an implementer's resume or implement prompt. When
   it moved the checkout, append a `checkout_synced` event. When it couldn't
   (not an ancestor, or dirty), add the prompt section from Task 2 instead.

**Tests:**
- `TestResumeSyncsAdoptedHead`: an adopted head two commits ahead; after the
  resume the checkout is at the adopted head, and a publish pushes nothing.
- `TestResumeDirtyCheckoutGetsPromptInstead`.

**Verify:** `go test ./web/bridge -run 'SyncsAdopted|DirtyCheckout' -count=1`
passes.

## Final verification

```bash
gofmt -l web/ | (! grep .)
go vet ./web/...
go test ./web/bridge/... -count=1
```
