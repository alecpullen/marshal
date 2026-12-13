# Plan: changing the models on work already in flight

Spec: [`docs/factory-model-routes/design.md`](design.md) (approved).
Authored against base commit `9a77f23d2`.

## Goal

One command — `POST /api/factory/routes`, an MCP `set_routes` action, and a
*Change models…* action in the Studio — re-points the named model routes on
every non-terminal factory item, per role, with one result per item, without
cancelling a running turn and without discarding anybody's pending question.

## Non-goals

Everything the spec lists as a non-goal, restated so an executor does not
scope-creep into it:

- no write to the project's `FactoryDefaults` (`PUT /api/projects/settings` is a
  separate existing control and stays the caller's second call);
- no draft rewriting (`WorkingDraftContent.ReviewerOverride` is untouched);
- no `FactorySubagentOverrides` change;
- no cancelling, restarting or re-running a step;
- no per-item confirmation UI beyond reporting results;
- no all-or-nothing mode, and no dedupe key.

## Assumptions

- The journal's existing route vocabulary is reused: an appended
  `FactoryApproval` revision and a `FactoryEvent{Kind: "route_changed"}`, with
  the message `factoryRouteChangeMessage` already produces. No new event kind.
- `FactoryItem.Decision` is the authoritative record of an outstanding
  question. "Preserved" means that field is not written.
- The Studio's role-route picker is the one the handoff sheet already uses
  (`app/lib/src/ui/shared/model_picker_sheet.dart`), via `RouteSpec`.

### One correction to the spec

The spec says an invalid route value is a `400`. The existing validation path
cannot produce that: `factoryValidateRoutes` returns `factoryConfigRefusal`,
which wraps `errFactoryConfig`, which `factoryWriteError` maps to **`422`
`unsupported`**. This plan keeps the real mapping (422) and reserves `400`
`invalid_input` for what `errFactoryInput` covers — a `null` role and a request
that names no role. Nothing else about the spec's validation rule changes.

## Contracts

### `web/bridge/contract/factory_routes.go` (new file, complete)

```go
package contract

import "encoding/json"

// FactoryRouteSet names the routes a bulk model change replaces. Only the
// roles named change: an absent role keeps the route the approval holds.
type FactoryRouteSet struct {
	Implementer      json.RawMessage `json:"implementer,omitempty"`
	Reviewer         json.RawMessage `json:"reviewer,omitempty"`
	FollowUpReviewer json.RawMessage `json:"followUpReviewer,omitempty"`
}

// FactoryRouteChangeRequest is POST /api/factory/routes's body.
//
// ProjectRoot and ItemIDs are optional filters, intersected when both are
// given. Reason and RequestID are recorded in the bridge log, not in the item's
// route_changed event, and never block. RequestID is not a dedupe key: the
// operation is naturally idempotent because an item already on the target
// route is reported unchanged.
type FactoryRouteChangeRequest struct {
	RequestID   string          `json:"requestId,omitempty"`
	Routes      FactoryRouteSet `json:"routes"`
	ProjectRoot string          `json:"projectRoot,omitempty"`
	ItemIDs     []string        `json:"itemIds,omitempty"`
	Reason      string          `json:"reason,omitempty"`
}

// The outcomes one item's route change can have.
const (
	FactoryRouteChanged   = "changed"
	FactoryRouteUnchanged = "unchanged"
	FactoryRouteSkipped   = "skipped"
	FactoryRouteRefused   = "refused"
)

// FactoryRouteRoleChange names one role whose route moved, as labels a person
// reads: a role with no route reads "-".
type FactoryRouteRoleChange struct {
	Role string `json:"role"` // implementer | reviewer | followUpReviewer
	From string `json:"from"`
	To   string `json:"to"`
}

// FactoryRouteChange is one item's outcome. Roles is set for changed and
// unchanged only; error is set for refused only.
type FactoryRouteChange struct {
	ItemID   string                   `json:"itemId"`
	Outcome  string                   `json:"outcome"`
	Roles    []FactoryRouteRoleChange `json:"roles,omitempty"`
	Revision uint64                   `json:"revision,omitempty"`
	Error    string                   `json:"error,omitempty"`
}

// FactoryRouteChangeResult is the whole operation's answer: four counts and
// one entry per in-scope item.
type FactoryRouteChangeResult struct {
	Changed   int                  `json:"changed"`
	Unchanged int                  `json:"unchanged"`
	Skipped   int                  `json:"skipped"`
	Refused   int                  `json:"refused"`
	Results   []FactoryRouteChange `json:"results"`
}
```

### Bridge declarations Tasks 2–5 share

