# Factory queue and backlog — feature specification

Date: 2026-12-04
Status: implementation specification drafted from the
[design](factory-queue-design.md), for review. Plans:
[1 lanes](plans/2026-12-04-factory-queue-1-lanes-plan.md),
[2 rank and edges](plans/2026-12-04-factory-queue-2-edges-plan.md),
[3 stacking](plans/2026-12-04-factory-queue-3-stacking-plan.md),
[4 backlog](plans/2026-12-04-factory-queue-4-backlog-plan.md),
[5 Studio](plans/2026-12-04-factory-queue-5-studio-plan.md),
[6 MCP submissions](plans/2026-12-04-factory-queue-6-mcp-submissions-plan.md).

Authored against `main` at `5d1c29ea`. "Decision N" refers to the design.

## 1. Outcome

A host's factory runs several work items at once, up to a number of lanes the
person sets. Items are started in an order the person ranks, and an item can
name the items it needs: it starts once they are ready, built on their work, and
is kept on top of them until they merge. Several drafts can be approved
together with their edges. Each project has a ranked backlog of work not yet
planned, which the person, the Studio and permitted MCP clients add to, and
from which a working draft is started. An agent submits a feature's plans,
with their order and needs, in one MCP call.

Approval, answers, retries and merges stay where they are today: the person's,
or an MCP client's only where its existing grant already allows it. Nothing in
this slice merges a pull request automatically.

## 2. Model

### 2.1 Work item fields

`FactoryItem` gains, each optional so an item journalled before them replays
unchanged:

- `rank`: a fractional-index string. Items sort by `rank` ascending; an item
  without one sorts after every ranked item, by `approvedAt`, then `id` (the
  order today). Moving one item writes only that item: its new rank sorts
  between its new neighbours' ranks. Ranks are compared bytewise.
- `needs`: the ids of the items this one builds on (§4).
- `notAlongside`: the ids of items this one never runs beside (§3.4). The
  relation is symmetric: the scheduler reads it from both items.
- `stack`: where the item stands on its needs (§4), absent for an item with
  none.
- `backlogEntryId`: the backlog entry it was started from (§6), if any.
- `submission`: the submission it came from (§5.4), if any: its `id`, its
  `title`, and the item's `position` in it, counted from 1, and `size`. Only a
  submission sets it; create and replace never do, and it never changes.

`FactoryCreate` gains `needs`, `notAlongside` and `backlogEntryId`, applied
when a draft is created or replaced. `FactoryEffect` gains `resumeTo`, the
step a parked worker resumes into (§3.3).

### 2.2 Host settings

A new `FactoryHostSettings` holds `lanes`, an integer from 1 to the daemon's
agent-slot limit, default 1. It is kept by the factory store beside its journal
(`<state>/factory/v1/host-settings.json`), read with an ETag and written with
`If-Match`. A missing file is the default. A stored value above the slot limit
is honoured as the slot limit and reported as such.

`hostLanes` gives each host its own lanes value (multi-host factory design H5,
decision 2); the factory's total is their sum, and a host with no entry uses the
single `lanes` value on the local host and none on every other host. A
one-host factory whose settings name `hostLanes` counts lanes per host too:
its local host answers a capacity report and runs the smaller of its setting,
the report's free slots and its `laneCeiling` (§3.1), so host settings with
`hostLanes` never report a count the scheduler does not use. With one host and
no `hostLanes`, lanes behave exactly as before.
`memoryFloor` is the least memory a host must leave available for lanes
(1 GiB by default). A host's effective lanes are the smaller of its setting
and its free slots from its capacity report, and zero while it is below its disk
floor or under its memory floor. `config.hostId` is a preference or a pin: a
host name or `local` pins the item there, and `any` (the default for a draft)
lets placement choose. The store accepts a known host or `any` and refuses an
unknown host. An existing approval with `local` keeps meaning `local`. With only
`local` configured and no `hostLanes`, placement always chooses `local` and
lanes behave exactly as before.

## 3. Scheduling

### 3.1 Lanes

