# Factory stalled worker — recover a turn the provider cut off

**Factory key** `factory-stalled-worker`
**Needs** None. **Not alongside** `factory-stale-review-settlement`, `studio-recovery-cause-copy`, or the report synthesis plans.
**Spec** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Authored against** `main` at `4e6eb89b4`.
**Executed as** one commit per task, `factory-stalled-worker: task N — <title>`.

**Goal** A Factory worker turn cut off by its model provider is retried, not
confirmed as a worker failure. The agent loop stops continuing a dead stream on
narration that adds nothing, synthesis names the real cause, and an incomplete
round checkpoints its work.

**Tech stack** Go (cgo for tree-sitter), SQLite, the ACP agent loop, the
`web/bridge` factory, and the Studio's generated contract.

Read AGENTS.md, docs/ARCHITECTURE.md and docs/request-timeouts/feature-spec.md
before editing.

## Global constraints

- `web/` is standard library only; a wire change regenerates
  `app/lib/src/contract.g.dart` (`go test ./web/bridge/contract/dartgen -run
  TestDartContractIsCurrent -update`).
- Old journals stay byte-stable: new `FactoryEffect`/`FactoryOutcome` fields are
  `omitempty` and re-encode unchanged.
- Prompt-prefix stability: nothing added here goes ahead of the transcript
  mid-turn (`TestPromptPrefixStableAcrossSteps`).
- Tests use `testenv.Run`, injected clocks and fixtures; no real daemon, forge or
  provider. Never enable `MARSHAL_CREDENTIALS_LIVE_TEST`.
- Do not edit the reviewer-checkout-head path (`factory_workers.go:328,938`) or
  the report-copy wording: those belong to in-flight item `8089b59c` and `cc30b3e6`.
- Do not change the report synthesis schema fields owned by the synthesis plans:
  only `reason`'s requirement and the new turn-error input.

## Review focus

- A retry never re-dispatches a turn that succeeded, and never charges a round.
- The retry budget is bounded and survives a daemon restart (journalled, not
  in-memory).
- A salvaged narration sentence cannot keep a dead stream alive a second time.
- An incomplete synthesis carries the worker's real error into the decision.
- A checkpoint never publishes over the item's recorded head or creates a PR.

## Task 1 — A stream-stalled worker result is retried, not confirmed

**Files**
- `web/bridge/factory_workers.go`
- `web/bridge/factory_controller.go`
- `web/bridge/contract/factory.go`
- `web/bridge/factory_stalled_worker_test.go` (new)

- [ ] Add failing coverage first: `TestStalledWorkerResultIsRetried` and
  `TestStalledWorkerRetryBudgetExhausted`. Build an implementer effect whose
  `Execute` returns `ErrFactoryInvalidResult` wrapping a provider stall
  (`no stream activity from deepseek/deepseek-v4.1-flash for 5m0s; reconnect
  budget of 2m0s exhausted`), and assert the item re-dispatches the same round at
  the same `ExpectedHead` without a `worker_failed` decision and without charging
  a repair round; assert the second stall past the budget raises a
  `worker_failed` decision whose reason contains the transport cause.
