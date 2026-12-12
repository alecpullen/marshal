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


---

# Factory authoring 4: plans and specs by reference, and growing a submission — feature specification

Date: 2026-12-12
Status: specification. Plans to follow.
Authored against `main` at `64aeb565`.

One of four factory-authoring specifications. [Spec 1](factory-authoring-1-discard-spec.md)
explains the set. This is the largest of the four: it changes what a draft
stores and how a submission is shaped.

## 1. Why

**The spec is copied into every draft.**

- Every draft carries its plan and its spec inline (`FactoryCreate.Plan`,
  `Spec`), and `factory_submit_plans` requires both on every plan.
- A feature's plans share one design document. On 2026-12-12, five plans meant
  sending a 16 KB design document five times, about 140 KB in one call.
- The two botched submissions that day were the client cutting that payload
  down to one plan, and putting placeholders where the spec belonged. The
  factory accepted both as given.

**The text cannot be read from the repository.**

- The design document was in the repository, on a pushed branch, and the
  factory could not read it from there.
- That morning's stall had the same cause: a reviewer stopped to ask where the
  design document was, because it was not on the branch it had checked out.
  The worker's prompt carried the approved spec text inline
  (`buildFactoryPrompt`) but did not say where the text came from.

**A submission cannot be extended.**

- A submission (`FactorySubmissionRef`) is fixed by the one call that made it:
  its id is a digest of the client, the project and that call's request id,
  and each member stores its position and the call's size.
- A plan that was left out, or written after the others, cannot join it. Nor
  can a draft made with `factory_create_draft`.
- So the 2026-12-12 plans ended up as three groups, and the Floor's Programme
  grouping (floor-attention D4) shows them as three programmes.

## 2. Outcome and scope

**The outcome:**

- A plan or a spec can be given as a file in the item's repository at a branch
  or commit, instead of as text. The bridge reads the file and stores its text
  in the draft exactly as if it had been sent, with a record of where it came
  from.
- A submission can state one spec, which every plan in it inherits unless the
  plan states its own.
- A submission can be added to after it is made, by a later submission call or
  a single create. A draft can be moved into a submission, or out of one,
  while it is still a draft.
- The worker's prompt says where its plan and spec came from.

**Not in scope:**

- Storing a spec once and sharing it between items in the journal. Each draft
  still stores its own text, so approval keeps binding exact bytes. Sharing
  storage is a later optimisation if journal size matters.
- Reading from a repository other than the item's own, or from a branch that
  is not pushed to its forge.
- Following a file as it changes. A draft holds the text read when it was
  created or updated (§D2).
- Renaming a submission, or reordering its plans after the fact (the queue's
  `rank` already orders items).

## 3. Decisions

### D1. A source is a file at a ref, read once, stored as text

- Wherever a request takes `plan` or `spec` text, it may take `planSource` or
  `specSource` instead: `{ref, path}`.
  - `ref` is a branch or a full commit SHA on the item's repository.
  - `path` is relative to the repository root.
  - Giving both the text and the source for the same field is refused.
- **The bridge reads the file:**
  1. It fetches the ref into the repository's mirror, holding the mirror's
     lock (`factoryFetchBase` already does this for bases).
  2. It resolves the ref to a commit.
  3. It refuses a path that is absolute or contains `..`, as the seed already
     does (`factoryInsideCheckout`).
  4. It reads the blob at that commit.
  5. It checks the import limit on the text it read.
  6. It stores the text in `Plan` or `Spec`.
- **It records the source** beside the text, as `planFrom` or `specFrom`:
  `{ref, path, commit, blob}`.
- **Approval is unchanged.** It still binds the stored text
  (`factoryApprovalHash`), and the record is information, not part of the
  approved identity.
- **Refusals name the field and say what failed** (spec 2):
  - "specSource: the branch docs/x is not on the forge";
  - "specSource: docs/a.md is not in commit 1a2b3c4";
  - "specSource: the file is not UTF-8 text";
  - "specSource: plan and spec together exceed 1 MiB".
- **No forge.** A source on a repository with no forge credential is refused,
  as preflight already refuses that repository.

### D2. A draft holds what it read; a person refreshes it on purpose

- A draft's text never changes because the file moved on its branch.
- `factory_update_draft` and the replace route take sources too.
  `refreshSources: true` re-reads every recorded source at its recorded `ref`
  (the branch, not the commit), and replaces the text where it changed.
- The update's answer says which fields changed, with their old and new
  commits.
- **The Studio:**
  - the plan and spec tabs of a draft with a source show "From {path} at
    {short commit} on {ref}";
  - they offer *Refresh from {ref}* when the branch has moved past the recorded
    commit;
  - they show "{n} commits behind {ref}" when the bridge knows. It knows only
    from its last fetch, and it never fetches just to render the page.

### D3. A request's replay identity is what was sent

- A create or submission that uses sources is replayed by its request id and
  its request as sent, sources and all, as today.
- A replay whose branch has since moved returns the item the first call made.
  It does not re-read.
- That is the existing replay rule, applied unchanged: the request is the
  identity, and the bridge's reading of it happened once.