A lane is one live factory worker. An item holds a lane while any of its
workers is not parked, and while a `spawn` or `resume` effect of its own is
prepared, dispatched or uncertain. An item waiting for CI, at ready, or waiting
on the person holds none. Before the controller dispatches a `spawn` or a
`resume`, it counts the lanes held by every item; when they equal `lanes`, the
effect stays prepared and is dispatched on a later tick, and the item records
nothing new. No other effect needs a lane: it runs on a worker that already
holds one, or on none (`seed` and `publish` use the parked checkout through the
worker that holds the lane; `create_pr`, `set_ready` and `set_draft` use none).

When lanes are counted per host — more than one host, or `hostLanes` set — each
host answers a read-only capacity report (its slot limit and free slots, free
disk above its floor, available memory or unknown, and the projects and
workspaces it can run for the home). The home reads the reports on its
scheduling cadence, and treats a stale report as a reachable host with unknown
capacity: it places nothing new there. Lanes are counted per host; an item
placed on a host competes only on that host, and a queued item takes a lane on
any eligible host. #356's priority rule holds within each host, so a started
item never waits behind a queued one on the host it is placed on.

A host's effective lanes are the smallest of its stored setting, its report's
free slots and its slot ceiling: a lane is one work item and an item can hold
two workers at once, so a host with four slots runs at most two lanes — the
`laneCeiling` the host settings report, and a one-host factory with `hostLanes`
set counts them the same way, reading its local host's report. A peer host is
registered under one grant for one project, which the host's own capacity
report names for the home, so an item of another project has no grant covering
it there.

At an item's first spawn the home places it on one eligible host (project
registered, grant covering it, workspace or native mode available, capacity
admitting a lane), choosing a host already holding the item's or a need's
checkout, then the most free lanes, then the host the operator listed first:
the order the home's adapter registered its peer hosts (the local host comes
first), and a host map with no recorded order is read local first and then by
name. It journals a `place` record with the host's instance identity, and
every later effect goes to that host. An item placed on no host waits for a
lane and says why: the queue entry's `waiting` is `host` and `lacks` names
what each host lacks — the project, the grant, the workspace, its capacity
report, its floors or a free lane; a stale or unknown report is `capacity`
beside whatever the home can still state statically (the project and workspace
the host's last answer named, and the grant where the home states it
statically). A peer host that has never answered is not reported as lacking
the grant: it was registered under the grant its owner issued, so its wait
names only `capacity` until its first answer says which of the home's
projects that grant is for, and only a peer host registered under no grant
lacks the grant beside it. An item placed on a host that no longer admits it
waits on its host the same way — `waiting` is
`host` and `lacks` names that host's lacks — while a placed host with no free
lane, and no other lack, leaves the item waiting for a `lane` there. This is
so only when lanes are counted per host: with one host and no `hostLanes`, no
capacity report is read, and a placed item there waits for its lane, never for
its host. An operator can `move` an item
between rounds, only when its latest round is published and no worker is
running: the target must admit the item (its project registered there, a grant
covering it, the approved workspace available, a capacity report naming it), so
a move to a host lacking any of them is refused, naming what it lacks, and a
target that lacks only a free lane is admitted and the item waits for a lane
there. The move records the new placement, asks the old host to release, and
the next spawn on the new host starts fresh from the published head. A list
read of the item names its placed host, with the host's instance identity and
when it was placed.

At one lane this differs from today in one way, on purpose: an item waiting
for CI, at ready or waiting on the person no longer stops the next item from
starting.

### 3.2 Order

Each tick the controller considers every item it owns, not one. An item with a
dispatched or uncertain effect is left alone; others are not held up by it.
Items are visited in this order:

1. items with a dispatched effect to reconcile, a stop, or a closure (today's
   first loops, unchanged);
2. items already started (they have at least one effect), by rank;
3. queued items not yet started whose edges allow a start (§3.4, §4.1), by
   rank.

When a lane frees, the first item in that order whose next effect needs a lane
gets it. An item visited in step 3 is started only if a lane is free when its
`spawn` is about to be dispatched.

