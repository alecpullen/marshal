# Checks the forge cannot report: plan

**Goal:** A required check of a kind the project's forge does not have is refused before approval, and an approved item that already waits for one asks a person instead of waiting for good.

**Spec:** the approved specification beside this plan (F1–F5).
**Factory key:** checks-the-forge-cannot-report
**Needs:** none
**Base commit:** `3962f2a2a`

## Non-goals

- No guess about whether a workflow will run. No change to GitHub projects. No new settings page.
- No change to how a check is judged once it is reported.

## Assumptions (verified at `3962f2a2a`)

- `EvaluateFactoryCI` in `web/bridge/factory_forge.go` answers `waiting` when a required check is missing.
- `ObserveFactoryCI` in `web/bridge/forge_gitea_factory.go` serves both Gitea and Forgejo, and reports only `commit_status` keys. `web/bridge/forge_github_factory.go` reports both kinds.
- `factoryNormalize` in `web/bridge/factory_store.go` accepts both kinds for any repository.
- `factoryChecksSettled` is asked in `web/bridge/factory_http.go`, `web/bridge/factory_controller.go`, `web/bridge/factory_dryrun.go`, `web/bridge/mcp_factory_tools.go`, `web/bridge/thread_ready.go`, `web/bridge/factory_actions.go` and `web/bridge/factory_store.go`.
- A decision answered by one of its own labels already exists: `factoryDisputeKind`, answered in `factoryApplyDispute` (`web/bridge/factory_dispute.go`) from `factoryAnswerQuestion`. The Studio special-cases it in `app/lib/src/model/work_item_model.dart` and `app/lib/src/ui/factory/item_asks.dart`.

## Contracts

In `web/bridge/contract/factory.go`, last in their structs:

```go
	// Kinds is the kinds of check this forge can report, when it cannot report
	// every kind. Empty means it can report all of them. (FactoryCI)
	Kinds []string `json:"kinds,omitempty"`

	// ChecksWaived is the required checks a person let this item go on without,
	// because its forge can never report them. (FactoryItem)
	ChecksWaived []FactoryCheckKey `json:"checksWaived,omitempty"`
```

In `web/bridge/factory_unreportable_checks.go`:

```go
// factoryUnreportableKind is the decision an item asks when it requires a check
// its forge can never report.
const factoryUnreportableKind = "checks_cannot_report"

// factoryForgeCheckKinds is the kinds of check a forge can report, or nil when
// it can report every kind.
func factoryForgeCheckKinds(forge string) []string

// factoryUnreportableChecks is the expected checks whose kind is not in kinds.
// Nil kinds means every kind can be reported.
func factoryUnreportableChecks(expected []FactoryCheckKey, kinds []string) []FactoryCheckKey

// factoryRequiredChecks is what the item requires now: its newest approval's
// expected checks without the waived ones, and whether requiring none is
// acknowledged. Waiving the last one acknowledges it.
func factoryRequiredChecks(i FactoryItem) (expected []FactoryCheckKey, acknowledged bool)
```

## Task 1: Know which checks a forge can report, and refuse the others

**Goal:** Nobody can approve a plan that waits for a check that cannot arrive (F1).

**Files:** `web/bridge/contract/factory.go`, `web/bridge/contract/fixture_test.go`, `web/bridge/factory_unreportable_checks.go` (new), `web/bridge/factory_unreportable_checks_test.go` (new), `web/bridge/forge_gitea_factory.go`, `web/bridge/forge_gitea_factory_test.go`, `web/bridge/factory_http.go`, `web/bridge/factory_dryrun.go`, `web/bridge/mcp_factory_tools.go`, `web/bridge/thread_ready.go`, `app/lib/src/client/contract.g.dart`

