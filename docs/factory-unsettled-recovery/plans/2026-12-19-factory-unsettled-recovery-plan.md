# Factory unsettled recovery — settle a refused restack and a turn with no new report

**Factory key** `factory-unsettled-recovery`
**Needs** None. **Not alongside** `factory-stalled-worker` (`140afecead16291e18627b3491f8888b`), `factory-stale-review-settlement` (`8089b59c128f571b3cda0cf0e9dc8aa8`), `factory-round-note-optional` (`5868c6deb89345ec7b7be993a75015c9`), or `studio-recovery-cause-copy` (`cc30b3e61ef18322c289dd1c0bc82c19`).
**Spec** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Authored against** `main` at `4e6eb89b4`.
**Executed as** one commit per task, `factory-unsettled-recovery: task N — <title>`.

**Goal** Two recovery-pass holds that park an item on a question the factory can
answer itself are settled from the journal and the observation the pass already
takes: a restack that refused on its own precondition, and a restart-collected
turn that has reported nothing new.

**Tech stack** Go (cgo for tree-sitter), the `web/bridge` factory, SQLite.

Read AGENTS.md and docs/ARCHITECTURE.md before editing. Re-read every anchor
named here on your execution base: line numbers drift between the base the plan was
authored against and the base it runs on.

## Global constraints

- `web/` is standard library only; there is no wire change here.
- Old journals stay byte-stable: no new stored field, no reordering of recorded
  history.
- The refusal and error texts already journalled are unchanged: classify them by
  reading the journal, never by rewriting them.
- `factoryRestackRefusedOnBase`, `factoryRestackRefusedOffBase` and
  `factoryRestackDidNotRun` keep their present meanings; the new rule sits beside
  them.
- Tests use `testenv.Run`, injected clocks and fixtures; no real daemon, forge or
  provider. Never enable `MARSHAL_CREDENTIALS_LIVE_TEST`.
- Do not edit the reviewer-checkout-head path (`factory_workers.go`, the
  `reviewer checkout head changed` error) or the round-note requirement in
  `factory_synthesize.go`: those belong to the in-flight items named above.

## Review focus

- Settling a refused restack never re-dispatches a restack on a dirty checkout
  without the implementer's round in between, and never charges a round.
- A turn collection that has proved nothing stays `dispatched` and is collected
  again; only a collection that proves the turn ended without a report settles a
  failure.
- A definite refusal, settled twice or replayed, stays a definite refusal and the
  item's version guards the write.
- Neither path calls the forge or the provider.

## Task 1 — A restack refused on its own precondition is settled, not left uncertain

**Files**
- `web/bridge/factory_git.go`
- `web/bridge/factory_recovery.go`
- `web/bridge/factory_restack_precondition_test.go` (new)

- [ ] Add failing coverage first: `TestRestackRefusedOnDirtyCheckoutIsSettled` and
  `TestRestackRefusedOnForeignBranchIsSettled` in the new test file. Build an
  item whose newest effect is a `restack`, journalled `uncertain` with no outcome,
  whose `History` carries a `recovery` event no older than the effect reading
  `factory effect outcome uncertain: restack: factory: restack requires clean
  owned branch`, and whose retained implementer checkout is dirty (and in the
  second case, on another branch at the head the journal recorded). Run
  `reconcile` and assert: the effect becomes `completed` with a confirmed error
  carrying the refusal text, `Decision` is nil, `State` is the state the step
  derives (not `recovering`), a `restack_refused_cleared` history event is
  journalled, and a second `reconcile` changes nothing (the effect is no longer
  `uncertain`).