Effects that run synchronously (`seed`, `publish`, `create_pr`, `set_ready`,
`set_draft`, `park`, `resume`, `spawn`, and plan 3's `stack` and `restack`)
still run inside the tick, one after
another; `implement` and `review` still run in their own goroutine. The
controller's poll delay is the smallest `ciPollSeconds` among items waiting for
CI or at ready.

### 3.3 An item waiting on the person parks its worker

When an item has a decision and a worker that is not parked, and the worker's
turn and work are observed idle, the controller journals a `park` effect for
that worker, with `resumeTo` set to the effect kind the item's next step would
have been had the decision been resolved without a replacement: the kind
`AdvanceFactory` derives for the item with its decision cleared. A worker whose
idleness cannot be observed is left live, and the item keeps its lane.

After an answer or a retry clears the decision, any step that needs a parked
worker's checkout or session is preceded by a `resume` of that worker. After
the `resume` completes, the next step is the last park's `resumeTo` when the
decision it parked for is the one that was cleared, and otherwise what
`AdvanceFactory` derives today. A park and its resume are recorded in history
as `parked_waiting` and `resumed_after_waiting`.

### 3.4 Not alongside

Two items joined by a not-alongside edge never hold lanes at the same time.
When the higher-ranked one holds a lane, the other's `spawn` or `resume` waits.
This is for contention that is not about code: a shared environment, a heavy
build. Plans that would touch the same files use a need instead, because two
items branched from the same base conflict at merge whether or not they ran at
the same time.

## 4. Needs and stacks

### 4.1 When a need is met

A need on item A is:

- **met** while A is `ready`, or A's delivery PR is merged;
- **paused** when A is `stopped`: a stop is a pause, not an end, so the
  dependent waits with "need X (title) is paused; resume it or drop the need",
  and goes on by itself when A resumes and becomes ready
  (see [factory-pause-close.md](factory-pause-close.md));
- **failed** when A is `closed` without a merged delivery PR, or `discarded`,
  or deleted;
- **waiting** otherwise, including while A is a draft or queued.

A queued item starts only when every need is met. An item whose need fails
gets a decision of kind `need_failed` naming the need; it is resolved by the
command `drop_need`, which removes the edge, or by `stop`.

### 4.2 The base

When an item with needs is about to start, its base is fixed:

- one unmerged need: that need's ready head, and the PR base is the need's
  branch;
- several unmerged needs: the controller makes a merge commit of their ready
  heads, in rank order, on a branch `marshal/factory/<item id>/base`, pushes it,
  and uses that commit; the PR base is that branch. If the merge conflicts and
  every conflicting need is settled (merged, stopped or closed), nothing is
  pushed and the item gets a `need_conflict` decision naming the two needs that
  conflict; it is resolved by `drop_need` or `stop`. While any conflicting
  need is still unmerged and owned by the factory (queued, implementing,
  reviewing, repairing or checking), the item waits in the queue with a
  waiting-on-needs reason instead, and stacking is tried again when a need's
  head moves or merges;
- needs all merged: the target branch's head, as today.

`stack` records the PR base branch, the kind (`need`, `integration` or
`target`), and for each need the head the base was made from. `BaseSHA` is the
base commit, as today, so a round's review base and the reviewer's diff are
B's own work.

The worker's checkout must contain the base commit: a spawn whose clone cannot
see the need's head fetches the need's branch first.

The delivery PR is created against `stack`'s base branch, not the target
branch.

### 4.3 Restacking

A stacked item is restacked when a need's head differs from the head its base
was made from, or a need merges, or the forge reports its PR conflicting with
its base. A restack is a new effect, `restack`, run on the implementer's
checkout at the item's next boundary: after its current effect completes and
before its next `publish`, or at once when it is waiting for CI or at ready.
Before a restack or a target merge replays commits over the checkout, the
factory removes untracked ignored files under its own scratch path `.gotmp/`
(`git clean -fdX -- .gotmp`); every other untracked file is left untouched.

- The new base is made as in §4.2 from the needs' current heads; merged needs
  contribute the target branch's head.
- The item's own commits (those after its old base) are rebased onto the new
  base.
- A branch that already merged its base — one of the item's own commits is a
  merge commit — is not rebased: a rebase would linearize the merge and
  replay the base branch's own commits. Like a branch off its base, it takes
  the new base by a merge: the implementer merges it and the prompt names the
  paths a merge would conflict in, or the merge is clean when there are none.
- A clean rebase is published with a lease on the old remote head, and the
  item returns to waiting for CI. When the rebased commits have the same patch
  ids as before (`git patch-id --stable`), the last review is carried to the new
  head, journalled with both heads, and satisfies the ready check; otherwise
  the item is reviewed again.
- A conflicted rebase is aborted and the item takes an implementer turn whose
  prompt names the conflicting paths and the new base; that turn's result is
  published and reviewed as a repair round. It does not consume a round of the
  item's allowance. The turn merges the new base into the item's branch, never
  rebases and never rewrites published history, so its head descends from the
  published one and a plain push publishes it. Should a head not descend from
  the published one anyway, the publish is sent with the same lease the restack
  uses, on exactly the head the item published, and a remote that moved is
  refused.
- A rebase that exits non-zero is aborted. When it left no unmerged path and
  the checkout is clean on the item's branch at the head read before the
  rebase, the restack did not run: the item takes the new base by a merge as
  above, with the paths `merge-tree` finds, not an uncertain effect. Only a
  checkout that moved or is dirty, or cannot be read, stays uncertain. The
  restack's error carries a bounded, masked tail of git's stderr so the
  decision says why it stopped. A restack on a peer host carries the same
  classification in its receipt: the branch's base and the `merge-tree` paths,
  or the failed rebase's bounded, masked stderr tail, so the origin settles
  the item as a merge rather than an uncertain effect.
- A ready item that is restacked first returns its PR to draft through the
  existing `set_draft`.

`Publish` gains the lease: it pushes with `--force-with-lease` naming the
expected remote head, only for a restack.

An item with no needs whose PR conflicts with its target branch is already
handled by PR 231: a repair round merges the target's head (never a rebase),
and that round's base moves to the merged commit while the PR-side checks
compare with the base the forge recorded (`factoryRoundPRBase`). A stacked
item restacks instead, and reads the same `FactoryPR.Mergeable`, which PR 231
adds; plan 3 reuses it rather than adding it again.

### 4.4 Ready

An item with needs can be marked ready only while every need is met. If a need
leaves ready, a ready dependent returns its PR to draft through `set_draft` and
waits; one still working keeps working.

Readiness still requires every approved required check and a completed review
of the round's head; a review that was skipped for a direct CI repair counts as
no review (see §4.7).

### 4.5 Merges

When a need merges, the controller retargets each dependent whose PR base is
that need's branch to the need's own base branch, through a new optional forge
capability, `SetFactoryPRBase`, then restacks it (§4.3). A forge without the
capability gives the dependent a `retarget_unavailable` decision. When an
integration branch's last need merges, the dependent is retargeted to the
target branch and the integration branch is deleted.

A merge command for an item whose PR base is not the target branch is refused
with a reason naming the needs to merge first. The Studio offers the needs'
merges first, in rank order, each as its own completion command, then the
item's once it has been retargeted.

### 4.6 The reviewer's context

`BuildFactoryPrompt` gains, for a review of an item with needs, a "Built on"
section: for each need, its title, its PR number and URL, and its last
implementation narration's `issue` and `approach`, each cut to 1,000 runes.
The reviewer is told to review only the diff from the review base.

### 4.7 Direct repair of clear CI failures

When a published candidate's required check fails with a clear, locally
reproducible Go test failure, the factory routes the failure straight to the
approved implementer instead of commissioning a review of a broken head. The
reviewer is then spawned on the repaired successor head in the ordinary way.
The CI evaluator and readiness rules are unchanged.

**Supported evidence.** At the implementer's post-publish park boundary, a
direct repair needs all of:

- The CI observation is complete for the recorded head; the open draft pull
  request is the item's own at that head and its expected base, and the round
  belongs to the current approval and has no attached review (a carried review
  included).
- Every approved required check row is present and terminal exactly once, for
  that head; the existing evaluator reports the CI state `failed`; and any
  optional row reported is for that head, terminal, and of conclusion
  `success`, `skipped` or `neutral` (an optional failure, a pending optional
  row and a generic commit status stay on the existing path).
- Each failed row is an exact approved check key with kind `check_run`, a
  positive app ID, a nonempty run ID, status `completed` and conclusion
  `failure`. Queued, error, cancelled and pending rows fall back.
- Each failed row's retained log tail carries a complete Go test failure block:
  a `--- FAIL: TestName` (or subtest) line followed by an unambiguous package
  `FAIL\t<package>\t<duration>` footer. Plain and GitHub timestamp-prefixed
  logs are accepted, including the GitHub Actions runner's terminal
  `##[error]Process completed with exit code N.` step annotation after a
  completed failure block (it is framing around an ordinary failing `go test`
  step; any other `##[error]` line or annotation before the block falls back).
  Build or setup failures, compiler output, panics, stack traces, timeouts,
  cancellation, runner errors, dependency or network failures, truncated
  blocks, quoted examples, generic `FAIL` lines and ambiguous package
  association all fall back.

The log is untrusted input: only bounded Go package and test identifiers are
extracted, and raw log prose never reaches the repair prompt. The original log
and check link stay available through the existing Checks display.

**One attempt per approval.** A direct repair is allowed once per approval
revision. The prepared implementation effect carrying the `directCiRepair`
payload counts as the attempt, while a dedicated repair resume (opened only
when the implementer is parked) reserves nothing, so restarts, worker
replacements, repeated polls and retries cannot mint another shortcut. The
evidence is bound to the source round, approval revision and head and is
revalidated when the resume continues and again at dispatch: a CI rerun that
changed the run IDs or parsed identifiers withdraws the prepared effect and
returns to the park boundary for a fresh routing decision; a stale approval
uses the existing revision flow; a moved head or pull request uses the existing
conflict or recovery flow. The repair prompt is sent only when the worker's
checkout stands at the source head and is clean; drift is an uncertain
completion reconciled by the existing recovery flow.

**Fallback.** Anything the classifier or the predicates cannot prove keeps the
existing failed-CI path: the reviewer is spawned on the head as before. The
shortcut adds no effect kind, no synthetic review verdict, no reviewer bypass
and no extra allowance.

**Prompt.** The direct repair prompt carries the failed check names, their safe
links where available (a malformed or forged link is omitted), and the parsed
package/test pairs, bounded to eight pairs and 2 KiB with any truncation
marked. Raw log tails are omitted for this route. Ordinary plan, spec, report
instructions and earlier review findings still apply where they already did,
and the implementer is asked to reproduce locally, repair within the approved
scope, run the relevant tests and use the existing `needs_input` outcome with
`not_reproducible` or `infrastructure_suspected` when the failure cannot be
reproduced or looks like infrastructure. Legacy repair rounds keep rendering
their existing round evidence.

**Reading the decision in the journal.** The effect that prepares the repair
carries the optional `directCiRepair` field with the source round, approval
revision, source head and the bounded failed checks (`key`, `runId`, `url`,
`pairs`, and `truncated` when the classifier cut pairs). Implementation
preparation appends one `direct_ci_repair` history entry naming the source
round, the failed check names and that the reviewer was skipped; a prepared
repair withdrawn at dispatch appends `direct_ci_repair_withdrawn`. The Checks
view still reports the real CI and review evidence.

## 5. Edges, ranks and programmes

### 5.1 Commands

New item command kinds, each with `expectedVersion` and a `requestId`:

- `rank`, with `queue.before` or `queue.after` naming a neighbour, or neither
  for the bottom. It is allowed for any item that is not closed.
- `set_edges`, with `queue.needs` and `queue.notAlongside`, replacing both
  lists. Needs may change only while the item has no effects. Not-alongside may
  change at any time.
- `drop_need`, with `queue.itemId`, resolving `need_failed` or `need_conflict`.

### 5.2 Rules

An edge names an item in the same repository, never the item itself; a need may
not create a cycle among needs. A dangling id is refused when the edge is made;
a need whose item is later deleted fails (§4.1). Every rule is checked when an
edge is made, by create, replace or `set_edges`, under the store's lock, so two
racing writes cannot make a cycle.

An approval sets the item's rank to the bottom of the queue when it has none.

### 5.3 Programmes

A programme is a set of drafts approved in one action from the Studio. There is
no programme record: the Studio sends one `approve` command per item, needs
first, each with the request id `<programme request id>:<item id>`, so a
repeated action replays rather than approving twice. A programme that stops
part way is shown as partly approved, and repeating it approves the rest. An
item approved before its needs waits for them like any other.

### 5.4 Submissions

A submission is a feature's plans, sent by an MCP client in one call
(`factory_submit_plans`, §7.2) under `createDraft`. It carries:

- `requestId`, and a `title` for the whole submission;
- `defaults`: configuration every plan starts from, with the fields
  `factory_create_draft`'s `config` takes;
- `plans`, from 1 to 32, in the order they should run. Each has a `key` (1 to
  64 characters of `a-z`, `0-9` and `-`, unique in the submission), a `title`, a
  `plan`, a `spec`, an optional `config` laid over `defaults` field by field,
  `needs` and `notAlongside` (each entry either `key:<key>` naming a plan of
  this submission or an item id), and an optional `backlogEntryId`;
- an optional `approve`, with an `authority` of `user_directed` or `standing`.

**Checked as a whole.** Every plan is normalised and checked as a create would
be, and every edge by §5.2, under the store's lock with the existing items and
the submission's own plans visible. A need on a key must name a plan earlier in
the list, so the list is always an order in which needs come first, and the
submission cannot make a cycle. A `notAlongside` key may name any plan in the
submission. One refusal refuses the submission, naming the plan's key and the
reason, and nothing is written.

**Written in order.** The drafts are created in list order, with request ids
`<requestId>:<key>`, edges on keys resolved to the new items' ids. The
submission id is derived from the client, the project and `requestId`. A crash
part way leaves the first drafts written; a repeat with the same `requestId`
and the same content replays those and writes the rest. A repeat with
different content is a conflict, as for any request id.

**Approval, when asked.** `approve` is refused before anything is written unless
the client's grant holds `approveAndQueue` with that authority, by the same
rules as `factory_approve_and_queue`. When it holds, each draft is approved in
list order after all are written, with request id `<requestId>:<key>:approve`,
journalled under that authority. Approval stops at the first refusal; the
drafts before it stay approved and the rest stay drafts, and a repeat approves
the rest. Approving in list order gives the items ranks in that order (§5.2).

**The answer** lists every plan: its key, item id, version, and state
(`draft` or `approved`), with the refusal for the first plan whose approval was
refused, and the submission id.

Without `approve`, the person approves the submission in the Studio (§8), which
is §5.3's programme action over the submission's drafts in its order.

## 6. Backlog

### 6.1 Entries

`BacklogEntry` has an id, project root, title (required, at most 200 runes),
notes (markdown, at most 64 KiB), tags (at most 16, each at most 40 runes),
links, rank, state, source, a started record, a note, version and timestamps.

- A link has a kind (`issue`, `pr`, `item`, `finding`, `entry`, `url`), a
  reference and an optional title. A finding's reference is its item id, round
  number and finding index.
- The state is `open`, `started`, `done` or `dropped`.
- The source is the person, an MCP client by its id, or the bridge (`factory`)
  for an entry it filed from a review (§6.4).
- The started record holds the working draft id or factory item id the entry
  became.

### 6.2 Store

A `BacklogStore` journal at `<state>/factory/backlog/v1/journal.jsonl`,
following `WorkingDraftStore`: checksummed records, request-id replay,
`expectedVersion` on every write, one owner lock. Deleting writes a tombstone;
a list leaves tombstones out.

### 6.3 Life of an entry

- **Start** (Studio): creates a working draft whose plan is the entry's notes
  and title is its title, and marks the entry started with the draft's id.
- **Start** (MCP): `factory_create_draft` with `backlogEntryId` marks the entry
  started with the item's id, in the same request.
- A working draft converted to an item moves the started record to the item.
- When the item's completion status becomes `complete`, the entry becomes `done`.
  When the item is closed without completion, or its draft is deleted, the entry
  returns to `open` with a note saying which and when.
- **Drop** sets `dropped`; **reopen** sets `open`. Only open entries can be
  started.

### 6.4 From a review

The item page offers "Add to backlog" on a review finding. It creates an entry
whose title is the finding's title, whose notes are its body and path, and
which links the finding and its item.

The bridge also files what it will not act on, without being asked: every nit
a recorded review carries, and every blocking or should-fix finding a person
accepted at readiness. The backlog reconciler files them after each item
change and once at start-up, one entry per finding, tagged `review` and `nit`
or `accepted`, linked to the finding and its item, with the bridge as the
source. A finding already linked by an entry, or whose title one filed from
the same item carries, is not filed again, and nothing is retracted when a
later repair fixes it. `docs/factory-backlog/design.md` holds the design.

## 7. Interfaces

### 7.1 HTTP

- `GET /api/factory/host-settings`, `PUT /api/factory/host-settings`.
- `GET /api/factory/queue`: the lanes, the lanes held, and for each item the
  controller owns its rank, whether it holds a lane, and why it is waiting:
  `lane`, `need` (with the need ids), `not_alongside` (with the item id),
  `provider`, `ci`, `person`, or none. `provider` is an item held back for a
  model provider the factory paused after a usage, rate or quota limit; it
  names the provider and when the pause lifts (`provider`, `until`), and it
  lifts by itself. `person` is a decision the item holds, or a request — a
  subagent's model-cost consent, an approval, a question — its worker agent is
  parked on in the fleet; the latter carries `ask`: the agent, the request
  and what it asks, answered where any agent's request is answered.
  `not_alongside` covers a started item too: one
  whose last effect completed and whose derived spawn or resume a partner's
  lane refused names every partner holding a lane, from the scheduler's
  memory of that refusal (kept like a lane want, never journalled), until the
  partner gives the lane back.
- `POST /api/factory/items/{id}/commands` accepts §5.1's kinds.
- `GET /api/factory/backlog?project=<root>`, `POST /api/factory/backlog`,
  `GET|PUT|DELETE /api/factory/backlog/{id}`,
  `POST /api/factory/backlog/{id}/start`.

Every new wire type is in `web/bridge/contract` and the Dart module is
regenerated.

### 7.2 MCP

- `factory_create_draft` and `factory_update_draft` accept `needs`,
  `notAlongside` and `backlogEntryId`, under `createDraft` and `editDraft`.
- `factory_submit_plans`, under `createDraft`, and `approveAndQueue` when it
  asks to approve (§5.4).
- `factory_queue`, under `read`: §7.1's queue, for the project's items only,
  with each item's submission.
- `factory_rank` and `factory_set_edges`, under `editDraft`, send §5.1's `rank`
  and `set_edges` for an item in the client's project, with `expectedVersion`
  and `requestId`.
- `factory_get` and `factory_list` show an item's rank, edges, need states and
  submission.
- New tools `factory_backlog_list`, `factory_backlog_add` and
  `factory_backlog_update`, under a new optional grant capability, `backlog`,
  absent meaning none. `factory_backlog_update` may edit, drop and reopen; it
  cannot delete.
- Approving one item remains `factory_approve_and_queue`, under
  `approveAndQueue`.

## 8. Studio

- **Settings › Factory**: lanes, with the slot limit beside it.
- **Factory Floor › Queue**: the lanes and the item in each; the ranked waiting
  list, draggable, each row saying why it waits; edges drawn on the DAG canvas
  between orders.
- **Approve together**: select drafts, set needs and not-alongside, approve in
  one action (§5.3). A submission's drafts are shown together under its title,
  in its order, with **Approve all**.
- **Work item**: what it needs and what needs it, its stack's state, and the
  merge order (§4.5).
- **Project › Backlog**: list, drag to rank, quick add, start, drop, reopen,
  and the entry each item came from.

Every new screen handles loading, empty, stale, error and unavailable, and is
registered in `app/test/support/screens.dart`.

## 9. Compatibility

An item without the new fields behaves as today apart from §3.1's one
difference. Journals written before this slice replay byte for byte. A daemon
whose host settings file is missing runs one lane. A client that never sends
the new commands never sees an edge.

## 10. Verification

Use fake clocks, isolated stores, scripted workers and disposable Git
repositories. Test, at least:

- one lane; then three lanes with five items, edges and ranks;
- parking a waiting item and resuming into the right step, including plan 22's
  case (an implementer whose report was refused, retried into `publish`);
- not-alongside from both sides;
- a need met, waiting and failed;
- one need, several needs, and a conflicting pair;
- a restack after a need's repair, clean and conflicted;
- a need merged by merge commit and by squash;
- retargeting, and a forge without it;
- refusing an early merge;
- the reviewer's "Built on" section;
- cycle and cross-repository refusals;
- a programme interrupted and repeated;
- a submission: refused whole for one bad plan, a key need naming a later
  plan, written and replayed after a crash part way, approved by an agent with
  the capability, refused up front without it, and stopped part way through
  approval then repeated;
- `factory_rank`, `factory_set_edges` and `factory_queue` over MCP, each with
  and without its capability;
- the backlog's whole life, including the MCP capability and a draft deleted;
- restart at every new durable boundary;
- legacy journal replay.

Prove the scheduler change by mutation: put back the global early return and
watch a two-lane test fail.