- [ ] Add `factoryStreamStalled(err error) (string, bool)` in
  `factory_workers.go`: report the cause when `err` wraps `ErrFactoryInvalidResult`
  or `ErrFactoryWorkerFailed` and its text carries the stream timeout
  (`no stream activity from`, `reconnect budget of`, `context deadline exceeded`,
  or the agent's `failTurn` transport text). Return the cause text.
- [ ] Add `StallRetries int \`json:"stallRetries,omitempty"\`` and
  `StallCause string \`json:"stallCause,omitempty"\`` to `FactoryEffect` in
  `contract/factory.go`, and regenerate the Dart contract.
- [ ] In `factory_controller.go:4401–4412`, route an invalid result whose cause
  is a stream stall to `c.settleStreamStalled(dispatched, e, cause)` before the
  `out.Confirmed = true` branch. `settleStreamStalled` journals
  `stall_retry` and leaves the effect `dispatched` for a re-dispatch of the same
  step while `e.StallRetries < factoryStallRetryLimit` (2), and otherwise raises
  `factoryDecision(dst, "worker_failed", cause, now)`.
- [ ] Journal the retry's cause in the `History` event and keep old journals
  re-encoding unchanged (`TestFactoryJournalBytesStable`).
- **Verify** `scripts/test.sh quick ./web/bridge -run 'TestStalledWorker|TestFactoryJournalBytesStable|TestWebIsStdlibOnly'`

## Task 2 — The loop stops continuing a dead stream on narration that adds nothing

**Files**
- `internal/agent/runner.go`
- `internal/agent/runner_test.go`
- `internal/agent/turn_stats.go` (or the package's existing stats file)

- [ ] Add failing coverage first: `TestRepeatedNarrationSalvageFailsTurn`. A
  scripted provider emits one narration sentence, then a stream that stalls on the
  deadline, then the same narration again on the next request; assert the turn
  fails with the transport error and that the loop sent no further request.
- [ ] In `runner.go:1849–1868`, take the last salvage count from this turn's
  stats: a salvaged partial with no tool call that equals the last assistant
  message in the transcript is not progress — call `r.failTurn(task, err)` with
  the provider's error instead of adding the nudge message and looping.
- [ ] Cap `StreamRecoveries` per turn (one per turn) so a second salvage does not
  reach the parse-repair ladder; fail with the transport error.
- [ ] Keep the legitimate case: a salvage with a real tool call or new text still
  continues the turn (`TestSalvagedToolCallContinuesTurn`).
- **Verify** `scripts/test.sh quick ./internal/agent -run 'TestRepeatedNarrationSalvageFailsTurn|TestSalvagedToolCallContinuesTurn|TestPromptPrefixStableAcrossSteps'`

## Task 3 — Synthesis carries the worker's cause

**Files**
- `internal/agent/report_synth.go`
- `internal/acpwire/report_synth.go` (the params type)
- `web/bridge/factory_synthesize.go`
- `internal/agent/report_synth_test.go`

- [ ] Add failing coverage first:
  `TestSynthesizeIncompleteRequiresReason` and
  `TestFactorySynthRequestCarriesTurnError`. Assert an `incomplete` answer with
  an empty `reason` is rejected (or repaired) rather than substituted with the
  default, and that the synthesis request carries the worker turn's last stream
  error (`no stream activity from …`).
- [ ] `internal/agent/report_synth.go:510–516`: require a non-empty `reason` for
  `incomplete` (a schema-rejected answer is repaired by
  `synthesizeRepairPrompt`, `:952`), and stop substituting the default sentence.
- [ ] Add `TurnError string \`json:"turnError,omitempty"\`` to
  `SynthesizeReportParams` and render it in `synthesizeUserPrompt`
  (`report_synth.go:874`) as "the worker's turn ended: <error>".
- [ ] `web/bridge/factory_synthesize.go:319` (`factorySynthRequest`): populate
  `TurnError` from the worker turn's error or last stream error kept on the
  effect; and `:431–440` (`factoryReportFromSynthesis`): include the turn error
  in the returned message, so the `worker_failed` decision and the Studio's stop
  card name the transport cause.
- **Verify** `scripts/test.sh quick ./internal/agent ./web/bridge -run 'TestSynthesize|TestFactorySynthesize|TestFactoryWorker'`

## Task 4 — A turn that ends incomplete checkpoints its work

**Files**
- `web/bridge/factory_workers.go`
- `web/bridge/factory_git.go`
- `web/bridge/factory_controller.go`
- `web/bridge/contract/factory.go`
- `web/bridge/factory_stalled_worker_test.go`

- [ ] Add failing coverage first: `TestStalledWorkerCheckpointsWork`. Assert a
  stalled implementer turn commits the worker's worktree to a WIP ref (e.g.
  `refs/marshal/factory-wip/<item>/<effect>`), records its head on the effect,
  shows it in `factory_changes`, and does not move the item's recorded head, PR or
  round head.
- [ ] Add `Checkpoint string \`json:"checkpoint,omitempty"\`` to `FactoryEffect`
  and `factory_changes` read of it; regenerate the Dart contract.
- [ ] In `factory_git.go`, add `checkpointWorkerWorktree(item, worker, effect)`
  that commits the worktree's uncommitted changes to the WIP ref with the worker's
  own branch untouched; call it from the stalled-result path of Task 1 before the
  retry is journalled.
- [ ] Have the retry continue from the checkpoint head where one exists, and a
  discard keep the WIP ref readable for one item until the item is closed.
- **Verify** `scripts/test.sh quick ./web/bridge -run 'TestStalledWorkerCheckpointsWork|TestFactoryChanges|TestFactoryRecovery'`

## Task 5 — The snapshot store measurement failure is surfaced and fixed

**Files**
- `internal/snapshot/retention.go`
- `internal/snapshot/usage.go`
- `internal/snapshot/usage_test.go`

- [ ] Add failing coverage first:
  `TestReclaimForAdmissionReportsUsageCause` and
  `TestMeasureSharedStoreManyGenerations`. Assert the refusal's message carries
  the underlying `UsageContext` error, and assert a store of many generations
  under one workspace measures successfully.
- [ ] `internal/snapshot/retention.go:101–175` (`ReclaimForAdmission`) and
  `:217–231` (`reclaimUntil`): return the `UsageContext` error alongside the
  refusal so the caller logs the real cause, not "could not be measured".
- [ ] Fix the accounting pass over a store of many generations under one
  workspace that the bug report's store shape hits (capture the failing pass's
  error first in the failing test).
- **Verify** `scripts/test.sh quick ./internal/snapshot`
