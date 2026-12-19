# Factory polish 7: a review of a moved head starts a fresh reviewer

Factory: `key: factory-polish-7-stale-reviewer-checkout`, `needs: []`,
`notAlongside: []`.

Make the derivation derive a fresh reviewer `spawn` when the reviewer worker's
checkout does not stand on the head the round's review must read (R20), instead
of resuming the reviewer whose checkout still stands on the replaced head.

- **Design:** [../feature-spec.md](../feature-spec.md): finding F21,
  requirement R20, decision D9.
- **Authored against:** `main` at `2dbe66184`.
- **Executed as:** one commit per task, `factory-polish-7: task N — <title>`.

Re-read every anchor below on `main` before starting.

---

## Findings

1. **`web/bridge/factory_controller.go`.**
   - `factoryRoundReviewOfAnOlderHead` is 3288–3305. It is consumed in the
     reviewer-parked join at 2458–2472:
     `case factoryRoundReviewOfAnOlderHead(i, *r): kind = "review"; role = "reviewer"`.
   - At 2901–2911 a `review` whose reviewer worker is parked becomes `resume`
     of that worker (`kind, role, round = "resume", "reviewer", 0`), unless its
     route changed (then `spawn`).
   - After a resume of a reviewer, `case "create_pr", "resume"` (2130–2141)
     derives `kind = "review"; role = "reviewer"` again.
   - `factoryNextBased` (1253–1266) sets `e.ExpectedHead = r.HeadSHA` (1263) —
     the head the round stands on, which is the head the review must read.
   - `factoryAdoptForwardHead` is called at 1801 (`pr_head_adopted`):
     `factory_adopt_head.go:171–177` → `factoryHeadAdopted` (148–157) →
     `factoryRoundAdoptsHead` (121–133) moves the round's head onto the adopted
     head and clears the round's review-carried marker. The same head move is a
     restack that carried no review (`CarriedReviewFrom` empty).
   - The adopted-head draft path (ready items) already does it the right way:
     after the draft it derives `kind, role = "spawn", "reviewer"` (2624, 2639)
     — a fresh reviewer whose checkout is cut at the adopted head.
