# Factory authoring 1: discarding a draft — feature specification

Date: 2026-12-12
Status: specification. Plans to follow.
Authored against `main` at `64aeb565`.

One of four factory-authoring specifications. Each one fixes something that got
in the way when five plans were submitted to the factory over MCP on
2026-12-12:

1. **Discarding a draft** (this document).
2. [Refusals that say why, and dry runs](factory-authoring-2-reasons-and-dry-run-spec.md).
3. [What a draft inherits: `factory_defaults`](factory-authoring-3-defaults-spec.md).
4. [Plans and specs by reference, and growing a submission](factory-authoring-4-sources-and-submissions-spec.md).

## 1. Why

A factory draft cannot be removed once it is created:

- The command set (`factoryApplyCommandFrom`) has no kind that ends a draft.
- `stop` refuses a draft ("has nothing running to stop").
- `/api/factory/items/{id}` has no `DELETE` route, and no MCP tool removes an
  item.
- The Studio offers no control for it.

On 2026-12-12 two submissions came through with one plan each instead of five,
and with placeholder text where the specification belonged. The only repair
was to overwrite each draft's content in place with `factory_update_draft`.
That left the work split into three groupings:

- two one-plan submissions;
- three ungrouped drafts.

A wrong draft should be thrown away and made again. The factory should not keep
it for ever as a draft that nobody will approve.

Working drafts — the Studio's autosaved editor state, which a person later
converts into a factory draft — already have this, as a tombstone
([working-drafts spec](factory-working-drafts-spec.md) §3). Factory items do
not.

## 2. Outcome and scope

**The outcome:**

- A person or an MCP client can discard one or more factory drafts in one
  request.
- A discarded draft leaves every list, the queue, the Floor and the inbox. It
  can never be approved.
- It stays readable by its id, so links, request-id replays and the journal's
  history still resolve.

**Not in scope:**

- Discarding an item that has ever been approved. Approved work ends through
  `stop`, the completion commands, or its pull request closing, as today.
- Removing a discarded item from the journal. The journal is append-only, and
  a discard is a recorded state, not an erasure.
- Undoing a discard. A person who wants the draft back makes a new one, and
  §4 makes that cheap.
- Working drafts, which keep their own delete.

## 3. Decisions

### D1. Discard is a journalled command that ends in a new state

- A new command kind, `discard`, moves an item from `draft` to a new terminal
  state, `discarded`.
- It is journalled through `FactoryStore.Update` like every other command:
  - it carries a request id and an expected version;
  - a replay of the same request returns the same result;
  - a stale version is refused as stale.
- It records a history event, `discarded`, with the caller's attribution (the
  principal's event, as `approve` records one) and the reason, if one was
  given.

**Why a new state rather than `closed`.** `closed` means "its pull request
closed or merged":

- the completion and readiness code reads it that way;
- the queue treats a closed need as failed (`factoryNeedStateOf`);
- the Floor puts closed items under *Merged today*.

A discarded draft never ran and has no pull request. Folding it into `closed`
would make every one of those readers ask a second question.

### D2. Only a draft that was never approved can be discarded

A `discard` is refused, as a conflict naming the reason, when:

- the item's state is anything but `draft`: "the item is {state}, and only a
  draft can be discarded";
- the item has any approval on record: "the item was approved once, and approved
  work is stopped, not discarded". Today a draft with an approval cannot exist,
  but the rule is stated, so a later "return to draft" cannot open a hole;
- an item that is not discarded, and is not in the same request, names it in
  `needs` or `notAlongside`: "{title} ({id}) needs this item; discard it in the
  same request or drop the edge first". Every such item is named, up to five,
  then "and {n} more".

The dependents rule exists because the queue treats a missing or failed need as
a failure. An item left pointing at a discarded draft would stop with a
confusing reason the moment it was approved.

### D3. Many drafts in one request, all or nothing

The usual case is a whole set of plans that went wrong together, so a request
names a list of items, each with its expected version:

- Either every item is discarded, or none is, and the refusal names the first
  item that blocked it.
- Edges between items in the same request do not block each other (D2's third
  rule), so a chain of drafts goes in one call.
- The list holds at most 32 items, the submission limit
  (`factorySubmissionMaxPlans`).
- Each item is journalled as its own discard. The request's atomicity comes
  from checking every item before the first one is written, under the store's
  lock: the same pattern a submission's writes use.

### D4. What a discarded item looks like to readers

| Reader | Behaviour |
|---|---|
| `GET /api/factory/items` and `factory_list` | Leave it out by default. `?include=discarded` (HTTP) and `includeDiscarded: true` (MCP) list it. |
| `GET /api/factory/items/{id}` and `factory_get` | Return it with `state: "discarded"` and the discard event in its history. |
| `GET /api/factory/statuses` | Leaves it out. |
| `GET /api/factory/queue` and the scheduler | Never see it. It has no rank, and a `rank` naming it is refused: "item {id} was discarded and is not in the queue". |
| Edge commands (`set_edges` and the create and update edges) | Refuse a new edge to it: "item {id} was discarded". |
| A submission's grouping (`FactorySubmissionRef`) | Leaves it out of the members, so the Floor's Programme group and "{merged} of {size}" count only live items. This relies on spec 4 deriving a submission's size on read. |
| The inbox and the Floor | Leave it out. |
| The work item page, opened by link | Shows it read-only: "Discarded on {date} by {who}", the reason, the plan and spec as they were, and no actions. |

