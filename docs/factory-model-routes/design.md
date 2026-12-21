# Changing the models on work already in flight

Status: approved design, not implemented.

## Context

An approval freezes what was approved. `FactoryApproval.Config` carries the
implementer, reviewer and follow-up-reviewer routes, and the record is never
re-derived (`web/bridge/contract/factory.go`, and the comment on
`FactoryApproval`). That is the right default: a person approved a model, and a
later project-default change must not silently rewrite it.

It leaves one operation with no way to happen. A host had 14 items parked on
`ollama-cloud/glm-5.4` as their reviewer. The reviewer was misbehaving, and the
operator wanted every one of them — and everything they might become — moved to
`ollama-cloud/glm-5.3-flash` without discarding the plans, specs, snapshots or
subagent settings under review.

What existed was a **route-only retry**: a `retry` command carrying
`reviewerRouting` (`web/bridge/factory_routing.go`), applied by the controller
as a new approval revision plus a journaled `route_changed` event. It was built
to recover one blocked item, not to move a fleet, and four of its properties
say so:

- it needs a **pending decision** (`i.Decision != nil`); a running item has
  nothing to retry, so it cannot be reached at all;
- it **consumes** that decision, which is why the operation had to clear the
  operator's outstanding question as a side effect;
- it requires a **reason** per item;
- the Studio's retry card carries only the implementer's model, thinking,
  rounds and a note (`app/lib/src/ui/factory/recovery_form.dart`), so
  `bridge_client.dart` sends `reviewerRouting` only when a caller sets it, and
  no Studio screen does for an in-flight item.

Applying it by hand, item by item, over the API is what actually happened. It
worked for 13 of 14 items and left one refused for an unrelated reason, which
is the behaviour this design generalises rather than fixes.

## Goal

One command moves the routes on every non-terminal item in the journal, per
role, with per-item results, without touching a turn that is already running
and without discarding anybody's pending question.

## Approved design

### Command

`POST /api/factory/routes`:

```json
{
  "requestId": "downgrade-2026-11-03",
  "routes": { "reviewer": { "model": "ollama-cloud/glm-5.3-flash" } },
  "projectRoot": "/home/alec-strix/projects/marshal",
  "itemIds": ["05f6ed03"],
  "reason": "reviewer downgraded fleet-wide"
}
```

- `routes` names one or more of `implementer`, `reviewer`, `followUpReviewer`.
  Only the roles named change; every other route keeps the approval's value.
- Each value is a routing object exactly as `FactoryConfig` already stores one
  (`{"model": ..., "thinking": ...}`, or the pre-direct-model `{"profile": ...}`
  form). It is validated by the existing `factoryRouteSelectionOf`
  (`web/bridge/factory_routing.go`) before anything is written, so `ollama/`,
  an empty provider/model or a model containing whitespace is a `400` naming
  the role and no item is touched.
- `projectRoot` and `itemIds` are optional filters, intersected when both are
  given. With neither, the operation covers the whole host. `itemIds` naming an
  item that is not in scope is not an error; it is reported `skipped`.
- `reason` is optional and is only recorded in the bridge log. It never blocks
  the operation.
- `requestId` is optional and recorded in the same log, so a repeated request
  is readable as the same intent. It is not a dedupe key: the operation is
  naturally idempotent because an item already on the target route is
  `unchanged`. Neither field is added to the item's `route_changed` event, whose
  kind and message are the journal's fixed vocabulary.

