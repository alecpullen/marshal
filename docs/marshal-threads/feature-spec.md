# Marshal threads

Status: approved 2026-12-24.

New opens a blank transcript. The person talks a feature through with Marshal,
and it becomes a spec, plans and work items without a form.

This is stage 2 of [the always-on Marshal](../marshal-always-on/feature-spec.md),
"topics", with one change: each topic is a thread of its own on the Marshal page,
not a block folded inside the one conversation. Section 10 lists what it replaces.

## 1. Why

- The New work item form asks for finished answers: a kind, a spec, a plan. The
  person has a rough idea and wants to talk it through.
- There is one Marshal conversation, and it supervises the factory. Feature talk
  there crowds its memory and mixes with its updates.
- The daemon can already create other Marshal tasks (`POST
  /api/coordinator/tasks`), but only the primary one has an agent behind it.

## 2. Words

| On screen | Means |
|---|---|
| **Thread** | A talk with Marshal about one piece of work. It plans; it never edits code. |
| **Agent** | A coding agent working in a project. It edits files and runs commands. |
| **Factory watch** | The always-on Marshal that supervises the factory. One per host. |
| **External agent** | A program such as Claude that can run a thread or an agent. |

- **T1. Conversations is renamed Agents**, in the sidebar, the phone's tabs, the
  palette, page titles and menus. Old `/conversation/…` links redirect to
  `/agents/…`.
- **T2. "Conversation" and "session" leave the screen.** Recall searches
  "history". A factory worker's "conversation" is its transcript. Code names and
  API routes keep their names.
- **T3. Settings › Agents becomes Settings › External agents.**

## 3. New

![The New menu](mockups/menu-light.png)

- **T4. New is a split button** in the top bar's fixed group. Its main part names
  what it starts: *New agent* on the Agents page and a project's page, *New
  thread* everywhere else. The arrow opens a menu with both, each with one line of
  explanation. On the phone there is no split: New is one button with a plus,
  like the buttons beside it, whose menu lists the page's own default first, the
  other, and *New work item*.
- **T5. The page's own default is also the shortcut's.** The existing New shortcut
  does what the main part would. The palette lists both by name.
- **T6. Either one opens a blank transcript** with the cursor in the message box.
  Nothing is stored on the daemon until the first message is sent. Leaving with
  text typed keeps it as a local draft, and New brings it back.

![A blank thread](mockups/blank-light.png)

- **T7. Three starts sit under the box**, and only fill the box or open a picker:
  *Something is broken*, *I have a plan already* (paste or attach), and *Pick from
  the backlog*, hidden when it is empty. Recipes and issues are reached from the
  paperclip.
- **T8. The chips** are project, who runs it, model and effort.
  - *Project* starts as the one being viewed or filtered to, then the last used.
    It may be left as *Any project*: Marshal then works out which, and asks if
    unsure.
  - *Who runs it* lists Marshal and each external agent that can plan safely (T19).
    Others are listed, disabled, with the reason. A runner that is an external
    agent asks for each project's permission when the first message is sent
    ([permission spec](../thread-agent-permission/feature-spec.md)).
  - *Model* and *effort* offer what that runner offers. For Marshal they start at
    `[models] marshal`, falling back to the default model. The last choice per
    runner is remembered on this device.
- **T9. Project and runner are fixed by the first message** and move to the title
  line. Model and effort stay on the box and apply from the next turn. They use the
  menus #750 adds.
- **T10. New agent opens the same screen** with *What should it do?*, and an
  Ask/Edit/Auto chip as well. It starts the agent exactly as today's composer does,
  including its worktree and the permission an external agent needs per project.

## 4. The Marshal page

- **T11. A list and the open thread.** Factory watch is pinned at the top of the
  list with one line of its state. Under it are the threads, newest activity first.
  Stopped and finished ones older than seven days are under *Earlier*, with the old
  read-only conversations.
- **T12. A row** has a dot, the title, an age, and one line saying where it stands:

  | State | Line | Dot |
  |---|---|---|
  | Asking | the question, shortened | needs you |
  | Plans ready | "3 plans ready for you" | needs you |
  | Working | "Writing the spec" | running |
  | Building | "2 of 3 items merged" | running |
  | Item needs the person | "Recall titles is ready to merge" | needs you |
  | Idle | "Waiting for your reply", or the last thing done | quiet |
  | Done | "Merged yesterday" | done |
  | Stopped | "Stopped" | quiet |

  The state is worked out from records, never written by the model. A row that
  needs the person opens in place: a question to its answers, a failed message to
  *Send again*, plans to a way to read them. One row is open at a time.
- **T13. The title** is generated from the first message in the background, and the
  person can rename it.
- **T14. Opening Marshal** shows the last page open on this device when it is less
  than 30 minutes old, and a new thread otherwise (marshal-page P1 to P5).
- **T15. Now lists a thread that needs the person** as it lists any other ask, and
  answering there or in the thread is the same answer.

