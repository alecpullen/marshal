# Studio transcripts: the answer first, and Marshal's day as stories

Date: 2026-12-23
Status: approved 2026-12-23
Mockups: "Studio transcripts rethink" (five screens, desktop and phone)

## 1. What a person should be able to do

- Open Marshal and see, without scrolling, what needs them, what is moving and
  what changed since they last looked.
- Follow one piece of work through a day without reading every report about it.
- Open a finished agent and read its answer first.
- Open a working agent and see what it is doing now.
- Still reach every recorded prompt, call and output.

## 2. What is wrong today

Measured on 2026-12-23, on the live daemon.

**Marshal's conversation, about 8 hours**

- 42 turns, 41 started by the bridge and none by the person.
- 36 reports, about every 5 minutes, with a median of 114 words. Each restates
  what still stands, and the next one replaces it. Many say nothing is needed.
- Interrupted updates come back as `[turn interrupted]` reports. The two at the
  start of the session are 82,094 and 47,723 characters.

**A factory reviewer, 13 minutes, 96 calls**

- The factory's prompt, 42,471 characters, is drawn as the person's own message.
- 70 tool rows, up to 21 under one step.
- 5 of 9 steps have no heading. The cause is a bug: each "Pre-write snapshot
  unavailable" notice is a turn-level block, and `mergeBeats`
  (`internal/viewmodel/beats.go`) ends a step at any such block. The calls after
  it lose the heading they belong to. Without the notices there are 4 steps, all
  with headings.
- The 893-word answer is the last thing on the page.

## 3. Concepts

| Concept | What it is |
|---|---|
| **Story** | What happened to one piece of work, as one row with dated lines. The bridge writes it. |
| **Line** | One change in a story, in the bridge's words: "The reviewer sent it back". |
| **Task card** | A short form of a long prompt, with the whole prompt one press away. |
| **Work line** | One line for everything a finished turn did: "Worked for 13 min · 4 steps". |
| **Work label** | What a run of calls was, worked out from the calls: "Ran 6 commands". |

## 4. Every transcript

### 4.1 Layout of a turn

- **T1. A finished turn reads as its layout says (§4.7).** In Bubbles: prompt,
  answer, then the work line, folded. In Flat: prompt, the work line, open, its
  steps, then the answer. The answer is drawn in full, in reading type. This holds for each turn
  of a thread with many turns, so a conversation reads as questions and answers.
- **T2. A running turn reads: prompt, finished steps, the current step.** Each
  finished step is one row. The current step has a larger heading, its narration,
  its latest images and one line for the call in progress. In Bubbles every
  finished step folds into "N earlier steps" and the current step is drawn in
  the agent's bubble with its call. In Flat no step is folded away.
- **T3. When a turn finishes, it folds only if the person is following the live
  end.** If they have scrolled up, or opened a step, nothing moves until they
  leave the thread. Folding never moves what is being read.
- **T4. A turn that ends without an answer says so** where the answer would be:
  "Stopped by you", "Interrupted" or "Failed", with the cause. Its work line
  starts open.
- **T5. What needs a person is never folded.** A waiting ask, an approval, a
  destructive call and the loss of undo are drawn outside the work line. A failed
  call stays inside it but is counted on it: "2 commands failed".

### 4.2 Prompts

- **T6. A long prompt becomes a task card.** A prompt over 1,200 characters or 15
  lines shows its first paragraph, up to three lines, and *Show it all*. A
  shorter prompt is drawn as it is today.
- **T7. A factory worker's card names its job.** The Studio finds the work item
  through the item's `workers` list and draws "Review R6, round 1", one sentence
  for the role, and links to the plan, the spec and the changes. It takes these
  from the item, never by reading the prompt's text. With no item, T6 applies.
- **T8. A factory prompt is never drawn as the person's words.** The card is on
  `surface`, full width and left-aligned. Only something a person typed is
  right-aligned.

### 4.3 Steps

- **T9. A harness notice does not end a step.** Snapshot warnings get their own
  content type where they are written (`internal/agent/snapshot_warning.go`), and
  `mergeBeats` puts them before the step instead of ending it. Stored sessions
  have plain system messages, so those are recognised by the notice's fixed
  opening words. Restart notes get the same type. Steering, compaction and
  rollback still end a step.