Task 2 creates these; Tasks 3, 4 and 5 consume them.

```go
// factory_routing.go

// factoryRouteField reads one named routing field of a request. Absent leaves
// the route alone; JSON null is invalid input.
func factoryRouteField(name string, raw json.RawMessage) (json.RawMessage, bool, error)

// named reports whether the selection names at least one role.
func (s factoryRouteSelection) named() bool

// factoryRouteSetSelectionOf reads the routes a bulk change names.
func factoryRouteSetSelectionOf(s contract.FactoryRouteSet) (factoryRouteSelection, error)

// factoryRouteApproval returns the approval a route change appends, and
// whether one is appended: identical routes append nothing.
func factoryRouteApproval(i FactoryItem, sel factoryRouteSelection, now time.Time) (FactoryApproval, bool, error)

// factoryRouteRoleChanges names each role whose route moved, in
// implementer, reviewer, follow-up reviewer order.
func factoryRouteRoleChanges(before, after FactoryConfig) []contract.FactoryRouteRoleChange

// factoryUnsettledEffectText is the sentence for an effect whose outcome is not
// settled. It is the text factory_controller.go's command gate already uses.
func factoryUnsettledEffectText(e *FactoryEffect, verb string) string

// factoryValidateRoute validates one role's route with the rules
// factoryValidateRoutes applies to both.
func (a *factoryAPI) factoryValidateRoute(ctx context.Context, role, field string, route json.RawMessage, optional bool) error

// factoryValidateRouteSelection validates only the routes a request names.
func (a *factoryAPI) factoryValidateRouteSelection(ctx context.Context, sel factoryRouteSelection) error

// factory_routes.go

// factoryRouteFilter narrows which items a bulk change reaches.
type factoryRouteFilter struct {
	ProjectRoot string
	ItemIDs     []string
}

// ChangeRoutes re-points the routes one request names on every in-scope item.
func (c *FactoryController) ChangeRoutes(sel factoryRouteSelection, f factoryRouteFilter, requestID, reason string) contract.FactoryRouteChangeResult

// changeFactoryRoutes validates and applies one HTTP or MCP request.
func (a *factoryAPI) changeFactoryRoutes(ctx context.Context, req contract.FactoryRouteChangeRequest) (contract.FactoryRouteChangeResult, error)

// factoryIsHostAction reports whether a factory_act action is host-scoped
// rather than item-scoped. Task 4 adds the pause plan's two kinds to this.
func factoryIsHostAction(kind string) bool
```

`factoryRouteSelection.named()` is added because the same three-way
`hasImplementer || hasReviewer || hasFollowUpReviewer` test appears three times
already (`factory_routeSelectionOf`'s callers at `factory_routing.go:441` and
`:467`, and the revision-pending refusal at `factory_controller.go:5014`). Task
2 replaces those spellings with the method.

---

## Task 1: Contract types, JSON tags, and the generated clients

**Goal** — the five route-change types exist in `web/bridge/contract`, are
pinned in the tag table, and both generated clients carry them.

**Files**

- `web/bridge/contract/factory_routes.go` (new — the full file above)
- `web/bridge/contract/factory_tags_test.go`
- `web/bridge/contract/dartgen/testdata/*` (generated)
- `app/lib/src/client/contract.g.dart` (generated)

**Steps**

1. Create `web/bridge/contract/factory_routes.go` with exactly the contents in
   *Contracts*.
2. In `web/bridge/contract/factory_tags_test.go`, add five entries to the
   `factoryJSONTags` map, in the file's existing one-line-per-type style:

```go
	reflect.TypeOf(FactoryRouteChange{}):         {"Error": "error,omitempty", "ItemID": "itemId", "Outcome": "outcome", "Revision": "revision,omitempty", "Roles": "roles,omitempty"},
	reflect.TypeOf(FactoryRouteChangeRequest{}):  {"ItemIDs": "itemIds,omitempty", "ProjectRoot": "projectRoot,omitempty", "Reason": "reason,omitempty", "RequestID": "requestId,omitempty", "Routes": "routes"},
	reflect.TypeOf(FactoryRouteChangeResult{}):   {"Changed": "changed", "Refused": "refused", "Results": "results", "Skipped": "skipped", "Unchanged": "unchanged"},
	reflect.TypeOf(FactoryRouteRoleChange{}):     {"From": "from", "Role": "role", "To": "to"},
	reflect.TypeOf(FactoryRouteSet{}):            {"FollowUpReviewer": "followUpReviewer,omitempty", "Implementer": "implementer,omitempty", "Reviewer": "reviewer,omitempty"},
```

   The map's entries are alphabetically ordered by field name; keep that order.

