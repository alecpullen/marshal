# A worker turn the provider cut off is retried, not parked

Proposal • 19 December 2026 • baseline `main` at `4e6eb89b4`

## Problem

On 18 December a Factory implementer turn ran for "Scope and freshness for the
supervisor" (item `e22cace9ed521134a3adf97e75f8f2d6`, round 1) on
`openscale.so/deepseek/deepseek-v4.1-flash`. The turn was cut off by its model
provider, and the Factory confirmed the unusable result as a worker failure: the
item parked in `needs_input` with a `worker_failed` decision, about forty minutes
of work stranded in an untracked file in the worker's worktree, and a person asked
to intervene for what was a transport failure.

The sequence, from the worker's `.marshal/marshal.log` and the factory journal:

1. `14:39:10Z` — `provider connection lost; waiting for connectivity … read
   stream: context deadline exceeded`; the reconnect budget ran out at `14:41:10Z`
   (`no stream activity from deepseek/deepseek-v4.1-flash for 5m0s; reconnect
   budget of 2m0s exhausted`).
2. The loop salvaged the partial text (`salvaged_bytes=67`): one narration
   sentence, no tool call. It then nudged the model for the missing tool call and
   sent a fresh request, which stalled for another five minutes and failed the same
   way at `14:48:15Z`.
3. `host/synthesize_report` answered `outcome: "incomplete"` with an empty
   `reason`. `synthesizeParse` substituted its default sentence, and
   `factoryReportFromSynthesis` returned
   `ErrFactoryInvalidResult`.
4. `factory_controller.go` marked that error `Confirmed`, raised the
   `worker_failed` decision, and parked the item.

## What is wrong

**F1 — a transport stall is confirmed as a definitive worker failure.**
`web/bridge/factory_controller.go:4401–4412` sets `out.Confirmed = true` for every
`ErrFactoryInvalidResult` and `ErrFactoryWorkerFailed`. Beside it the controller
has a retry path for a worker runtime lost to a restart (`factoryWorkerRestarted`
→ `settleRestartedWorker`, `:4387–4395`) and for a provider rate, usage or quota
limit (`factoryProviderLimitOf` → `settleProviderLimited`, `:4381`), and none for a
turn whose provider stream stalled. The item has nothing to retry: it parks and
waits for a person.

**F2 — the agent loop continues a dead stream on narration that adds nothing.**
`internal/agent/runner.go:1849–1868` counts `StreamRecoveries++`, logs "recovered
from a mid-turn provider error", and adds a message for any non-empty partial. The
loop then nudges the model for a tool call and sends a fresh request. There is no
per-turn cap and no check that "the salvaged text adds nothing and repeats the
previous assistant message → fail with the transport error". The idle timeout and
the reconnect budget are per request, so two stalls cost about fourteen minutes of
wall time before the turn ends (`docs/request-timeouts/feature-spec.md`).

**F3 — the synthesis boundary loses the cause.** `internal/agent/report_synth.go`
lines 510–516 substitute the default "the turn did not finish the task, so it cannot
be reported as complete" for an `incomplete` outcome with an empty `reason`, and
the role schemas list `reason` as required but admit an empty string
(`report_synth.go:60–131`). `web/bridge/factory_synthesize.go:431–440` passes
that reason straight through. The worker's stream error is not in the synthesis
request (`factorySynthRequest`, `factory_synthesize.go:319`;
`synthesizeUserPrompt`, `report_synth.go:874`), so the decision, the Studio's stop
card and `history` show only a generic sentence.

**F4 — the round's work is not preserved.** `rounds[0].headSha` is `""` and
`implementation` is `null`; the only progress is the untracked
`app/lib/src/model/marshal_supervisor.dart` in the worker's worktree
(`state/work/fdbb49dc41530034`). A round whose turn ends incomplete commits
nothing, so the item's Changes tab and PR #585 show none of it, and a discard
loses it.

