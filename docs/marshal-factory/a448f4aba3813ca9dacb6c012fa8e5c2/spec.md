# Factory Prompts & Convergence: FindingAnswers, Clearing Reviews, Pre-Push Retries, Subagents, and Describe Q&A

## Problem

Auditing `web/bridge/factory_prompts.go`, `web/bridge/factory_controller.go`, and `web/bridge/factory_workers.go` on `origin/main` uncovered four high-severity convergence/prompt bugs and five medium-severity lifecycle/parser bugs:

1. **Unfixed `FindingAnswers` (`fixed: false`) breaks round-cause derivation, repair prompts, required answers, and convergence (`factory_prompts.go:910-926, 1946-1962, 2143-2145`, `factory_controller.go:3258-3306, 3385-3407`).**
   - A repeat review can validly send an item back with `Findings: nil` and `FindingAnswers: [{ID: "1/0", Fixed: false}]`.
   - `factoryRoundCausesOf` only sets `c.Findings = prev.Review` when `len(prev.Review.Findings) > 0`, leaving `c.Findings == nil` and causing `factoryRoundRepairsNothing` to halt the item in a **`nothing_to_repair` deadlock**.
   - Even when another cause keeps the round going, `factoryRepairFindingsSection` never shows the unfixed earlier findings to the implementer.
   - `factoryRepairRequiredAnswers` filters strictly to `earlier.Round == evidence.PreviousRound`, silently dropping round `N-2` findings answered `fixed: false` in round `N-1` from round `N`'s `requiredAnswers`.
   - `factoryRoundReviewSendBackCount` and `factoryNotConvergingReason` only inspect `r.Review.Findings`, reporting count `0` and bypassing non-convergence detection.
   - `factoryFindingAnswerFixed` returns on the **first** matching ID, failing open on duplicate conflicting entries (`[{id:"1/0", fixed:true}, {id:"1/0", fixed:false}]` evaluates to `true`).
2. **Clearing reviews with nits or `OutsideRepair` should-fix findings are misclassified as `review` repair causes (`factory_prompts.go:1946-1962, 2143-2145, 2178-2202`).**
   - Because `factoryRoundCausesOf` checks `len(prev.Review.Findings) > 0` instead of whether the review sent the item back, a round that **cleared** review with only nits or repeat-review `OutsideRepair: true` should-fix findings (or accepted findings) still gets stamped with `contract.FactoryRoundCauseReview`.
   - When that item later needs a **free** conflict-merge or stale-CI-merge round, `factoryRoundSpends` charges the repair allowance (immediately halting with `exhausted` if allowance is spent), and `factoryRepairFindingsSection` tells the implementer to fix `OutsideRepair: true` should-fix findings in untouched code.
   - Additionally, `factoryRoundCauseNames` appends `contract.FactoryRoundCauseConflict` twice when stale CI checks and a PR/restack conflict coincide.
3. **Retrying a parked `prepush_failed` decision deadlocks in `nothing_to_repair` (Round 1) or burns an extra round while dropping pre-push output (Round 2+) (`factory_controller.go:2099-2296, 2832-2893`, `factory_prompts.go:1398-1424`).**
   - After 3 pre-push failures, the controller parks the implementer (`ResumeTo: "implement"`). On retry, `deriveFactoryEffect` arrives via `case "park"` → `resume` → `case "resume"`, which never sets `prePushRepair = true`, and `factoryPrePushSection` stops walking backward on `Kind == "park"`.
   - Round 1 retries immediately deadlock in `nothing_to_repair`; Round 2+ retries open a new round (spending allowance) with zero pre-push error output.
4. **`factoryUnintegratedSection` is unreachable on `factoryDelegatedIntegration` rejections (`factory_prompts.go:1328-1380`, `factory_workers.go:802-809`).**
   - Rejected turns remain in the same round (`factoryRoundContinues == true`), entering the `if continues` branch of `buildFactoryPrompt` which never calls `factoryUnintegratedSection`. Moreover, `factory_workers.go:803` only calls `factoryRepairChildren` when `effect.Round > 1`, skipping Round 1 retries entirely, and the `HandBack != nil` branch also omits `factoryUnintegratedSection`.