3. Regenerate the Dart module and its fixtures:

```bash
go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update
```

   This rewrites `dartgen/testdata/` and `app/lib/src/client/contract.g.dart`.
   The `json.RawMessage` fields become the same nullable JSON type
   `FactoryConfig`'s routing fields already generate as — do not hand-edit the
   output.

**Verify**

```bash
go build ./web/bridge/...
go test ./web/bridge/contract/...
go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent
```

Expected: the tag test passes for all five types; the currency test passes
without `-update`; `go build` reports no unused-import error in the new file.

**Parallel-safe with:** nothing. This task owns `factory_tags_test.go` and the
generated Dart module, which the pause plan's Task 1 also edits. It runs first.

---

## Task 2: Extract route selection, route approval and per-role validation

**Goal** — the three helpers the bulk command needs exist, and the existing
retry path calls them, so the bulk command and the single-item retry cannot
drift apart.

**Files**

- `web/bridge/factory_routing.go`
- `web/bridge/factory_routing_test.go`
- `web/bridge/factory_routes.go` (the `factoryUnsettledEffectText` helper only)

**Ownership note** — this task must **not** edit
`web/bridge/factory_controller.go`. That file belongs to the pause plan's
Tasks 3 and 4, and two agents editing it concurrently is the one collision this
plan's parallelism cannot survive. Two consequences, both deliberate:

- the inline `hasImplementer || hasReviewer || hasFollowUpReviewer` spelling at
  `factory_controller.go:5014` is left alone; only the two spellings in
  `factory_routing.go` become `sel.named()`;
- the unsettled-outcome sentence at `factory_controller.go:4639` keeps its own
  inline format string. This task defines `factoryUnsettledEffectText` in
  `factory_routes.go` for the new command to use; unifying the existing call
  site is a cosmetic change that a later task may make once both features
  have landed.

**Steps**

1. Add `factoryRouteField` beside `factoryRouteSelectionOf`, and rewrite
   `factoryRouteSelectionOf` (`factory_routing.go:399`) to call it three times:

```go
// factoryRouteField reads one named routing field of a request: absent leaves
// its route alone, JSON null is invalid input.
func factoryRouteField(name string, raw json.RawMessage) (json.RawMessage, bool, error) {
	if raw == nil {
		return nil, false, nil
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, false, fmt.Errorf("%w: %s must be a routing object, not null", errFactoryInput, name)
	}
	return raw, true, nil
}
```

   The function's existing error texts are the field names it passes:
   `implementerRouting`, `reviewerRouting`, `followUpReviewerRouting`. Keep
   them byte-identical so `factory_routing_test.go`'s expectations still hold.

2. Add `named()`, `factoryRouteSetSelectionOf` (field labels
   `routes.implementer`, `routes.reviewer`, `routes.followUpReviewer`) and
   replace the **two** inline `hasX || hasY || hasZ` spellings in this file
   (`factory_routing.go:441` and `:467`) with `sel.named()`. The third spelling
   at `factory_controller.go:5014` stays: that file belongs to the pause plan.

3. Split `factoryRouteOnlyApproval` (`factory_routing.go:464`) into the
   selection-taking core plus a thin wrapper, keeping the wrapper's signature
   and behaviour exactly:

```go
// factoryRouteApproval returns the approval a route change appends, and
// whether one is appended at all: a change that re-states the routes in force
// appends nothing. Plan, Spec, PlanHash, EditSnapshot and both subagent
// settings belong to the caller, which carries them over.
func factoryRouteApproval(i FactoryItem, sel factoryRouteSelection, now time.Time) (FactoryApproval, bool, error) {
	if !sel.named() {
		return FactoryApproval{}, false, nil
	}
	if len(i.Approvals) == 0 {
		return FactoryApproval{}, false, fmt.Errorf("%w: no approved configuration to change", errFactoryConfig)
	}
	last := i.Approvals[len(i.Approvals)-1]
	candidate := factoryRouteApplied(last.Config, sel)
	if bytes.Equal(candidate.ImplementerRouting, last.Config.ImplementerRouting) &&
		bytes.Equal(candidate.ReviewerRouting, last.Config.ReviewerRouting) &&
		bytes.Equal(candidate.FollowUpReviewerRouting, last.Config.FollowUpReviewerRouting) {
		return FactoryApproval{}, false, nil
	}
	return FactoryApproval{
		Revision:   uint64(len(i.Approvals) + 1),
		Plan:       last.Plan,
		Spec:       last.Spec,
		PlanHash:   last.PlanHash,
		Config:     candidate,
		ApprovedAt: now,
	}, true, nil
}
```

   `factoryRouteOnlyApproval(i, c, now)` becomes: read the selection from the
   command, then `return factoryRouteApproval(i, sel, now)`.

