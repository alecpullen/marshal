# Factory polish 1: an answered need conflict stacks again

Factory: `key: factory-polish-1-need-conflict-restack`, `needs: []`, `notAlongside: []`.

Make the factory stack an item again once the `need_conflict` decision its
first `stack` raised has been answered — by a retry, by `drop_need`, or by the
needs merging themselves — instead of leaving it in `repairing` with nothing
running and nothing for a person to press. Three tasks: the scheduler re-stacks
an item that never had a base (R1), the decision names its needs so
`drop_need` answers it (R2), and the question resolves itself once every need
has merged (R3).

- **Design:** [../feature-spec.md](../feature-spec.md): findings F1 and F2,
  requirements R1–R3, decisions D1–D3.
- **Authored against:** `main` at `97b0ced89`.
- **Executed as:** one commit per task,
  `factory-polish-1: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move as
other work lands.

---

## Findings

1. **The scheduler (`web/bridge/factory_controller.go`).**
   - `scheduleItem` (line 5793) advances one item. Its needs gate is
     `if i.State == "queued" && len(i.Needs) > 0 {` (line 5804); inside it,
     `view := c.factoryNeedView()` (5816) and `factoryNeedsMet(view, i)`
     (5817) decide whether the needs are met, and the stack is made by
     `if i.Stack == nil && len(i.Effects) == 0 { return c.stackQueued(ctx, i, view) }`
     (5838–5842). An item in any other state, or one that already holds an
     effect, never reaches `stackQueued`.
   - `CompleteFactoryEffect`'s failure path: `kind := "worker_failed"`
     (line 3564); `if e.Kind == "stack" { kind = "need_conflict"; i.Stack = nil }`
     (3577–3581); `factoryDecision(&i, kind, outcome.Error, now)` followed by
     `return i, nil` (3621–3622).
   - The step derivation's `case "stack"` (line 1946) returns nothing when the
     last effect is a `stack` that failed. It is unchanged by this plan: once
     the scheduler re-stacks the item, the last effect is a `stack` that
     succeeded.
   - `factoryLastEffect(i FactoryItem) *FactoryEffect` (line 771).
2. **The stack (`web/bridge/factory_stack.go`).**
   - `factoryStackPlan` (line 125): a need that is not met is a wait; a merged
     need contributes no head; with every need merged the plan is the target
     branch (`factoryStackTarget`) and no heads are merged.
   - `factoryNeedMerged` (line 88), `factoryStackNeedOf` (line 211),
     `factoryStackHasMerged` (line 186), `stackQueued` (line 649).
3. **The queue (`web/bridge/factory_queue.go`).**
   - `factoryDecisionNamesNeed` (line 489) accepts only a `need_failed`
     decision.
   - `factoryApplyDropNeed` (line 522): the refusal for a started item is at
     547–553; when the decision names the need, the decision is cleared and the
     state set to `queued` at 555–558.
   - `factoryEdgeTarget(view, id)` and `factoryNeedStateOf` (line 443).
4. **The stack effect (`web/bridge/factory_effects.go`, lines 824–838).** On a
   conflict it returns `out.StackConflict` (the conflicting heads, not
   journalled) beside `out.Error`, with `out.Confirmed = true`.
5. **The contract (`web/bridge/contract/factory.go`).** `FactoryDecision`
   (lines 1199–1221) carries `NeedID string \`json:"needId,omitempty"\`` at
   line 1209.
6. **The Studio.** `app/lib/src/model/work_item_model.dart` reads
   `decisionNeedID: item.decision?.needID ?? ''` (line 3603) and builds the
   `need_conflict` ask with `AskAction(dropNeedLabel, primary: true)` and
   `AskAction(stopLabel)` (lines 1760–1776); `app/lib/src/ui/factory/
   item_asks.dart` (line 674) withholds the drop action while `decisionNeedID`
   is empty. No Studio source changes: the decision's `needId` is what the
   existing action reads.
7. **Tests.** `web/bridge/factory_stack_test.go`: `newStackFixture` (line 72)
   and its helpers `queue` (97), `branch` (117), `ready` (136), `merged` (151),
   `schedule` (166; one `scheduleItem` call, then the stored record);
   `TestFactoryConflictingNeedsAskThePerson` (line 313) is the existing
   conflict test. `historyHas(item, kind)` is in
   `web/bridge/factory_stop_worker_test.go` (line 135).

## Contracts

New helpers in `web/bridge/factory_stack.go`:

```go
// factoryStackNeverMade reports whether an item with needs has never had a
// base made: it holds no effect, or every effect it holds is a completed
// `stack` that made no base — a need conflict.
func factoryStackNeverMade(i FactoryItem) bool

// factoryStackConflictNeedIDs names the needs whose heads could not share one
// base, in the order the conflict names them.
func factoryStackConflictNeedIDs(i FactoryItem, heads []string) []string

// factoryEveryNeedMerged reports whether every need an item names has merged
// its delivery pull request.
func factoryEveryNeedMerged(view factoryItemView, i FactoryItem) bool
```

One new field on `FactoryDecision` in `web/bridge/contract/factory.go`:

```go
	// NeedIDs names every need a `need_conflict` decision is about, so the
	// bridge accepts `drop_need` for any of them. A decision of another kind,
	// or one journalled before this field existed, carries none.
	NeedIDs []string `json:"needIds,omitempty"`
```

Two new history event kinds, written by the scheduler:
`need_conflict_answered` (task 1) and `need_conflict_resolved` (task 3).

---

## Task 1: Stack again once the conflict is answered

**Goal.** An item whose every effect is a failed `stack`, with no decision
pending, is journalled back to `queued` and then stacked by the scheduler
exactly as a queued item is.

**Files.** `web/bridge/factory_stack.go`, `web/bridge/factory_controller.go`,
`web/bridge/factory_stack_test.go`.

**Steps.**

1. In `factory_stack.go`, add `factoryStackNeverMade` directly above the doc
   comment of `stackQueued`:

   ```go
   // factoryStackNeverMade reports whether an item with needs has never had a
   // base made: it holds no effect, or every effect it holds is a completed
   // `stack` that made no base — a need conflict. Such an item is stacked again
   // by the scheduler once nothing is asked of a person (factory-polish R1, D1).
   func factoryStackNeverMade(i FactoryItem) bool {
   	for _, e := range i.Effects {
   		if e.Kind != "stack" || e.Status != "completed" || e.Outcome == nil || e.Outcome.Error == "" || e.Outcome.BaseSHA != "" {
   			return false
   		}
   	}
   	return true
   }
   ```

2. In `factory_controller.go`, in `scheduleItem`, add this block directly
   above the needs gate `if i.State == "queued" && len(i.Needs) > 0 {`:

   ```go
   	if i.Stack == nil && len(i.Needs) > 0 && i.Decision == nil && i.State != "queued" && factoryStackNeverMade(i) {
   		// The item's needs could not share a base, the question about it has
   		// been answered, and nothing else has run on the item: it returns to
   		// the queue with a journalled event, and the gate below stacks it again
   		// the way it stacks any queued item (factory-polish R1, D1). The write
   		// is this pass's whole work, so the stack is journalled from the record
   		// this pass did not change.
   		if _, err := c.internalUpdate(i, "need_conflict_answered", func(dst *FactoryItem) error {
   			if dst.Decision != nil || dst.State != i.State {
   				return ErrFactoryConflict
   			}
   			dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "need_conflict_answered", Message: "the need conflict was answered; the item is queued to be stacked again"})
   			dst.State = "queued"
   			return nil
   		}); err != nil && !errors.Is(err, ErrFactoryConflict) {
   			return err
   		}
   		return nil
   	}
   ```

3. In the same gate, replace the condition of the stack call

   ```go
   		if i.Stack == nil && len(i.Effects) == 0 {
   ```

   with

   ```go
   		if i.Stack == nil && factoryStackNeverMade(i) {
   ```

   and extend the comment above it by one sentence: "An item whose earlier
   stack made no base is stacked the same way again (factory-polish R1)."

4. In `factory_stack_test.go`, add this test after
   `TestFactoryConflictingNeedsAskThePerson`:

   ```go
   // TestAnsweredNeedConflictStacksAgainOnceItsNeedsMerge is the live box's
   // stuck item: two needs could not share a base, the person answered the
   // need_conflict with a retry, and nothing stacked the item again although
   // both needs have since merged. The first pass returns the item to the
   // queue, the second stacks it on the target branch, and the third starts it
   // there (factory-polish R1).
   func TestAnsweredNeedConflictStacksAgainOnceItsNeedsMerge(t *testing.T) {
   	f := newStackFixture(t)
   	first := f.queue("first")
   	second := f.queue("second")
   	dependent := f.queue("dependent", first.ID, second.ID)
   	first = f.ready(first, f.branch(first, "docs/notes.md", "the first need\n"))
   	second = f.ready(second, f.branch(second, "docs/notes.md", "the second need\n"))
   	asked := f.schedule(dependent)
   	if asked.Decision == nil || asked.Decision.Kind != "need_conflict" {
   		t.Fatalf("conflicting needs raised no need_conflict decision: %+v", asked.Decision)
   	}

   	first = f.merged(first, first.PRs[0].HeadSHA)
   	second = f.merged(second, second.PRs[0].HeadSHA)
   	retried, err := f.ctrl.Command(context.Background(), asked.ID, FactoryCommand{Kind: "retry", RequestID: "retry-conflict", ExpectedVersion: asked.Version, DecisionID: asked.Decision.ID, AdditionalRounds: 1, Reason: "both needs have merged; stack the item again"})
   	if err != nil {
   		t.Fatal(err)
   	}
   	if retried.State != "repairing" || retried.Decision != nil {
   		t.Fatalf("retry: state=%s decision=%+v", retried.State, retried.Decision)
   	}

   	queued := f.schedule(retried)
   	if queued.State != "queued" || queued.Decision != nil || len(queued.Effects) != 1 || !historyHas(queued, "need_conflict_answered") {
   		t.Fatalf("the answered conflict did not return the item to the queue: state=%s decision=%+v effects=%+v history=%+v", queued.State, queued.Decision, queued.Effects, queued.History)
   	}
   	restacked := f.schedule(queued)
   	stacks := 0
   	for _, e := range restacked.Effects {
   		if e.Kind == "stack" {
   			stacks++
   		}
   	}
   	if stacks != 2 || restacked.Stack == nil || restacked.Stack.Kind != factoryStackTarget || restacked.Stack.BaseBranch != "main" || restacked.BaseSHA != f.base {
   		t.Fatalf("the item was not stacked on the target: stacks=%d stack=%+v base=%q want %q effects=%+v", stacks, restacked.Stack, restacked.BaseSHA, f.base, restacked.Effects)
   	}
   	spawned := f.schedule(restacked)
   	if len(spawned.Effects) != 3 || spawned.Effects[2].Kind != "spawn" || spawned.Effects[2].ExpectedBase != f.base {
   		t.Fatalf("the item did not start on its new base: %+v", spawned.Effects)
   	}
   }
   ```

**Verify.**

```bash
go test ./web/bridge -run 'TestAnsweredNeedConflictStacksAgainOnceItsNeedsMerge|TestFactoryConflictingNeedsAskThePerson|TestFactoryTwoNeedsMakeAnIntegrationBase' -count=1
```

All three pass. Before the change the new test fails at the first
`f.schedule(retried)` assertion: the item stays `repairing` with one effect.

---

## Task 2: The decision names its needs, and `drop_need` answers it

**Goal.** A `need_conflict` decision carries the needs it is about, so the
Studio shows "Drop this need" and the bridge accepts the drop; the item returns
to the queue on its remaining needs and task 1 stacks it again.

**Files.** `web/bridge/contract/factory.go`,
`app/lib/src/client/contract.g.dart` (generated),
`web/bridge/factory_stack.go`, `web/bridge/factory_controller.go`,
`web/bridge/factory_queue.go`, `web/bridge/factory_stack_test.go`.

**Steps.**

1. In `contract/factory.go`, add the `NeedIDs` field from Contracts directly
   after the `NeedID` field of `FactoryDecision`. Then regenerate the Dart
   module and commit it with this task:

   ```bash
   go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update
   ```

2. In `factory_stack.go`, add `factoryStackConflictNeedIDs` directly below
   `factoryStackNeedOf`:

   ```go
   // factoryStackConflictNeedIDs names the needs whose heads could not share one
   // base, in the order the conflict names them. A head the stack does not record
   // is left out: the reason still names it by its short id.
   func factoryStackConflictNeedIDs(i FactoryItem, heads []string) []string {
   	if i.Stack == nil {
   		return nil
   	}
   	var ids []string
   	for _, head := range heads {
   		for _, need := range i.Stack.Needs {
   			if need.HeadSHA == head {
   				ids = append(ids, need.ItemID)
   				break
   			}
   		}
   	}
   	return ids
   }
   ```

3. In `factory_controller.go`, in the failure path of `CompleteFactoryEffect`:

   - beside `kind := "worker_failed"`, add `conflictNeeds := []string{}`;
   - inside `if e.Kind == "stack" {`, before `i.Stack = nil`, add
     `conflictNeeds = factoryStackConflictNeedIDs(i, outcome.StackConflict)`;
   - directly after `factoryDecision(&i, kind, outcome.Error, now)` (the call
     followed by `return i, nil`), add:

   ```go
   	if kind == "need_conflict" && i.Decision != nil && len(conflictNeeds) > 0 {
   		// The needs are named structurally as well as in the reason, so a client
   		// offers `drop_need` for one of them and the bridge accepts it for any
   		// (factory-polish R2, D2).
   		i.Decision.NeedIDs = conflictNeeds
   		i.Decision.NeedID = conflictNeeds[0]
   	}
   ```

4. In `factory_queue.go`, in `factoryDecisionNamesNeed`, add this block at the
   top of the function body, before `if d == nil || d.Kind != "need_failed" {`:

   ```go
   	if d != nil && d.Kind == "need_conflict" {
   		// A conflict names its needs structurally (factory-polish R2): the first
   		// in NeedID, which the Studio's action reads, and all of them in
   		// NeedIDs. A conflict journalled before those fields carries neither.
   		if d.NeedID == id {
   			return true
   		}
   		for _, named := range d.NeedIDs {
   			if named == id {
   				return true
   			}
   		}
   		return false
   	}
   ```

   `factoryApplyDropNeed` needs no change: once the decision names the need, it
   already clears the decision and sets the state to `queued`.

5. In `factory_stack_test.go`, add this test after task 1's test:

   ```go
   // TestDropNeedAnswersANeedConflictDecision: the decision a conflicting stack
   // raises names its needs, and dropping one of them answers it — the item
   // returns to the queue on its remaining need and is stacked on it
   // (factory-polish R2).
   func TestDropNeedAnswersANeedConflictDecision(t *testing.T) {
   	f := newStackFixture(t)
   	first := f.queue("first")
   	second := f.queue("second")
   	dependent := f.queue("dependent", first.ID, second.ID)
   	first = f.ready(first, f.branch(first, "docs/notes.md", "the first need\n"))
   	second = f.ready(second, f.branch(second, "docs/notes.md", "the second need\n"))
   	asked := f.schedule(dependent)
   	if asked.Decision == nil || asked.Decision.Kind != "need_conflict" {
   		t.Fatalf("conflicting needs raised no need_conflict decision: %+v", asked.Decision)
   	}
   	if asked.Decision.NeedID != first.ID && asked.Decision.NeedID != second.ID {
   		t.Fatalf("the decision's needId %q names neither need", asked.Decision.NeedID)
   	}
   	if len(asked.Decision.NeedIDs) != 2 {
   		t.Fatalf("the decision does not name both needs: %+v", asked.Decision.NeedIDs)
   	}
   	for _, need := range []FactoryItem{first, second} {
   		if asked.Decision.NeedIDs[0] != need.ID && asked.Decision.NeedIDs[1] != need.ID {
   			t.Fatalf("the decision's needIds %v do not name %s", asked.Decision.NeedIDs, need.ID)
   		}
   	}

   	dropped, err := f.ctrl.Command(context.Background(), asked.ID, FactoryCommand{Kind: "drop_need", RequestID: "drop-first", ExpectedVersion: asked.Version, DecisionID: asked.Decision.ID, Queue: &FactoryQueueCommand{ItemID: first.ID}})
   	if err != nil {
   		t.Fatalf("drop_need was refused for the decision it answers: %v", err)
   	}
   	if dropped.Decision != nil || dropped.State != "queued" || len(dropped.Needs) != 1 || dropped.Needs[0] != second.ID {
   		t.Fatalf("the item did not return to the queue on its remaining need: state=%s decision=%+v needs=%v", dropped.State, dropped.Decision, dropped.Needs)
   	}
   	restacked := f.schedule(dropped)
   	if restacked.Stack == nil || restacked.Stack.Kind != factoryStackNeed || restacked.Stack.BaseBranch != factoryNeedBranch(second) || restacked.BaseSHA == "" {
   		t.Fatalf("the item was not stacked on its remaining need: stack=%+v base=%q", restacked.Stack, restacked.BaseSHA)
   	}
   }
   ```

**Verify.**

```bash
go test ./web/bridge -run 'TestDropNeedAnswersANeedConflictDecision|TestFactoryConflictingNeedsAskThePerson|TestFactoryNeedConflictReasonsNameTheNeed' -count=1
go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -count=1
go test ./web/bridge -run TestWebIsStdlibOnly -count=1
```

All pass; the second command passes without `-update`, so the committed Dart
module is current. Before the change the new test fails at the `drop_need`
command with "has started, so … can be dropped only for the decision it
raised".

---

## Task 3: The question resolves itself once every need has merged

**Goal.** A pending `need_conflict` decision is withdrawn, with a journalled
event, once every need it is about has merged, and the item is then stacked on
the target branch.

**Files.** `web/bridge/factory_stack.go`, `web/bridge/factory_controller.go`,
`web/bridge/factory_stack_test.go`.

**Steps.**

1. In `factory_stack.go`, add `factoryEveryNeedMerged` directly below
   `factoryStackHasMerged`:

   ```go
   // factoryEveryNeedMerged reports whether every need an item names has merged
   // its delivery pull request. Their work is then only in the target branch, and
   // no two of their heads remain that could fail to share a base.
   func factoryEveryNeedMerged(view factoryItemView, i FactoryItem) bool {
   	if len(i.Needs) == 0 {
   		return false
   	}
   	for _, id := range i.Needs {
   		need, ok := factoryEdgeTarget(view, id)
   		if !ok || !factoryNeedMerged(need) {
   			return false
   		}
   	}
   	return true
   }
   ```

2. In `factory_controller.go`, in `scheduleItem`, add this block directly
   above the block task 1 added:

   ```go
   	if i.Decision != nil && i.Decision.Kind == "need_conflict" && i.Stack == nil && factoryStackNeverMade(i) && factoryEveryNeedMerged(c.factoryNeedView(), i) {
   		// Every need the conflict was about has merged since the question was
   		// raised, so no heads remain that could fail to share a base: the needs
   		// have answered the question themselves. It is withdrawn with a
   		// journalled event and the item returns to the queue, where the gate
   		// below stacks it on the target (factory-polish R3, D3).
   		if _, err := c.internalUpdate(i, "need_conflict_resolved", func(dst *FactoryItem) error {
   			if dst.Decision == nil || dst.Decision.ID != i.Decision.ID {
   				return ErrFactoryConflict
   			}
   			dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "need_conflict_resolved", Message: "every need the conflict was about has merged; the item is queued to be stacked again"})
   			dst.Decision = nil
   			dst.State = "queued"
   			return nil
   		}); err != nil && !errors.Is(err, ErrFactoryConflict) {
   			return err
   		}
   		return nil
   	}
   ```

3. In `factory_stack_test.go`, add this test after task 2's test:

   ```go
   // TestANeedConflictResolvesItselfOnceEveryNeedMerges: a need_conflict question
   // waits while any need it is about is unmerged, and once every one has merged
   // the factory withdraws it, journals why, and stacks the item on the target
   // (factory-polish R3).
   func TestANeedConflictResolvesItselfOnceEveryNeedMerges(t *testing.T) {
   	f := newStackFixture(t)
   	first := f.queue("first")
   	second := f.queue("second")
   	dependent := f.queue("dependent", first.ID, second.ID)
   	first = f.ready(first, f.branch(first, "docs/notes.md", "the first need\n"))
   	second = f.ready(second, f.branch(second, "docs/notes.md", "the second need\n"))
   	asked := f.schedule(dependent)
   	if asked.Decision == nil || asked.Decision.Kind != "need_conflict" {
   		t.Fatalf("conflicting needs raised no need_conflict decision: %+v", asked.Decision)
   	}

   	first = f.merged(first, first.PRs[0].HeadSHA)
   	if waiting := f.schedule(asked); waiting.Decision == nil || waiting.Decision.Kind != "need_conflict" || historyHas(waiting, "need_conflict_resolved") {
   		t.Fatalf("the question was withdrawn while one need is unmerged: decision=%+v history=%+v", waiting.Decision, waiting.History)
   	}

   	second = f.merged(second, second.PRs[0].HeadSHA)
   	resolved := f.schedule(asked)
   	if resolved.Decision != nil || resolved.State != "queued" || !historyHas(resolved, "need_conflict_resolved") {
   		t.Fatalf("the question was not withdrawn once every need merged: state=%s decision=%+v history=%+v", resolved.State, resolved.Decision, resolved.History)
   	}
   	restacked := f.schedule(resolved)
   	if restacked.Stack == nil || restacked.Stack.Kind != factoryStackTarget || restacked.BaseSHA != f.base {
   		t.Fatalf("the item was not stacked on the target: stack=%+v base=%q want %q", restacked.Stack, restacked.BaseSHA, f.base)
   	}
   }
   ```

**Verify.**

```bash
go test ./web/bridge -run 'TestANeedConflictResolvesItselfOnceEveryNeedMerges|TestAnsweredNeedConflictStacksAgainOnceItsNeedsMerge|TestDropNeedAnswersANeedConflictDecision' -count=1
```

All three pass. Before the change the new test fails at the `resolved`
assertion: the decision is still pending after both needs merge.

---

## Final verification

```bash
gofmt -l web/bridge
go vet ./web/bridge/...
go test ./web/bridge/... -count=1
go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -count=1
cd app && flutter test
```

`gofmt -l` prints nothing; every test passes. The Flutter suite is the repo's
own check that the regenerated contract module did not disturb the Studio; its
gallery goldens run only on Linux and say so elsewhere.

**Integration notes.**

- No migration: an older journal replays unchanged. A `need_conflict` decision
  journalled before task 2 carries neither `needId` nor `needIds`, so the
  bridge refuses a drop of it as it does today; task 1 still moves the item
  once the person retries it.
- On the first scheduler pass after this lands, the live item `5a59e95a…`
  ("Factory queue priority 2") meets task 1's block — no decision, one failed
  `stack`, both needs merged — and is journaled back to `queued`; the next pass
  stacks it on `main` and the one after that starts it. `12d37f12…`, which
  needs it, then waits on an item that is moving.