- [ ] Add `factoryRestackRequiresClean = "factory: restack requires clean owned
  branch"` beside `factoryRestackNotOnBase` in `factory_git.go`, and make
  `Restack`'s precondition refusal say it: `if branch != item.Branch || dirty {
  return "", "", nil, fmt.Errorf("factory: %s", factoryRestackRequiresClean) }`.
- [ ] Add `factoryRestackRefusedUnclean(item FactoryItem, e FactoryEffect) bool`
  in `factory_recovery.go`, next to `factoryRestackRefusedOnBase`: report true
  when `e` is the newest effect, `e.Kind == "restack"`, `e.Status ==
  "uncertain"`, `e.Outcome == nil`, and a `History` event with `Kind ==
  "recovery"` and `!At.Before(e.CreatedAt)` carries
  `"restack: factory: " + factoryRestackRequiresClean` (the same shape
  `factoryRestackRefusalOnBaseJournalled` already reads for the base refusal).
- [ ] Add `settleRestackRefusedUnclean(item FactoryItem, e FactoryEffect)
  (FactoryItem, error)` beside `settleRestackRefusedOnBase`: inside
  `c.internalUpdate(item, "restack_refused_cleared", ...)`, complete the effect
  with `FactoryOutcome{EffectID: e.ID, Error: "<the refusal text>", Confirmed:
  true}`, clear a `recovery` decision, set `State` to
  `factoryStateAfterRecovery` of the completed effect, and journal the
  `restack_refused_cleared` event. Never set `Stage` to `restack` and never
  dispatch anything: the implementer's next round is the derivation's own.
- [ ] In `reconcile`, call it beside the other restack brands:
  `if e.Kind == "restack" && !c.executing(e.ID) &&
  factoryRestackRefusedUnclean(item, e) { return
  c.settleRestackRefusedUnclean(item, e) }`. Keep it before the
  `restack_not_run` branch, which stays as it is.
- [ ] Assert an unchanged existing case: a clean checkout at the recorded PR head
  still settles through `factoryRestackDidNotRun` with the definite failure and a
  `worker_failed` decision (the existing test for it must still pass).
- **Verify** `scripts/test.sh quick ./web/bridge -run 'TestRestack|TestFactoryJournalBytesStable|TestWebIsStdlibOnly'`

## Task 2 — A collected turn with no new report stays in flight

**Files**
- `web/bridge/factory_recovery.go`
- `web/bridge/factory_collect_no_report_test.go` (new)

- [ ] Add failing coverage first: `TestCollectedTurnWithNoNewReportStaysDispatched`
  and `TestCollectFailedStillBlocksADefiniteFailure`. Build an item whose newest
  effect is a `dispatched` implement turn, journalled through `collectTurn` (a
  `turn_collecting` event). Call `applyCollected` with an error whose text is
  `ErrFactoryInvalidResult` + `": no new final report in turn"`. Assert the effect
  is still `dispatched`, `Decision` is nil, `State` is the step's own (not
  `recovering`), no `turn_collecting_failed` event was journalled, and
  `factoryCollectFailed` is still false so `collectWorkerEffect` collects the same
  turn again. Assert that an error whose text is any other
  `ErrFactoryInvalidResult` still sets the effect `uncertain`, journals
  `turn_collecting_failed` and raises the `recovery` decision (the existing
  behaviour), and that once that event is journalled `factoryCollectFailed` is true
  and a later pass does not collect the same turn again.
- [ ] Add `factoryNoNewReport(err error) bool` in `factory_recovery.go`: true when
  `errors.Is(err, ErrFactoryInvalidResult)` and `strings.Contains(err.Error(),
  "no new final report in turn")`. Do not touch
  `resolveTurnReport`'s wording: it is the read's to change, and the item
  `factory-stalled-worker` owns that function's cause-carrying path.
- [ ] In `applyCollected`, before the `err != nil` branch that writes
  `collected_uncertain`: if `factoryNoNewReport(err)`, leave the effect exactly
  as the collection found it (still `dispatched`) and return without journalling
  anything. A live turn the restart collected that has reported nothing new is
  the same state as one still running: waiting, not failed.
- [ ] Confirm the definite failure still holds: a collected turn whose turn has
  ended with no new report and whose `Recent` is empty is still a failure the
  read returns as `ErrFactoryInvalidResult` with its own text, and the existing
  tests for `resolveTurnReport` and `applyCollected` pass unchanged.
- [ ] Keep the journal byte-stable: no field is added to `FactoryItem`,
  `FactoryEffect` or any event, and no history event is reordered.
- **Verify** `scripts/test.sh quick ./web/bridge -run 'TestCollect|TestTurnCollecting|TestFactoryJournalBytesStable'`