**F5 — the pre-write snapshot store could not be measured (secondary, same
window).** Every `file.edit` and `shell.run` logged `snapshot capture unavailable
… reason=unreadable_file path=…/snapshots`, suppressed for five minutes at a time
(`internal/snapshot/retention.go:101,132,163`). `ReclaimForAdmission` returns the
generic "the snapshot store could not be measured" message whenever
`reclaimUntil` yields nil, which it does for any `UsageContext` error
(`retention.go:223–228`; `usage.go:361`, `usageWith` at `:390`). A store of 9.7 GB
with 360 generations is readable by the user right now, so the measurement
failure is a bug in the accounting pass, not a permission problem. It disabled
rollback protection for the whole run and blocked generation reclamation.

## Decisions

**D1 — A worker result is invalid because its provider stream stalled is retried,
not confirmed.** Classify the error's cause: a worker turn that ended from the
transport (the agent's own no-stream-activity timeout or a
`context deadline exceeded` on the stream) takes a retry path beside
`settleProviderLimited`. The same step (the same `implement` or `review`, round
and `ExpectedHead`) is re-dispatched after a bounded backoff with a per-effect
retry budget, journalled with its cause; it does not charge a repair round and
raises no `worker_failed` decision. When the budget is exhausted the
`worker_failed` decision names the cause. Old journals stay byte-stable: the
budget is a new `omitempty` field on `FactoryEffect`.

**D2 — The loop stops continuing a stalled stream on narration that adds
nothing.** A salvaged partial with no tool call that repeats the last assistant
message is not progress: the turn fails with the transport error instead of
nudging again. Cap recoveries per turn, and make the stream idle timeout and the
reconnect budget per-turn budgets rather than per-request, so a second stall
cannot buy a second full wait.

**D3 — Synthesis carries the cause.** Require a non-empty `reason` for an
`incomplete` outcome in `synthesizeParse`, and pass the worker turn's last stream
error into `SynthesizeReportParams` so the synthesizer writes it. An empty reason
is repaired with the existing repair turn (`synthesizeRepairPrompt`, which answers
a schema-rejected answer) rather than substituted.

**D4 — A turn that ends incomplete checkpoints its work.** When a worker result
is invalid for a transport cause, commit the worker's worktree to a WIP ref and
record its head on the effect, so the work shows in the item's Changes and PR and
survives a retry or a discard; the retry continues from that head.

**D5 — The snapshot measurement failure is fixed and its error is surfaced.**
`ReclaimForAdmission` carries the underlying `UsageContext` error into its
message instead of replacing it, and the accounting pass that failed on this
store's shape is fixed, with a regression test for a store of many generations
under one workspace.

## Anchors to re-read on the execution base

- `web/bridge/factory_controller.go:4381–4412` — the provider-limit, restarted
  worker and confirmed-invalid-result branches.
- `web/bridge/factory_provider_limits.go:102,474,499` — `factoryProviderLimitOf`,
  `factoryProviderLimitedDispatch`, `settleProviderLimitRecovery`.
- `web/bridge/factory_synthesize.go:319,431–440` — `factorySynthRequest` and
  `factoryReportFromSynthesis`.
- `internal/agent/runner.go:1849–1868` — the mid-stream salvage path.
- `internal/agent/report_synth.go:60–131,495–516,874,952` — the role schemas,
  `synthesizeParse`, `synthesizeUserPrompt`, `synthesizeRepairPrompt`.
- `internal/snapshot/retention.go:101–175,217–231` and
  `internal/snapshot/usage.go:361–430` — `ReclaimForAdmission`, `reclaimUntil`,
  `UsageContext` and `usageWith`.

## Constraints

Keep `web/` standard library only and the contract finance generated (regenerate
the Dart module on any wire change). Preserve prompt-prefix stability: nothing
written here goes ahead of the transcript mid-turn. Use `testenv.Run` in any new
test package. Do not overlap the in-flight Factory work: stale-review settlement
(item `8089b59c`), the Studio recovery cause copy (`cc30b3e6`) and the report
synthesis plans already own the reviewer-checkout-head case and the report
prompt schema.
