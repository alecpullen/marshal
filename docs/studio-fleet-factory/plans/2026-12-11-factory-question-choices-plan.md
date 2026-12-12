# Factory questions with choices

**Spec:** [factory-question-choices-design.md](../factory-question-choices-design.md),
decisions C1–C7.
**Authored against:** `main` at `212454a0`.
**Executed as:** one commit per task, `question-choices: task N — <title>`.
**Runs after:** the pull request from branch `fix/factory-question-decisions`
has merged. That PR:
- puts the question in `FactoryDecision.Question` and the worker's reason in
  `Reason`, where `web/bridge/factory_controller.go` raises the decision from a
  `needs_input` report;
- adds the answered-question section to the worker's next prompt.

Tasks 2 and 3 edit the code that PR (#274) adds or changes:
- `factoryQuestionDecision` in `factory_controller.go` raises the question
  decision; Task 2 copies the choices there;
- `factoryAnsweredQuestionSection` in `factory_prompts.go` writes the
  answered-question section ("You asked: … The person answered: …"); Task 3
  extends it;
- the `answer` history event now carries the asking effect's `EffectID`.

Re-read every anchor below on `main` before starting: line numbers will have
moved.

## Goal

A factory worker that stops for the person can offer two to four choices.
The Studio shows them as buttons beside the free reply, a tap answers, and the
worker's next prompt says which choice was taken.

## Non-goals

- Choices on any decision kind other than `question`.
- A new command, route or MCP argument: a choice is answered with the existing
  `answer` command, whose text is the choice's label (C4).
- A kit change. `AskCard` already draws option actions and a reply.
- Notifications carrying the choices.

## Assumptions

Verified on `212454a0`:

- `contract.FactoryReport` and `contract.FactoryDecision` are in
  `web/bridge/contract/factory.go`. `web/bridge/contract/factory_tags_test.go`
  pins every JSON tag of both. The `FactoryDecision` row is around line 47
  and the `FactoryReport` row around line 66.
- `web/bridge/contract/fixture_test.go` has `fixtureTypes` (line 63), and the
  shared fixture values are in `test/contract/factory.json`.
- The Dart contract is regenerated with
  `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
- `ParseFactoryReport` (`web/bridge/factory_prompts.go`, line 29):
  - decodes into a local `wire` struct (lines 35–46);
  - checks `needs_input` for a question and a reason (line 77);
  - builds the `FactoryReport` it returns (line 119).
- `factoryReportFieldsPrompt` (same file, line 509) tells both roles the
  report's fields. Its `outcome (complete or needs_input), summary, question,
  reason` text is shared by both roles.
- The question decision is raised in `factory_controller.go` around line 1388,
  from `outcome.Report`.
- The `answer` command (`factory_controller.go`, around line 3497) accepts any
  non-empty answer text for an open question decision.
- `WorkItemView`'s question ask (`app/lib/src/model/work_item_model.dart`,
  around line 331) has one action:
  `AskAction('Answer', primary: true, kind: AskActionKind.reply)`.
- `ItemAsks` (`app/lib/src/ui/factory/item_asks.dart`):
  - its `_act` handles `AskKind.decision` by sending the typed text through
    `onAnswer` (around line 435);
  - it disables a reply action while the text is empty (around line 329).
- The fleet's questions build their actions in `_questionActions`
  (`app/lib/src/model/inbox_model.dart`, around line 1460): one `AskAction`
  per option, which defaults to `AskActionKind.option`, then a reply.
- `factory_answer_question`'s tool description is in
  `web/bridge/mcp_factory_tools.go` (around line 2889).

## Contracts

In `web/bridge/contract/factory.go`:

```go
// FactoryChoice is one way forward a worker offers with a needs_input report
// (factory-question-choices C1). Label is what the person taps; it is also
// the answer text when chosen.
type FactoryChoice struct {
	Label       string `json:"label"`
	Detail      string `json:"detail,omitempty"`
	Recommended bool   `json:"recommended,omitempty"`
}

// added to FactoryReport:
	Choices []FactoryChoice `json:"choices,omitempty"`

// added to FactoryDecision:
	Choices []FactoryChoice `json:"choices,omitempty"`
```

In `web/bridge/factory_prompts.go`:

```go
const (
	factoryChoiceMax       = 4
	factoryChoiceLabelMax  = 80
	factoryChoiceDetailMax = 280
)

// factoryCleanChoices applies C2: trim, drop empty and repeated labels, cut
// long text at a word boundary with "…", keep the first four, keep only the
// first recommendation, and return nil when fewer than two remain.
func factoryCleanChoices(in []FactoryChoice) []FactoryChoice
```

In the bridge's alias block in `web/bridge/factory_types.go`:

```go
FactoryChoice = contract.FactoryChoice
```

## Task 1: The contract

**Goal:** the type and the two fields exist, are pinned, are in the shared
fixture, and the Dart module is regenerated.

**Files:**
- `web/bridge/contract/factory.go`
- `web/bridge/contract/factory_tags_test.go`
- `web/bridge/contract/fixture_test.go`
- `test/contract/factory.json`
- `web/bridge/factory_types.go`
- `app/lib/src/client/contract.g.dart` (regenerated)

**Steps:**
1. Add `FactoryChoice` and the two `Choices` fields as Contracts declares.
   Write a doc comment on `FactoryDecision.Choices`: it is copied from the
   report for a `question` decision, and is empty for every other kind and for
   every decision journalled before it existed.
2. In `factory_tags_test.go`:
   - add `"Choices": "choices,omitempty"` to the `FactoryReport` and
     `FactoryDecision` rows;
   - add a row for `FactoryChoice`.
3. Add `"FactoryChoice"` to `fixtureTypes`. In `test/contract/factory.json`,
   add a `FactoryChoice` value with all three fields set. Give the existing
   `FactoryDecision` value, if there is one, two choices.
4. Add the alias to `web/bridge/factory_types.go`.
5. Regenerate the Dart module.

**Verify:**
- `go test ./web/bridge/contract/... -count=1` passes.
- `cd app && flutter test test/client/contract_fixture_test.dart` passes.

## Task 2: Parse, clean and carry the choices

**Goal:** a `needs_input` report's choices are cleaned and copied to the
question decision.

**Files:**
- `web/bridge/factory_prompts.go`
- `web/bridge/factory_controller.go`
- `web/bridge/factory_choices_test.go` (new)

**Steps:**
1. Add `Choices []FactoryChoice` with tag `json:"choices"` to the `wire` struct
   in `ParseFactoryReport`.
2. Add the constants and `factoryCleanChoices` from Contracts, implementing C2
   in the order the design lists it:
   - "Repeated" compares labels with `strings.EqualFold` after trimming.
   - The cut keeps whole words, and the result, "…" included, is within the
     limit counted in runes.
   - A detail is trimmed, and an empty detail stays empty.
3. When the report's outcome is `needs_input`, set the returned report's
   `Choices` to `factoryCleanChoices(wire.Choices)`. For `complete`, leave it
   nil. A report is never rejected because of its choices.
4. Where the question decision is raised (`factory_controller.go`, the
   `needs_input` branch the dependency left), set `i.Decision.Choices` to the
   report's `Choices`.

**Tests** in `factory_choices_test.go`:
- `TestFactoryCleanChoicesKeepsAGoodList`: three distinct choices, one
  recommended, come back unchanged.
- `TestFactoryCleanChoicesDropsEmptyAndRepeatedLabels`: `"A"`, `" "`, `"a"`,
  `"B"` gives `A`, `B`.
- `TestFactoryCleanChoicesNeedsTwo`: one good choice gives nil.
- `TestFactoryCleanChoicesKeepsFour`: six choices give the first four.
- `TestFactoryCleanChoicesKeepsOneRecommendation`: two recommended give only
  the first marked.
- `TestFactoryCleanChoicesCutsLongText`: a 120-rune label is cut at a word to
  at most 80 runes and ends with "…". The same for a 400-rune detail at 280.
- `TestParseFactoryReportCarriesChoicesOnlyForNeedsInput`:
  - a `needs_input` report with choices parses with them;
  - a `complete` report with choices parses with none;
  - a `needs_input` report with one malformed choice still parses, with nil
    choices.
- `TestFactoryQuestionDecisionCarriesChoices`: drive a `needs_input` outcome
  with two choices through the controller, as the existing needs_input
  controller tests do. The decision carries both choices.

**Verify:** `go test ./web/bridge -run 'TestFactoryCleanChoices|TestParseFactoryReport|TestFactoryQuestionDecision' -count=1`
passes.

## Task 3: Tell the worker, and tell it back

**Goal:** both roles know they may offer choices, and the worker's next
prompt says which one the person took.

**Files:**
- `web/bridge/factory_prompts.go`
- `web/bridge/factory_prompts_test.go`

**Steps:**
1. In `factoryReportFieldsPrompt`, after the fields list for either role, add
   one sentence:
   - a `needs_input` report may add `choices`: two to four objects with
     `label`, an optional one-sentence `detail` and an optional
     `recommended: true` on the worker's own pick;
   - offer them when the ways forward are known.

   Keep it to that sentence. The text after the fields list differs by role,
   so add it in both branches, or once before the role split. Choose the place
   that keeps each role's existing text byte-identical apart from the
   addition.
2. In the answered-question section the dependency added:
   - when the answered decision has choices, list them one per line, with
     "(recommended)" after the recommended one;
   - then write "The person chose: {label}" when the answer equals a label,
     comparing with `strings.EqualFold` after trimming;
   - otherwise keep the dependency's "answered" line.

**Tests:**
- `TestFactoryReportFieldsPromptOffersChoices`: the implement and the review
  field prompts each contain the choices sentence once.
- `TestFactoryPromptNamesTheChosenChoice`: an item whose question decision
  had two choices, answered with the second label in different case. Its
  next implement prompt lists both choices and says "The person chose:"
  followed by that label.
- `TestFactoryPromptKeepsAFreeAnswer`: the same with an answer matching no
  label. The prompt says the dependency's answered line, not "chose".
- Run the existing prompt tests in `factory_prompts_test.go` unchanged.
  (`TestPromptPrefixStableAcrossSteps` covers the agent loop in
  `internal/agent`, not factory prompts.)

**Verify:** `go test ./web/bridge -run 'TestFactoryPrompt|TestFactoryReportFieldsPrompt|TestParseFactoryReport' -count=1`
passes.

## Task 4: The Studio's buttons

**Goal:** the work item's question ask shows each choice as an option, then
the free reply, and a tap answers at once.

**Parallel-safe with:** Task 3, once Task 1 has regenerated the Dart module.

**Files:**
- `app/lib/src/model/work_item_model.dart`
- `app/lib/src/ui/factory/item_asks.dart`
- `app/test/model/work_item_model_test.dart`
- `app/test/ui/factory/item_asks_test.dart`

**Steps:**
1. In `WorkItemView`'s question ask:
   - the actions become one `AskAction` per decision choice, in order, of the
     default kind (`AskActionKind.option`), none primary. A recommended
     choice's label is `'{label} (recommended)'`.
   - The existing reply follows: `AskAction('Answer', kind:
     AskActionKind.reply)`. It is primary only when there are no choices, so
     a question without choices draws exactly as today.
   - The ask's body is the worker's reason, followed by one line
     `'{label}: {detail}'` per choice that has a detail.
2. In `ItemAsks._act`, case `AskKind.decision`:
   - an `option` action sends the choice's label through `onAnswer`. That is
     the action's label without the `' (recommended)'` suffix, so match the
     action back to its choice by position, not by stripping text;
   - a `reply` action sends the typed text, as now.
   - Keep the empty-text guard (around line 329) for the reply only, so the
     options stay enabled with an empty text box.
3. Add a doc comment on the ask that names design C6.

**Tests:**
- `work_item_model_test.dart`: `a question with choices offers each, then a
  reply`. Check the action labels and kinds in order, the recommended suffix,
  no primary among the options, and the detail lines in the body. A second
  test: `a question without choices still offers one primary Answer`.
- `item_asks_test.dart`:
  - `tapping a choice answers with its label`: the recommended one, so the
    sent text has no suffix;
  - `typing still answers beside the choices`.
- Run `test/overflow_test.dart`, `test/tooltips_test.dart` and
  `test/states_test.dart`. If a screen fixture in
  `app/test/support/screens.dart` shows a factory question, give it two
  choices, so the 390px overflow check covers the buttons.

**Verify:**
- `cd app && flutter analyze` reports no issues.
- `cd app && flutter test test/model/work_item_model_test.dart test/ui/factory/item_asks_test.dart test/overflow_test.dart test/tooltips_test.dart test/states_test.dart`
  passes.

## Task 5: MCP wording

**Goal:** an MCP client knows a choice's label is a valid answer.

**Files:**
- `web/bridge/mcp_factory_tools.go`
- the MCP tool-description test, if one pins descriptions:
  `git grep -n "Answer the open question" web/bridge`

**Steps:**
1. Append to `factory_answer_question`'s description: "When the question
   offers choices (factory_get's decision.choices), answering with a choice's
   label takes that choice."

**Verify:** `go test ./web/bridge -run 'MCP|Mcp' -count=1` passes.

## Final verification

- `gofmt -l web/bridge` prints nothing, and `go vet ./web/bridge/...` is
  clean.
- `go test ./web/bridge/... -count=1` passes, apart from failures recorded as
  pre-existing in `docs/testing-ci-audit.md`. On macOS, use a short
  `TMPDIR`.
- `go test ./web/bridge -run TestWebIsStdlibOnly -count=1` passes.
- `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -count=1`
  passes.
- `cd app && flutter analyze && flutter test` passes.

Integration: a journal written before this replays unchanged (every new field
is `omitempty`). An older Studio ignores `choices` and shows the free reply. A
worker that never sends choices is unaffected.
