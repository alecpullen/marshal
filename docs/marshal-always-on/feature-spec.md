# Always-on Marshal: one conversation that supervises the factory

**Status:** approved 2026-12-22. Stage 1 has implementation plans in
[`plans/`](plans/); stages 2 and 3 are designed here and planned later.
**Written against** `main` at `411fdcf9f`.
**Supersedes** the parts of the marshal-supervisor design that keep routine
updates out of the conversation, put persistent monitoring out of scope, and
give the panel its Overview, Work and Activity tabs.

## 1. What a person should be able to do

1. Open Marshal and see what changed since they last looked, what it did about
   it, and what it needs from them.
2. Say "yes" to a decision once, on a card that is still true.
3. Ask "why is this stuck?" or "what are we waiting on?" and get an answer from
   current evidence.
4. Hand over an outcome ("tell me when these fixes are ready") and trust that it
   is remembered, without a person repeating it.
5. Work through a feature with Marshal until it is a plan in the queue
   (stage 2).

There is **one** Marshal conversation per host. It is the supervisor of
whatever that host's factory is working on.

## 2. What is wrong today

**Nobody is on the other end.** `POST /api/coordinator/tasks` mints a session
id (`coord-…`, `coordinator_store.go`), but nothing starts a session under it:

- `app.WithCoordinatorRole` (`internal/app/coordinator.go`) composes the
  coordinator's tools and prompt, and has no caller.
- `coordinatorStore.WorkDir`, the directory the conversation should run in, has
  no caller outside its own file.
- Enrolment (`marshal_enrollment.go`) recognises agents and project children
  only, so a coordinator session would be refused its factory tools.
- `CoordinationRegistry` keeps an allowlist of local tools, and it is applied
  after the MCP tools are registered. A studio attach that succeeds at startup
  therefore has its factory tools filtered out.

On the maintainer's daemon the one existing task, from 2026-12-15, answers
"unknown session" to every session read.

**The page answers a question nobody asked.** As rendered from its fixtures:

- The panel is a second dashboard. Running, Queued, Waiting on checks, Blocked,
  In review, lanes and hosts all exist in Work, Now and the sidebar.
- Nothing says what Marshal is doing, watching, or has done.
- The conversation is an empty column until the person types.
- On a phone the page has no title and one line of text: "Needs you · capacity.
  Open the panel for detail."
- An empty page offers *New task*, *New conversation*, a project note, recent
  conversations and starters: five ways in, for one conversation.

## 3. Concepts

| Concept | What it is |
|---|---|
| **Marshal's conversation** | One coordinator task per host, marked primary. It outlives browsers and daemon restarts. |
| **Commitment** | Something Marshal is watching until it is done: a title, a goal, the work items it concerns, what it waits on, and what happens next. Created by the person or by Marshal. |
| **Update** | A turn Marshal starts because something changed. It says what moved, why, and what it did. |
| **Quiet check** | A check that found nothing worth saying. It costs no model call and is counted, not narrated. |
| **Decision** | One question for the person, with a recommendation and its options. It lapses by itself when the facts it rests on change. |
| **Action** | Something Marshal did to the factory without being asked, recorded by the bridge rather than claimed by the model. |
| **Topic** (stage 2) | A piece of feature work inside the conversation with its own memory and document. |

## 4. Stage 1: the always-on supervisor

### 4.1 The agent

- **D1. One child per primary conversation.** The bridge runs
  `marshal acp --coordinator`, rooted in the task's own work directory, through
  the project-child machinery. It gets the same event log, session registry,
  socket reattach and drain handling as any project child. It is never listed as
  a project, and it is not stopped for being idle.
- **D2. The daemon opens the session.** On first use the bridge opens the
  session and stores the id the agent returned on the task. A restart resumes
  that id. The conversation is never opened by a browser's request alone.
- **D3. It enrols as the coordinator.** While the bridge is opening or running a
  task's session, an enrolment whose root is that task's work directory binds to
  the task. The binding reaches every project in the task's scope. Each call
  still resolves that one project's access under the policy lock, so a project
  that denies Marshal stays denied.
- **D4. It can read, not write.** The coordination tool set stays as it is, plus
  the studio's own MCP tools. The scoped project roots are given as additional
  directories, so it can read code while investigating. It has no shell and no
  file editing.

### 4.2 Watching