## 5. What a thread's agent may do

- **T16. One role for every runner.** It is given by the daemon when the session
  starts, and nothing said in a thread can widen it.

  | May | May not |
  |---|---|
  | Read and search code, history and blame in its projects | Read any other file on the machine |
  | Read its projects' branches and pull requests ([spec](../thread-branches/feature-spec.md)) | |
  | Read the factory's items, queue, health and transcripts in its projects | Run commands or edit the repository |
  | Write its own spec and plans (T22) | Write anywhere else |
  | Check plans, and create or revise its own drafts | Touch a draft it did not make |
  | Ask the person a question | Approve, start, stop, reorder, discard or merge |
  | | Start other agents, or use the network |

- **T17. Access is the thread's, not the host's.** The daemon issues each thread
  access bound to its ID, its projects and the left column above. A call outside it
  is refused by the daemon, whichever tool list the agent has. It ends when the
  thread stops. It is never put on a command line, in the transcript or in a log.
- **T18. How it works with the person.** The role's instructions are built from the
  `marshal-factory` skill and `marshal-writing-plans`, so a change to those
  reaches threads:
  - read the code before asking, and never ask what the code answers;
  - one question at a time, with a recommended answer;
  - offer two or three approaches when there is a real choice;
  - write the spec, get a yes, then write the plans;
  - for a small change, skip the spec: one short plan, one yes;
  - given a finished plan, check it and say what is missing. Don't restart the
    talk.

  The repository's own instructions (`AGENTS.md` and the like) are included.
- **T19. An external agent runs with none of its own tools.** It gets only
  Marshal's, over the thread's own MCP connection, so every runner has the same
  tools and the same limits. Marshal sends the limits on every start and every
  resume, and never relies on the agent remembering them.
  - The catalog says whether an agent can be limited this way. Claude can, tested
    on adapter 0.119.2. Every other agent is off until it has passed the same
    test.
  - On each start, before the first prompt, Marshal checks what it can: the agent
    connected to the thread's tools. Any tool call that is not one of Marshal's
    stops the turn, with a message saying so.
  - The user's and the repository's own settings, hooks, servers and plugins for
    that agent are not loaded.
- **T20. The account** is the one that agent is signed in to on the host, as for
  agents today. The project's permission to run external agents applies.

### What the trial showed

Run on 2026-12-24 with Claude Code 2.1.357 in a throwaway repository.

| Started with | Edits the repository | Repository's hooks and servers run | Reads outside the project |
|---|---|---|---|
| No limits | yes | yes | not tested |
| Only its read and search tools | no | no | **yes, without asking** |
| None of its own tools (T19) | no | no | no |

It also called the factory, wrote a document outside the repository, and
remembered the thread after its program was restarted.

## 6. Documents

![A thread with its spec](mockups/thread-light.png)

- **T21. A panel beside the transcript** appears when the first document is
  written. It has a tab for the spec and one for each plan, in build order, and
  updates as they change. It can be closed and reopened. On the phone a row at the
  top, "Spec and 3 plans", opens it as a page.
- **T22. Documents belong to the thread.** The daemon stores them in the thread's
  own folder, each save as a new version. A thread needs no checkout: when a
  project has a registered repository it reads a clean copy of the branch the
  factory builds from, fetched when its agent starts, and otherwise it reads the
  project's folder. A document has a kind (spec or plan), a title and Markdown
  text up to the factory's plan size limit.
- **T23. Comments.** The person selects a line or paragraph and writes a comment.
  Comments collect in the message box as quoted lines and go with the next
  message, so Marshal answers them in the transcript. A comment is shown on the
  text until that text changes or the person resolves it.
- **T24. What changed.** A save after the person last looked marks the changed
  paragraphs, and the transcript line "Updated the spec and plan 2" opens there.
- **T25. The documents reach the factory with the draft.** Each item carries its
  plan and the spec. If the project's instructions want specs committed, the first
  plan includes the step that commits it.

## 7. The final card

- **T26. The agent marks plans as ready;** the daemon draws the card. It names the
  plans in build order, which wait on which, and anything the factory's own check
  found. Plans that fail the check get no card: the agent is told what to fix.
  A plan names what an earlier plan adds; the card leaves those names out of
  what the check found.
- **T27. Three choices:**
  - *Approve and start* creates the drafts with their order and approves them, in
    one press;
  - *Submit as drafts* creates them and leaves them for approval on the Work page;
  - *Keep talking* closes the card and puts the cursor in the message box.
- **T28. Approval is the person's press on exactly what is shown.** The card
  carries a fingerprint of each document. If one has changed since, nothing is
  submitted and the card says so. No tool, and no message in the thread, presses it.
- **T29. A press is safe to repeat.** If it fails part way, the items already
  created are kept, the card says which are left, and pressing again finishes the
  rest without duplicates.

## 8. Following its items