4. Add `factoryRouteRoleChanges` beside `factoryRouteChangeMessage`
   (`factory_routing.go:504`). The two must iterate the same three roles in the
   same order, so implement `factoryRouteChangeMessage` in terms of it:

```go
// factoryRouteRoleChanges names each role whose route moved, in the order the
// journal message names them.
func factoryRouteRoleChanges(before, after FactoryConfig) []contract.FactoryRouteRoleChange {
	out := []contract.FactoryRouteRoleChange{}
	for _, r := range []struct {
		role      string
		old, next json.RawMessage
	}{
		{"implementer", before.ImplementerRouting, after.ImplementerRouting},
		{"reviewer", before.ReviewerRouting, after.ReviewerRouting},
		{"followUpReviewer", before.FollowUpReviewerRouting, after.FollowUpReviewerRouting},
	} {
		if bytes.Equal(r.old, r.next) {
			continue
		}
		out = append(out, contract.FactoryRouteRoleChange{
			Role: r.role,
			From: factoryRouteLabel(r.old),
			To:   factoryRouteLabel(r.next),
		})
	}
	return out
}
```

   The journal message keeps its own wording, which names roles in prose
   ("follow-up reviewer"), so it keeps its own role table and calls
   `factoryRouteLabel` directly. Do **not** derive the message from
   `factoryRouteRoleChanges`: the message's role names are sentences, the
   result's are JSON keys. Add a test that both report the same *set* of moved
   roles rather than asserting one is built from the other.

5. Add `factoryUnsettledEffectText` to `factory_routes.go` (not
   `factory_routing.go`, and not to `factory_controller.go` — see the ownership
   note):

```go
// factoryUnsettledEffectText is the sentence for an effect whose outcome is not
// settled. It restates, for this command, the text factory_controller.go's
// command gate already gives, naming the step and what the person may do.
func factoryUnsettledEffectText(e *FactoryEffect, verb string) string {
	return fmt.Sprintf("the %s step %s is %s, so its outcome is not settled; check the item again before you %s it", e.Kind, e.ID, e.Status, verb)
}
```

   Add `TestFactoryUnsettledEffectTextMatchesTheGate` in
   `factory_routes_test.go`: it formats the helper and the sentence
   `factoryApplyCommandFrom` produces for the same effect and asserts they are
   equal, so the two texts cannot drift while they remain separate call sites.

6. Split the per-role body of `factoryValidateRoutes`
   (`factory_routing.go:317`) into `factoryValidateRoute` and make
   `factoryValidateRoutes` a three-iteration loop over it. The loop passes
   `optional: true` only for `config.followUpReviewerRouting` and skips an
   empty optional route, exactly as today. Add
   `factoryValidateRouteSelection`, which calls `factoryValidateRoute` once per
   named role with the request's field labels (`routes.implementer`, …) and
   `optional: false`.

**Verify**

```bash
go test ./web/bridge -run 'TestFactoryRouting|TestFactoryRouteChange|TestFactoryRetry|TestFactoryRecovery|TestFactoryRefusal'
```

Expected: every existing routing, retry and refusal test passes unchanged.
Then add and run two new tests in `factory_routing_test.go`:

- `TestFactoryRouteRoleChangesNamesMovedRoles` — one config pair per role
  moved, asserting role, `from` and `to`, and that an unchanged pair reports
  nothing.
- `TestFactoryValidateRouteSelectionNamesTheRole` — a `null` value is
  `errFactoryInput` naming the field; `ollama/` is `errFactoryConfig`.

**Parallel-safe with:** nothing. It edits files Task 3 and Task 4 read, and
Task 1 must land first.

---

## Task 3: The bulk change core

**Goal** — `FactoryController.ChangeRoutes` re-points the named routes across
the journal, one durable write per item, with a per-item outcome.

**Files**

- `web/bridge/factory_routes.go` (new)
- `web/bridge/factory_routes_test.go` (new)

**Steps**

1. Create `web/bridge/factory_routes.go` with this content (complete):

```go
package bridge

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"marshal/web/bridge/contract"
)
```

   The import path is `marshal/web/bridge/contract` — the same line
   `web/bridge/backlog_store.go:21` and `web/bridge/automation.go:18` carry.
   `web/` is standard library only, so nothing under `marshal/internal/` may be
   imported; this package is the sanctioned wire-type package.

   Then the bodies:

