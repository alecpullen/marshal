# Factory polish 4: a restack on a moved base, and a base that could not be made

Factory: `key: factory-polish-4-restack-basis`, `needs: []`, `notAlongside: []`.

Make the restack rule judge the journal's base rather than the forge's word
(R4), make a restack that could not build its new base re-plan and be
answerable with `drop_need` (R5), and make the integration-branch push refuse a
foreign move instead of overwriting it (R6).

- **Design:** [../feature-spec.md](../feature-spec.md): findings F4–F6,
  requirements R4–R6, decisions D4–D5.
- **Authored against:** `main` at `2dbe66184`.
- **Executed as:** one commit per task, `factory-polish-4: task N — <title>`.

Re-read every anchor on `main` before starting. If factory-polish 1 has landed
(it adds `NeedIDs` and a `need_conflict` branch in `factoryDecisionNamesNeed`),
keep its `NeedIDs` handling and add only what is missing here.

---

## Findings

1. **`web/bridge/factory_stack.go`.**
   - `factoryRestackDue` is 363–401. The conflicting branch is 382–400:
     after the `factoryRestackRepair(factoryLastEffect(i))` check, only
     `i.Stack.Kind == factoryStackTarget && o.TargetHead != "" && o.TargetHead
     == i.BaseSHA` (397–399) falls through to `factoryRestackNeeded`; every
     other case reaches `return true` (400) — need/integration kinds always,
     and target when `o.TargetHead == ""`.
   - `factoryRestackNeeded` is 315–355; it compares each recorded need's
     `HeadSHA` with the current head and its `Merged` flag with the need's
     state, and with `view == nil` falls back to `observedBase != i.BaseSHA`.
   - `factoryRestackRepairPending` is 450; `factoryStackedConflictPersists` is
     681 (the existing terminal "the conflict persists after a restack" stop).
   - `factoryStackPlan` is 125; `factoryStackHeads` answers recorded unmerged
     heads.
2. **`web/bridge/factory_controller.go`.**
   - `CompleteFactoryEffect` restack branch: `if e.Kind == "restack"` at 3584;
     the `outcome.BaseSHA == ""` path is 3585–3590:
     `factoryDecision(&i, "need_conflict", outcome.Error, now); return i, nil`
     — leaving `i.Stack` (State `factoryStackRestacking`) in place.
   - `deriveFactoryEffect`: the restack plan block is guarded by `if restack &&
     i.Stack.State != factoryStackRestacking` at 1662; the `case "restack"`
     branch of the last-effect switch is at 2044, and its `BaseSHA == ""` arm
     returns nil ("the decision the effect raised is the person's to answer")
     around 2055–2072.
3. **`web/bridge/factory_effects.go`.** `case "restack"` is 854–930; the
   stackConflict return is 869–878 (`out.StackConflict = conflict;
   out.Error = factoryStackConflictReason(nil, *item.Stack, conflict);
   out.Confirmed = true`).
4. **`web/bridge/factory_queue.go`.** `factoryDecisionNamesNeed` is 489–497:
   it accepts only `d.Kind == "need_failed"`.
5. **`web/bridge/factory_git.go`.** `publishIntegrationBase` is 1502–1521; the
   `default:` branch at 1514–1515 is
   `_, err = g.fleet.git.PushLease(dir, branch, remote, cred)`.
6. **Tests.** `web/bridge/factory_stack_test.go` holds `newStackFixture`,
   `queue`, `branch`, `ready`, `merged`, `schedule`, and
   `TestFactoryConflictingNeedsAskThePerson`; `web/bridge/factory_restack_conflict_loop_test.go`
   holds `stackedOnMergedNeed` (target-kind only).
   `web/bridge/factory_sources_refresh_http_test.go` is unrelated.

## Contracts

New helper in `web/bridge/factory_stack.go`:

```go
// factoryRestackConflictNeedIDs names the needs whose recorded heads are the
// conflicting ones, in the order the stack records them.
func factoryRestackConflictNeedIDs(i FactoryItem, heads []string) []string
```

No contract field change is required for this plan (it uses the existing
`FactoryDecision.NeedID`); if `FactoryDecision.NeedIDs` exists when this is
executed, set it beside `NeedID` with the same slice.

---

## Task 1: The conflicting word restacks only a base that moved

**Goal.** `factoryRestackDue` in its `conflicting` branch returns true only
when the journal (or a readable target head) says the base moved, for every
stack kind.