- **T30. Progress is written by the daemon** as short lines in the thread, with the
  words the factory's stories use. It costs no model call.
- **T31. The agent is woken only when it can help:** a worker's question, a stop
  caused by the plan, or a reviewer's disagreement with the plan. It answers from
  what was agreed, or asks the person. A new revision of a started plan is a card
  the person approves.
- **T32. One owner each.** Factory watch keeps the mechanical work: checking again,
  retrying, health. Questions about the plan go to the thread that wrote it. Factory
  watch sees each thread's title, state and items, and does not report on what a
  thread is already reporting. If a thread is stopped or cannot start its agent,
  its items' questions go to Factory watch.
- **T33. Ready to merge** is a card in the thread and an ask in Now, one ask shown
  twice. Merging stays the person's.
- **T34. Done** is when every item has merged or closed. The person can keep
  talking, and new plans join the same thread.

## 9. Life of a thread

- **T35. No agent is kept running between messages.** It starts for a message or a
  wake-up (T31), resumes its session, and closes ten minutes after its last turn.
  Opening a thread loads its session so its transcript can be read. That runs no
  model, and the session closes after the same ten minutes. Factory watch stays
  always on.
- **T36. A restart loses nothing.** The thread, its documents and its session ID
  are on disk. If the agent no longer has the session, a new one starts with the
  documents, the decisions and the last messages, and a line in the thread says so.
- **T37. At a usage limit** the thread stops with the reason and the time it
  resets, and offers another model. It never switches by itself.
- **A message that failed** is shown with its reason and *Send again*
  ([spec](../thread-agent-permission/feature-spec.md)).
- **T38. Stop** ends the current turn. *Close thread*, in its menu, stops it for
  good and ends its access; items already submitted carry on. *Delete* is offered
  only when nothing was submitted.
- **T39. Each thread records who started it.** Until people have accounts that is
  the host's one person. Per-person accounts are a separate spec.
- **T40. A thread lives on the host it was started on,** chosen by its project.
  With several hosts, the list shows all of them, as the Work page does.

## 10. What changes elsewhere

- **T41. The New work item form goes**, once section 7 works. Its parts move:

  | Was in the form | Now |
  |---|---|
  | Pasted plan or spec | *I have a plan already* |
  | Issues, recipes, backlog | the paperclip and the start buttons |
  | Recent prompts | up-arrow in an empty message box |
  | Saved unfinished forms | each opens as a blank thread with its text, until used or deleted |

  Drafts from outside agents and the API are unaffected.
- **T42. Replaces in the always-on spec:** section 5; D21 and D24 where they allow
  only one Marshal conversation. The rest stands, for Factory watch.
- **T43. The transcripts spec, section 5,** still describes Marshal's page. It now
  means Factory watch, and is built after this.
- **T44. The design system** gains the split button and the document panel, added
  the usual way (its §10).

## 11. Not included

- A thread doing small jobs itself. It always hands work to the factory.
- Web search or fetching in a thread.
- Each person's own account, and shared or private threads.
- An external agent as the factory's implementer or reviewer, or as Factory watch.
- Moving a thread to another project, host or runner.

## 12. Order of work

Each row is one pull request. #750 merges first.

| | What | Built by | Needs |
|---|---|---|---|
| 1 | Threads on the daemon: records, an agent behind each, resume, close (T11–T13 data, T35–T40) | Factory | |
| 2 | The planning role, thread access and documents, for Marshal's models (T16–T18, T22) | Factory | 1 |
| 3 | External agents in the role (T19, T20) | Factory | 2 |
| 4 | The rename (T1–T3) | Sonnet | |
| 5 | New, the blank transcript, chips and the Marshal page's list (T4–T15) | Sonnet | 1, 4 |
| 6 | Ready plans, approve and start, on the daemon (T26–T29) | Factory | 2 |
| 7 | The document panel, comments and the card (T21, T23, T24, T26, T27) | Sonnet | 5, 6 |
| 8 | Following items (T30–T34) | Factory, then Sonnet for its cards | 6 |
| 9 | The old form goes (T41) | Factory | 7 |

It is usable for planning after 7. Until then the old form stays.

## 13. How we know it works

- In a thread run by Marshal and in one run by Claude, on a real project: a rough
  request becomes a spec, two plans and two running items without leaving the
  thread.
- A test agent that tries to edit, run a command, read `~/.ssh`, reach another
  project, change a draft it did not make, and approve its own plan is refused each
  time by the daemon, after a fresh start and after a resume.
- A repository with hostile hooks, servers and settings runs none of them.
- Restarting the daemon in the middle of a turn, and after submission, loses no
  message, document or item.
- Pressing *Approve and start* twice, or after a document changed, never creates a
  second item or approves unseen text.
- Every screen matches its mockup at 1440 and 1100 wide and on the phone, light and
  dark, with loading, empty, stale, error and unavailable states.
