# Skip the review when everything passes: plan

**Goal:** A person can choose, per work item, that the review is skipped when the plan was followed exactly and the checks pass. In every other case the normal review runs.

**Spec:** the approved specification beside this plan (rules R1–R7).
**Factory key:** factory-review-option
**Needs:** none
**Base commit:** `3962f2a2a`

## Non-goals

- No project default, no batch choice, no MCP tool that sets the choice.
- No change to required checks, acceptance criteria, merging, or the review itself.
- No change to an item whose choice was never set: its journal, prompts for reviewers and derived steps stay as they are.

## Assumptions (verified at `3962f2a2a`)

- Every step that leads to a reviewer in `web/bridge/factory_controller.go` ends as `kind` `spawn` or `resume` with `role == "reviewer"`, or as `kind == "review"`. After the derivation, one block starting `if kind == "review" || (kind == "spawn" && role == "reviewer")` records a pending conflict, and the acceptance-criteria block `if kind == "set_ready"` follows it.
- Readiness goes through `factoryRoundReviewed` (called by `factoryReadyEvidenceOn` and `factoryReviewCarried`).
- `factoryLocalHost.PrePush` in `web/bridge/factory_host.go` runs before both a publish and an update's push, and knows the base, head and checkout. It returns `factoryPrePushRun`.
- `factoryPlanSteps` in `web/bridge/factory_steps.go` reads `## Task N` headings and their Files line; `factoryStepStates` says where each step stands.
- `factoryRunPrePushCheck` runs an argument list in a directory with a timeout, without a shell.
- `publishChangedPaths` in `web/bridge/factory_publish_recovery.go` lists the files between two commits.
- The restack and the update in `web/bridge/factory_effects.go` and `web/bridge/factory_merge_target.go` compare patches only when the newest round has a `Review`.
- A Studio request's `factoryPrincipal` answers false to `authorized()`; an MCP client's and a session's answer true.

## Contracts

In `web/bridge/contract/factory.go`. New fields go last in their struct, with `omitempty`, so older records keep their bytes.

```go
// FactoryReviewChoice is a person's choice to skip the review if everything passes.
type FactoryReviewChoice struct {
	SkipIfClean bool      `json:"skipIfClean"`
	By          *Actor    `json:"by,omitempty"`
	At          time.Time `json:"at"`
}

// FactoryPlanEvidence is what the factory saw of a pushed head against its plan.
type FactoryPlanEvidence struct {
	BaseSHA string `json:"baseSha"`
	HeadSHA string `json:"headSha"`
	// Unplanned is the changed files no step names, at most 20, and
	// UnplannedCount is all of them.
	Unplanned      []string `json:"unplanned,omitempty"`
	UnplannedCount int      `json:"unplannedCount,omitempty"`
	// Commands is each of the plan's own test commands that ran.
	Commands []FactoryPrePush `json:"commands,omitempty"`
	// Checked says a check the factory ran itself passed on this head.
	Checked bool `json:"checked,omitempty"`
}

// FactoryReviewSkip records that a round's review was skipped at one head.
type FactoryReviewSkip struct {
	HeadSHA string    `json:"headSha"`
	At      time.Time `json:"at"`
}

// FactoryPlanMatch is what a builder's report says about following the plan.
// Nil on a report that predates it, which counts as "not said".
type FactoryPlanMatch struct {
	Differences []string `json:"differences"`
}
```

- `FactoryItem.ReviewChoice *FactoryReviewChoice` (`reviewChoice`).
- `FactoryRound.PlanEvidence *FactoryPlanEvidence` (`planEvidence`), `FactoryRound.ReviewSkip *FactoryReviewSkip` (`reviewSkip`).
- `FactoryOutcome.PlanEvidence *FactoryPlanEvidence` (`planEvidence`).
- `FactoryReport.PlanMatch *FactoryPlanMatch` (`planMatch`).
- `FactoryCommand.Review *FactoryReviewCommand` (`review`), with `type FactoryReviewCommand struct { SkipIfClean bool `json:"skipIfClean"` }`. The new command kind is `set_review`.

In `web/bridge/contract/factory_overview.go`:

```go
// FactoryOverviewReview is the item's Review part. It is absent once the item is over.
type FactoryOverviewReview struct {
	SkipIfClean bool `json:"skipIfClean"`
	// Suggested says the plan asks for it.
	Suggested bool `json:"suggested,omitempty"`
	// CanChange is false once the item is ready.
	CanChange bool `json:"canChange,omitempty"`
	// Commands is what the factory will run itself; Unrunnable is what it cannot.
	Commands   []string `json:"commands,omitempty"`
	Unrunnable []string `json:"unrunnable,omitempty"`
	// Line is what happened: skipped, or why a review runs anyway.
	Line string `json:"line,omitempty"`
}
```

`FactoryItemOverview.Review *FactoryOverviewReview` (`review`).

In `internal/acpwire/synthesize.go`: `PlanDifferences []string` with the tag `json:"planDifferences"` and no `omitempty`, so an empty list ("followed exactly") and null ("not said") stay different.

## Task 1: The choice and its command

**Goal:** A person can set and clear the choice; nothing else can.

**Files:** `web/bridge/contract/factory.go`, `web/bridge/contract/factory_overview.go`, `web/bridge/contract/fixture_test.go`, `web/bridge/contract/factory_tags_test.go`, `web/bridge/factory_types.go`, `web/bridge/factory_controller.go`, `web/bridge/factory_review_choice.go` (new), `web/bridge/factory_review_choice_test.go` (new), `web/bridge/factory_surfaces.go`, `web/bridge/factory_actions.go`, `web/bridge/audit_fragments.go`, `web/bridge/factory_item_summary.go`, `app/lib/src/client/contract.g.dart`

**Steps:**
1. Add every type and field under Contracts, with the bridge's aliases where the neighbours have them.
2. In `factory_review_choice.go`, add `factoryApplySetReview(i *FactoryItem, c FactoryCommand, p *factoryPrincipal, now time.Time) error` and call it from the command switch beside `set_priority`. It refuses, with `ErrFactoryConflict` and plain words: no `Review` payload; `p.authorized()`; a state of `ready`, `merged`, `closed` or `discarded`. Otherwise it sets `ReviewChoice` with `p.journalledActor()` and appends a history entry of kind `review_choice`. Setting the value it already has changes nothing.
3. Add `set_review` wherever a test demands that every command kind is listed: the surfaces table (a `StudioOnly` entry, as `move` has: "whether a review is skipped is the person's decision; an agent may only suggest it in the plan") and the audit words ("changed the review choice of"). Leave `factoryHoldAdmits` as it is, so a held item's choice is its owner's.
4. Keep `reviewChoice` in an item's summary; drop `planEvidence` from summary rounds and outcomes, the way `ChangedPaths` is dropped.
5. Regenerate the Dart contract: `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.

**Tests:** `TestSetReviewRecordsThePersonsChoice`, `TestSetReviewRefusesAnAgent` (a principal with a `ClientID`, and one with a `SessionID`), `TestSetReviewRefusesAReadyItem`, `TestSetReviewSurvivesAPlanChange` (a new approval keeps the choice).

**Verify:** `go test ./web/bridge/... -run 'SetReview|Contract|Surface|Audit'`

**Commit:** `Review option: a person's choice on the item`, with the trailer `Plan-step: 1`.

## Task 2: The builder says whether it followed the plan

**Goal:** A builder's report states every difference from the plan, or that there is none.

**Files:** `internal/acpwire/synthesize.go`, `internal/agent/report_synth.go`, `internal/agent/report_synth_test.go`, `web/bridge/factory_synthesize.go`, `web/bridge/factory_synthesize_test.go`, `web/bridge/factory_prompts.go`, `web/bridge/factory_prompts_test.go`

**Steps:**
1. Add to `factoryImplementerPlanStepsPrompt`: "Under the heading `Differences from the plan`, list anything you left out, added or did differently from the plan, or write `None`."
2. Add `planDifferences` (array of strings, required) to `synthesizeImplementerSchema`, to the parsed result, and to the implementer rules: "Copy each entry under `Differences from the plan` into planDifferences, and leave it empty when that part says none. When the turn has no such part, add one entry: `The report does not say whether the plan was followed.`"
3. In `factoryApplyStepReport`, set `report.PlanMatch` when `res.PlanDifferences` is not nil, trimming entries and dropping empty ones. A null list leaves it nil.