```go
// factoryRouteFilter narrows which items a bulk route change reaches.
type factoryRouteFilter struct {
	ProjectRoot string
	ItemIDs     []string
}

// ChangeRoutes re-points the routes one request names on every in-scope item.
//
// It is a fan-out of independent durable writes, not a transaction: an item
// that cannot be written is refused on its own and the rest still change.
// A turn that is already running keeps the route it started with, because the
// new approval revision is read when the item next prepares a step, and a
// pending decision stays pending so the person still answers what they were
// asked.
func (c *FactoryController) ChangeRoutes(sel factoryRouteSelection, f factoryRouteFilter, requestID, reason string) contract.FactoryRouteChangeResult {
	out := contract.FactoryRouteChangeResult{Results: []contract.FactoryRouteChange{}}
	if c == nil || c.store == nil {
		return out
	}
	named := make(map[string]bool, len(f.ItemIDs))
	for _, id := range f.ItemIDs {
		named[strings.TrimSpace(id)] = true
	}
	items := c.Items()
	sort.Slice(items, func(a, b int) bool { return items[a].ID < items[b].ID })
	now := c.now()
	for _, item := range items {
		change := factoryRouteChangeFor(c, item, sel, f, named, now)
		switch change.Outcome {
		case contract.FactoryRouteChanged:
			out.Changed++
		case contract.FactoryRouteUnchanged:
			out.Unchanged++
		case contract.FactoryRouteRefused:
			out.Refused++
		default:
			out.Skipped++
		}
		out.Results = append(out.Results, change)
	}
	return out
}
```

   And the per-item worker, which is the only place that writes:

```go
// factoryRouteChangeFor decides one item's outcome and, when it changes,
// writes it.
func factoryRouteChangeFor(c *FactoryController, item FactoryItem, sel factoryRouteSelection, f factoryRouteFilter, named map[string]bool, now time.Time) contract.FactoryRouteChange {
	skip := func(why string) contract.FactoryRouteChange {
		return contract.FactoryRouteChange{ItemID: item.ID, Outcome: contract.FactoryRouteSkipped, Error: why}
	}
	if f.ProjectRoot != "" && item.ProjectRoot != f.ProjectRoot {
		return skip("the item belongs to another project")
	}
	if len(named) > 0 && !named[item.ID] {
		return skip("the item is not one of the items named")
	}
	if !factoryOwnsState(item.State) {
		return skip("the item has ended")
	}
	if item.State == "stopping" {
		return skip("the item is stopping")
	}
	if len(item.Approvals) == 0 {
		return skip("the item has no approval to change")
	}
	if last := factoryLastEffect(item); last != nil && last.Status == "uncertain" {
		return contract.FactoryRouteChange{
			ItemID:  item.ID,
			Outcome: contract.FactoryRouteRefused,
			Error:   factoryUnsettledEffectText(last, "retry"),
		}
	}
	approval, changed, err := factoryRouteApproval(item, sel, now)
	if err != nil {
		return contract.FactoryRouteChange{ItemID: item.ID, Outcome: contract.FactoryRouteRefused, Error: err.Error()}
	}
	if !changed {
		last := item.Approvals[len(item.Approvals)-1]
		return contract.FactoryRouteChange{
			ItemID:  item.ID,
			Outcome: contract.FactoryRouteUnchanged,
			Roles:   factoryRouteRoleChanges(last.Config, last.Config),
			Revision: last.Revision,
		}
	}
	roles := factoryRouteRoleChanges(item.Approvals[len(item.Approvals)-1].Config, approval.Config)
	saved, err := c.internalUpdate(item, "routes", func(dst *FactoryItem) error {
		if len(dst.Approvals) == 0 {
			return fmt.Errorf("%w: no approved configuration to change", errFactoryConfig)
		}
		previous := dst.Approvals[len(dst.Approvals)-1]
		next := approval
		next.Revision = uint64(len(dst.Approvals) + 1)
		// The approved work is carried over, not re-derived: a route change
		// moves a model, not what was approved.
		next.EditSnapshot = factoryCloneSnapshot(previous.EditSnapshot)
		next.ImplementerSubagents = previous.ImplementerSubagents
		next.ReviewerSubagents = previous.ReviewerSubagents
		dst.Approvals = append(dst.Approvals, next)
		dst.History = append(dst.History, FactoryEvent{
			At:      c.now(),
			Kind:    "route_changed",
			Message: factoryRouteChangeMessage(previous.Config, next.Config),
		})
		return nil
	})
	if err != nil {
		why := "the route change could not be written"
		if errors.Is(err, ErrFactoryConflict) {
			why = "the item changed while the route update ran; try again"
		}
		return contract.FactoryRouteChange{ItemID: item.ID, Outcome: contract.FactoryRouteRefused, Error: why}
	}
	return contract.FactoryRouteChange{
		ItemID:   item.ID,
		Outcome:  contract.FactoryRouteChanged,
		Roles:    roles,
		Revision: saved.Approvals[len(saved.Approvals)-1].Revision,
	}
}
```

   Notes the executor must not "improve":

   - `change.Revision` is `omitempty` in the contract, so an `unchanged` item's
     zero revision is omitted on the wire; set it anyway for callers that read
     the Go value.
   - The `internalUpdate` mutate closure recomputes `Revision` from `dst` and
     re-reads `previous` from `dst`: the compare-and-save may be retried against
     a newer item, and the closure must be correct on the retry.
   - `requestID` and `reason` are accepted and currently only logged; do not
     add them to the journal's `FactoryEvent` — the event kind has no field for
     either and the message is the vocabulary the spec fixes.