- **D5. Checks are code; updates are the model.** A watcher in the bridge reads
  the factory's changes since the last check. It uses no model. It starts an
  update only when something is *notable* (marshal-wakes-less W1):
  - an item entered `needs_input`, `recovering`, `stopped`, `ready` or `closed`;
  - an item in an open commitment changed state;
  - the factory scheduler stopped, or a pass is stuck.
  A change the person made is held and told with the next update, and does not
  start one, unless it finishes an open commitment.
  Everything else notable — a step of the work itself such as `checking`,
  `reviewing` or `repairing`, and other items closing — is routine (W2): it is
  held and told with the next update rather than starting one.
- **D6. Updates are paced.** Changes are gathered for 60 seconds, and updates
  start at least 5 minutes apart. A stopped scheduler or a stuck pass skips the
  wait. A routine change alone starts an update after an hour at most (W3),
  still under the rest of the pacing and the person's quiet. Changes that are
  waiting this way are not counted as waiting to be told until they are due, so
  the page can say the watch is quiet (W5).
- **D7. Updates never talk over a person.** While a turn is running, or within 10
  minutes of the person's last message, changes are held and delivered together
  afterwards. The panel stays current in the meantime.
- **D8. An update carries its evidence.** The bridge's message to Marshal lists
  the changes, the open commitments and the open decisions. Marshal does not
  depend on remembering them from earlier in the conversation.
- **D9. Watching can be paused** by the person, and says so on the page. Paused
  watching still records changes and delivers them on resume.

### 4.3 What it may do

- **D10. The split.**

| Does it, then says so | Asks with a decision | Always the person's own act |
|---|---|---|
| Read and investigate | Stop or close an item | Merge |
| Check an item again (`reconcile`) | Change priorities or dependencies | Approve a plan to start |
| Retry an item, at most twice a day per item, granting no extra rounds | Revise an approved plan | Change Marshal's limits |
| Create a draft fix plan | Grant extra rounds | |

- The bridge enforces the split; the prompt only explains it. Anything outside
  the first column keeps today's user-direction receipt.
- Two entries from the agreed split wait for a tool that does not exist yet:
  rerunning a flaky check and redeploying the daemon. Until then Marshal asks,
  with a link. Answering a worker's recommended question is already the
  factory's own job (#686).
- **D11. Actions are recorded where they happen.** The bridge writes the action
  when it applies one of Marshal's commands. The *Did on its own* list is that
  record, never the model's summary.
- **D11a. Each item's story is served.** The bridge answers `GET /api/marshal/stories`
  with each work item's story, worked out from its journal in the bridge's own
  words and without a model. `docs/studio-transcripts` is its spec.

### 4.4 Decisions

- **D12. A decision is data.** Marshal raises one with a tool: the question, why
  it matters, a recommendation, and up to three options. Each option does one
  thing: runs a factory command as the person, opens a place, or replies to
  Marshal.
- **D13. Pressing an option is the person's act.** It runs through the Studio's
  own command path under the person's identity, so a merge from a card is a merge
  by the person. A refusal is shown on the card in the bridge's words.
- **D14. Decisions lapse.** A decision records the state of each item it rests
  on. When one differs, the bridge marks the decision superseded and says why:
  "Superseded: #688 went back to draft". A superseded card has no buttons.
- **D15. One question, one card.** Sending just "yes" presses the recommended
  option when exactly one decision is open and nothing was said after its card.
  The page does this, so it is the person's act like any press. In every other
  case the message goes to Marshal as written.

### 4.5 The page

- **D16. The panel is about Marshal, not the factory.** It has no tabs, and three
  sections in this order; an empty one is not drawn:
  1. **Needs your call:** open decisions, oldest first. A row jumps to its card.
     Other asks stay in Now, as one line: "3 more need you in Now".
  2. **Watching:** open commitments, each with its title, one sentence saying
     what it waits on, and its age. *Factory* is always first. A row expands to
     its goal, its items and *Stop watching*.
  3. **Did on its own:** the five newest actions with their reasons, then *All
     actions*.
- **D17. The header is one line.** "Marshal", then a status sentence: "Watching
  12 items · checked 2m ago", "Watching paused", or "Not running" with its cause
  and *Try again*. *Pause watching*, *Permissions* and *Earlier conversations*
  are in one overflow menu.
- **D18. The conversation reads as a briefing.**
  - An update is Marshal's own message under a small time label. The bridge's
    prompt to Marshal is never drawn as the person's message.
  - On opening, a *Since you were last here* rule marks the first unseen update.
  - Consecutive quiet checks are one muted line: "Quiet since 14:14 · 5 checks".
  - Tool steps are folded to one line by default, as in any thread.
  - Work items and pull requests named by an update are links.
