# Factory decision cards — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md)
**Factory key** `factory-decision-cards`
**Needs** `factory-retry-guidance`; Studio redesign R3, "The work-item page"; and
Studio redesign R6, "Triage and notifications". **Not alongside**
`factory-floor-signals`.
**Authored against** `main` at `816af761b`. Read the R3/R6 code on your base
before Task 3: they move these widgets.
**Skill:** `marshal-writing-plans`

## Goal

Every stop says, in plain words:
- what happened;
- what kind of cause it is;
- what the factory already tried;
- one recommended action, plus the other options with their consequences.

The raw reason stays one tap away. MCP clients get the same object.

## Non-goals

- Changing any decision's kind, reason text or admitted actions.
- New kit components. `AskCard` (with `body` and `detail`), `WhyBlock` and
  `Pill` cover the design. If R3 replaced one, use its replacement. Never draw
  a second card.

## Assumptions

- `contract.FactoryItemStatus` is assembled in `web/bridge/factory_status.go`.
  Its `Actions` come from
  `factoryAdmittedActions(item, nil, queue.itemsFunc(), now)`
  (`factory_actions.go`), and every action listed there is accepted.
- `factoryRetryBrief(i)` comes from `factory-retry-guidance`.
- Automatic history events carry `Auto` when `factory-auto-settle` is on your
  base. Without it, the `tried` list falls back to event kinds: `stall_retry`,
  `auto_reconcile`, `need_conflict_resolved`, `escalation_grant` and
  `escalation_fallback`.
- The MCP tools `factory_get` and `factory_status` (`mcp_factory_tools.go`,
  `factoryToolGet` and `factoryToolStatus`) return the served item and status.
- The kit has these components:
  - `AskCard(kind, title, body, detail, waiting, actions, …)`, which allows at
    most one primary action, and it must be first;
  - `WhyBlock(status, heading, sentence, excerpt, actions)`;
  - `Pill(label)`.

## Contracts

```go
// web/bridge/contract/factory_status.go

// FactoryExplain is a stop told plainly: what happened, its cause, what the
// factory already did about it, and what to do now.
type FactoryExplain struct {
	What         string                `json:"what"`
	Cause        string                `json:"cause"` // environment|model|code|plan|external|conflict|unknown
	Tried        []string              `json:"tried,omitempty"`
	Recommend    *FactoryExplainAction `json:"recommend,omitempty"`
	Alternatives []FactoryExplainAction `json:"alternatives,omitempty"`
	Detail       string                `json:"detail"` // the decision's raw reason, unchanged
	// Waiting is set when the factory will settle the stop itself; Recommend
	// is then nil.
	Waiting string `json:"waiting,omitempty"`
}

type FactoryExplainAction struct {
	Kind        string `json:"kind"` // an admitted action kind, e.g. "retry"
	Label       string `json:"label"`
	Consequence string `json:"consequence"`
	Reason      string `json:"reason,omitempty"` // prefilled reason, e.g. the retry brief
}

// Appended to FactoryItemStatus:
Explain *FactoryExplain `json:"explain,omitempty"`

// web/bridge/factory_explain.go (new)
func factoryExplain(i FactoryItem, actions []string, view factoryItemView) *FactoryExplain
func factoryCauseOf(kind, reason string) string
```

## Task 1: the explain model

**Goal:** `factoryExplain` is a pure, table-tested function.

**Files:**
- `web/bridge/factory_explain.go` (new)
- `web/bridge/factory_explain_test.go` (new)

**Steps:**
1. `factoryCauseOf(kind, reason)`:
   - If the kind is `need_conflict`, `conflict` or `finding_dispute`, return
     `conflict`.
   - Otherwise, take the first match of a lowercase substring table over the
     reason:
     - `environment`: "no space left", "enospc", "disk", "permission denied",
       "connection refused", "no such host";
     - `model`: "request ceiling", "no stream activity",
       "provider's response was interrupted", "synthesizer reported an
       incomplete turn", "rate limit", "quota";
     - `external`: "forge api returned", "github", "503", "502";
     - `code`: "review finding", "checks failed", "ci failed", "build failed";
     - `plan`: "question", "criteria", "plan".
   - Otherwise return `unknown`.
2. `What` per kind, one sentence:
   - `recovery`: "A step's outcome couldn't be confirmed."
   - `worker_failed`: "The worker's turn ended without finishing."
   - `not_converging`: "Reviews keep finding the same kind of problem."
   - `exhausted`: "The item used all its rounds."
   - `need_conflict`: "Two of the work this item builds on conflict."
   - `question`: "The worker asked a question."
   - `conflict`: "The pull request changed outside the factory."
   - `finding_dispute`: "The implementer and reviewer disagree about a finding."
   - Any other kind: "The item stopped."
