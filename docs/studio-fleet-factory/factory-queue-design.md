# Factory queue and backlog

Date: 2026-12-04
Status: design, for review, with its [specification](factory-queue-spec.md)
and six plans (`plans/2026-12-04-factory-queue-*`).

## Intent

Two things the factory cannot do today:

- **Queue several plans with their order.** Say which plan needs which, and let
  the rest run side by side. Plans 22–29 are a typical load: their README table
  already says "depends on 22, 24" and "parallel-safe with FF-3", but the
  factory reads none of it and runs one item at a time.
- **Keep a backlog.** A ranked list of work that is not yet a plan: a follow-up
  a review raised, an idea, an issue worth doing later. Today the smallest thing
  the factory stores is a working draft, which is already a handoff being
  reviewed.

A backlog entry becomes a working draft, a working draft becomes a queued item,
and the queue decides when each item starts. The person still approves every
item, and still clicks merge.

## What exists

All read from `main` at `47c62b8a`. Nothing was run.

1. **One item runs at a time per host.** `cmd/webbridge` builds one
   `FactoryController`. Each tick, a step in flight on any item stops the tick
   (`factory_controller.go`, before `factoryPick`), and `factoryPick` advances
   only the oldest active item. A queued item starts only when no other item is
   active. Every project on the host shares that one lane, however many agent
   slots the daemon has.
2. **Queue order is approval time.** `factoryPick` sorts by `ApprovedAt`, and
   the recovery spec keeps `ApprovedAt` fixed for that reason (D8). Nothing
   reorders the queue, and nothing says "after X".
3. **An item starts from the target branch.** A queued item records its base
   commit when it first advances (`AdvanceFactory`), not when it is approved, and
   the reviewer is handed that base explicitly (`Review base SHA`). The delivery
   PR always targets the configured target branch (`create_pr`).
4. **"Ready" is already a well-defined state.** An item is `ready` when its
   last round's review found nothing, its CI passed on the reviewed head, and
   its PR was marked ready (`set_ready`). It drops back to `checking`, by a
   `set_draft` effect, when its head, CI or PR changes.
5. **A parked worker holds no agent slot.** `ParkFactoryWorker` confirms the
   turn is idle, ends the session's work, stops the runtime and releases the
   slot; the saved session survives, and a parked implementer is resumed
   (`resume`) before it works again. The implementer parks after each publish,
   and the reviewer is spawned on the head it pushed at once — while that
   head's checks are still running — and parks after its review. A repair round
   starts only once both the review and the checks have reported, and carries
   both. So an item has at most one live worker: the implementer's during its
   turn, then the reviewer's beside the checks, and none once it is ready. The
   one idle state that keeps a slot is waiting on the person: a question, or a
   failed worker.
6. **Merging is the person's, and batches are ordered.** The completion surface
   merges one PR or an ordered batch, rechecking each PR's head and base before
   each merge, and stops at the first surprise.
7. **The Studio can already draw a stack.** The Factory Floor's `DagCanvas`
   draws layered nodes and conduits, and chains PRs whose base branch is another
   PR's head branch.
8. **The forge cannot move a PR's base.** `forge_github_factory.go` creates PRs
   and marks them ready or draft; it has no call to retarget one.

## Words

- **Backlog entry**: one piece of work not yet planned. It belongs to a project.
- **Queue**: a host's approved items that have not finished, in rank order.
- **Lane**: room for one live factory worker. A host has N lanes.
- **Needs**: an edge from B to A. B starts once A is ready, built on A's work.
- **Not alongside**: an edge between A and B. They never have live workers at
  the same time. It is for contention that is not about code; plans that touch
  the same files use a need.
- **Stack**: B built on A's ready head, with B's PR based on A's branch.
- **Programme**: several drafts approved together, with their edges.

## Decisions

### The backlog

1. **The backlog lives in the bridge's store, per project**, beside working
   drafts and items. Nothing is written into the repository. The Studio, MCP
   clients and, later, the TUI read and write it through the bridge's API.
2. **An entry is small.** A title, notes (markdown), tags, links and a rank. A
   link points at an issue, a PR, a work item, a review finding, another entry
   or a URL. It records who added it: the person, or an MCP client by its id.
3. **An entry has four states**: open, started, done and dropped. Dropping is
   how an entry leaves the list; deleting is a separate action for the person.
4. **Starting an entry makes a working draft** (plan 22) whose plan begins as
   the entry's notes. The entry becomes started and links to the draft, then to
   the item the draft becomes. When that item completes, the entry is done. When
   the item is closed without completing, the entry is open again, with a note
   saying why.
5. **Agents may add and edit entries under a new grant capability.** An MCP
   client with the `backlog` capability may add, edit, drop and reopen entries,
   but not delete them. One that may already create drafts may start an entry by
   creating a draft that names it. A reviewer's `nit` or `should-fix` finding can
   be sent to the backlog from the item page in one action, and the bridge files
   the nits and the findings a person accepted itself
   (`docs/factory-backlog/design.md`).