2. **`web/bridge/factory_workers.go`.**
   - `Spawn` cuts a reviewer's checkout at the round head: 228–235
     (`ref = item.Rounds[len(item.Rounds)-1].HeadSHA`) and the `SpawnOptions`
     `Ref: ref` (about 250–255).
   - Nothing moves it afterwards: `resetReviewerCheckout` (953–…) returns early
     when the checkout is clean and only resets dirty paths to
     `effect.ExpectedHead`; `fleet.resume` (`fleet.go:3685–3780`, the target of
     `factoryLocalHost.Resume`) restores the runtime on the retained checkout.
   - `completeWorkerTurn` refuses a reviewer whose observed checkout head is
     not the effect's expected head: 448–449 and 1592–1593 (`factory: reviewer
     checkout head changed`). `Execute`'s deferred wrap (598–604) records the
     refusal as `ErrFactoryUncertain`, so the effect completes uncertain and
     the item stops in a `recovery` decision.
3. **Evidence (this box, 2026-12-18).**
   - Item `757d30071914…` (Factory polish 2): `pr_head_adopted`
     `eccbc9e3` → `6e231b5a` at 03:17:25Z; resume effect `-19` (reviewer
     `86540d4cf2…`, expectedHead `6e231b5a`) completed 03:26:19Z; review `-20`
     (expectedHead `6e231b5a`) went uncertain; recovery decision `factory:
     reviewer checkout head changed` at 03:32:43Z, re-raised 06:11:31Z after
     the turn was collected. The item's status reported the reviewer checkout
     still at `eccbc9e3`.
   - Item `82e0d1360ec0…` (Multi-host factory 5): `pr_head_adopted`
     `1e70ae42` → `27eb00e0` at 03:34:21Z; resume `-39`; review `-40`; the same
     uncertainty at 03:48:58Z.
   - Item `23b5504399d6…` (Studio polish 3) stopped separately on
     `worker_failed` ("a later implementer round report requires a round note…")
     — a worker report omission, not this finding.
4. **Tests.** `TestReviewOfAnOlderHeadDoesNotClearTheNewHead`
   (`factory_review_beside_ci_test.go:144–176`) currently accepts
   `e.Kind == "review"` or a reviewer `resume` for the older-head case.
   `TestFactoryReadyItem…` in `factory_head_adopt_ready_test.go:100–120` shows
   the fixture and the expectation for the ready-item adopted-head spawn
   (`e.Kind == "spawn" && e.WorkerRole == "reviewer"`).

## Contracts

No exported types and no contract or Dart change. The controller only needs a
small read of the journal: the reviewer worker's spawn effect
(`w.SpawnEffectID`) records `ExpectedHead` = the head its checkout was cut at.

---

## Task 1: a review of a head the reviewer checkout does not stand on spawns a fresh reviewer

**Goal.** When `deriveFactoryEffect` derives a `review` for role reviewer and
the newest reviewer worker's checkout was cut at a head other than the round's
head (`r.HeadSHA`), the derived effect is `spawn` for role reviewer (a fresh
reviewer with a checkout at the round head) instead of `review` (and therefore
not a `resume` of that worker). When the spawn effect is missing or its
`ExpectedHead` is empty, today's behaviour is kept. A reviewer whose checkout
does stand on the round head is still reviewed/resumed as today.

**Files.** `web/bridge/factory_controller.go`,
`web/bridge/factory_review_beside_ci_test.go` (update),
`web/bridge/factory_head_adopt_test.go` (new test).
Maybe: helper in `factory_controller.go` next to `factoryWorker` (710).

**Steps.**

1. In `factory_controller.go`, add a helper next to `factoryWorker` (710):

   ```go
   // factoryReviewerStandsAt reports whether the item's newest reviewer worker's
   // checkout stands on head: the head its spawn effect recorded.
   func factoryReviewerStandsAt(i FactoryItem, w *FactoryWorker, head string) bool {
       if w == nil || w.SpawnEffectID == "" || head == "" {
           return true
       }
       for n := len(i.Effects) - 1; n >= 0; n-- {
           e := i.Effects[n]
           if e.ID != w.SpawnEffectID {
               continue
           }
           return e.ExpectedHead == "" || e.ExpectedHead == head
       }
       return true
   }
   ```

2. In `deriveFactoryEffect`, replace the 2901–2911 block:

   ```go
   if kind == "review" {
       if w := factoryWorker(i, "reviewer"); w != nil {
           head := ""
           if n := len(i.Rounds); n > 0 {
               head = i.Rounds[n-1].HeadSHA
           }
           switch {
           case !factoryReviewerStandsAt(i, w, head):
               // The reviewer's retained checkout stands on a head the round has
               // left (a forward head adoption, or a restack that carried no
               // review): review the head the round stands on with a fresh
               // reviewer cut at it (D9), as the adopted-head draft path does.
               kind, role, round = "spawn", "reviewer", 0
           case w.ApprovalRevision != ... && factoryReviewerRouteChanged(...):  // existing route-change spawn
               kind, role, round = "spawn", "reviewer", 0
           case w.Parked:
               kind, role, round = "resume", "reviewer", 0
           }
       }
   }
   ```

   Keep the existing route-change arm exactly as today (it is behind the
   `len(i.Approvals) > 0` guard; preserve that).

3. Leave `completeWorkerTurn`'s refusal (448–449, 1592–1593) and the
   `factoryRoundReviewOfAnOlderHead` branch at 2465 untouched: they stay the
   guard; the derivation now never hands a moved head to a stale reviewer.

4. Tests.
   - Update `TestReviewOfAnOlderHeadDoesNotClearTheNewHead`
     (`factory_review_beside_ci_test.go:144–176`): give the reviewer worker a
     spawn effect carrying `ExpectedHead` = the old head (e.g. append a `spawn`
     effect `{ID: <worker.SpawnEffectID>, Kind: "spawn", Status: "completed",
     ExpectedHead: "oldhead"}` to `i.Effects`, keep `w.SpawnEffectID` naming
     it), then expect `e.Kind == "spawn" && e.WorkerRole == "reviewer" &&
     e.ExpectedHead == "newhead"` instead of review/resume. Keep the
     not-`set_ready` / not-`ready` assertions.
   - New `TestAdoptedHeadReviewSpawnsFreshReviewer` (in
     `factory_head_adopt_test.go`): start from a parked round whose reviewer
     was spawned at the pre-adoption head (spawn effect `ExpectedHead` = old),
     drive a forward head adoption (`forwardHead` fixture in
     `factory_head_adopt_ready_test.go` / `adoptedRepairObservation` in
     `factory_restack_conflict_loop_test.go:138`), pass CI on the adopted head,
     and assert the derived effect is `spawn` role reviewer with
     `ExpectedHead` = the adopted head (not `review`/`resume`).
   - Add a same-head control: a parked reviewer whose spawn effect
     `ExpectedHead` equals the round head still derives `review`/`resume`.

**Verify.**

```bash
go test ./web/bridge -run 'TestReviewOfAnOlderHead|TestAdoptedHeadReview|TestFactoryHeadAdopt' -count=1
```

Fails before the change (the older-head case derives `review`/`resume`) and
passes after.

---

## Final verification

```bash
gofmt -l web/bridge
go vet ./web/bridge/...
go test ./web/bridge/... -count=1
```

`gofmt -l` prints nothing and every test passes.

**Integration notes.**

- If factory-polish 3 (controller decisions) has landed, re-read 2458–2472 and
  2901–2911: it changes the same function's decision arms but not this block.
- The two items already stopped on this refusal (Factory polish 2
  `757d3007…`, Multi-host factory 5 `82e0d136…`) need the person's `retry`
  once this is merged; retrying before it lands re-derives the same
  `resume`+`review` and the same uncertain outcome.
- No contract, Dart or Studio change.