**Files.** `web/bridge/factory_stack.go`,
`web/bridge/factory_restack_conflict_loop_test.go`.

**Steps.**

1. In `factoryRestackDue`, replace the target-only guard and the trailing
   `return true` (lines 385–400 region) with:

   ```go
   if o.PR.Mergeable == "conflicting" {
       // A rebase git could not apply is answered by the implementer's turn,
       // not by the same rebase again (unchanged).
       if factoryRestackRepair(factoryLastEffect(i)) {
           return factoryRestackNeeded(view, i, o.PR.BaseSHA, nil)
       }
       // The forge's word says the merge conflicts, not that the base moved.
       // A target stack stands on that branch's head, so a readable target
       // head that differs is news; everything else rests on the journal.
       if i.Stack.Kind == factoryStackTarget && o.TargetHead != "" && o.TargetHead != i.BaseSHA {
           return true
       }
       return factoryRestackNeeded(view, i, o.PR.BaseSHA, nil)
   }
   ```

   Keep the comment above the function accurate: the forge's word alone no
   longer restacks a need or integration stack.
2. Add `TestFactoryConflictingWordRestacksOnlyAMovedBase` to
   `factory_restack_conflict_loop_test.go`: build a stacked item of each kind
   (`factoryStackNeed`, `factoryStackIntegration`, `factoryStackTarget`) whose
   PR observation has `Mergeable: "conflicting"`, assert `factoryRestackDue`
   is false when the recorded need heads equal the current heads and
   `o.TargetHead` is either empty or equal to `i.BaseSHA`; then move one need
   head (or set `o.TargetHead` different for target) and assert true. Also
   assert that after a completed restack that returned the unchanged head, a
   second `AdvanceFactory` pass derives no restack.

**Verify.**

```bash
go test ./web/bridge -run 'TestFactoryConflictingWordRestacksOnlyAMovedBase|TestFactoryRestack|TestFactoryConflicting' -count=1
```

Passes. Before the change the unchanged-base cases return true and re-derive a
restack on the next pass.

---

## Task 2: A restack that could not make its base re-plans and names its needs

**Goal.** When `outcome.BaseSHA == ""` on a restack, the item's stack is
cleared, the raised `need_conflict` decision names the conflicting need(s) in
`NeedID`, `factoryDecisionNamesNeed` accepts a `need_conflict` decision that
names the need, and the derivation re-plans from `factoryStackPlan` once the
decision is answered.

**Files.** `web/bridge/factory_stack.go`, `web/bridge/factory_controller.go`,
`web/bridge/factory_queue.go`, `web/bridge/factory_stack_test.go`.

**Steps.**

1. Add `factoryRestackConflictNeedIDs(i, heads)` to `factory_stack.go` beside
   `factoryStackNeedOf`: for each `head` in `heads`, find the `i.Stack.Needs`
   entry with `HeadSHA == head` and append its `ItemID`.