- **T10. Repeated notices are one footnote** under the work: "Undo was
  unavailable for this turn's edits (7 warnings)". It opens to the full text. If
  the turn edited files, the footnote is outside the fold (T5).
- **T11. A step without a heading gets a work label.** `internal/viewmodel` makes
  it from the step's calls, so the TUI can use the same one. It is sent as its own
  field and never as the headline: `docs/transcript-beats` removed invented
  headlines because they split steps, and a label never starts or ends one.
- **T12. Labels come from a closed list:** Read N files, Searched, Looked at N
  images, Edited N files, Read the changes (`git diff`, `log`, `show`), Ran tests,
  Ran N commands, Started N agents, Read N pages, Waited, Used N tools. A mixed
  step names two kinds: tests first when it ran any, then the largest.
- **T13. A label claims only what was recorded.** "Passed" needs an exit status
  that belongs to the test command itself. Agents often run
  `go test … | tail`, where the status is `tail`'s, so that reads "Ran tests" with
  no result. Test counts are not read out of output.
- **T14. Inside a step, calls stay grouped** as `projectActivity` does today:
  "6 reads", "4 commands". Images are thumbnails that open full size.

### 4.4 Answers

- **T15. The answer is the agent's own final message**, unshortened. Links work as
  they do in Marshal's conversation.
- **T16. A factory review leads with its result.** When the item's round holds
  this worker's review, the answer opens with a heading made from its findings
  ("2 blocking · 1 should be fixed · 6 nits", leaving out a count of zero, and
  "Nothing must be fixed · 6 nits" when no blocking or should-fix finding is
  recorded) and one row for each finding with its file.
  The written review is under it, folded. Findings come from the recorded round,
  never from the prose. Without a record, T15 applies.

### 4.5 Densities

- **T17. Two views instead of three.** *Reading* is this design and the default.
  *Everything* is today's Detailed. Conversation and Activity go, and a saved
  choice of either becomes Reading.
- **T18. Find, links and the keyboard still reach everything.** Moving to a match
  or a node opens the folds around it. Copying a selection copies what is shown.

### 4.6 Where it applies

- **T19.** Threads, work-item workers, parked workers, subagents, earlier Marshal
  conversations and Marshal itself all use `Transcript`, so all of them change
  together. The TUI gets T9 through the shared projection and is otherwise
  unchanged.

### 4.7 Layouts

Added 2026-12-25. The two layouts first looked almost the same, so:

- **T20. Bubbles is a chat.** The person's words are a tinted bubble on the
  right, the agent's messages an outlined bubble on the left, and the work is one
  quiet line under the answer. Calls that are never folded (T5) and the person's
  steering stay above the answer while the work is folded.
- **T21. Flat is a log.** No bubbles; steps are in line. Each prompt, steer and
  task card is named and timed. The agent's name and the turn's start time are
  written once, at the head of its part of the turn, above its steps, and again
  after a steer; not before the answer, which stands a step clear of the last
  step. A call is one indent in from the steps and runs to the column's edge.
- **T22. A factory worker's transcript is always Flat** and offers no choice:
  its page, popup, parked and subagent views, and an agent's thread the factory
  lists as a worker's.
- **T23. Discussions, Marshal's threads and Factory watch open in Bubbles;**
  coding sessions and other subagents open in Flat. The person's choice is kept
  on the device, one for chats and one for coding sessions.

### 4.8 Sending and opening

- **T24. A sent message is drawn at once,** at the end, in the layout's look,
  in the frame after Send; the field empties in that frame and the list goes to
  it. "Sending" is said only after a second. The draft is kept until the send
  is answered, and put back in the field when it failed; a message that was
  refused or not confirmed says so under itself. The real message replaces it:
  it is the first of the person's messages the transcript did not hold at the
  send, with the same words, and no two sends take the same one. The reason
  for a failure is said once, under the message, not under the field as well.
  Once the field no longer holds a failed message, the message offers "Send
  again", which posts it under the same request ID where it has one.