2. Create `web/bridge/factory_routes_test.go` with one test per behaviour. Build
   each fixture the way `factory_routing_test.go` builds its items (copy its
   helper that makes an approved item rather than inventing a second one).
   Tests to write, each asserting the one thing named:

   - `TestFactoryChangeRoutesMovesOnlyTheNamedRoles` — a request naming
     `reviewer` moves `ReviewerRouting` and leaves `ImplementerRouting`,
     `FollowUpReviewerRouting`, `Plan`, `Spec`, `PlanHash`, `EditSnapshot`,
     `ImplementerSubagents` and `ReviewerSubagents` byte-identical.
   - `TestFactoryChangeRoutesIsIdempotent` — a second identical call reports
     `unchanged` for every item, appends no approval and journals no event.
   - `TestFactoryChangeRoutesKeepsAPendingDecision` — an item with a `Decision`
     still has it, with the same `ID` and `Kind`, after `changed`.
   - `TestFactoryChangeRoutesLeavesARunningEffect` — an item whose last effect
     is `dispatched` is `changed`, the effect is still `dispatched` with the
     same `ID`, and the appended approval is the one the next prepare reads.
   - `TestFactoryChangeRoutesSkipsEndedAndStopping` — a `closed` item and a
     `stopping` item are `skipped` with a sentence, and their `Version` does not
     move.
   - `TestFactoryChangeRoutesRefusesAnUnsettledItem` — an item whose last effect
     is `uncertain` is `refused` with the unsettled sentence while its
     neighbour is `changed`.
   - `TestFactoryChangeRoutesFiltersByProjectAndItem` — `projectRoot` and
     `itemIds` intersect, and an `itemIds` entry naming nothing is `skipped`,
     not an error.
   - `TestFactoryChangeRoutesReportsRoleLabels` — a two-role request reports
     both roles; an `unchanged` entry reports `from == to`.

**Verify**

```bash
go test ./web/bridge -run 'TestFactoryChangeRoutes'
go vet ./web/bridge
```

Expected: all eight pass; `go vet` clean.

**Parallel-safe with:** the pause plan's **Task 2**. That task edits
`factory_store.go`, `factory_controller.go` (the `reserveDispatch` gate only) and
creates `factory_pause.go`; this task creates `factory_routes.go` and
`factory_routes_test.go` and edits nothing either of those two touches. Confirm
the pause plan's Task 2 has landed (or is landing) before relying on the
marker: if it edits `factory_controller.go` in the same region, serialize
instead.

---

## Task 4: HTTP route and the MCP `set_routes` action

**Goal** — `POST /api/factory/routes` and `factory_act`'s `set_routes` answer
the same result object through one implementation.

**Files**

- `web/bridge/factory_routes.go` (the `changeFactoryRoutes` entry point)
- `web/bridge/factory_http.go`
- `web/bridge/factory_http_test.go`
- `web/bridge/mcp_factory_tools.go`
- `web/bridge/factory_actions.go`
- `web/bridge/mcp_factory_tools_test.go`

**Steps**

1. Add to `factory_routes.go`:

```go
// changeFactoryRoutes validates one HTTP or MCP request and applies it.
func (a *factoryAPI) changeFactoryRoutes(ctx context.Context, req contract.FactoryRouteChangeRequest) (contract.FactoryRouteChangeResult, error) {
	sel, err := factoryRouteSetSelectionOf(req.Routes)
	if err != nil {
		return contract.FactoryRouteChangeResult{}, err
	}
	if !sel.named() {
		return contract.FactoryRouteChangeResult{}, fmt.Errorf("%w: routes names no role to change", errFactoryInput)
	}
	if err := a.factoryValidateRouteSelection(ctx, sel); err != nil {
		return contract.FactoryRouteChangeResult{}, err
	}
	if a.controller == nil {
		return contract.FactoryRouteChangeResult{}, fmt.Errorf("%w: fleet unavailable", ErrFactoryUnavailable)
	}
	return a.controller.ChangeRoutes(sel, factoryRouteFilter{ProjectRoot: req.ProjectRoot, ItemIDs: req.ItemIDs}, req.RequestID, req.Reason), nil
}
```

   Validation happens before any write, which is what makes "an invalid route
   changes nothing" true rather than a hope.