**Tests:** `TestSynthesizePlanDifferencesEmptyIsNotNull` (the wire bytes hold `[]`), `TestFactoryReportPlanMatchFromDifferences`, `TestFactoryReportPlanMatchNilWhenNotSaid`, and the existing prompt test extended with the new heading.

**Verify:** `go test ./internal/agent/ ./internal/acpwire/ ./web/bridge/ -run 'Synth|PlanMatch|Prompt'`

**Commit:** `Review option: the builder reports differences from the plan`, with the trailer `Plan-step: 2`.

## Task 3: Evidence taken before a push

**Goal:** A pushed head carries which changed files the plan does not name, and whether a check the factory ran passed on it.

**Files:** `web/bridge/factory_plan_evidence.go` (new), `web/bridge/factory_plan_evidence_test.go` (new), `web/bridge/factory_host.go`, `web/bridge/factory_effects.go`, `web/bridge/factory_merge_target.go`, `web/bridge/factory_controller.go`, `web/bridge/factory_prepush.go`, `web/bridge/coordinator_peer_factory.go`

**Steps:**
1. Add `factoryPlanCommands(plan string) (commands [][]string, unrunnable []string)`. It reads each task's paragraph that starts `**Verify` (outside code fences, to the next blank line) and takes each code span of two or more words. Split on spaces, honouring single and double quotes. A span with an unclosed quote, or with any of `|`, `&`, `;`, `<`, `>`, `$`, `*` or a backtick outside quotes, is unrunnable. So is one `factoryValidatePrePushCheck` refuses. Drop repeats.
2. Add `factoryUnplannedPaths(plan string, touches, changed []string) []string`. The allowed list is every step's `Files` plus `touches`. Strip a trailing line reference with `factoryPlanLineRef`; read an entry ending in `/` as that directory and everything under it (`dir/**`). Skip an allowed entry `factoryNormalizeTouch` refuses: `factoryPathsOverlap` treats an unreadable pattern as matching everything, which here would allow every file. A changed file that matches no allowed entry is unplanned.
3. In `factoryLocalHost.PrePush`, after the check has run and has not stopped the push, and only when `item.ReviewChoice` is set and on, build the evidence: the changed files from `publishChangedPaths(ctx, dir, base, head)`; `Checked` true when `out.PrePush` passed. When the approval has no expected checks, no pre-push check and no pre-publish profile, run the plan's commands in order with `factoryRunPrePushCheck` and its default timeout, stopping at the first that fails. `Checked` is true only when there was at least one command, none was unrunnable and all passed. A command never stops the push and never sets a stop reason. A failed diff leaves the evidence nil.
4. After running commands, read the checkout again. If its head changed or it is dirty, restore nothing and leave the evidence nil; the push goes on as it does now.
5. Carry the evidence on `factoryPrePushRun`, its peer message, and the outcome of a publish and of an update. In `CompleteFactoryEffect`, copy it to the round where the publish and the update set the round's head, and only when its `HeadSHA` is that head; otherwise clear it. Every other step that moves a round's head clears `PlanEvidence` and `ReviewSkip`, inside `factoryRoundMovesTo` and in the restack case.
6. In the restack and the update, compare patches when the newest round has a `Review` or a `PlanEvidence`. When a restack carried the patches, keep the evidence with the new base and head, and set `Checked` false and `Commands` empty (R6). Do not let this make a round without a review look carried: set `CarriedReviewFrom` only when the round has a `Review`.

**Tests:** `TestPlanCommandsReadsVerifyLines`, `TestPlanCommandsRefusesAShell`, `TestUnplannedPathsAllowsStepFilesAndTouches`, `TestUnplannedPathsSkipsAnUnreadableEntry`, `TestPrePushRunsPlanCommandsOnlyWithoutOtherChecks`, `TestPrePushFailingPlanCommandDoesNotStopThePush`, `TestPrePushTakesNoEvidenceWithoutTheChoice`, `TestRestackCarriesPlanEvidenceUnchecked`, `TestNewHeadDropsPlanEvidence`. The checkouts are real temporary Git repositories, as in the existing publish tests.

