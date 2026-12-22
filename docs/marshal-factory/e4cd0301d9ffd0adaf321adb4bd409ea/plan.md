# Factory pause and close — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Factory key** `factory-pause-close`
**Needs** None.
**Not alongside** `factory-auto-settle` (d2f3c785) and
`factory-self-resolving-stops` (12ec9535): all three edit command admission and
need status in `factory_controller.go` / `factory_queue.go`.
**Authored against** `main` at `411fdcf9f`. Re-find each anchor on your base.
**Executed as** one commit per task, `factory-pause-close: task N — <title>`.
**Skill:** `marshal-writing-plans`

## Goal

A stopped item is paused, not finished: it can be resumed, it still follows its
PR, its dependents wait for it, and its checkout is reclaimed without ending
it. `close` is the one manual way to end an item, with or without closing its
PR. Every stop records who asked for it and why.

Read AGENTS.md and docs/ARCHITECTURE.md first.

## Global constraints

- `web/` is standard library only (`TestWebIsStdlibOnly`).
- Wire changes are additive: a new command kind, an optional `close` object on
  `FactoryCommand`, and new event kinds. The stored state stays `stopped` and
  the wire kind stays `stop`. After any contract change, regenerate the Dart
  module with
  `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
- Journals written before this change must replay unchanged. A `stopped` item
  without a `stopped` event dates its pause from its last write.
- Studio changes follow `docs/studio-flutter/design-system.md`: kit pieces and
  `tokens.dart` only, no new colour or status, and fixtures in
  `app/test/support/screens.dart`.
- Tests use `testenv.Run`, injected clocks, fake hosts and forges, and temp git
  repos.

## Assumptions (verify on your base)

- `web/bridge/factory_controller.go`:
  - `factoryApplyCommandFrom` (around line 8929): the answer guard at around
    8937 refuses `retry`, `answer`, `accept`, `drop_need` and `adopt_head` on
    `stopping`/`stopped`/`closed`/`discarded`; `case "stop":` is at around
    8997;
  - `scheduleItem` (around line 6704): its `if i.State == "stopping"` block
    (around 6917) parks workers and sets `stopped`, or `closed` if the last PR
    is closed or merged;
  - `factoryStateContinues` is around line 604;
  - `factoryClosureRecorded` is around line 1540 and accepts `stopped`.
- `factoryOwnsState(state)` (`factory_ownership.go`) is false for `stopped`.
  It gates `scheduleItem` (around lines 6426 and 6718), `advanceDelegated`,
  the queue status and others. Do not change what it returns: add narrow paths
  beside it.
- `factory_queue.go`: the need status switch (around line 459) maps `stopped`
  to `factoryNeedFailed`, and the reason text (around line 646) says "need %s
  was stopped; drop the need or stop this item to go on".
- `factory_delivery.go`: `factorySettleClosedRun(i, preparedError)` closes a
  run, or leaves it `stopping` while an effect is live.
- `factory_recovery.go`: `factoryStateAfterRecovery(e FactoryEffect) string`
  is at around line 2306.
- `factory_restart_recovery.go`: `reprepareRestartCasualty` is at around line
  71.
- `factory_retire.go`: retirement covers `closed` and `discarded` (around line
  126), and `factoryClosedAt` dates the grace from `pr_closed` or `discarded`.
- `factory_forge.go`: optional capabilities follow the `FactoryPRDescription`
  / `FactoryPRDescriptionFor` pattern (around line 337).
- `factory_actions.go`: `factoryRunControls` and `factoryActionKinds` list the
  run controls, and `factoryActionWords` words them.
- Event provenance: `factoryBusinessOutcomeEvent(p, kind, message, now)`
  stamps the principal. Use it, or the same provenance field, for every
  actor-bearing event below.
- Studio:
  - `app/lib/src/model/work_item_model.dart`: `stopLabel = 'Stop'` is at
    around line 3645; the card action switch is at around 1771; `_cardKinds`
    is at around 1804;
  - `app/lib/src/ui/floor/floor_list.dart`: the terminal set is at around 624,
    and `'stopped' => (Status.failed, 'Stopped')` is at around 769;
  - `app/lib/src/ui/floor/floor_item_view.dart`: the terminal set is at around
    570;
  - `app/lib/src/model/audit_log_model.dart`: `'stop': 'stopped work on'` is
    at around line 86;
  - `app/lib/src/ui/project/project_page.dart`: `'stopped' => 'Stopped'` is at
    around line 638.

## Task 1: every stop says who and why (D4)

**Files:**
- `web/bridge/factory_controller.go`
- `web/bridge/factory_delivery.go`
- other files that set `stopping`: find them with
  `grep -n 'State = "stopping"' web/bridge/*.go`
- `web/bridge/factory_stop_provenance_test.go` (new)

**Steps:**
1. In `case "stop":`, append a `stop_requested` event carrying the principal
   and `c.Reason`. Refuse a `stop` whose reason is blank only for MCP
   principals, matching how other MCP commands require reasons. Check how
   `reconcile` does it, and keep Studio stops admissible without a reason.
2. In `scheduleItem`'s stopping block, the `internalUpdate(i, "stopped", …)`
   also appends a `stopped` event, or `pr_closed` when it lands on `closed`, as
   it does today.
3. For every other path that sets `stopping` without a command (for example
   `factorySettleClosedRun`), append `stop_requested` with actor `factory` and
   a message naming the cause.

**Tests:**
- `TestStopRecordsActorAndReason`
- `TestStoppedEventOnSettle`
- `TestFactoryInitiatedStopRecordsCause`

## Task 2: dependents wait on a paused need (D5)

**Files:**
- `web/bridge/factory_queue.go`
- its test file, or `web/bridge/factory_paused_need_test.go` (new)

**Steps:**
1. In the need status switch, map `stopped` to the waiting status the queue
   already uses for a need that hasn't arrived yet. Read the switch for its
   name. `closed` and `discarded` stay `factoryNeedFailed`.
2. Give the dependent a waiting reason: "need X (title) is paused; resume it
   or drop the need". Remove the `stopped` branch of the failure text.
3. A dependent that already holds a `need_failed` or `need_conflict` decision
   only because a need is `stopped` has that decision cleared on its next
   pass, with a `need_paused_wait` event. Reuse the clearing helper that
   `need_conflict_resolved` uses.

**Tests:**
- `TestNeedOnStoppedItemWaits`
- `TestNeedOnClosedItemStillFails`
- `TestStaleNeedFailedOnPausedNeedClears`

## Task 3: resume (D1)

**Files:**
- `web/bridge/factory_controller.go`
- `web/bridge/factory_actions.go`
- `web/bridge/factory_resume_test.go` (new)

**Steps:**
1. Add a `case "resume":` to `factoryApplyCommandFrom`:
   - refuse unless `i.State == "stopped"`, with "only a paused item can be
     resumed";
   - set the state to `factoryStateAfterRecovery(newest effect)`, or `queued`
     when the item has no effect;
   - clear any decision;
   - append a `resumed` event with the principal and reason.
   Leave rounds, approvals, workers, PRs and edges untouched.
2. Add `resume` to `factoryRunControls` and `factoryActionKinds` (after
   `stop`), and word it as `"Resume", "work items"` in `factoryActionWords`.
   The action probe offers it exactly when the item is `stopped`.
3. In `scheduleItem`, after a resume, a parked worker resumes through the
   ordinary park/resume path. If a worker is marked retired (Task 6), or its
   checkout directory is missing, prepare it again from the item's branch with
   `reprepareRestartCasualty`, or the helper it calls. That gives a fresh
   checkout of the branch head, with no reset of the branch.

**Tests:**
- `TestResumeRefusedUnlessStopped`
- `TestResumeRestoresStateAndDerivesNextStep`: a stopped item whose last round
  was published but not reviewed gets a reviewer.
- `TestResumeAfterRetirementReprepares`: the branch head is unchanged and the
  checkout is recreated.
- `TestResumeKeepsRoundsAndApprovals`

## Task 4: a paused item follows its PR (D2)

**Files:**
- `web/bridge/factory_controller.go`
- `web/bridge/factory_paused_observe_test.go` (new)

**Steps:**
1. In the pass, after the live items, select `stopped` items whose last PR is
   open and that weren't observed in the last 10 minutes. Keep the
   last-observed time in memory on the controller, keyed by item id; after a
   restart they are observed once, which is fine. Observe their PR with the
   same forge read `observeFor` uses.
2. When the observation says the PR is merged or closed, apply the ordinary
   closure (the function that calls `factoryClosureModeOf`) and journal it as
   `pr_closed`. For a merged PR, record the merge as a closure, not a
   delivery-decision question: the run isn't going.
3. Derive nothing else for a stopped item.

**Tests:**
- `TestPausedItemClosesWhenPRClosed`
- `TestPausedItemClosesWhenPRMerged`
- `TestPausedItemObservedAtMostEveryTenMinutes`
- `TestPausedItemDerivesNoStep`

## Task 5: close (D3)

**Files:**
- `web/bridge/contract/factory.go`
- `web/bridge/factory_controller.go`
- `web/bridge/factory_forge.go`
- `web/bridge/forge_github_factory.go`
- `web/bridge/forge_gitea_factory.go`
- `web/bridge/factory_effects.go`
- `web/bridge/factory_retire.go`
- `web/bridge/factory_actions.go`
- `web/bridge/factory_close_test.go` (new)

**Steps:**
1. Contract: add `Close *FactoryCloseCommand \`json:"close,omitempty"\`` to
   `FactoryCommand`, where `FactoryCloseCommand{ClosePR bool \`json:"closePR"\`}`.
   Add it to the tag test (`contract/factory_tags_test.go`), then regenerate
   Dart.
2. Add a `case "close":` to `factoryApplyCommandFrom`:
   - refuse unless the state is `stopped`, `needs_input` or `ready`;
   - refuse a blank reason;
   - append `closed_by_person` with the principal, the reason and
     `closePR`;
   - call `factorySettleClosedRun(i, "closed by person")`;
   - when `ClosePR` and the item has an open PR, queue a `close_pr` effect.
   Model it on the `describe`/`set_draft` forge effects: the effect kind
   constant, the dispatch case in `factory_effects.go`, and its outcome
   handling. A `close_pr` effect must run even though the item is `closed`.
   Check how `retire` (a non-lane effect) is admitted for closed items and
   follow it.
3. Forge: add an optional capability
   `FactoryPRCloser{CloseFactoryPR(ctx, repo, number, comment, cred) error}`
   with `FactoryPRCloserFor`, following `FactoryPRDescription`:
   - GitHub: comment, then `PATCH /repos/{o}/{r}/pulls/{n}` with
     `{"state":"closed"}`;
   - Gitea: the equivalent edit.
   A forge without it completes the effect with "the forge cannot close pull
   requests; it is still open".
4. In `factoryClosedAt`, add `closed_by_person` beside `pr_closed` and
   `discarded`.
5. Add `close` to `factoryRunControls` and `factoryActionKinds`, and word it
   `"Close", "work items"`. The probe offers it on `stopped`, `needs_input` and
   `ready`.

**Tests:**
- `TestCloseStoppedItemLeavesPROpen`
- `TestCloseWithClosePRClosesAndComments`, with a fake forge
  `FactoryPRCloser`
- `TestCloseOnForgeWithoutCloserSaysSo`
- `TestCloseWithLiveEffectGoesThroughStopping`
- `TestCloseRefusedOnRunningItem`
- `TestCloseRequiresReason`
- `TestClosedByPersonStartsRetirementGrace`
- a GitHub and a Gitea forge test with `httptest` for `CloseFactoryPR`

## Task 6: retention for paused items (D6)

**Files:**
- `web/bridge/factory_retire.go`
- `web/bridge/factory_retire_paused_test.go` (new)

**Steps:**
1. Retirement also considers `stopped` items. Their grace runs from the
   newest `stopped` event, or `UpdatedAt` when there is none.
2. For a `stopped` item, retire each worker as now (stop it if it is somehow
   running, remove its checkout through `releaseAgent`), but keep the worker
   record and mark it retired instead of dropping it. Add an optional
   `Retired bool \`json:"retired,omitempty"\`` to the worker type if none
   exists; check for an existing field first, and regenerate Dart if it
   changes the contract. Task 3 reads it.
3. The item's state does not change.

**Tests:**
- `TestPausedItemCheckoutRetiredAfterGrace`
- `TestPausedItemNotRetiredBeforeGrace`
- `TestRetiredPausedWorkerKeptAndMarked`

## Task 7: Studio and MCP words (D7)

**Files:**
- `app/lib/src/model/work_item_model.dart`
- `app/lib/src/ui/floor/floor_list.dart`
- `app/lib/src/ui/floor/floor_item_view.dart`
- `app/lib/src/model/audit_log_model.dart`
- `app/lib/src/ui/project/project_page.dart`
- `app/test/support/screens.dart`
- `web/bridge/audit_fragments.go`
- `web/bridge/mcp_factory_tools.go` (tool descriptions only)

**Steps:**
1. Rename `stopLabel` to `'Pause'`, and add `resumeLabel = 'Resume'` and
   `closeLabel = 'Close'`. Draw `resume` and `close` in the card action switch.
   A paused item's card offers Resume (primary) and Close. The Close action
   asks for a reason and whether to close the PR, using the kit's existing
   confirm/form pieces; read how the retry form is drawn and reuse that
   pattern. No new component.
2. Floor list: `stopped` is no longer in the terminal set, and its row is
   `(Status.idle, 'Paused')`. The project page and item view say "Paused".
   The item view's priority picker stays read-only for `stopped`.
3. Audit: map `stop` to "paused work on", `resume` to "resumed work on" and
   `close` to "closed", in both the Dart map and `audit_fragments.go`.
4. MCP: in the factory tool descriptions, say that `stop` pauses an item,
   `resume` continues a paused item and `close` ends one. `factory_act`
   already runs every kind in `factoryRunControls`.
5. Add a Paused fixture with Resume and Close to `app/test/support/screens.dart`
   and update the goldens on Linux.

**Verify:** `cd app && flutter test`, including `design_rules_test.dart`,
`tooltips_test.dart`, `states_test.dart` and `gallery_test.dart`.

## Task 8: docs

Update the factory docs that describe stopping: search
`docs/studio-fleet-factory/` and `docs/marshal-factory*/` for "stopped". Say
that a stop is a pause, that Resume and Close exist, how retention works, and
how paused needs behave. Add a line to `AGENTS.md` only if it already
describes the factory's stop.

## Final verification

```bash
gofmt -l web/ | (! grep .)
go vet ./web/...
go test ./web/bridge/... -count=1
go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent
cd app && flutter test
```

`TestCompletionBatchNextPassIsNotPacedByThePollDelay` is flaky on main, about
14 runs in 100. Rerun it alone before treating a failure as yours.

## Review focus

- A resumed item never re-sends a turn the journal says was dispatched, and
  never resets its branch.
- A paused item derives no step apart from PR closure.
- `close` with a live effect goes through `stopping` and ends `closed`, not
  `stopped`.
- Old journals replay byte-stable.