2. Register the route in `factory_http.go`, inside the same
   `func` that registers `PUT /api/factory/host-settings`
   (`factory_http.go:1086`), immediately after that handler. Copy the
   `concrete, ok := api.(*factoryAPI)` guard verbatim from it. Decode with
   `factoryDecode(w, r, &body)` and answer errors with
   `factoryWriteError(w, err, "", 0)`, so the codes stay `invalid_input`,
   `unsupported`, `conflict` and `unavailable`.

3. `factory_actions.go`: add `factoryIsHostAction(kind string) bool` returning
   true for `"set_routes"`, and (when the pause plan lands) `"pause"` and
   `"resume"`. Do **not** add these to `factoryActionKinds`
   (`factory_actions.go:35`): that list is per item, and these are host-scoped.

4. `mcp_factory_tools.go`: in the `factory_act` handler, make the item
   requirement host-action aware and add the branch:

   - change `case len(a.Items) == 0:` to
     `case len(a.Items) == 0 && !factoryIsHostAction(action):`
   - immediately after the validation `switch` block and before
     `if !factoryIsRunControl(action) {` (`mcp_factory_tools.go:2719`), insert:

```go
	if factoryIsHostAction(action) {
		result, err := s.factoryToolHostAction(ctx, action, a)
		if err != nil {
			writeFactoryToolFailure(w, id, factoryFailureOf(err))
			return
		}
		writeFactoryToolResult(w, id, result)
		return
	}
```

   Match the surrounding file's exact response helper name — read the success
   path of the run-control branch and use the same one; do not introduce a
   second writer.

5. Add the host-action handler in `mcp_factory_tools.go`, as a method on the
   same receiver that already handles `factory_act` (the function that begins
   with `decodeFactoryToolArgs(args, &a)` and switches on `a.Action`). The args
   struct (`factoryToolActArgs`, `mcp_factory_tools.go:4261`) gains three
   fields:

```go
	Routes      contract.FactoryRouteSet `json:"routes,omitempty"`
	ProjectRoot string                   `json:"projectRoot,omitempty"`
	ItemIDs     []string                 `json:"itemIds,omitempty"`
```

   `ItemIDs` is separate from `Items` on purpose: `Items` entries carry an
   `expectedVersion` for an item-scoped action, and a host-scoped action must
   not demand a version for an item it may not change.

   Signature: a method on that same receiver,
   `factoryToolHostAction(ctx context.Context, action string, a factoryToolActArgs) (any, error)`.
   For `set_routes` it builds a `contract.FactoryRouteChangeRequest` from
   `a.Routes`, `a.ProjectRoot`, `a.ItemIDs` and `a.Reason`, and calls
   `changeFactoryRoutes` on the API object the run-control branch already uses
   — read how that branch reaches the bridge and reuse it; do not construct a
   `factoryAPI` locally.

6. Advertise the new arguments in the tool's `inputSchema`. The `factory_act`
   descriptor is the `"name": factoryToolAct` block at
   `mcp_factory_tools.go:5023`; add `routes` (object with `implementer`,
   `reviewer`, `followUpReviewer`), `projectRoot` (string) and `itemIds`
   (array of string) to its `properties`, following the shape the neighbouring
   properties use. Without this a client cannot send the fields, so the tool is
   unusable even though the handler accepts them.

**Verify**

```bash
go test ./web/bridge -run 'TestFactoryRouteHTTP|TestFactoryAct|TestFactoryHostSettings'
go test ./web/bridge -run TestWebIsStdlibOnly
```

New tests to add:

- `factory_http_test.go`: `TestFactoryRoutesHTTPRejectsEmptyRoutes` (400),
  `TestFactoryRoutesHTTPRejectsUnknownField` and `…TrailingJSON` (400 via
  `factoryDecode`), `TestFactoryRoutesHTTPAnswersCounts` (200, counts and
  results), `TestFactoryRoutesHTTPRejectsAnInvalidRoute` (422, code
  `unsupported`, nothing written).
- `mcp_factory_tools_test.go`: `TestFactoryActSetRoutesMatchesHTTP` — the same
  request through both surfaces yields the same `FactoryRouteChangeResult`.