3. `Tried`: walk `i.History` since `i.Decision.CreatedAt` minus 24h. Collect a
   short phrase for each automatic event, such as "retried after a stall" or
   "checked again automatically", using the `Auto` field when present, else the
   kind list in Assumptions. Keep the newest 5.
4. `Recommend` per kind, chosen only from `actions`:
   - recovery: `reconcile` ("Check again");
   - worker_failed, not_converging, exhausted: `retry`, with
     `Reason: factoryRetryBrief(i)`;
   - question: `answer`;
   - finding_dispute: `answer`;
   - conflict: `adopt_head`.

   `need_conflict` is special: if any conflicting need (`i.Decision.NeedIDs`)
   is still factory-owned and unmerged according to `view`, set
   `Waiting: "waiting for <need title> (<state>)"` and no Recommend. Otherwise
   recommend `drop_need`.
5. `Alternatives`: every other admitted action, with a fixed consequence line
   for each kind:
   - stop: "ends the item; its branch stays";
   - stop_worker: "stops the worker's process and records it stopped";
   - set_route: "changes the model for the next step";
   - accept: "accepts the known findings and moves on";
   - discard: "throws the item away".
6. `Detail = i.Decision.Reason`. Return nil when `i.Decision == nil`.

**Tests** (table-driven, `TestFactoryExplain`): one case per kind, with:
- the 2026-12-21 reasons as fixtures (disk exhaustion, request ceiling, rebase
  exit status 1, need conflict with a moving need);
- a recommendation that is never outside `actions`;
- `Detail` equal to the reason.

Also `TestFactoryCauseOf`.

**Verify:** `go test ./web/bridge -run 'FactoryExplain|FactoryCauseOf' -count=1`
passes.

## Task 2: serve it to the API and MCP

**Goal:** status and the MCP tools include `explain`.

**Files:**
- `web/bridge/contract/factory_status.go`
- `web/bridge/factory_status.go`
- `web/bridge/mcp_factory_tools.go`
- `app/lib/src/client/contract.g.dart` (regenerated)

**Steps:**
1. Add the Contracts types and the `Explain` field. In the status literal,
   after `Actions` is computed, and after `factoryKeepStopWorker` filters it,
   set `st.Explain = factoryExplain(item, st.Actions, <the item view the
   function has>)`.
2. MCP: `factory_status` returns the status, so `explain` is included as is.
   Add one sentence to the `factory_get` and `factory_status` tool descriptions:
   "A stopped item's explain says what happened, its cause, what was tried and
   the recommended action."
3. Regenerate Dart:
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.

**Tests:**
- `TestStatusServesExplainForStoppedItem`;
- `TestStatusOmitsExplainWithoutDecision`.

**Verify:** `go test ./web/bridge -run 'ServesExplain|OmitsExplain' -count=1`
passes, and `go test ./web/bridge/contract/dartgen -count=1` passes.

## Task 3: the Studio card

**Goal:** stops render `explain` through the existing card. The raw reason is
behind a disclosure.

**Files:**
- `app/lib/src/model/work_item_model.dart`, which carries `explain` on the item
  view, next to `retryBrief`;
- `app/lib/src/ui/factory/item_asks.dart`, or its R3 successor;
- `app/test/support/screens.dart`;
- a widget test under `app/test/factory/`.

**Steps:**
1. Model: add a `FactoryExplain? explain` to `WorkItemView`, read from
   `status?.explain` in `WorkItemView.of`.
2. Where a decision's `AskCard` is built:
   - title = `explain.what`;
   - body = `explain.waiting`, or the joined `tried` list under the heading
     "Already tried";
   - detail = a `WhyBlock` with heading "Details" and sentence
     `explain.detail`, collapsed behind the card's existing detail affordance.
     If the card has none, show the cause `Pill` and leave `detail` empty;
   - actions = `recommend` first as the primary action, then the
     `alternatives`, each with its consequence as the action's tooltip;
   - show `Pill(label: explain.cause)` beside the waiting time.

   Selecting `retry` sends the existing retry with `reason: recommend.reason`
   when it is non-empty.
3. A decision with `waiting` set gets no primary action. Its only action is
   "Stop".
4. Register fixtures in `app/test/support/screens.dart` for each cause, one
   waiting card, and an item without `explain`, which falls back to today's
   rendering.

**Tests:**
- `explain card shows what, cause and recommended action first`;
- `waiting card has no primary action`;
- `raw reason is not visible until details are opened`.

**Verify:** in `app/`, the widget tests above pass, along with
`test/design_rules_test.dart`, `test/tooltips_test.dart`,
`test/states_test.dart` and `test/overflow_test.dart`. Regenerate the gallery
goldens on Linux only if this changed a kit component, which it should not.

## Final verification

- `gofmt -l web/` prints nothing.
- `go vet ./web/...` passes.
- `go test ./web/bridge/... -count=1` passes.
- In `app/`: the analyzer is clean and the widget test suite passes.