- **D19. A decision card sits where it was asked**, using `AskCard`. When it is
  scrolled out of view, a one-line bar above the composer says "1 decision
  waiting" and jumps to it.
- **D20. The composer** says "Ask Marshal, or tell it what to do". Send is
  available while Marshal works, and steers the running turn as in any thread.
- **D21. First use** is a short message from Marshal's side of the page: what it
  watches, what it does on its own, what it will always ask, and three starters:
  *What needs me?*, *What's holding up the queue?*, *Watch something for me*.
  There is one way in, not five.
- **D22. Phone.**
  - The place title, the status sentence under it, and the conversation.
  - One bar under the title, "1 needs your call · watching 4", opens the panel as
    a sheet.
  - Decision buttons stack, primary first, at least 44 px tall.
- **D23. Every state is designed:** loading, first use, watching, working, paused,
  not running, host unreachable, stale and unauthorised. A stale page keeps its
  last content with its age. Decision buttons are disabled while the host is
  unreachable.
- **D24. What goes.** The Overview, Work and Activity tabs; factory totals, lanes
  and hosts in the panel; *New task* and *New conversation*. The proposal review
  and the blocker and worker details stay, opened from cards and links. *Ask
  Marshal* elsewhere in the Studio adds its reference to the one conversation's
  composer instead of opening a new draft.

### 4.6 Away from the Studio

- **D25.** A new decision, or the factory stopping, notifies through the existing
  occurrence ledger and its devices and webhooks. Ordinary updates do not. A
  decision about an ask the ledger already sent is not sent twice.

### 4.7 Acceptance

1. After a daemon restart with no browser open, Marshal's session resumes and the
   next notable change produces an update.
2. An hour in which nothing notable happens makes no model call, and shows as one
   quiet line.
3. An item that stops with a retryable cause is retried by Marshal, and appears in
   *Did on its own* with the reason. A third retry in a day is refused by the
   bridge and becomes a decision.
4. Marshal cannot merge, approve, stop, or change priority without the person,
   whatever its prompt says.
5. A decision to merge a pull request loses its buttons when that item leaves
   `ready`.
6. A change that arrives while the person is mid-conversation is not spoken until
   10 minutes after their last message.
7. The page passes the design-system tests at 390 and 1440 px in every state in
   D23.

## 5. Stage 2: topics

- **A topic is one piece of feature work.** It starts when the person says so, or
  when Marshal suggests it and they agree.
- **It has its own session**, so its memory does not crowd the supervisor's. The
  supervisor holds its summary and outcome.
- **It sits inside the conversation** as a block that opens and folds: "Pause and
  Close → submitted, waiting for your approval".
- **While it is open, the panel shows the document:** the spec, then the plan,
  updating as they talk.
- **It ends in the factory.** Submitting creates the draft and a commitment that
  watches it to merge.
- **Updates are held while a topic is open** and delivered when it folds, except
  the urgent ones in D6.
- **It needs a checkout** to write files, so a topic runs as a project agent in
  its project, reached through the existing handoff.

## 6. Stage 3: limits and memory

- **Adjustable limits.** Each "asks" row in D10 can become "does it", per project,
  from Permissions. Marshal may suggest a change after repeated yeses; only the
  person makes it. A limit is a stored grant and is never an ML-03 preference,
  because a preference is never a permission.
- **Learning when a topic ends.** Offer `/reflect` (ML-01) over the finished topic
  and put its suggestions through ML-02's review.
- **Preferences (ML-03)** reach Marshal's conversation as they reach any session.
- **Recall.** Extend ML-05's search to Marshal's own past topics across projects,
  and let Marshal search them. Today it is person-driven and covers one project.
- **More hands.** Rerun a failed check, and restart the daemon after a merge, each
  as its own capability.

## 7. Non-goals

- Marshal writing code, running commands, or merging.
- A second factory dashboard.
- Supervising another host's factory from this conversation. Each host has its
  own Marshal.
- Replacing Now as the place where every ask is answered.

## 8. Decided

1. **The model.** Marshal gets its own `[models] marshal` slot, falling back to the default model (MA-1
   Task 5).
2. **The old conversation.** Tasks made before this stay under *Earlier conversations*, read-only.
3. **Who builds it.** The page (MA-4) is built directly, in its own pull request, with the shared
   contract files. The factory builds MA-1 to MA-3.