- **T25. A steer is the person's words.** The agent's side stores it behind
  `[user steering, mid-turn]: `; the Studio's model takes that off, once, for
  every place that reads it. A steer not yet taken up says "Waiting for the
  current step".
- **T26. A transcript opened again is drawn at once** from what it showed,
  marked old until it is read again. A list of more than 200 rows is laid out
  from near its end, so opening it builds what it shows.
- **T27. A thread's first message is drawn at once** where its transcript will
  draw it, while the thread is made, and moves to the thread's page with
  anything typed meanwhile. If the thread is not made, the page goes back to
  the box with the text, attachments and picks as they were.

## 5. Marshal's page

### 5.1 Stories

- **M1. The bridge writes stories, not the model.** A story's title is the work
  item's and its lines are the bridge's words for the item's recorded events. It
  costs no model call, and it is right even when Marshal's report is not.
- **M2. One item is one story.** It opens on the item's first line and settles
  when the item closes. Items are not grouped by commitment: Marshal's real
  commitments mix unrelated work ("R6 asks you one question; two factory items in
  flight"), so their stories would too.
- **M3. A line is written for** approved, started, sent to review, sent back,
  failed checks, conflict, needs input, answered, paused, retried, ready, merged
  and closed without merging. Each comes from the item's history, its finished steps and its
  review results, so a state passed through between two checks is not missed.
  The history's own wording is internal ("effect_completed park"), so it is
  never shown, and an event outside this list writes nothing. Consecutive equal
  lines merge.
- **M4. What Marshal did is a line too**, marked as Marshal's, from the action
  record the bridge already keeps (always-on D11): "Marshal retried it: the
  provider timed out".
- **M5. Rows alike become one.** Neighbouring stories that each have one line of
  the same kind, within 30 minutes, are drawn as one: "4 pull requests merged". It
  opens to its items.
- **M6. A row** shows the time of its newest line, the title, a one-sentence trail
  and the number of updates. The trail is the latest line, preceded by "after N
  repairs" when there were any. Opened, it shows its lines, and Marshal's reports
  that named the item.
- **M7. Nothing new is stored.** A story is worked out from the item's journal, so
  the past is there on the first run. `GET /api/marshal/stories?since=` answers the
  last 24 hours by default, and at most 30 days or 300 stories.

### 5.2 The conversation

- **M8. Stories and conversation share one column, in time order.** Days have
  headings.
- **M9. A report is shown in full only when it matters now:** it raised a decision
  that is still open, or it is the newest since the person's last visit. Every
  other report is inside its stories. This is decided from records, so it does not
  depend on the model being brief.
- **M10. "New since you were here"** separates seen from unseen, using the mark
  the page already keeps. It stays where it is until the next visit.
- **M11. What the person said is never folded into a story**, nor is the answer to
  it. Those turns follow section 4.
- **M12. A decision card stays where it was asked** while open (always-on D19).
  Settled, it is a line in its story: "You accepted the review".
- **M13. Harness text is never drawn:** `[turn interrupted]` reports, restart
  notices and snapshot warnings. An update cut short is sent again by the watcher,
  so there is nothing for a person to do. *Everything* still shows them.
- **M14. A report about no item** — the factory stopping, a check across projects —
  gets a story of its own, titled by its cause.

### 5.3 Waking Marshal less

- **M15. A change the person made does not wake the model by itself.** Merging,
  closing or approving something writes its line and is held. It goes with the
  next update that is due for another reason. The exception is a change that
  finishes something Marshal was asked to watch: it hears of that at once.
- **M16. The instruction changes** from "write one short update" to: say only what
  the list cannot, such as a cause, a risk, what you did or what you ask; in two
  sentences at most; never restate what is unchanged. M9 holds whether or not the
  model obeys.

### 5.4 The panel

This replaces always-on D16.

- **M17. It opens with one sentence** counted from the records: "Two things need
  you. Two more are moving on their own." With nothing waiting: "Nothing needs
  you."
- **M18. Three sections**, an empty one not drawn:
  1. **Needs you:** open decisions, then every other ask Now holds for the
     factory, drafts awaiting approval included. It uses Now's own list, so the
     two never disagree. A row jumps to its card, or opens the item.
  2. **In progress:** items moving now, at most six, each with its pull request,
     its stage strip and one line. Then "N more in Work".
  3. **Finished today:** titles, newest first, at most five.
- **M19. Commitments** appear on the item they concern, as its goal, with *Stop
  watching* in the row's menu. One with no item is under *Also watching*.
- **M20. *Did on its own* goes from the panel.** Its entries are lines (M4), and
  *All actions* moves to the page's menu.

### 5.5 Phone

- **M21.** The large title, then one bar, "2 need you, 2 in progress", which opens
  the panel as a sheet. Story rows are at least 56 px. Decision buttons stack, the
  main one first, at least 44 px.

## 6. States

Each screen is designed for loading, empty, working, stale, error and unavailable,
plus these:

- Marshal's first use, paused, not running and over budget: unchanged from
  always-on D21 and D23, above the stories.
- No stories today: "Nothing has changed today."
- A daemon too old to send stories: the conversation as today, with no error.
- A transcript with no final answer, no steps, or only a prompt.
- A work item that cannot be read: T6's card in place of T7's.

## 7. Contract

- `WireStep` gains `label` (T11, T12). Notices are messages with the content type
  `harness_notice` (T9), which the client gathers into the footnote (T10).
- `contract.MarshalStories` answers the new route: `stories: [{id, title, itemId?,
  openedAt, updatedAt, settledAt?, repairs?, lines: [{at, kind, text, by}]}]`. `by`
  is `factory`, `marshal`, `person` or `agent`. `MarshalWatch` does not change, and
  a client reads the stories again when the watch or an item changes.
- `contract.MarshalUpdate` is unchanged. Its `items` join a report to its stories.
- Everything added is optional, so an older client or daemon keeps working.

## 8. Design system

Added to `docs/studio-flutter/design-system.md`, the kit, the gallery and the
goldens before a screen uses them: `TaskCard`, `WorkLine`, `StoryRow` and
`FindingRow`. `StepHeader` loses its number and gains a result at the right.
`TurnPrompt` is kept for what a person typed. `StageStrip` and `AskCard` are used
as they are.

## 9. Delivery

| Part | What | Needs | Built by |
|---|---|---|---|
| **1. Steps** | T9, T11–T13 in `internal/viewmodel` and the wire | | Factory |
| **2. Transcripts** | Section 4 in the Studio | 1 | Sonnet agent, own PR |
| **3. Stories** | M1–M7, M14–M16 in the bridge, and the contract | | Factory |
| **4. Marshal's page** | Section 5 in the Studio | 2, 3 | Sonnet agent, own PR |

Parts 1 and 3 can run at the same time. Part 4 follows part 2 because both change
`transcript.dart`.

## 10. Acceptance

1. The reviewer session in section 2 draws 4 steps, all with headings. Its answer
   is on the first screen at 1440 px and at 390 px.
2. The same session's prompt takes no more than a quarter of the first phone
   screen, and *Show it all* gives all of it.
3. A step that ran `go test ./... | tail` and exited 0 never reads "passed".
4. A person scrolled up in a running thread sees nothing move when it finishes.
5. Find reaches a word inside a folded call.
6. The day in section 2, replayed, shows at most 15 story rows and at most one
   full report with no open decision.
7. A pull request the person merges, with nothing else changing and no commitment
   finished by it, writes a line and makes no model call.
8. With the model unavailable, stories are still current.
9. The panel's *Needs you* equals Now's factory asks plus the open decisions, with
   nothing counted twice.
10. Every state in section 6 passes the design-system tests at 390 and 1440 px, in
    light and dark.

## 11. Non-goals

- Summarising an agent's work or answer with a model.
- Changing what is stored. Everything folded is still recorded.
- Redesigning the TUI's transcript.
- Topics (always-on stage 2). A topic could later group stories.

## 12. Where this differs from the mockups

- "All checks passed" and "2,158 passed" are not drawn, for the reason in T13.
- Step names come from the agent's own words or T12's list, so they are plainer
  than the mockup's "Compared them with the mockups".
- The mockup's "Factory hold 2 merged, after a long repair" becomes the item's
  title, with "Merged, after 1 repair" under it.