**Steps:**
1. Add the two contract fields and the functions. `factoryForgeCheckKinds` answers `commit_status` alone for `gitea` and `forgejo`, and nil for everything else, an unknown forge included.
2. `ObserveFactoryCI` for Gitea sets `Kinds` from the same function, so the two cannot disagree.
3. Add `factoryUnreportableRefusal(names []string) error` with this text: "the approval requires checks this forge cannot report (NAMES): Forgejo and Gitea report commit statuses, never GitHub check runs. Name them as commit_status, or set config.noRequiredCIAcknowledged when the repository requires none". It is a configuration refusal on `config.expectedChecks`.
4. Ask it right after each `factoryChecksSettled` test that has a repository to read: `preflight` in `web/bridge/factory_http.go` (which covers the Studio's approval), the approving submit, its dry run and the batch approval in `web/bridge/mcp_factory_tools.go`, the draft view in `web/bridge/factory_dryrun.go`, and the thread's ready check. A repository that is not registered is left to its own refusal.
5. A draft can still be saved with such a list; only approval is refused. The dry run reports it as `ApprovalRefusal`.
6. Regenerate the Dart contract: `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.

**Tests:** `TestForgeCheckKinds`, `TestGiteaObservationNamesItsKinds`, `TestApprovalRefusesAChecksKindTheForgeLacks` (Forgejo refused, GitHub taken), `TestDryRunReportsUnreportableChecks`, `TestThreadReadyReportsUnreportableChecks`.

**Verify:** `go test ./web/bridge/... -run 'Unreportable|CheckKinds|ChecksKind|Observation|DryRun|ThreadReady|Contract'`

**Commit:** `Unreportable checks: refused before approval`, with the trailer `Plan-step: 1`.

## Task 2: An approved item asks

**Goal:** An item already waiting for such a check stops waiting and asks once (F2, F4).

**Files:** `web/bridge/factory_unreportable_checks.go`, `web/bridge/factory_unreportable_checks_test.go`, `web/bridge/factory_controller.go`, `web/bridge/factory_dispute.go`, `web/bridge/factory_explain.go`, `web/bridge/factory_actions.go`

**Steps:**
1. In the step derivation, add one test before any branch that reads the checks. It applies when the item has a round with a published head, no decision and no effect in flight; the observation's CI is complete and for that head; and `factoryUnreportableChecks(expected, CI.Kinds)` is not empty, with `expected` from `factoryRequiredChecks`. Raise the decision with `factoryDecision` and return with no step. Use only the fresh observation, never the round's stored CI, so an old record without `Kinds` raises nothing.
2. The reason reads: "This plan requires checks that this project's Git host cannot report: NAMES. They can never arrive." The choices, in order: `Go on without these checks` (recommended, detail "Every other check still has to pass") and `Stop`. Set `PersonOnly`.
3. Answer it where `factoryApplyDispute` is called, by the exact label. Going on appends the unreportable checks to `ChecksWaived`, clears the decision, sets the state to `checking` and journals an `answer` entry naming the checks. *Stop* uses `factoryApplyStopCommand`. Any other text is refused. An authorized principal (an MCP client or a session) is refused, and the policy that takes a recommendation skips this kind.
4. Add the kind wherever a test requires every decision kind to be explained or served with actions. Its only action is `answer`, beside what every waiting item offers.

**Tests:** `TestItemAsksWhenItsForgeCannotReportACheck`, `TestItemDoesNotAskFromAnOldRecord`, `TestItemDoesNotAskOnGitHub`, `TestGoingOnWaivesOnlyTheseChecks`, `TestStopFromUnreportableChecks`, `TestAgentCannotWaiveChecks`, `TestPolicyNeverWaivesChecks`.

**Verify:** `go test ./web/bridge/ -run 'Unreportable|Report|Waive|Dispute|Explain|Decision|Action'`

**Commit:** `Unreportable checks: the item asks a person`, with the trailer `Plan-step: 2`.

## Task 3: Everything reads the same list

**Goal:** After the answer, readiness, repair and merging all use what the item requires now (F3).

**Files:** `web/bridge/factory_controller.go`, `web/bridge/factory_effects.go`, `web/bridge/factory_completion_batch.go`, `web/bridge/factory_queue_context.go`, `web/bridge/factory_check_wait.go`, `web/bridge/factory_awaited_check.go`, `web/bridge/factory_ci_repair.go`, `web/bridge/factory_status.go`, `web/bridge/factory_unreportable_checks_test.go`

**Steps:**
1. Replace every read of an approved item's `Config.ExpectedChecks` and `Config.NoRequiredCIAcknowledged` that judges or marks checks with `factoryRequiredChecks`. Leave the reads that judge a draft, a default or a stored approval. After it, `git grep 'conf.ExpectedChecks' web/bridge` finds no call to `EvaluateFactoryCI`.
2. No approval is appended, so the review at the head still counts and its findings go to a repair as usual.

**Tests:** `TestWaivedItemWithFindingsRepairs` (a review with a should-fix, then the answer, then a new round), `TestWaivedItemWithNitsBecomesReady`, `TestWaivedItemStillFailsOnAFailedStatus`, `TestWaivedItemMerges`, `TestPartlyWaivedItemStillWaits` (one status left to wait for).

**Verify:** `go test ./web/bridge/ -run 'Waive|Ready|Merge|CI|Check'`

**Commit:** `Unreportable checks: one list for every reader`, with the trailer `Plan-step: 3`.

## Task 4: The question in the Studio

**Goal:** The card shows the two choices and sends the chosen label.

**Files:** `app/lib/src/model/work_item_model.dart`, `app/lib/src/ui/factory/item_asks.dart`, `app/test/model/work_item_model_test.dart`, `app/test/ui/factory/work_item_test.dart`, `app/test/support/screens.dart`

**Steps:**
1. Read `docs/studio-flutter/design-system.md` first. Handle the new kind beside `finding_dispute` in both files: the title is "These checks can never arrive", the body is the decision's reason, the two choices are its own labels, and there is no free-text answer.
2. Register the state for the work item page in the screens fixtures.

**Tests:** `a check the forge cannot report offers going on or stopping` in the model test; `going on without the checks sends its label` in the item test.

**Verify:** `cd app && flutter analyze`, then the two test files with the states, tooltips and design rules tests. Leave the overflow test and the full suite to CI.

**Commit:** `Unreportable checks: the question in the Studio`, with the trailer `Plan-step: 4`.

## Final verification

1. `go vet ./...` and `gofmt -l web` print nothing.
2. `go test ./web/... ./cmd/webbridge/...`
3. `cd app && flutter analyze`

## Integration note

Two items are waiting in this state now. After the update their next reading of the checks raises the question by itself, so nothing needs repairing by hand.
