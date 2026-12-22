# Factory retry guidance — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md)
**Factory key** `factory-retry-guidance`
**Needs** None. **Not alongside** `factory-self-resolving-stops`.
**Authored against** `main` at `816af761b`. Re-find the anchors on your base.
**Skill:** `marshal-writing-plans`

## Goal

Every retry carries a reason that tells the worker why the item stopped and
what to do next. The Studio pre-fills that reason, and the bridge adds it when a
placeholder reason comes in.

## Non-goals

- Changing when a retry is admitted, which rounds it grants, or how the reason
  reaches the prompt. `factoryRetryReasonSection`
  (`web/bridge/factory_prompts.go`) already puts the newest person grant's
  reason into the next implement or review prompt.
- Recovery decisions (`kind == "recovery"`): a retry there continues a step, so
  no brief is made.

## Assumptions

- The served item status is `contract.FactoryItemStatus`
  (`web/bridge/contract/factory_status.go`). It is assembled in
  `web/bridge/factory_status.go`, in the literal that sets
  `RetryNeedsMerges: factoryRetryNeedsMerges(item, next)`.
- The Studio reads it in `WorkItemView.of` (`app/lib/src/model/work_item_model.dart`,
  where `retryNeedsMerges: status?.retryNeedsMerges ?? false`).
- The reviews under the current approval come from
  `factoryApprovalReviews(i) []factoryReviewed`
  (`factory_controller.go`; `factoryReviewed{Round, Count, Repeat}`). A finding
  sends the change back when `factoryFindingSendsBack(f, repeat)` says so
  (`factory_prompts.go`).
- `FactoryRound.Review.FindingAnswers []FindingAnswer{ID, Fixed}`. The ID has the
  form `<round>/<index>` and refers to a finding of an earlier round.
- The retry command is applied in `factory_controller.go`, in the
  `case "retry":` branch. It refuses an empty reason, then journals a grant whose
  `Reason` is the command's `Reason`.
- There are two placeholder notes:
  - `'Continue'`: the default `RecoveryChoice.note` and `_note` in
    `app/lib/src/ui/factory/recovery_form.dart`;
  - `retryNote = 'Retry from the Studio'`: in
    `app/lib/src/model/work_item_model.dart`, used by the one-click retry in
    `item_asks.dart`.

## Contracts

```go
// web/bridge/factory_retry_brief.go (new)

// factoryRetryBriefMax bounds the brief so a prompt never grows without limit.
const factoryRetryBriefMax = 4000

// factoryRetryBrief is the instruction a retry of item's current decision
// should carry, or "" when the decision is absent, is a recovery, or has nothing
// to say.
func factoryRetryBrief(i FactoryItem) string

// factoryRetryPlaceholder reports whether reason says nothing beyond "go on".
func factoryRetryPlaceholder(reason string) bool

// web/bridge/contract/factory_status.go — appended to FactoryItemStatus.

// RetryBrief is the instruction the bridge suggests for a retry of the item's
// current decision: the findings that keep it from converging, or the failure
// that stopped it. Empty when there is none. A client pre-fills its retry
// reason with it.
RetryBrief string `json:"retryBrief,omitempty"`
```

```dart
// app/lib/src/model/work_item_model.dart — WorkItemView gains:
final String retryBrief; // default ''
```

## Task 1: compute the brief

**Goal:** `factoryRetryBrief` returns the right text for each decision kind.

**Files:**
- `web/bridge/factory_retry_brief.go` (new)
- `web/bridge/factory_retry_brief_test.go` (new)

**Steps:**
1. If `i.Decision == nil` or `i.Decision.Kind == "recovery"`, return `""`.
2. For `"not_converging"`:
   - Take `reviews := factoryApprovalReviews(i)` and `last := reviews[len(reviews)-1]`.
   - For each finding `f` of `last.Round.Review.Findings` where
     `factoryFindingSendsBack(f, last.Repeat)`, write
     `"- [<severity>] <title> (<path>:<line>): <body shortened to 600 bytes>\n"`.
   - A finding counts as re-raised when an earlier review in `reviews` holds a
     finding with the same `Path` and the same title once trimmed and
     lowercased, and a later review's `FindingAnswers` answered that earlier
     finding's id `"<round>/<index>"` with `Fixed: true`.
   - For a re-raised finding, append
     `"  Marked fixed in round <a>, raised again in round <b>: address the reviewer's specific case, and add a test that fails without the fix.\n"`.
   - Prefix the list with
     `"The reviews keep finding the following. Fix each one, and say in your report how each is fixed:\n"`.
3. For `"worker_failed"`, `"no_progress"`, `"nothing_to_repair"` and
   `"exhausted"`, write:
   - `"The item stopped: <i.Decision.Reason, shortened to 800 bytes>\n"`;
   - when the last round's `Implementation.Summary` is non-empty,
     `"The last round reported: <Summary, shortened to 800 bytes>\n"`;
   - finally `"Continue from the committed work. Do not redo finished tasks."`.