An empty `routes` object is a `400` — a request that names nothing to change is
a client bug, not a no-op. A role written as JSON `null` is also a `400`: with
`factoryRouteSelectionOf` already refusing `null` for a route ("must be a
routing object, not null"), there is no reading of `null` here that means
"clear it", and inventing one would let a client silently strip a model.

### Eligibility

In scope is every item in the journal that the controller would still dispatch:

- `factoryOwnsState(item.State)` is true, and the state is neither `stopping`
  nor ended;
- the item has at least one approval revision.

Everything else is `skipped` with a sentence, and nothing about it is written.

### Per item

For a `changed` item, in this order:

1. Copy the current (last) approval revision. Change only the route fields the
   request names. `Plan`, `Spec`, `PlanHash`, `EditSnapshot`,
   `ImplementerSubagents` and `ReviewerSubagents` are carried over unchanged —
   this operation approves nothing new, it only re-points a model.
2. Set `Revision` to the previous revision + 1 and `ApprovedAt` to now.
3. Append the revision, bump `Version`, and append

   ```go
   FactoryEvent{Kind: "route_changed", Message: "reviewer route ollama-cloud/glm-5.4 -> ollama-cloud/glm-5.3-flash"}
   ```

   with the same person provenance the single-item route retry writes.
4. Write through the store's compare-and-save on `Version`.

The write is per item, so the operation is a fan-out of independent durable
transitions rather than one transaction. That is deliberate; see *Partial
success*.

### What is deliberately not changed

- **A pending decision stays pending.** The item's question, its
  `Decision.ID`/`Kind` and any `Proposals` are left exactly as they are. The
  operator still answers the question they were asked; they answer it about the
  new model. This is the one behaviour that had to differ from retry, and it is
  the reason the bulk command exists rather than a client-side loop.
- **A running turn keeps the route it started with.** The effect in flight —
  an implementer or reviewer turn — already carries its route in its own
  dispatch record. The new approval revision is read when the item next
  *prepares* a step. No turn is cancelled, and no tokens are discarded. The
  worst case is a review finishing on the old model, and the item's next step
  using the new one.
- **A parked item's outstanding question is not "restarted".** No park effect
  is appended, no state moves.

### Outcomes

Every in-scope item gets exactly one result:

| Outcome | Meaning | Writes? |
|---|---|---|
| `changed` | the routes named were written, a revision and a `route_changed` event were appended | yes |
| `unchanged` | every route named already holds that exact value (model and thinking) | no |
| `skipped` | out of scope: ended, `stopping`, or no approval revision | no |
| `refused` | the item could not be written now, with the reason in `error` | no |

`refused` today has three causes, each passing through an existing sentence:

- the item's last effect is `uncertain`, so its outcome is not settled (the
  wording the controller already uses for an unsettled park step);
- the compare-and-save lost a race — `"the item changed while the route update
  ran; try again"`;
- the store refused the write.

### Partial success

The command is **not** all-or-nothing, and there is no mode that makes it so.
One unsettled item must not block the other thirteen — that is exactly the
observed failure mode that motivated this design. The response counts each
outcome and carries one entry per in-scope item; a `refused` or `skipped` entry
explains itself and the caller retries that item alone when it is ready.

### Response

```json
{
  "changed": 13,
  "unchanged": 0,
  "skipped": 0,
  "refused": 1,
  "results": [
    {"itemId": "05f6ed03", "outcome": "changed", "revision": 7,
     "roles": [{"role": "reviewer",
                "from": "ollama-cloud/glm-5.4", "to": "ollama-cloud/glm-5.3-flash"}]},
    {"itemId": "a0d6d6e7", "outcome": "refused",
     "error": "the park step a0d6d6e7...-14 is uncertain, so its outcome is not settled; check the item again before you retry it"}
  ]
}
```

`roles` carries one entry per **named** role, so a request that changes two
roles reports both instead of an ambiguous single `from`/`to` pair. Each
`from`/`to` is a `factoryRouteLabel`, so a role with no route reads `-`; an
`unchanged` item reports `from == to`; `skipped` and `refused` report no
`roles` at all, because nothing about that item was read against the request.

### Contract types

In `web/bridge/contract` (stdlib only, as the boundary test requires):

```go
type FactoryRouteSet struct {
    Implementer      json.RawMessage `json:"implementer,omitempty"`
    Reviewer         json.RawMessage `json:"reviewer,omitempty"`
    FollowUpReviewer json.RawMessage `json:"followUpReviewer,omitempty"`
}

type FactoryRouteChangeRequest struct {
    RequestID   string          `json:"requestId,omitempty"`
    Routes      FactoryRouteSet `json:"routes"`
    ProjectRoot string          `json:"projectRoot,omitempty"`
    ItemIDs     []string        `json:"itemIds,omitempty"`
    Reason      string          `json:"reason,omitempty"`
}

const (
    FactoryRouteChanged   = "changed"
    FactoryRouteUnchanged = "unchanged"
    FactoryRouteSkipped   = "skipped"
    FactoryRouteRefused   = "refused"
)

type FactoryRouteRoleChange struct {
    Role string `json:"role"` // implementer | reviewer | followUpReviewer
    From string `json:"from"` // factoryRouteLabel of the route before
    To   string `json:"to"`   // factoryRouteLabel of the route after
}

type FactoryRouteChange struct {
    ItemID   string                   `json:"itemId"`
    Outcome  string                   `json:"outcome"`
    Roles    []FactoryRouteRoleChange `json:"roles,omitempty"`
    Revision uint64                   `json:"revision,omitempty"`
    Error    string                   `json:"error,omitempty"`
}

type FactoryRouteChangeResult struct {
    Changed   int                  `json:"changed"`
    Unchanged int                  `json:"unchanged"`
    Skipped   int                  `json:"skipped"`
    Refused   int                  `json:"refused"`
    Results   []FactoryRouteChange `json:"results"`
}
```

`factory_tags_test.go` gains the camelCase expectations for all four types, and
the Dart module is regenerated
(`go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`).

