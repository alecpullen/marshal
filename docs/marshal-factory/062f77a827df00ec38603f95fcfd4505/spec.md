# Marshal as the factory's manager

Status: design, 2026-12-12; open questions settled the same day.
Authored against `main` at `64aeb565`.

**Builds on:**
- [Conversations in Marshal Studio](agent-first-studio.md): Marshal's own
  destination and the coordinator.
- [Marshal agent access to Studio and Factory](../studio-fleet-factory/marshal-agent-studio-integration-design.md):
  built-in factory access, per-session permissions and user-direction
  receipts.
- The factory legibility design (draft PR #250).
- The Floor as an attention list (draft PR #298).
- The factory authoring specs (draft PR #306).

## Why

On 2026-12-12 one person ran the factory for a day:

- Four items had sat stopped overnight. Finding out why meant reading journals
  over SSH, and the fixes were split between Studio clicks and a code change.
- Later, submitting five plans over MCP failed twice, then was repaired by
  hand.
- Through the day the questions were conversational:
  - "what is stuck, and why?"
  - "retry that one";
  - "submit these so 3–5 wait for legibility 3 and 5";
  - "what models are those?"

The Studio already has a conversation for this. Marshal's destination is a
host-local coordinator that can read what needs the person and hand work to
projects (agent-first Studio). But it cannot manage the factory:

- **Its attention read leaves factory decisions out.** It reads agent asks,
  spawn approvals, CI-fix asks and reviews ready for a person
  (`coordinatorEvidence`, `marshal_studio_tools.go`). An item stopped on a
  reviewer's question is not among them.
- **Its factory tools are the MCP authoring set:** list, get, create, submit,
  update, approve, accept, answer, revisions, backlog, queue, rank and edges.
  - It cannot read why an item stopped (the served statuses), the factory's
    health, an item's activity or its worker's transcript.
  - It cannot retry, stop, drop a need, recover, reconcile, adopt a head, link
    a pull request or discard.
- **The integration design limited it to the MCP surface that existed then.**
  It added no merge and no operation absent from that surface, and said that
  each further action needs its own explicit capability.

This design gives Marshal those capabilities, so that one conversation can
manage the factory: see, explain, act and author, with the person's authority
kept where it is now.

## Principles

- **One contract.**
  - Marshal manages the factory through the same operations the Studio uses,
    served by the same bridge code.
  - Nothing is reimplemented for the conversation, and there is no
    Marshal-only factory API.
  - The MCP surface is that contract for agents.
- **The bridge decides, Marshal words it** (legibility principle 2).
  - Marshal explains an item from served facts: its status, its stop card,
    who it waits on, its activity and its timeline.
  - It does not infer them from journal history or timestamps. Where a fact is
    not served, the fix is to serve it, not to let the model guess.
- **The person stays the authority.**
  - Every change Marshal makes is one the person directed, bound to that exact
    operation by a receipt the bridge minted.
  - Standing authority stays an explicit, per-capability, revocable choice,
    off by default, as in the integration design.
  - Marshal can never widen its own permissions.
- **The conversation complements the Floor; it does not replace it.**
  - Every item Marshal mentions is a link that opens it on the Floor.
  - The Floor and the conversation read the same facts, so they cannot
    disagree.
- **Local models are first-class.**
  - The tools a manager needs must fit a local model's context.
  - Their count and their descriptions are a design constraint, measured, not
    an afterthought.

## The conversations it must handle

These are taken from 2026-12-12, and they are the design's acceptance
scenarios.

| # | The person says | Marshal does |
|---|---|---|
| 1 | "How's the factory?" | Gives the health line (scheduler, lanes busy, lost now, lost in 12 h) and the counts by who each item waits on. Names the oldest wait. |
| 2 | "What needs me?" | Lists items waiting on the person, oldest first, with their existing asks, each linked to the item on the Floor. Says which hosts it could not read. |
| 3 | "Why is the restack one stuck?" | Gives the item's stop card in words: its cause, what it continues into, its last activity sentences, and the tail of its worker's transcript if asked. It does not speculate past what is served. |
| 4 | "Retry it with two more rounds." | Confirms the exact action, then retries. Reports the new state when the next status arrives. |
| 5 | "Tell the reviewer the design doc is in the spec." | Answers the item's question (`factory_answer_question`), after confirmation. |
| 6 | "Submit the floor-attention plans; 3–5 wait for legibility 3 and 5." | Commits the plans to a branch, then dry-runs one submission that takes each plan and spec by reference. It shows the dry run (plans, needs as titles, models, sources) as one confirmation, then submits. |
| 7 | "Approve 1 and 2." | One confirmation naming both, then two approvals. |
| 8 | "Throw those drafts away." | One confirmation that lists the drafts and any drafts depending on them, then one discard request. |
| 9 | "Merge it when checks pass." | See D6. |
| 10 | "What happened while I was away?" | Gives the changes since the conversation last looked: items started, stopped, waiting on the person, merged. Each is linked. |

## Decisions

### D1. Marshal's destination is the manager

There is no new surface:

- The factory manager is Marshal's existing conversation, with factory
  capabilities added.
- Any Marshal conversation on a host can manage that host's factory, within
  the permissions its session holds (integration design, *Permissions and
  identity*).
- A project agent's conversation gets the same read tools for its own project,
  as the integration design already gives it read.

**Marshal's place shows factory attention.**

- The attention read gains a kind, `decision`, for every item that waits on
  the person (floor-attention D2's `waitingOn: person`).
- Each such entry links to `/floor?item=<id>` (floor-attention D10).
- "What needs my attention?" then covers the factory too. The rule that
  "nothing needs you" is said only when every source was read fresh applies
  unchanged.

### D2. Parity with the Studio is a rule, and a test holds it

Every factory command kind the controller accepts is one of three things:

1. served by an MCP tool;
2. reached through `factory_act` (D4);
3. listed as Studio-only, with a written reason.

**A table in the bridge is the record.** It maps each command kind to its tool,
or to its reason. A test fails when:

- the controller's switch (`factoryApplyCommandFrom`) accepts a kind the table
  does not name;
- the table names a tool that does not exist.

**Why a test.** The MCP surface fell behind the Studio because nothing noticed.
The repo's boundary tests (`TestWebIsStdlibOnly`,
`TestTUIStaysOnTheClientSeam`) show that a rule held by a test stays held.

The same applies to reads. Each factory read route the Studio uses has a tool
or a listed reason.

### D3. Reads that let Marshal explain

New read tools. Each one needs the existing `read` capability:

| Tool | Answers | Served from |
|---|---|---|
| `factory_status` | One item's or every item's status: the cause, what it continues into, retry rounds, worker, checkout, who it waits on and since when, and the actions it admits now (D4). | `GET /api/factory/statuses` (legibility D1) and floor-attention D2. |
| `factory_health` | The scheduler, the forge pause, unreadable items, lanes, lost now and lost in 12 h. | `GET /api/factory/health` (legibility D8) and floor-attention D9. |
| `factory_activity` | An item's newest history entries, newest first: each event's kind, time and message, with the effect or decision it names (kind, role, status). Five by default, and more on request. Marshal words them, as the Studio's `activitySentence` does (legibility D7). | The item's journalled history. |
| `factory_transcript` | The tail of an item's worker transcript: the last N turns, bounded in bytes. | `factory_worker_transcript.go`. |
| `factory_timeline` | An item's spans and totals over a range. | Floor-attention D7's route. |
| `factory_changes` | What changed since a cursor the conversation holds (D9). | New. |

- **Compact by default.** Each answer is short. A `detail` option adds the
  long fields (full history, full transcript tail), so a conversation spends
  context only when it asks to.
- **Statuses replace `factory_get` as the way to explain an item.**
  `factory_get` stays for the plan, the spec and the configuration.
- **Activity is served as facts, not sentences.** Legibility 3 words history
  in the app (`activitySentence`), following the rule that the bridge decides
  and the Studio words it. Marshal is a second client doing the wording, so it
  reads the same structured entries rather than a second copy of the
  sentences.

### D4. Actions are what the item admits, through one tool

The run controls are the actions a stop card offers: retry (with or without
rounds), stop, drop a need, recover, reconcile, adopt a head, link a pull
request, refresh evidence, and discard (authoring spec 1).

**The bridge decides which actions are admitted.**

- Today the Studio decides which stop-card actions to show, from the served
  cause.
- This design moves that rule into the bridge: each item's status gains
  `actions`, the list of command kinds the item admits now. It is computed by
  the same rules the controller refuses by, so an offered action is never
  refused for its state.
- The Studio's stop cards read `actions` too, so the two cannot offer
  different things.

**One tool runs them:**

- `factory_act` takes an item, its version, one action from that list, and the
  action's arguments: rounds for a retry, the need for a drop, the head for an
  adopt, the pull request for a link, a reason where the command takes one.
- One tool instead of nine keeps the tool list short (principle 5).
- The bridge, not the tool's schema, says which actions apply. An action not
  in the item's current `actions` is refused, with the reason from the status.

**Capabilities and authority.**

- `factory_act` needs a new capability, `operate`. It has the same two
  authorities as approval: `user_directed`, or `standing`, which is off by
  default.
- Approval, acceptance, answers and merging keep their own tools and
  capabilities. They are the consequential decisions, and each deserves its
  own description and grant.

### D5. Confirming in the conversation

- Every mutation that Marshal makes on the person's direction uses the
  existing user-direction receipt: a receipt the bridge minted for exactly
  that operation, consumed by the attempt that presents it
  (`WithAuthorizedMarshalUserDirection`).
- In the conversation, the confirmation is the thread's existing ask card,
  placed beside the request (agent-first Studio: permission choices beside
  the ask). It names the operation in the bridge's words, for example "Retry
  *Floor attention 3* with 2 more rounds", and its target is a link.
- **A batch is confirmed once,** because the batch is one call. When the
  person directs several operations together ("approve 1 and 2", "throw those
  drafts away"), Marshal makes one call that names every item: `factory_act`,
  `factory_approve_and_queue` and `factory_discard` each take a list. That call
  raises one challenge, the person confirms once, and the receipt covers
  exactly that call. A receipt still covers exactly one operation; the
  operation is the whole list.
- **The ask says what it does.** Today the session's approval ask shows the
  tool's name and its arguments as `key=value;` text (`internal/app/runtime.go`,
  `requestMarshalUserDirectionApproval`). The bridge's challenge gains a
  `summary`, which the bridge words from the item titles and the action, and
  the ask shows that instead.
- Under standing authority for a capability, the operation runs without an
  ask and is recorded as standing in the item's history, as today.

### D6. Merge and complete: on the person's direction, or an explicit standing grant

Today `merge_pr`, `merge_and_complete`, `complete` and `reopen` are
Studio-only. The code says that declaring the business outcome is not part of
a client's authority over a run. This design allows them to Marshal through a
new capability, `merge`, under either authority. Being explicitly authorised
is something the bridge checks, never something Marshal judges.

**Under `user_directed`:** a merge or a completion runs only with a receipt the
person confirmed for that exact item and head (D5).

**Under `standing`:**

- **It is a grant of its own.** Standing authority for `merge` is a separate,
  explicit choice the person makes in the project's (or the session's)
  permissions. It is off by default and revocable.
- **Nothing implies it:** not standing approval, not standing `operate`, not
  the project's trust, not Autonomous mode, not a worker's role, and not
  anything said in a conversation.
- **The grant records who enabled it and when.** The Studio shows it beside
  the other grants, in the integration design's permissions surface.
- **Marshal acts on it only when the bridge reports it.**
  - Marshal reads its effective authority for the item's project (the
    capabilities `factory_projects` reports, plus the authority).
  - It does not infer authority from the conversation, from an earlier
    instruction, or from another item.
  - The bridge re-checks the grant on the call itself, under the policy lock,
    as it does for approval today. A grant revoked a moment earlier refuses the
    merge.
- **The factory's own gates are unchanged.** A standing merge is refused,
  exactly as the Studio's button is, when required checks, review or readiness
  do not hold. Standing authority removes the person's confirmation, not the
  factory's rules.
- **"Merge it when checks pass".**
  - Under standing, Marshal watches and merges once the item is ready.
  - Under `user_directed` only, it asks for the confirmation once the item is
    ready, and does not merge unattended.
- **It is recorded as standing.** The merge's history entry says it ran on
  standing authority and names the grant, so it can be told apart from a
  confirmed one afterwards.

**Why.** The person asked for standing merges, on the condition that the agent
is sure it was explicitly authorised. A separate grant that nothing else
implies, read from the bridge and re-checked on the call, is what makes that
true. Marshal's own belief never enters into it.

### D7. Authoring without carrying the text

When Marshal authors factory work, the plan and spec never pass through the
conversation as tool arguments:

1. Marshal writes the plans as files and commits them to a branch, as an agent
   with the repository does today.
2. It dry-runs one submission that takes each plan and spec by reference
   (authoring specs 2 and 4).
3. It shows the dry run to the person as one confirmation: plans by title,
   needs by title, models, sources with their commits, and any refusals with
   their fields.
4. On confirmation it submits with `expectedPlans` set.

This answers the 2026-12-12 failure directly. A 140 KB call cut down to
placeholders cannot happen when the call carries references, and the dry run
shows the person what will be written before it is.

Plans can be added to an existing programme by `submissionId` (authoring
spec 4 D5), so a missed plan joins its submission rather than starting a
second one.

### D8. A tool list that fits

- **`tools/list` answers only the tools the session's permissions allow.** A
  read-only session sees reads, and a session without `operate` does not see
  `factory_act`.
  - Today every client gets one fixed list (`mcpToolDefinitions`, answered at
    `mcp.go:201`). Only a coordinator session gets one more tool, its own
    attention read.
  - Advertising a tool the session cannot call costs context and invites
    refusals, so this design filters the list by the session's capabilities.
- **Descriptions are short and say when to use the tool,** not how the
  factory works. The *how* belongs in the answers, which the bridge words.
- **The tool list is measured.** The full manager set (reads, `operate`,
  approval) is counted in tokens as a test fixture. A change that grows it by
  more than ten percent says so in its plan.

### D9. Changes since the conversation last looked

- `factory_changes` takes an opaque cursor and answers the items whose state,
  waiting party or decision changed since it. Each change carries the item's
  title, its state and waiting party now, and its history entries since the
  cursor, structured as in `factory_activity`, with a link and a new cursor.
- The cursor is built over the journal's append order. A client cannot read
  meaning into it, and a cursor from before a restart still works.
- Marshal keeps the cursor with the conversation's task, so opening the
  conversation the next day answers "while you were away" without
  re-reading every item.

**Nothing here makes Marshal proactive.** It does not post into a conversation
on its own. Telling the person something happened stays with the existing
notifications (legibility D10).

### D10. The Floor and the conversation link both ways

- Every item Marshal names is a link to `/floor?item=<id>`.
- The item modal (floor-attention D5) gains *Ask Marshal*. It opens Marshal's
  conversation on that host with the item referenced in the composer, so
  "why is this stuck?" needs no copying of ids.
- It is shown only when Marshal's session holds `read` on the item's project,
  because otherwise the conversation could not answer.

## Not in this design

- Marshal acting without the person on anything consequential beyond what
  the person granted. Standing authority stays per capability, off by default,
  and merge's grant is implied by no other (D6).
- Marshal administering its own permissions. That is unchanged from the
  integration design.
- Proactive messages from Marshal (D9).
- Managing a factory on another host beyond what the coordinator's host
  qualification already allows. The first release is the selected host's
  factory, as the coordinator's first release was.
- Voice, and any new surface beyond Marshal's place and the Floor.
- Changing how the factory decides anything: rounds, review, readiness or
  ranking.

## Order

Plans in [`plans/`](plans/), each with its factory needs in its header:

| Plan | Runs after |
|---|---|
| [1. See: read tools and factory decisions in attention](plans/2026-12-12-factory-manager-1-see-plan.md) | Floor attention 1 |
| [2. Act: served actions, `factory_act`, `operate`, worded confirmations](plans/2026-12-12-factory-manager-2-act-plan.md) | 1, factory authoring 1 |
| [3. Studio: decisions in Marshal's attention, stop cards from served actions, the new grants](plans/2026-12-12-factory-manager-3-studio-plan.md) | 2, legibility 3 and 5 |
| [4. Parity and the tool list](plans/2026-12-12-factory-manager-4-parity-and-tool-list-plan.md) | 2 |
| [5. Author: Marshal's authoring flow](plans/2026-12-12-factory-manager-5-author-plan.md) | 4, factory authoring 3, 5 and 6 |
| [6. Decide: merge and complete, under direction or an explicit standing grant](plans/2026-12-12-factory-manager-6-decide-plan.md) | 4 |
| [7. Catch up: changes since a cursor, and Ask Marshal](plans/2026-12-12-factory-manager-7-catch-up-plan.md) | 1, 3, Floor attention 4 |

Phase 1 (*See*) is plans 1, 3 (in part) and 4; phase 2 (*Act*) is plans 2
and 3; phases 3–5 are plans 5–7.

## Acceptance

- **Tool-level tests** for every new read and action:
  - permissions, authority and receipts, including a refused stale version;
  - an action not admitted;
  - a consumed receipt.
- **The parity test** (D2) and the tool-list measurement (D8).
- **A scripted run of 2026-12-12's morning.** A fixture journal holds the four
  stuck items: two on a restack that could not run, one on a reviewer's
  question, one with a rejected report.
  - Through the tools alone, a test reads each item's cause and admitted
    actions, and clears each one with the action it admits.
  - No journal or log is read outside the tools.
- **A walkthrough of the ten conversations** with a real model, on desktop
  and at 390 wide, recorded as findings. Run it once with a hosted model and
  once with the local model the user runs.

## Settled with the user, 2026-12-12

1. **Merge and complete (D6).** Allowed under `user_directed`, and under
   `standing` when the person has explicitly granted it. Marshal must be sure it
   was authorised, which D6 makes the bridge's check.
2. **Actions (D4).** One `factory_act` tool for the run controls. Approve,
   accept, answer and merge keep separate tools.
3. **Ask Marshal (D10).** Shown only when the session holds `read` on the
   item's project.
