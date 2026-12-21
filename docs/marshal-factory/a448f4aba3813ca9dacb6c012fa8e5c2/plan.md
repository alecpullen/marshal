# Implementation Plan: Factory Prompts & Round Convergence

Follow `AGENTS.md`. Keep `web/` standard-library only (`TestWebIsStdlibOnly`). Do not modify `web/bridge/reciperun.go` (owned by `studio-auto-1-recipes`).

---

### Task 1: Fix `FindingAnswers` convergence, clearing-review causes, `OutsideRepair` filtering, and duplicate cause names

**Files:**
- `web/bridge/factory_prompts.go`
- `web/bridge/factory_controller.go`
- `web/bridge/factory_round_causes_test.go` (or `factory_controller_test.go`)

**Changes:**
1. In `web/bridge/factory_controller.go`:
   - Fix `factoryFindingAnswerFixed` (lines 3258-3265) to fail safe on duplicate IDs: return `true` only when at least one answer matches `id` and **every** matching answer has `Fixed == true`.
   - Add a shared helper `factoryUnfixedEarlierFindings(i FactoryItem, r FactoryRound) []FactoryEarlierFinding`: given round `r` (when `r.Review != nil`), collect every required earlier finding for `r` where `!factoryFindingAnswerFixed(r.Review.FindingAnswers, ef.ID)` and no direct finding in `r.Review.Findings` already duplicates the same location/title.
   - Update `factoryRoundReviewSendBackCount` (lines 3294-3306) and `factoryNotConvergingReason` (lines 3385-3407) to include `factoryUnfixedEarlierFindings(i, r)` so repeat reviews rejecting via `FindingAnswers` (`fixed: false`) are counted accurately and trigger non-convergence properly.
2. In `web/bridge/factory_prompts.go`:
   - Extend `factoryRoundCauses` with `UnfixedEarlier []FactoryEarlierFinding` (and `FindingsRepeat bool` to know whether `Findings` came from a repeat review).
   - In `factoryRoundCausesOf` (lines 2143-2145): set `c.Findings = prev.Review` and `c.UnfixedEarlier = factoryUnfixedEarlierFindings(i, prev)` **only** when `prev.Review != nil && !factoryRoundReviewClears(i, prev)` (i.e. the review actually sent the item back and was not accepted).
   - In `factoryRoundCauseNames` (lines 2172-2210):
     - Emit `contract.FactoryRoundCauseReview` when `c.Findings != nil || len(c.UnfixedEarlier) > 0`.
     - Guard `contract.FactoryRoundCauseConflict` (line 2201) with `!factoryCauseNamed(names, contract.FactoryRoundCauseConflict)` so stale CI + PR/restack conflict never appends `conflict` twice.
   - In `factoryRepairFindingsSection` (lines 1946-1962):
     - Exclude repeat-review `OutsideRepair: true` `should-fix` findings from the `required` section (checking `factoryFindingSendsBack(finding, repeat)`).
     - Render any `c.UnfixedEarlier` findings in the `required` section with their ID, severity, location, title, and body so the implementer knows exactly what remained unfixed.
   - In `factoryRepairRequiredAnswers` (lines 910-926): include not only `earlier.Round == evidence.PreviousRound` findings, but also any earlier finding from prior rounds that was required in `PreviousRound` and remained unfixed (`!factoryFindingAnswerFixed(prev.Review.FindingAnswers, earlier.ID)`).
3. Add tests covering:
   - Repeat review returning `Findings: nil` + `FindingAnswers: [{ID: "1/0", Fixed: false}]` derives `review` cause (no `nothing_to_repair`), renders the unfixed finding in the repair prompt, carries `"1/0"` forward into Round 3's `requiredAnswers`, and counts toward `factoryRoundReviewSendBackCount` / `factoryNotConvergingReason`.
   - Duplicate `FindingAnswers` `[{ID:"1/0", Fixed:true}, {ID:"1/0", Fixed:false}]` evaluates to `false`.
   - Clearing review with only `nit`s or repeat-review `OutsideRepair: true` `should-fix` findings does **not** stamp `review` cause on a subsequent conflict/stale-CI merge round (stays free, does not hit `exhausted`), and does not place `OutsideRepair` should-fix findings into required repairs.
   - Stale CI + conflict produces only one `conflict` cause.

**Verify:**
```bash
go test ./web/bridge -run "TestFactoryRoundCauses|TestFactoryRepeatReview|TestFactoryNotConverging|TestFactoryFinding" -v
```

---

### Task 2: Fix `prepush_failed` retry across `park`/`resume` and make `factoryUnintegratedSection` reachable

**Files:**
- `web/bridge/factory_controller.go`
- `web/bridge/factory_prompts.go`
- `web/bridge/factory_workers.go`
- `web/bridge/factory_controller_test.go` (or existing prepush/subagent tests)

**Changes:**
1. In `web/bridge/factory_prompts.go` and `web/bridge/factory_controller.go`:
   - Add a helper `factoryPrePushRepairBefore(i FactoryItem, at int) *FactoryEffect` that walks backward from `at-1` skipping `Kind == "resume"` and `Kind == "park"` and returns the preceding `publish`/`update` effect if its `Outcome != nil && Outcome.StopReason == factoryPrePushFailed`.
   - In `deriveFactoryEffect` (`web/bridge/factory_controller.go:2260-2296`, `2832-2893`): set `prePushRepair = true` when resuming into `"implement"` after a parked `prepush_failed` publish/update so Round 1 retries continue Round 1 (never deadlocking in `nothing_to_repair`) and Round 2+ retries continue their current round instead of opening a new round.
   - In `factoryPrePushSection` (`web/bridge/factory_prompts.go:1398-1424`): use `at := factoryEffectAt(item, effect.ID)` and reuse `factoryPrePushRepairBefore(item, at)` so the failing pre-push command and evidence are rendered even after `park` + `resume`.