5. **Medium prompt, lifecycle, and legacy-parser bugs:**
   - **Stale-CI merge command (`factory_prompts.go:2449`):** Writes `git fetch origin %s, then git merge %s` with `factoryTargetBranch(item)` twice — merging local `<branch>` (often stale or missing) instead of `c.ChecksTarget`.
   - **`RequestRepair` drops user instruction (`factory_controller.go:4641-4650`):** When round allowance is not exhausted, no `FactoryGrant` is appended, so `factoryRetryReasonSection` never delivers the user's repair note to the implementer.
   - **`describe` `needs_input` & `partial` (`factory_controller.go:2598-2608`, `factory_prompts.go:264, 1728-1740`, `factory_synthesize.go:723`):** `case "describe"` only checks `last.Outcome.Error != ""` (parking instead of continuing after a question is answered), `factoryQuestionAt` skips `describe` (never delivering the answer), and `parseFactoryReport`/`factoryReportFromSynthesis` allow `outcome: "partial"` on `describe`.
   - **Unjournalled effects in `factoryRetryReasonSection` / `factoryAnsweredQuestionSection` (`factory_prompts.go:1680-1689, 1845-1884`):** Stale retry reason can leak onto unjournalled effects and `describe`, while `factoryAnsweredQuestionSection` uses `at := -1` instead of `factoryEffectAt`, dropping answers for unjournalled effects.
   - **Legacy report extraction & validation ordering (`factory_prompts.go:55-167, 270-376`):** `lastBareJSONBlock` rejects 4+ backtick fences and terminates early on embedded ```` ``` ````; `factoryEscapeControlsInStrings` corrupts `\` followed by a raw control byte into `\\n` (dropping the newline); `parseFactoryReport` checks `summary == ""` before converting `inputsAccessible: false` to `needs_input` and retains foreign narration/findings fields.

## Goals & Decisions

1. **Fail-safe `FindingAnswers` & full unfixed-finding propagation:**
   - `factoryFindingAnswerFixed(answers, id)` returns `true` only when at least one entry matches `id` and **every** matching entry has `Fixed == true`.
   - Add a shared helper `factoryUnfixedEarlierFindings(i FactoryItem, r FactoryRound) []FactoryEarlierFinding` that returns required earlier findings for round `r` whose answer in `r.Review.FindingAnswers` is not fixed (deduplicated against findings re-reported directly in `r.Review.Findings`).
   - In `factoryRoundCausesOf`: set `c.Findings = prev.Review` (and `c.UnfixedEarlier = factoryUnfixedEarlierFindings(i, prev)`) **only** when `prev.Review != nil && !factoryRoundReviewClears(i, prev)` (i.e. `factoryRoundReviewSendsBack(i, prev)` and not accepted).
   - Update `factoryRepairFindingsSection` to render both required direct findings (excluding `OutsideRepair: true` `should-fix` findings on repeat reviews via `factoryFindingSendsBack`) and `c.UnfixedEarlier`, keeping `nit`s in the optional block.
   - Update `factoryRepairRequiredAnswers` to carry forward any earlier finding answered `fixed: false` in `PreviousRound` (in addition to `PreviousRound`'s own sending-back findings).
   - Update `factoryRoundReviewSendBackCount` and `factoryNotConvergingReason` to count/describe unfixed earlier findings alongside direct sending-back findings.
   - Deduplicate cause names in `factoryRoundCauseNames` so `conflict` is never appended twice.
2. **Pre-push retry across `park`/`resume`:**
   - Add a helper (e.g. `factoryPrePushRepairPending(i, at)`) walking back past `"resume"` and `"park"` effects to detect a preceding `publish`/`update` with `StopReason == factoryPrePushFailed`. Use it in `deriveFactoryEffect` (staying on the same round with `prePushRepair = true` on retry) and in `factoryPrePushSection` (using `factoryEffectAt(item, effect.ID)` and skipping both `"resume"` and `"park"`).
3. **Always-reachable `factoryUnintegratedSection`:**
   - In `factory_workers.go:803`, fetch `factoryRepairChildren` whenever `effect.Kind == "implement"` and subagents are enabled (including Round 1 retries).
   - In `buildFactoryPrompt` (`factory_prompts.go`), emit `factoryUnintegratedSection(unintegrated)` whenever `effect.Kind == "implement"` and `len(unintegrated) > 0` (in `continues`, `HandBack`, direct-CI, and normal repair branches alike).
4. **Prompt, `RequestRepair`, `describe` Q&A, and legacy-parser fixes:**
   - Fix `factory_prompts.go:2449` to `git fetch origin %s, then git merge %s` with `factoryTargetBranch(item), c.ChecksTarget` (updating `factory_ci_fresh_test.go:431`).
   - In `RequestRepair` (`factory_controller.go:4641-4650`), when `strings.TrimSpace(reason) != ""` and allowance is not exhausted, append a 0-round `FactoryGrant{ID: requestID, Reason: reason, AdditionalRounds: 0, At: now}` (keeping `granted == false`) so `factoryRetryReasonSection` delivers the user's instruction.
   - In `deriveFactoryEffect` `case "describe"`, check `last.Outcome.Error != "" || (last.Outcome.Report != nil && last.Outcome.Report.Outcome != "complete")`. Include `"describe"` in `factoryQuestionAt` (scoped to matching step kind), and reject `outcome == "partial"` on `describe` in `parseFactoryReport`.
   - Fix `factoryRetryReasonSection` (guard `implement`/`review`, track `foundAfterGrant`) and `factoryAnsweredQuestionSection` (use `factoryEffectAt`).
   - Harden `factoryReportBlock` / `lastBareJSONBlock` (line-by-line CommonMark backtick fence scanner handling `>= 3` backticks and tagged `json`/`JSON` or bare fences without touching `reciperun.go`) and `factoryEscapeControlsInStrings` (preserve `\` before raw control bytes). Run `inputsAccessible: false` conversion before `summary == ""` check and strip foreign fields in `parseFactoryReport`.

## Non-Goals

- Touching `web/bridge/reciperun.go` (`lastJSONBlock` is handled in `studio-auto-1-recipes`).
- Touching `web/bridge/factory_ci_repair.go` or `web/bridge/factory_ocr.go` (handled in Plans 3 and 4).

## Verification

- `go test ./web/bridge/...` passes, including `TestWebIsStdlibOnly` and new unit/controller tests covering every scenario above.