6. **The backlog is ranked by hand**, by dragging, per project. A new entry
   goes to the bottom.

### The queue

7. **Rank replaces approval time as the start order.** Each host's queue is
   ranked by hand; a newly approved item goes to the bottom. `ApprovedAt` stays
   what it is, the plan's approval time, so the recovery spec's D8 still holds:
   a route-only retry does not reorder anything.
8. **Items run side by side by default.** Two items with no edge between them
   may have live workers at the same time, in the same project or not. Plans
   that would touch the same files get a need, so one is built on the other: a
   not-alongside edge cannot prevent that conflict, because both items would
   still branch from the same base. Not-alongside is for a shared environment or
   a heavy build. A conflict that slips through shows up as the forge reporting
   the PR conflicting, and is handled as decision 16 handles a moved base.
9. **A lane is one live factory worker, and a host has N of them.** N is a host
   setting under Settings › Factory, default 1, which keeps today's behaviour.
   An item takes a lane only while it has a live worker: implementing,
   repairing, reviewing. Waiting for CI, sitting at ready, or waiting on the
   person holds none (decision 10). At one lane this differs from today in one
   way, on purpose: an item waiting for CI, at ready or on the person no longer
   stops the next from starting. The lane setting is the factory's share of
   the daemon's agent slots, and never more than the daemon's
   `--max-concurrent`; on strix, with 8 slots, 4 lanes leaves 4 for interactive
   agents.
10. **An item that waits on the person parks its worker.** When an item stops
    for a question or a failed worker, the factory parks its idle worker, which
    saves the session and frees the slot, and gives the lane back. An answer or
    a retry resumes the worker first, through the existing `resume`, before the
    step it unblocks.
11. **Work already started outranks work not yet started.** When a lane frees,
    an item that needs one to continue (a CI repair, a review, an answered
    question) gets it before any queued item starts, in rank order among
    themselves. Then the highest-ranked queued item whose edges allow it
    starts.
12. **Each item is scheduled on its own.** The controller's single flight
    becomes per item: a step in flight or uncertain on one item holds that item,
    and its dependents' starts, but not unrelated items. Mutations are already
    serialised per item (completion spec); the scheduler and recovery stop
    assuming one active item. This is the largest change and the riskiest.

### Needs: building on a ready item

13. **B may start once A is ready.** Ready means the state "What exists" 4
    describes: reviewed clean, CI green on the reviewed head, PR marked ready,
    and waiting only for the person's merge. B does not wait for the merge.
14. **B is stacked on A.** B's base commit is A's ready head, and B's PR is
    based on A's branch, so the PR shows only B's work and cannot be merged into
    the target branch ahead of A. B's reviewer reviews B's own diff, because the
    factory already hands it the base, and its prompt gains a short "built on"
    section for each need: the title, the PR, and the issue and approach from
    that item's narration. B's CI runs on B's head, which contains A, so the two
    are tested together.
15. **When B needs several items**, the factory merges their ready heads into a
    base branch of B's own (`marshal/factory/<B>/base`) and stacks B on that. If
    the heads conflict and every conflicting need is settled, B does not start:
    it gets a decision naming the conflicting needs. While any conflicting need
    is still unmerged and owned by the factory, B waits in the queue instead,
    and stacking is tried again when a need's head moves or merges.
16. **When A moves, B is restacked.** A's head can change after B started: a
    repair round, a revision, a push. B finishes its current step, then its
    own commits are rebased onto A's new head before its next publish, and
    pushed with a lease on B's old head. A clean rebase needs only CI again. A
    conflicted one becomes an implementer turn on B, and then a review. Before
    a restack or a target merge, untracked ignored files under `.gotmp/` are
    removed; no other untracked file is touched.
17. **B can be ready only while its needs are.** If A drops out of ready, B
    keeps working, but cannot be marked ready until A is ready again or merged.
18. **When A merges, B is moved onto the target branch.** The factory retargets
    B's PR to A's base branch (a new forge call). If A was merged by squash or
    rebase, B is also restacked onto the target branch. B's own base branch,
    from decision 15, is deleted once its last need merges.
19. **When A is closed without merging, or discarded**, B gets a decision:
    drop the need and restack onto the target branch, or stop B. A B that has
    not started waits on the same decision. A **paused** A is not that: a stop
    is a pause, so B waits on the paused need (see
    [factory-pause-close.md](factory-pause-close.md)).
20. **B cannot be merged ahead of its needs.** Its PR is based on A's branch,
    so merging it would land in A's branch, not the target. The factory refuses
    that merge and says which needs come first. The Studio offers A's merge,
    then B's once B has been moved onto the target branch. The person can still
    merge A alone.

### Edges and programmes

21. **Edges stay within one repository.** A need across repositories cannot be
    stacked; it is a later question.