2. In `web/bridge/factory_workers.go` (line 803) and `web/bridge/factory_prompts.go` (lines 1328-1380):
   - In `factory_workers.go:803`: fetch `unintegrated := w.factoryRepairChildren(...)` whenever `effect.Kind == "implement"` and subagents are enabled (not gated on `effect.Round > 1`).
   - In `buildFactoryPrompt` (`factory_prompts.go:1328-1381`): emit `factoryUnintegratedSection(unintegrated)` for `implement` prompts whenever `len(unintegrated) > 0` — including inside the `continues` branch and the `causes.HandBack != nil` branch (avoiding duplicate emission in the existing repair branch).
3. Add tests covering:
   - Round 1 and Round 2 `prepush_failed` → `park` → user retry → `resume` → `implement` continues the same round (no `nothing_to_repair`, no extra round spent) and includes the pre-push command/output in the implementer prompt.
   - Round 1 `factoryDelegatedIntegration` rejection → retry (`continues == true`) includes `factoryUnintegratedSection` with the unintegrated subagent IDs.

**Verify:**
```bash
go test ./web/bridge -run "TestFactoryPrePush|TestFactorySubagent|TestFactoryDelegated|TestFactoryPrompt" -v
```

---

### Task 3: Fix stale-CI merge target, `RequestRepair` reason, `describe` Q&A, prompt section scoping, and legacy report parser

**Files:**
- `web/bridge/factory_prompts.go`
- `web/bridge/factory_controller.go`
- `web/bridge/factory_ci_fresh_test.go`
- `web/bridge/factory_prompts_test.go` (or existing prompt/describe tests)

**Changes:**
1. **Stale-CI merge target (`web/bridge/factory_prompts.go:2449`, `web/bridge/factory_ci_fresh_test.go:431`):**
   - Change line 2449 to pass `factoryTargetBranch(item), c.ChecksTarget` (merging the target commit SHA, matching line 2425; if `c.ChecksTarget == ""`, fall back to `"origin/" + factoryTargetBranch(item)`). Update `factory_ci_fresh_test.go:431` from `"git fetch origin main, then git merge main"` to `"git fetch origin main, then git merge main-now"`.
2. **`RequestRepair` user reason (`web/bridge/factory_controller.go:4641-4650`):**
   - When `strings.TrimSpace(reason) != ""` and round allowance is not exhausted, append a 0-round `FactoryGrant{ID: requestID, Reason: reason, AdditionalRounds: 0, At: now}` (leaving `granted == false`) so `factoryRetryReasonSection` delivers the user's instruction to the implementer.
3. **`describe` `needs_input` continuation & Q&A (`web/bridge/factory_controller.go:2598-2608`, `web/bridge/factory_prompts.go:264, 1728-1740`):**
   - In `deriveFactoryEffect` `case "describe"`: check `last.Outcome.Error != "" || (last.Outcome.Report != nil && last.Outcome.Report.Outcome != "complete")` so a `describe` returning `needs_input` continues `describe` once answered instead of parking.
   - In `factoryQuestionAt` (`factory_prompts.go:1728-1740`): include `"describe"` and only attach an answered question to a matching step kind so an older `implement` Q&A never leaks into `describe`.
   - In `parseFactoryReport` (`factory_prompts.go:264`): check whether the role/step allows `partial` (only `implementer` implement turns; reject `partial` when `describe` or `reviewer`).
4. **Unjournalled effects in `factoryRetryReasonSection` and `factoryAnsweredQuestionSection` (`web/bridge/factory_prompts.go:1680-1689, 1845-1884`):**
   - In `factoryRetryReasonSection`: return `""` when `effect.Kind != "implement" && effect.Kind != "review"`, track `foundAfterGrant`, and return `""` when `(foundAfterGrant && !shown) || (!foundAfterGrant && journalled)`.
   - In `factoryAnsweredQuestionSection`: use `at := factoryEffectAt(item, effect.ID)`.
5. **Legacy report extraction & validation hygiene (`web/bridge/factory_prompts.go:55-167, 270-376`):**
   - Upgrade `factoryReportBlock` / fenced extraction to scan lines tracking CommonMark backtick fence lengths (`>= 3` backticks at line start after optional spaces/tabs, closed only by a line with `>=` opening backticks and no info string), preferring the last `json`/`JSON` tagged fence whose trimmed body is `{...}`, else the last bare fence whose trimmed body is `{...}`, else raw trimmed `{...}` (do not modify `reciperun.go`).
   - In `factoryEscapeControlsInStrings`: when `escaped && ch < 0x20`, emit an extra `\` before `factoryControlEscape(ch)` so `\` + `<ctrl>` stays valid JSON decoding to `\` + `<ctrl>`.
   - In `parseFactoryReport`: run the `inputsAccessible == false` → `needs_input` conversion **before** checking `summary == ""`, and clear `Narration`/`RoundNote` unless `role == "implementer" && wire.Outcome != "partial"` and `Findings`/`FindingAnswers` unless `role == "reviewer" && wire.Outcome == "complete"`.
6. Add unit tests covering each fix above.

**Verify:**
```bash
go test ./web/bridge/...
```