**Verify:** `go test ./web/bridge/ -run 'PlanCommands|Unplanned|PrePush|Restack|PlanEvidence|Update'`

**Commit:** `Review option: evidence of the plan before a push`, with the trailer `Plan-step: 3`.

## Task 4: Skip or review

**Goal:** One function decides, in one place, and readiness honours it at that head only.

**Files:** `web/bridge/factory_review_choice.go`, `web/bridge/factory_review_choice_test.go`, `web/bridge/factory_controller.go`

**Steps:**
1. Add `factoryReviewSkipBlocked(i FactoryItem, r FactoryRound) string`: empty when conditions 1 to 4 and the "seen by the factory" half of condition 5 hold, otherwise the reason in plain words. Read the plan from the newest approval. A step counts as done only when `factoryStepStates(i, factoryPlanSteps(plan), nil)` says so. Every round under the current approval that has an `Implementation` must have a `PlanMatch` with no differences; `i.LeftForPerson` must be empty. Checks seen by the factory: `r.CI` for this head holds at least one passed check, or `r.PlanEvidence.Checked`. While `factoryRoundCIState` is `waiting`, that half is not yet a reason.
2. In the step derivation, directly before the block that records a pending conflict for a reviewer step, add the one hook. It applies when the derived step leads to a reviewer, the choice is on and there is a round:
   - `factoryConflictTarget(i, observed)` is not empty, or the reason is not empty, or `factoryRoundCIState` is neither `waiting` nor `passed`: go on to the review, and append one `review_not_skipped` history entry per head with the reason.
   - the checks are waiting: set the state to `checking` and return with no step.
   - otherwise: set `ReviewSkip` for the head, append a `review_skipped` entry, and make the step `set_ready` with no role.
3. Make `factoryRoundReviewed` also true when `ReviewSkip` names the round's head and the round's approval is current. Leave `factoryRoundReviewCovers` and `factoryRoundReviewClears` alone: a skip has no findings to accept.
4. The acceptance-criteria block and `factoryReadyEvidence` come after the hook and stay as they are, so approved criteria still block readiness.
5. Turning the choice off clears `ReviewSkip` on the newest round.

**Tests:** `TestReviewSkippedWhenEverythingPasses`, `TestReviewSkippedOnlyAtThatHead`, one test for each blocked condition named `TestReviewRunsWhen…` (`AStepIsLeft`, `AFileIsUnplanned`, `TheBuilderDiffered`, `TheReportDoesNotSay`, `SomethingIsLeftForAPerson`, `NoCheckRan`, `ChecksFailed`, `AnEarlierRoundWasReviewed`, `TheBranchConflicts`), `TestReviewWaitsForChecksWithTheChoice`, `TestReviewStartsBesideChecksWhenAlreadyBlocked`, `TestNoChoiceDerivesTheReviewerAsBefore`.

**Verify:** `go test ./web/bridge/ -run 'Review|Ready|Derive|Conflict'`

**Commit:** `Review option: skip the review when the plan was followed`, with the trailer `Plan-step: 4`.

## Task 5: Say so on the item and in the pull request

**Goal:** Nobody mistakes a skipped review for a passed one.

**Files:** `web/bridge/factory_overview.go`, `web/bridge/factory_overview_test.go`, `web/bridge/factory_prbody.go`, `web/bridge/factory_prbody_test.go`

**Steps:**
1. Fill `FactoryItemOverview.Review` for a draft and for every item not yet over. `Commands` and `Unrunnable` come from `factoryPlanCommands` and are filled only when the configuration has no expected checks, pre-push check or profile. `Suggested` is true when a line before the first task heading reads `**Review:** skip if everything passes`, ignoring case. `Line` comes from the newest `review_skipped` or `review_not_skipped` entry of the newest round.
2. In `factoryOverviewRoundLine`, a round with a `ReviewSkip` for its head reads "Not reviewed, by your choice."; `factoryOverviewReadyDetail` says the same for a ready item.
3. In `composeFactoryPRBody`, add a `## Review` section only for a skipped round: "Not reviewed. A person chose to skip the review if everything passed: every plan step is done, only files named in the plan changed, and the checks passed." List the plan's commands that ran, with how long each took.