**Parallel-safe with:** the pause plan's **Task 3** (hold, health and queue
reporting). That task edits `factory_status.go`, `factory_health.go` and the
controller's `Queue`; this one edits `factory_http.go`,
`mcp_factory_tools.go`, `factory_actions.go` and `factory_routes.go`. No file
overlap. Both follow the pause plan's Task 2 and this plan's Task 3.

---

## Task 5: Studio — *Change models…*

**Goal** — a person can change the routes on the whole floor from the Studio and
sees what happened, built from the kit only.

**Files**

- `app/lib/src/client/bridge_client.dart`
- `app/lib/src/model/factory_store.dart`
- `app/lib/src/ui/factory/route_change_sheet.dart` (new)
- `app/lib/src/ui/floor/floor_screen.dart`
- `app/test/support/screens.dart`
- `app/test/ui/factory/route_change_sheet_test.dart` (new)

**Steps**

1. `bridge_client.dart`, beside `factoryCommand` (`bridge_client.dart:1732`):

```dart
  /// POST /api/factory/routes: re-point the named model routes on every
  /// in-flight item the request's filters reach. The answer is one entry per
  /// in-scope item, so a refused item is retried on its own.
  Future<FactoryRouteChangeResult> factoryRoutes(
    FactoryRouteChangeRequest request,
  ) => _objectOf(
    '/api/factory/routes',
    FactoryRouteChangeResult.fromJson,
    method: 'POST',
    body: request,
  );
```

2. `factory_store.dart`, beside `retry` (`factory_store.dart:616`): add
`Future<FactoryRouteChangeResult> changeRoutes(FactoryRouteChangeRequest request)`
that calls `_client.factoryRoutes(request)` (copy how `retry` reaches the
client, including the host it resolves), and refreshes the floor afterwards by
calling the store's existing refresh rather than mutating items locally.

3. Create `route_change_sheet.dart`: a `Sheet` with one `Field` per role and a
   model picker per role reusing `app/lib/src/ui/shared/model_picker_sheet.dart`
   exactly as `handoff_sheet.dart` does. Reviewer is the preselected role. The
   sheet's primary `Btn` is disabled while no role differs from the current
   route, with `note:` saying why (§9), and the confirm step states how many
   items will change — read that count from the floor model's owned items, not
   from a bridge round trip.

4. `floor_screen.dart`: add the action beside the existing floor actions near
   `floor_screen.dart:602` (`Btn.primary('New work item', …)`). It opens the
   sheet, and on completion shows the counts plus the refused items' `error`
   through `StateMessage` — not a second result widget.

5. `app/test/support/screens.dart`: add one fixture for the sheet's
   disabled state (no role changed) and one for a populated result with a
   refusal, in the list where `name: 'factory floor'` lives
   (`screens.dart:2082`).

**Verify**

```bash
cd app && flutter test test/ui/factory/route_change_sheet_test.dart
cd app && flutter test
```

`route_change_sheet_test.dart` asserts: the confirm action is disabled until a
role changes and says why; a two-role request posts both roles; the result
renders the counts and lists a refused item's reason. The full `flutter test`
run covers `design_rules_test.dart`, `tooltips_test.dart`, `states_test.dart`,
`overflow_test.dart` and `boundary_test.dart` — all must pass, because this task
adds a screen the design system's tests enumerate.

**Parallel-safe with:** the pause plan's Task 5 — **no**. Both edit
`bridge_client.dart`, `factory_store.dart` and `floor_screen.dart`. Serialize;
this task runs first (the pause banner reads cleaner once the header already has
an action region).

---

## Task 6: Full verification

**Goal** — the whole tree builds, the suite is green, and the seams still hold.

**Files** — none.

**Steps**

```bash
cd /home/alec-strix/projects/marshal
gofmt -l .
CGO_ENABLED=1 go build ./...
go vet ./...
scripts/test.sh quick
cd app && flutter analyze && flutter test
```

Expected: `gofmt -l .` prints nothing; build and vet are clean;
`scripts/test.sh quick` passes, including `TestWebIsStdlibOnly` and
`TestTUIStaysOnTheClientSeam`; `flutter analyze` is clean and `flutter test`
passes.

**Integration notes**

- Commit one task per commit, message `factory-model-routes: task N — <title>`.
- Nothing in this plan changes a durable format that an older daemon cannot
  read: the contract types are new and additive, and the journal gains only
  records it already knows (`FactoryApproval` revisions and `route_changed`
  events).
- The Studio's *Change models…* action is additive; a client that predates it
  simply has no such action.
