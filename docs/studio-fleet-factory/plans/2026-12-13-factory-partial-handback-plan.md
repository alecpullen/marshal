# Factory partial hand-back: continue work an implementer hands back

Factory: `key: factory-partial-handback`, `needs: []`, `notAlongside: [ci-speed-3, factory-journal-size-3]`.

An implementer that commits part of the plan and says exactly what remains has
behaved well. Today the factory treats that as an invalid result and stops for
a person. After this plan, the factory resumes the same implementer session
with its own list of what remains, as a round against the item's allowance. It
stops for a person only when:
- the allowance runs out;
- a turn makes no progress;
- the turn really was cut off or unclear.

- **Authored against:** `main` at `144ce73e5`.
- **Executed as:** one commit per task,
  `factory-partial-handback: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move.

## Findings

1. **The case that prompted this.** On 12 December, B15 (`4EC0CD`) ran one
   implementer turn of 57 minutes and made one commit per task for its three
   tasks: 25 files, +845/−170. Its final message listed what was left of
   tasks 2 and 3, and said no web build was run.
   - The synthesizer answered `incomplete`.
   - The item went to `needs_input` with a `worker_failed` decision ("factory
     worker result invalid: factory: synthesizer reported an incomplete
     turn").
   - It had used 1 round of 5. Its commits were in the checkout, unpublished.
2. **The synthesizer.** `internal/agent/report_synth.go` offers three
   outcomes (`complete`, `needs_input`, `incomplete`; schemas around lines 68
   and 111). The implementer rules (around line 801) say: "Never report
   'complete' for a turn that was cut off, stopped early, abandoned the task,
   or handed work back. Use 'incomplete'". So an honest hand-back and a turn
   that was cut off share one outcome.
   - The wire mirror is `internal/acpwire/synthesize.go`
     (`SynthesizeOutcomeIncomplete`).
3. **The bridge side.** `factoryReportFromSynthesis`
   (`web/bridge/factory_synthesize.go:426`) turns `incomplete` into an error
   wrapping `ErrFactoryInvalidResult`. The executor marks it confirmed
   (`factory_controller.go`, around line 3769). Completing an effect with an
   error makes a `worker_failed` decision (around line 1662).
4. **The parsed report.** `ParseFactoryReport` (`factory_prompts.go:165`)
   reads a worker's own final JSON report, with outcomes `complete` and
   `needs_input`.
5. **Rounds.**
   - The allowance is the sum of the item's grants (`factoryAllowance`,
     `factory_controller.go:27`), starting from the approval's `MaxRounds`.
   - A repair is a resumed implementer turn in a new round, with
     `BuildFactoryRepairPrompt` (`factory_prompts.go:687`).
   - The existing "continuation" machinery (`prepareContinuation` and the
     functions after it, around line 3504) is a different thing: it continues
     a turn that waited on subagents. Leave it alone.
6. **What a person can do today:** retry from the decision, which continues
   the same session with the commits in place.

## Decisions

1. **A fourth outcome, `partial`.**
   - The synthesizer may answer `partial` for an implementer turn that handed
     work back on purpose: it says what it finished and what remains, and it
     left its work committed.
   - `partial` requires a non-empty `summary` (what was done) and a
     non-empty `remaining` list, each item one piece of plan work in the
     turn's own words.
   - `incomplete` keeps its meaning for a turn that was cut off, stopped
     without saying why, or cannot be read, and still stops for a person.
   - A reviewer is never `partial`.
   - The rules text says which is which, with the two cases side by side.
2. **The parsed report too.** A worker's own final report may say
   `"outcome": "partial"` with `summary` and `remaining`, validated the same
   way. The implementer prompt gains one paragraph:
   - if the plan cannot be finished in this turn, commit what is done, and
     report `partial` with the remaining work;
   - never report `complete` for unfinished work.
3. **The bridge accepts it.** An implement effect whose report is `partial`
   completes successfully, with the report on the round:
   - the summary;
   - the remaining list;
   - the commits from the turn's start head to its end head, which the bridge
     reads and the model never supplies.

   Nothing is published.
4. **What follows a partial.**
   - The controller derives a `resume` of the same implementer in a new
     round, with a continuation prompt naming:
     - the remaining list;
     - the commits so far;
     - that the turn should finish the plan and then report as usual.
   - The round counts against the allowance, as a repair does. When the
     allowance is spent, the item stops with a `rounds_exhausted` decision
     that carries the remaining list. That uses the decision kind the factory
     already uses for a spent allowance, if there is one (read the code), or
     a new one named so.
5. **No progress stops it.** A partial stops for a person, with a
   `no_progress` decision carrying both remaining lists, when:
   - the turn's end head equals its start head and the tree is unchanged;
   - or its remaining list is the same as the previous partial's in the same
     run of continuations, compared after normalising whitespace and case.
6. **Publishing waits for a finished turn.** Continuations run against the
   unpublished checkout. The first non-partial `complete` turn publishes as
   today, so CI and review see the finished plan.
7. **Visibility.**
   - The item's history records `handed_back`, with the remaining list, and
     `continued`, with the round.
   - The timeline and the item's status show "continuing: N items left".

## Non-goals

- Splitting a plan automatically.
- Publishing partial work. A later plan may publish after each continuation,
  so the work survives losing the checkout, once multi-host factory plan 6
  makes that matter.
- Changing what `incomplete` means for a reviewer.

## Contracts

- Synthesis outcome `partial` with `remaining` (a list of strings), in
  `internal/acpwire`, `internal/agent/report_synth.go`'s schemas, and the
  bridge's mirror in `factory_synthesize.go`.
- `FactoryReport.Remaining`.
- History kinds `handed_back` and `continued`.
- Decision `no_progress`.

Regenerate the Dart contract if `FactoryReport` is on the wire.

## Tasks

1. **The synthesizer.** Implement Decision 1 on the host side.
   - Tests in `internal/agent`: `TestSynthPartialNeedsSummaryAndRemaining`,
     `TestSynthReviewerIsNeverPartial`,
     `TestSynthRulesTellPartialFromIncomplete`.
2. **The bridge's reading.** Implement Decisions 2 and 3.
   - Tests: `TestPartialSynthesisCompletesTheImplementEffect`,
     `TestParsedPartialReportIsAccepted`,
     `TestPartialWithoutRemainingIsInvalid`,
     `TestIncompleteStillStopsForAPerson`.
3. **Continuing.** Implement Decision 4.
   - Tests: `TestPartialResumesTheSameSessionWithTheRemainingList`,
     `TestContinuationCountsAgainstTheAllowance`,
     `TestSpentAllowanceStopsWithTheRemainingList`.
4. **No progress.** Implement Decision 5.
   - Tests: `TestPartialWithoutNewCommitsStops`,
     `TestRepeatedRemainingListStops`.
5. **Publishing and visibility.** Implement Decisions 6 and 7, with a Studio
   widget test for the status line if the Studio renders it.
   - Test: `TestFinishedContinuationPublishesOnce`.
6. **An end-to-end scenario** in the factory's scripted end-to-end test: an
   implementer hands back once with two items left, then finishes. Exactly
   one publish follows, and the review sees the whole change.
7. **Documentation.** Describe partial hand-back in the factory spec's round
   section and `docs/studio-fleet-factory/README.md`.

## Verification

`CGO_ENABLED=1 go test ./internal/agent/... ./internal/acpwire/... ./web/...`,
`go vet ./...`, `gofmt -l .`, the Dart contract currency test, and
`cd app && flutter test` if the Studio changed.