### Surfaces

- **HTTP** — the route is registered in `web/bridge/factory_http.go` beside
  `PUT /api/factory/host-settings`, decoded with the shared `factoryDecode`
  (unknown fields and trailing JSON refused) and answered through
  `factoryWriteError`, so its errors carry the existing codes (`invalid_input`,
  `conflict`, `unavailable`).
- **MCP** — `factory_act` gains a `set_routes` command taking `routes`,
  `projectRoot`, `itemIds` and `reason`, and returning the same result object.
  It goes through the same controller method as HTTP; there is no second
  implementation.
- **Studio** — a *Change models…* action on the factory screen header. It
  offers one route picker per role (reviewer preselected), states how many
  items will change before confirming, and reports the outcome counts with the
  refused items listed. It is built from the kit only: existing pickers, the
  existing confirmation and `StateMessage` for the result — no new component.
  The action is disabled when there is nothing in scope, and the screen keeps
  its loading/empty/stale/error/unavailable states.

## Decisions and trade-offs

- **Bulk command over a client-side loop.** A loop over the existing retry
  cannot reach a running item, needs a reason per item, and clears the
  operator's question. Reusing it would have meant building the wrong
  semantics into a surface and calling it done.
- **New approval revision over mutating the current one.** Mutating would
  rewrite history the journal has already recorded and would make the
  `route_changed` record a lie. A revision is what the rest of the factory
  already does, and it costs one record per item.
- **A partial result over a transaction.** Atomicity was rejected because a
  single unsettled item is exactly the case that must not block the rest.
- **Decisions preserved.** Discarding a pending question to change a model
  loses information the operator paid for. Keeping it means the answer applies
  to the new model, which is what a person expects when they asked for a model
  change and still had a question open.
- **No live "active route" override.** A host- or project-level route the
  resolver consulted would be simpler and would journal nothing, but it would
  silently override a frozen approval and make every item's effective model
  depend on a setting outside its record. Rejected.
- **Routes only, not model presets.** The command takes a route; it does not
  take thinking-level changes on their own. A thinking change rides along in
  the routing object, which is the same shape the approval already stores.

## Assumptions

- The single-item route retry's journal vocabulary (`route_changed`, person
  provenance) is the vocabulary this command reuses. No new event kind is
  introduced.
- An item's `Decision` field is the authoritative record of an outstanding
  question, so "preserved" means that field is untouched.
- `factoryRouteLabel` is the one label format shown to people, in the journal
  message and in the Studio confirmation alike.
- The Studio has no role-route picker today; the bulk dialog reuses the route
  picker the handoff sheet already has rather than adding a second one.

## Non-goals

- **Project defaults.** Changing `FactoryDefaults` so future work inherits the
  new model is a separate, existing control (`PUT /api/projects/settings`). The
  bulk command does not write it, and the spec for a caller that wants both
  says to make both calls.
- **Drafts.** A draft that never stated a reviewer route already follows the
  project default live; a draft that stated one is the approver's choice and is
  not rewritten here.
- **Subagent models.** `FactorySubagentOverrides` carry their own routes; this
  command does not reach into them.
- **Cancelling or restarting a step.** Explicitly out: the approved behaviour
  is step-boundary application.
- **A per-item confirmation UI.** The bulk action reports results; re-running
  it for one item is the retry path that already exists.

## Testing

- `web/bridge/factory_routes_test.go` (new): a batch changes only the named
  roles; `PlanHash`, `EditSnapshot` and both subagent settings survive
  byte-for-byte; a second identical call changes nothing and journals nothing;
  a pending decision is still pending afterwards; a running effect is untouched
  and the next prepare reads the new route; an ended item and a `stopping`
  item are `skipped`; an `uncertain` item is `refused` while its neighbours
  change; a lost compare-and-save is `refused` with the retry sentence;
  `projectRoot` and `itemIds` filter as specified; an invalid route is a `400`
  with nothing written.
- `web/bridge/factory_http_test.go`: the route's decode path (unknown field,
  trailing JSON, oversized body), the `400` for an empty `routes`, and the
  result shape.
- `web/bridge/mcp_factory_tools_test.go`: `set_routes` returns the same object
  as HTTP and refuses the same inputs.
- `web/bridge/contract/factory_tags_test.go` and the Dart currency test.
- Studio: a widget test for the dialog's confirm-state count and its
  changed/unchanged/refused summary, a fixture in `app/test/support/screens.dart`
  for the disabled and populated states, and the standard `design_rules`,
  `tooltips` and `states` tests.
- `TestWebIsStdlibOnly` and `TestTUIStaysOnTheClientSeam` must pass unchanged:
  the feature adds contract types and a client call, and moves no logic across
  the seams.

## Open questions

None.