22. **Edges are checked when they are made.** A cycle is refused. A queued item
    that has not started may gain or lose either edge. A started item may gain a
    not-alongside edge but not a need, because that would change its base under
    it.
23. **A programme is approved in one action.** In the Studio, the person picks
    several drafts, draws their edges on the Floor's DAG canvas, and approves
    them together. There is no programme record: the Studio sends one approval
    per item, needs first, with request ids derived from the action's, so
    repeating an interrupted action approves the rest and nothing twice. An item
    approved before its needs simply waits for them.
24. **An agent submits a feature's plans in one call.** Once a feature's plans
    are written, the person tells their agent to submit them, and it queues
    them all with their order and needs over MCP (decisions 26–29). Approving
    follows the agent's grant: with `approveAndQueue` it may approve the set as
    part of the call; without it, the person approves the set with one action.

### Surfaces

25. **The Studio gains a Backlog view per project** (list, drag to rank, quick
    add, start, drop) and a **Queue view on the Factory Floor**: the lanes and
    the workers in them, the ranked waiting list, and the edges on the DAG
    canvas. An item page shows what it needs, what needs it, and where its stack
    stands: based on A, restacking, waiting for A.

### Submissions over MCP

26. **A submission is one atomic call.** `factory_submit_plans`, under
    `createDraft`, carries every plan of a feature: a title, a plan, a spec and
    configuration for each, a key local to the request, and needs and
    not-alongside edges naming earlier keys in the same submission or items
    that already exist. The list's order is the order the plans should run, so
    a need must name a plan earlier in the list. The whole submission is
    checked before anything is written, and nothing is written if any plan is
    refused. A repeat with the same request id replays it, and finishes one a
    crash interrupted.
27. **A submission lives on its drafts, not in a record of its own.** Each
    draft carries the submission's id and title and its place in the list. The
    Studio groups a submission's drafts and offers **Approve all**, which is
    decision 23's action over that set in the submission's order. Ranks follow
    the order the drafts are approved in, so approving all keeps the
    submission's order at the bottom of the queue.
28. **Approval is chosen per submission.** The call may ask to approve the
    plans as well. That needs `approveAndQueue` and an approval authority,
    under the rules `factory_approve_and_queue` follows, and every approval is
    journalled under that authority. A call that asks for approval without the
    capability is refused before anything is written, so asking never leaves
    drafts behind by surprise. Without the request, the drafts wait for the
    person's Approve all.
29. **An agent can read the queue and change its order.** `factory_queue`
    (under `read`) reports the lanes and, for each item, its rank, its
    submission and why it waits. `factory_rank` and `factory_set_edges` (under
    `editDraft`) send the `rank` and `set_edges` commands, with the same rules
    as the Studio's.

## Non-goals

- Needs across repositories (decision 21).
- Ordering inside the backlog beyond rank. Entries have no edges; edges begin
  at drafts.
- Merging automatically. The person still clicks merge.
- Limiting CI. Lanes bound agent slots; items waiting for CI are not counted,
  and the forge's runners are the forge's concern.
- TUI surfaces. The fleet screen may follow once the Studio's are settled.
- Reading a plans README table directly. An agent reads it and submits the
  plans (decision 26).

## Settled questions

Raised in the first draft and answered by the user on 2026-12-04:

1. **Do parked workers hold agent slots?** No; read from the code ("What
   exists" 5). This turned lanes into live workers (decision 9).
2. **Does an item waiting on the person give back its lane?** Yes, and it parks
   its worker so the slot is freed too (decision 10).
3. **Should B's reviewer see A's plan or narration?** A's title, PR, and the
   narration's issue and approach; not the whole plan (decision 14).
4. **How are lanes set?** Per host, default 1 (decision 9).
5. **Who approves an agent's submission?** Chosen per submission: the agent
   when its grant allows and it is asked to, otherwise the person with one
   action (decision 28).

## Plans, roughly

1. Per-item scheduling and lanes, parking a waiting item, the order of resumed
   and new work (decisions 9–12). Behaviour with one lane is unchanged; the
   tests prove that first.
2. Rank, edges and programme approval in the store, the commands and MCP
   (decisions 7–8, 21–24).
3. Stacking: base from needs, the PR's base branch, the reviewer's "built on"
   section, restacking, retargeting, several needs (decisions 13–20).
4. The backlog: store, API, MCP capability, promotion to a draft (decisions
   1–6).
5. The Studio: queue view, edges on the canvas, backlog view, item page,
   Approve all for a submission (decisions 25, 27).
6. Submissions over MCP: one call for a feature's plans, approval chosen per
   submission, reading the queue, ranking and edges (decisions 26–29).

Plans 1 and 4 are independent. Plan 3 needs 1 and 2. Plan 6 needs 1 and 2.
Plan 5 needs 2, 4 and 6, and 3 for the stack display.