### D4. A submission's own spec

- `factory_submit_plans` takes an optional `spec` or `specSource` at the top
  level, beside `title` and `defaults`.
- A plan that states neither `spec` nor `specSource` inherits it.
- A plan that states one uses its own.
- Each draft stores the text it ended up with, so a draft read alone is
  complete.
- **The per-plan spec stops being required.** A submission with no top-level
  spec and a plan without one still writes that plan with an empty spec, as
  `factory_create_draft` allows today.
- **The description warns** that a plan with no spec gives its worker only the
  plan.

### D5. Growing a submission

**Appending plans.**

- `factory_submit_plans` takes an optional `submissionId`. With it, the call's
  plans join that existing submission instead of starting one:
  - their positions follow the submission's last member;
  - their key edges may name the call's own earlier plans, and the existing
    members by item id;
  - the call's `title` is ignored, and the submission keeps its own;
  - the call still has its own request id, its own all-or-nothing write and its
    own replay.
- The submission must be in the same project.
- The caller needs `createDraft`, as for any submission. A submission is not
  owned by the client that made it: any client with `createDraft` on the
  project's repositories may add to it, as any of them may create a draft
  beside it today.

**Joining or leaving as a draft.**

- `factory_create_draft` takes an optional `submissionId`, and joins it as its
  last member.
- `factory_update_draft` takes an optional `submissionId`:
  - with an id, the draft joins that submission as its last member;
  - with `""`, it leaves its submission.
- Only a draft moves this way. An approved item stays where it was approved.
- **The Studio** shows a submission's members (the approve-together sheet and
  the Floor's Programme group) and gains no way to move them in this spec.

### D6. A submission's size is counted, not stored

- A member's stored `Size` was the call's length, so it cannot stay true once a
  submission grows, or once spec 1 discards a member.
- The size is now counted when an item is read: the members that are not
  discarded.
- Position stays as stored, and a gap left by a discarded member is kept,
  because positions are order, not a count.
- **The stored field remains, and replays keep their bytes:**
  - new writes still store it, as the size at write time;
  - every reader uses the counted value: the item view, `factory_get`,
    `factory_list` and the Floor.
- The existing check that a repeated submission's drafts match
  (`factory_submission.go`, the `ref.Size != size` comparison) compares the
  call's own plans, not the grown submission.

### D7. The worker's prompt names the source

- When an approved plan or spec has a source record, the prompt gives the
  record after the text: "Approved spec: from {path} at commit {commit} (branch
  {ref}). It may not be on your branch; the text above is the approved
  version."
- This tells a reviewer, without a question, why the file is missing from its
  checkout and that the inline text is the one to judge against.

## 4. Contract changes

- `FactorySource`, holding `ref`, `path`, `commit` and `blob`.
- `FactoryCreate` and `FactoryItem.Draft` gain optional `planFrom` and
  `specFrom`. They are optional, so a journal written before them replays with
  its bytes.
- `FactoryApproval` gains the same two, copied from the draft when it is
  approved.
- The request side gains `planSource` and `specSource` (`{ref, path}`) on
  create, update and each submission plan, and `spec` and `specSource` at the
  submission level. They are request options that the bridge turns into text
  and `…From` records, and they are not stored as sent.
- `submissionId` on create, update and submit.
- `refreshSources` on update.
- `FactorySubmissionRef.Size` is documented as derived on read.
- `contract.g.dart` is regenerated.

## 5. Acceptance

**Reading sources.** A local bare repository that the test owns stands in for
the forge remote, and holds a plan and a spec on a branch:

- a create with sources stores the same text and digests as one that sends the
  text;
- each refusal in D1 is reached and worded;
- a path escaping the repository is refused before git is run;
- the mirror's lock is held during the fetch.

**Replay and refresh.**

- After the branch moves, a replay returns the original item, unchanged.
- `refreshSources` reads the new text, reports old and new commits, and leaves
  an unchanged field alone.

**Submission spec.**

- A plan without a spec inherits the submission's.
- A plan with its own keeps it.
- Every stored draft is complete when it is read alone.

**Growing.**

- Appending to a submission continues its positions and resolves edges to
  existing members by id.
- A create with `submissionId` joins it.
- An update moves a draft in, and moves it out.
- An approved item cannot move.
- Each member's counted size includes the new members and excludes discarded
  ones.
- A repeat of the original submission call still matches its own drafts.

**The prompt.** An approval with a source record produces the source sentence,
and one without produces today's prompt byte for byte.

**The Studio.** The source line and *Refresh* appear on a draft with a source,
and not on one without. The fixtures cover both, and the enforcement suite
passes at 390, 800 and 1440 wide.

## 6. Order against the other three

- **Spec 1 (discard)** depends on D6 for the counted size. Planning settled
  this: [plan 1](plans/2026-12-12-factory-authoring-1-discard-plan.md) lands D6
  with the discard, and plan 6 builds on it.
- **Spec 2's refusals** carry D1's source refusals. Whichever lands second uses
  the other's types.
- **Spec 2's dry run** reports the text a source would store, as byte counts
  and digests, so a source can be checked before anything is written.