4. For every other kind, return `""`.
5. Shorten the whole brief to `factoryRetryBriefMax` bytes on a UTF-8 boundary.
6. `factoryRetryPlaceholder(reason)`: trim and lowercase the reason, strip a
   trailing `.` or `!`, and return true for `""`, `"continue"`, `"retry"`,
   `"go"`, `"ok"`, `"go on"` and `"retry from the studio"`.

**Tests** (table-driven, `TestFactoryRetryBrief`):
- no decision gives `""`; recovery gives `""`;
- not converging with one sending-back finding: the brief names the title and
  path;
- not converging with a re-raised finding: the brief says "Marked fixed in
  round 1, raised again in round 3";
- worker failed: the brief carries the reason and the summary;
- a brief longer than the bound is cut to `factoryRetryBriefMax` bytes.

Also `TestFactoryRetryPlaceholder`, covering each placeholder and a real
sentence.

**Verify:** `go test ./web/bridge -run 'FactoryRetryBrief|FactoryRetryPlaceholder' -count=1`
passes.

## Task 2: serve the brief, and add it to placeholder retries

**Goal:** status carries `retryBrief`, and a placeholder retry journals the
brief.

**Files:**
- `web/bridge/contract/factory_status.go`
- `web/bridge/factory_status.go`
- `web/bridge/factory_controller.go`
- `app/lib/src/client/contract.g.dart` (regenerated)
- `web/bridge/factory_retry_brief_test.go`

**Steps:**
1. Add the `RetryBrief` field from Contracts. In the status literal, set
   `RetryBrief: factoryRetryBrief(item)`.
2. In `case "retry":`, after the empty-reason refusal: if
   `factoryRetryPlaceholder(c.Reason)` and `brief := factoryRetryBrief(*i)` is
   non-empty, set the reason to journal to
   `strings.TrimSpace(c.Reason) + "\n\n" + brief`. Then append the history event
   `FactoryEvent{Kind: "retry_brief_added", Message: "the retry's reason was a placeholder; the suggested instruction was added"}`
   at the same `now`. Use the same event constructor the branch already uses
   for its other events.
3. Regenerate Dart:
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.

**Tests:**
- `TestStatusServesRetryBrief`;
- `TestPlaceholderRetryJournalsBrief`: a "Continue" retry on a not-converging
  item journals a grant reason that contains the finding title, plus a
  `retry_brief_added` event;
- `TestRealRetryReasonUnchanged`: a sentence reason is journalled exactly as
  sent, with no event.

**Verify:**
`go test ./web/bridge -run 'RetryBrief|RetryReasonUnchanged' -count=1` passes, and
`go test ./web/bridge/contract/dartgen -count=1` passes.

## Task 3: the Studio pre-fills the reason

**Goal:** the retry form opens with the brief.

**Files:**
- `app/lib/src/model/work_item_model.dart`
- `app/lib/src/ui/factory/recovery_form.dart`
- `app/lib/src/ui/factory/item_asks.dart`
- `app/test/support/screens.dart`
- `app/test/factory/recovery_form_test.dart` (new, or the existing form test if
  there is one)

**Steps:**
1. `WorkItemView`: add `this.retryBrief = ''` and the field. In
   `WorkItemView.of`, set `retryBrief: status?.retryBrief ?? ''`.
2. `RecoveryForm`: add the constructor parameter `this.initialNote = 'Continue'`.
   Initialise `_note` with `TextEditingController(text: widget.initialNote)` in
   `initState`; it can't use the field initializer, because `widget` isn't
   available there. Seed the initial `RecoveryChoice` with that note.
3. `item_asks.dart`, at the `RecoveryForm(` call: pass
   `initialNote: <view>.retryBrief.isEmpty ? 'Continue' : <view>.retryBrief`.
   Use whichever `WorkItemView` instance the surrounding widget holds. The
   one-click retry stays `retryNote`, and the bridge adds the brief to it
   (Task 2).
4. Register fixture states in `app/test/support/screens.dart`: a work item with
   a not-converging decision and a brief, and one without a brief.

**Tests:**
- `recovery form opens with the brief`;
- `recovery form defaults to Continue without a brief`.

**Verify:**
- from `app/`, the package's widget tests under `test/factory/` pass;
- `test/design_rules_test.dart`, `test/states_test.dart` and
  `test/tooltips_test.dart` pass.

## Final verification

- `gofmt -l web/` prints nothing.
- `go vet ./web/...` passes.
- `go test ./web/bridge/... -count=1` passes.
- In `app/`: the analyzer reports nothing, and the whole widget test suite
  passes.