2. In `CompleteFactoryEffect`'s `if e.Kind == "restack"` block
   (`factory_controller.go:3584`), on the `outcome.BaseSHA == ""` path:
   - clear the plan: `i.Stack = nil` (so `factoryRestackDue` returns false and
     the derivation's last-effect `case "restack"` runs);
   - build `needs := factoryRestackConflictNeedIDs(i, outcome.StackConflict)`
     **before** clearing `i.Stack`;
   - call `factoryDecision(&i, "need_conflict", outcome.Error, now)` as today,
     then, when `i.Decision != nil && len(needs) > 0`, set
     `i.Decision.NeedID = needs[0]` (and `NeedIDs = needs` if the field exists).
3. In `deriveFactoryEffect`'s `case "restack"` (`factory_controller.go:2044`),
   in its `last.Outcome.Error != "" && last.Outcome.BaseSHA == ""` arm
   (2055–2072), before the final `return i, nil, nil` (after the
   `factoryRestackRepairBefore` check), add the re-plan:

   ```go
   if i.Stack == nil {
       // The base could not be made and the plan went with it: re-plan from
       // the needs the journal holds now (factory-polish D5).
       plan, _, err := factoryStackPlan(view, i)
       switch {
       case errors.Is(err, errFactoryNeedPending):
           i.State = "checking"
           return i, nil, nil
       case err != nil && view == nil:
           return i, nil, nil
       case err != nil:
           factoryDecision(&i, "need_conflict", factoryNeedBlockReason(view, err), now)
           return i, nil, nil
       default:
           plan.State = factoryStackRestacking
           i.Stack = &plan
           kind, role = "restack", "implementer"
       }
   }
   ```

   (`view` and `errors` are in scope in `deriveFactoryEffect`; mirror the
   error switch at 1662–1702.) When this branch sets `kind`, it must fall
   through the rest of the derivation as a restack (the existing trailing
   `if restack && !restackDeferred` pre-switch block has already run by then;
   set `kind, role` here and use a `break` out of the `case`, as the `update`
   arm does at ~2100).
4. In `factory_queue.go:489` `factoryDecisionNamesNeed`, accept a
   `need_conflict` decision that names the dropped need:

   ```go
   if d != nil && d.Kind == "need_conflict" {
       if d.NeedID != "" {
           return d.NeedID == id
       }
       for _, named := range d.NeedIDs { // when the field exists
           if named == id {
               return true
           }
       }
       return strings.Contains(d.Reason, id)
   }
   ```

   (If factory-polish 1 has already added a `need_conflict` branch, keep its
   version and only add the legacy reason fallback if missing.)
5. Add `TestRestackBaseFailureRePlansAndNamesNeeds` to `factory_stack_test.go`:
   build a dependent on two unmerged needs whose heads conflict; drive it to a
   restack effect, complete that effect with `FactoryOutcome{Error:
   "conflict", StackConflict: []string{head1, head2}, Confirmed: true}` and
   `BaseSHA == ""`; assert `i.Stack == nil`, the decision is `need_conflict`
   and `Decision.NeedID` names one of the two needs; apply `drop_need` for
   that need and assert it is accepted; then `AdvanceFactory` (or
   `scheduleItem`) derives a restack whose new plan names the remaining need
   (and a second drive with the same conflicting needs re-raises
   `need_conflict` rather than looping silently).

**Verify.**

```bash
go test ./web/bridge -run 'TestRestackBaseFailureRePlansAndNamesNeeds|TestFactoryConflictingNeedsAskThePerson|TestFactoryDropNeed' -count=1
```

Passes. Before the change `drop_need` is refused and the next pass replays the
stale plan.

---

## Task 3: The integration-branch push refuses a foreign move

**Goal.** `publishIntegrationBase` pushes plainly on a new branch, leases on
the recorded base, and returns an error (leaving the remote unchanged) when
the remote holds any other commit.

**Files.** `web/bridge/factory_git.go`, `web/bridge/factory_git_test.go`
(find the existing git-stub/fixture with `grep -rn 'PushLease\|remoteHead'
web/bridge/*_test.go`; if there is no fixture, add a small test using a bare
scratch repo as the other factory_git tests do).

**Steps.**

1. In `publishIntegrationBase` (1502–1521), replace the `default:` branch with:

   ```go
   default:
       return fmt.Errorf("factory: integration branch %s was moved outside the factory: remote is %s, the recorded base is %s",
           branch, factorySeedShortSHA(remote), factorySeedShortSHA(item.BaseSHA))
   ```

   Keep the doc comment (it already says a foreign move is refused).
2. Add `TestPublishIntegrationBaseRefusesAForeignMove`: with a stub/scratch git
   whose `remoteHead` returns a commit that is neither empty nor `item.BaseSHA`,
   assert `publishIntegrationBase` returns an error naming the branch and that
   the remote head is unchanged; with `remote == item.BaseSHA`, assert the
   lease push is attempted with that base.

**Verify.**

```bash
go test ./web/bridge -run 'TestPublishIntegrationBaseRefusesAForeignMove|TestFactoryIntegration|TestFactoryStack' -count=1
```

Passes.

---

## Final verification

```bash
gofmt -l web/bridge
go vet ./web/bridge/...
go test ./web/bridge/... -count=1
```

`gofmt -l` prints nothing and every test passes.

**Integration notes.**

- No contract or Dart change (unless `NeedIDs` from factory-polish 1 is present
  — then set it as the same slice; the currency test is unaffected).
- Task 1's rule is the one the conflict-persists stop
  (`factoryStackedConflictPersists`) already assumed; an item that was
  restacking every tick settles into that stop or into a restack only once
  its need moved.
- Task 2's cleared stack means an item with a base-less restack in its journal
  picks up the new derivation branch on its next pass; the decision it already
  carries (without `NeedID`) keeps the pre-change refusal for `drop_need`,
  while a retry re-plans and re-raises the decision with `NeedID`.
