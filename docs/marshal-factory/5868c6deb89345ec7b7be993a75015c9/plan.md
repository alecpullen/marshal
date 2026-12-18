# Factory polish 8: a missing round note does not fail a completed turn

Factory: `key: factory-round-note-optional`, `needs: []`, `notAlongside: []`.

Accept a valid completed implementer report when it has no separate round note
(F1/R1), without inventing one; retain the existing `describe` step when the
whole-change PR description is owed.

- **Design:** [../feature-spec.md](../feature-spec.md): F1, R1, D1.
- **Authored against:** `main` at `b3b1d41ab`.
- **Executed as:** one commit per task,
  `factory-round-note-optional: task N — <title>`.

Re-read anchors on the execution base before editing. The prompt requests a
round note, but the report synthesizer explicitly says it may be absent and
must not be invented; fix the validation mismatch, not the worker's completed
result.

## Findings and anchors

1. `web/bridge/factory_synthesize.go`:
   - `factoryReportFromSynthesis` validates `report.RoundNote` and then rejects
     an empty note for a complete later implementer effect (around lines
     710–715).
   - `resolveTurnReport` repeats that rejection for the legacy JSON fallback
     (around lines 1039–1045).
2. `internal/agent/report_synth.go:1141–1144`: the synthesizer is explicitly
   told to copy a round note only when the worker wrote a separate one,
   otherwise leave it empty and never invent it.
3. `web/bridge/factory_prompts.go:1307–1315`: later implementer prompts ask
   for a round note. Keep the request useful, but make clear that absence of a
   distinct round note does not invalidate the completed work.
4. `web/bridge/factory_narrated_round.go:41–63`: `factoryDescriptionOwed`
   already detects a later narration with no round note and keeps the PR
   description step owed.

## Task 1: pin optionality in tests

**Files:** `web/bridge/factory_synthesize_test.go`,
`web/bridge/factory_narrated_round_test.go`,
`web/bridge/factory_round_note_controller_test.go` (new).

- [ ] Add failing tests for both input paths: a synthesized complete report
  for an implementer round greater than one with a valid narration and an
  empty `RoundNote` is accepted; the legacy parsed report path accepts the same
  complete report with no `roundNote` field.
- [ ] Assert that a non-empty malformed/over-limit round note is still
  rejected, and that a missing required narration remains invalid. Do not make
  `RoundNote` a place to hide a missing whole-change description.
- [ ] Add a `factoryDescriptionOwed` test showing the accepted later narration
  with no round note still owes a description, while a completed `describe`
  report discharges that obligation.
- [ ] Run the new focused tests and verify they fail for the current mandatory
  checks, not because fixtures are malformed.

## Task 2: align the prompt and report contract

**Files:** `web/bridge/factory_synthesize.go`,
`web/bridge/factory_prompts.go`, and the tests above.

- [ ] Remove only the two “later implementer report requires a round note”
  rejections. Keep `validateFactoryRoundNote` for non-empty values and all
  other report identity, narration, outcome and size validation.
- [ ] Update the later-round prompt to request a note when the turn produced a
  distinct round-specific explanation, and state that it may be omitted rather
  than guessed. Keep the synthesizer instruction consistent; it transcribes
  the worker and never writes a narrative on its behalf.
- [ ] Repeat the tests from Task 1. Confirm a later round with no note is
  accepted, but `factoryDescriptionOwed` still routes the item through
  `describe` before readiness.
- [ ] Commit as `factory-round-note-optional: task 2 — accept complete reports without a round note`.

## Verify

Run `scripts/test.sh quick ./web/bridge -run 'Test.*(Synthesis|RoundNote|DescriptionOwed)'`
and then `scripts/test.sh quick ./web/bridge`. If the focused names differ after
re-reading the test file, use the actual names and record the command. Do not
claim the whole package passed if only the focused tests ran.