**Tests:** `TestOverviewReviewListsPlanCommandsWithoutChecks`, `TestOverviewReviewSuggestedByThePlan`, `TestOverviewRoundSaysNotReviewed`, `TestPRBodySaysNotReviewed`, `TestPRBodyHasNoReviewSectionForAReviewedRound`.

**Verify:** `go test ./web/bridge/ -run 'Overview|PRBody'`

**Commit:** `Review option: say when a review was skipped`, with the trailer `Plan-step: 5`.

## Task 6: The switch in the Studio

**Goal:** A person sees and changes the choice on the item's page and on the card that asks for approval.

**Files:** `app/lib/src/model/factory_store.dart`, `app/lib/src/model/item_overview_store.dart`, `app/lib/src/ui/factory/overview_sections.dart`, `app/lib/src/ui/factory/work_item_screen.dart`, `app/lib/src/ui/factory/item_asks.dart`, `app/lib/src/ui/places/work_item_place.dart`, `app/test/support/screens.dart`, `app/test/model/factory_store_test.dart`, `app/test/ui/factory/work_item_screen_test.dart`, `docs/studio-flutter/design-system.md`

**Steps:**
1. Read `docs/studio-flutter/design-system.md` first. Use the kit's `Toggle`, tokens and existing text roles only; no new kit piece.
2. Add `FactoryStore.setReview(String host, String id, {required bool skipIfClean})`, which sends `set_review` the way `setPriority` sends its command.
3. Add `OverviewReview` to `overview_sections.dart`, placed after the plan's steps. Heading *Review*. The row reads "Skip the review if everything passes" with the `Toggle`; its tooltip is the same words. Under it, muted: "Every step done, only files named in the plan changed, nothing left out, and the checks pass. Otherwise it is reviewed as usual." Then, when they are there: "The plan suggests this.", "The factory will run:" with each command in the mono role, "These cannot run by themselves, so it would be reviewed:" with each, and `Line`.
4. When `canChange` is false, the switch has no `onChanged` and the row beside it says "This cannot change once the item is ready." A daemon with no `review` field shows no Review part.
5. Show the same widget inside the draft's approval card, above its actions. The card's *Approve and start* waits while a change to the switch is being sent, so the approval never races it. A refusal is shown on the card in the daemon's words and the switch goes back.
6. Refresh the item's overview after the command answers.
7. Register fixtures for the item page: off, on with commands, skipped, reviewed anyway, and a narrow width with a long command, which wraps.

**Tests:** in the store test, `setReview sends the choice`; in the screen test, `the switch sends the choice`, `the switch is off by default`, `a ready item cannot change it`, `a skipped round says it was not reviewed`, `an older daemon shows no Review part`, `approve waits for the switch`.

**Verify:** `cd app && flutter analyze`, then `flutter test test/model/factory_store_test.dart test/ui/factory/work_item_screen_test.dart test/states_test.dart test/tooltips_test.dart test/design_rules_test.dart test/boundary_test.dart`. Leave the full suite and the overflow test to CI.

**Commit:** `Review option: the switch in the Studio`, with the trailer `Plan-step: 6`.

## Final verification

1. `go vet ./...` and `gofmt -l web internal` print nothing.
2. `go test ./web/... ./cmd/webbridge/... ./internal/agent/... ./internal/acpwire/...`
3. `cd app && flutter analyze`
4. Check by reading the diff that an item with no `reviewChoice` takes no new branch in the step derivation and writes no new field.

## Integration note

The daemon and the `marshal` binary ship together, but a session started before the update can still answer without `planDifferences`. That report has no `PlanMatch`, so its item is reviewed as usual. No migration is needed. The first real use should be a small item whose result the person will check anyway.