### D5. Request ids stay spent

- A `factory_create_draft` or `POST /api/factory/items` whose request id
  created an item that was later discarded returns that discarded item, as a
  replay does today (`priorRequest`). It does not create a new one.
- A caller that wants the draft back sends a new request id.
- The same holds for a submission's request id: a repeated `factory_submit_plans`
  finds its drafts, discarded or not, and does not write them again.
- The refusal and the returned state make this visible: the replay's response
  carries `state: "discarded"`, so a client cannot mistake it for a live draft.

### D6. The backlog entry a draft started goes back to open

- A draft created with `backlogEntryId` marks that entry started with the item.
- The backlog reconciler already reopens an entry whose item was closed or
  stopped (`backlog_reconcile.go`). It treats `discarded` the same way.
- The note it writes reads "Its item was discarded on {day}", beside the
  existing "closed" and "stopped" notes.

### D7. A working draft that converted into it

- A working draft records the factory item it converted into, and stays
  read-only with a link to it ([working-drafts spec](factory-working-drafts-spec.md) §6).
- When that item is discarded, the working draft's page says so, and offers
  *Copy into a new working draft*, which it already offers for a deleted or
  converted draft. Nothing in the working-draft store changes.

## 4. Surfaces

### 4.1 HTTP

- **One item:** `POST /api/factory/items/{id}/commands` with
  `{"kind": "discard", "requestId", "expectedVersion", "reason"}`.
  - `reason` is optional, at most 500 characters.
  - The conflict and stale answers are the route's existing ones.
- **Several items:** `POST /api/factory/discard` with
  `{"requestId", "reason", "items": [{"id", "expectedVersion"}]}`.
  - It answers `{"items": [...]}` with each discarded item.
  - A refusal answers 409, with the blocking item's id and the reason, and
    writes nothing.
- Both routes are behind the daemon web listener's existing guards
  (`webguard.go`), like every other state-changing factory route.

### 4.2 MCP

- **A new tool, `factory_discard`:**
  - inputs: `projectId`, `requestId`, `items` (`itemId` and
    `expectedVersion`), and an optional `reason`;
  - it answers each item's id, its new version and `state: "discarded"`.
- **Capability: `editDraft`.** A client that can replace a draft's whole
  content, edges included, can already make it say anything. Discarding is
  less than that, so a separate capability would add a grant step without
  adding protection. A client without `editDraft` on the item's repository is
  refused as `denied`.
- `factory_list` gains `includeDiscarded`.
- The tool's description says that discard is for drafts only, that it cannot
  be undone, and that a new request id is needed to make the draft again.

### 4.3 Studio

- **The work item page:** an item in `draft` shows a *Discard draft* action
  beside *Approve*.
  - It opens a confirming `Sheet`. The sheet names the draft, takes an optional
    reason and says it cannot be undone.
  - When other drafts need this one, it lists them and offers to discard them
    too, as one request.
  - A non-draft item needs neither: it lists only the items that block it.
- **The approve-together sheet** (`approve_together_sheet.dart`): a
  submission's drafts can be discarded together with *Discard these drafts*,
  using the same confirmation.
- **After a discard:** the Studio leaves the item's page for the Floor, with a
  one-line `Notice`: "Discarded {n} drafts".
- **Design-system rules:** the action and the sheet use the kit (`Btn` with the
  danger tone, `Sheet`, `Notice`), carry tooltips, and are registered in
  `app/test/support/screens.dart` with a fixture for the discarded item's
  read-only page.

## 5. Contract changes

`web/bridge/contract` gains the following, and `contract.g.dart` is regenerated:

- the state `discarded`, in the item state vocabulary;
- the command kind `discard`, with `reason`;
- `FactoryDiscardRequest`, holding `requestId`, `reason`, and `items` as a list
  of id and expected version;
- `FactoryDiscardResult`, holding the items.

The store's list of valid states (`factory_store.go`, the state switch used
when it validates a journal) accepts `discarded`, so a journal that contains
one replays.

## 6. Acceptance

**Store and controller tests:**

- a draft is discarded and replays as discarded after a restart;
- a queued, running, ready, stopped or closed item is refused, each with its
  reason;
- a draft that a live item needs is refused and names the dependent;
- the same draft discarded together with its dependent succeeds;
- a request with one blocked item writes nothing for any item;
- a replayed discard request returns the same result;
- a stale version is refused as stale.

**Reader tests:**

- list, statuses, queue and inbox leave the item out;
- get returns it;
- `include=discarded` lists it;
- a rank or a new edge naming it is refused;
- a submission's members and size leave it out.

**Replay tests:**

- a create whose request id made a discarded item returns the discarded item;
- a repeated submission does not rewrite its discarded drafts.

**Backlog:** the started entry reopens, with the discarded note.

**MCP tests:**

- `factory_discard` with and without `editDraft`;
- the many-item form;
- `factory_list` with `includeDiscarded`.

**Studio tests:**

- the *Discard draft* action appears only on drafts;
- the sheet lists dependents and discards them together;
- the read-only discarded page;
- the enforcement suite (`design_rules`, `tooltips`, `states`, `overflow`)
  passes with the new fixtures, at 390, 800 and 1440 wide.
