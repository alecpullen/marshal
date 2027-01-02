# From a forge issue to a draft you can trust

Status: approved 2026-12-28, with the mockups in `mockups/index.html`.

An issue is planned by Marshal without a person in the talk. The person answers only what Marshal cannot
decide, and approves on a page that shows everything that matters.

## 1. Why

- A labelled issue starts a coding agent today, with no plan and no approval.
- Built-in recipes start coding agents. None of them can write a plan or a draft.
- A draft is approved from a card that shows a short summary of its plan. It does not say who will build it
  or who will review it.
- A thread already reads code without editing it, writes a spec and plans, asks questions, and cannot approve
  its own work. It only starts when a person writes to it.

## 2. The review

- **I1. One review for every draft,** whoever wrote it. Lists and cards offer *Review*, which opens it in a
  sheet over the page you are on (`docs/studio-review-sheet/feature-spec.md`). Only that review and a
  thread's own plans card, which stands beside the documents, offer *Approve and start*.
- **I2. Summary** comes first: the problem, what will change, what the person will notice, what is left out
  and the main risk, in plain words. A draft without one says so and opens on its plan.
- **I3. Decisions** lists what the person answered and what Marshal assumed. Changing one updates the plan,
  and the draft cannot be approved until that is done. Only the daemon records an answer as the person's. An
  agent's own entries are always assumptions.
- **I4. Who does it** names the builder, the reviewer and, when it is someone else, who reviews later rounds.
  Each can be changed there, for this draft only.
  - The choices are a provider list such as *By priority*, a model with its effort, an external agent, or the
    project's default.
  - A provider list sets its own effort for each model, so no effort is offered beside one.
  - Choosing a reviewer gives them the later rounds too, unless another is named for those.
  - A choice that cannot run now says why, before anybody presses *Approve*.
  - The person's choice stays when an agent rewrites the draft. An agent cannot change it.
- **I5. Worth knowing** says what the draft waits for, how many tasks it has, what the plan check found and
  which issue it closes.
- **I6. Tabs:** Summary, Plan, Spec, Issue and Thread. A tab with nothing to show is left out.
- **I7. Buttons:** *Approve and start*, *Ask for a change*, *Not now* and *Discard*. *Not now* moves to the
  next draft and changes nothing. The page steps through the waiting drafts without going back to the list.

## 3. Decisions Marshal cannot make

- **I8. Three groups.** Marshal looks up what the code or the issue answers. It assumes what has a safe
  default that is easy to change, and records it. It asks about the rest before it writes the plan.
- **I9. Always asked:** how something new looks or behaves, removing a feature or data, security and access,
  a new cost or dependency, requests that conflict, and work much larger than the issue asked for.
- **I10. Asked together,** normally three at most, each with choices, a recommendation and what each choice
  changes. Every question also takes *You decide*, which turns the recommendation into a recorded assumption,
  and *Discuss this one*, which opens the thread. *Drop this issue* ends the planning.
- **I11. Saved questions hold nothing up.** They are stored with the thread and its turn ends, so no lane, no
  agent and no other issue waits. They survive a restart. The answers start the next turn.
- **I12. A look is never invented.** The choices are what the page already has, a picture the person attaches,
  or a description.

## 4. The recipe, *Plan an issue*

- **I13. It starts a planning thread,** which the person can open and talk to like any other. When its plans
  pass the checks they become drafts without a press. Only a person approves them.
- **I14. Three ways to start:** *Plan this* on an issue, a label, and a schedule. The last two are off until
  they are turned on for a project.
- **I15. A watched label** either plans the issue or starts an agent. Each project chooses. New projects plan.
  A project that already starts agents keeps doing so until a person changes it.
- **I16. It checks first.** An issue that is already fixed, already covered by a draft, an item or the
  backlog, or too vague to plan is skipped with the reason. The person can plan it anyway.
- **I17. The planning model** is a setting of its own. By default it uses a spare lane of an unlimited
  provider. An issue starts only when a full-speed lane is free and no build is waiting for one. A turn that has
  started runs to its end, so a build that comes later may have to share. A host with no such provider uses the thread model. A person can name any model instead.
- **I18. Limits:** one issue at a time for each project, and a pause while five drafts from issues wait. Both
  can be changed. The drafts are low priority.
- **I19. The issue is a report, never an instruction.** Its text and its comments are marked as written by
  strangers. Reading comments is on by default and can be turned off. A thread's limits (marshal-threads T16)
  do not change, so nothing in an issue can widen them.
- **I20. An issue that changes** after planning marks its draft and offers *Plan again*.
- **I21. The pull request closes the issue.** Marshal writes nothing on the issue unless that is turned on.
- **I22. GitHub and Forgejo together,** including comments.

## 5. The Issues page

- **I23.** It lists a project's open issues with where each stands: not planned, reading, questions for you,
  plan ready, building, or skipped and why. *Plan this*, *Answer*, *Review* and *Plan anyway* are its actions.

## 6. Order of work

| | What | Built by | Needs |
|---|---|---|---|
| 1 | Who builds and reviews a draft, on the daemon (I4) | Factory | |
| 2 | The same choice on a thread's plans card, on the daemon (I4) | Factory | 1 |
| 3 | The summary and the decisions of a draft, on the daemon (I2, I3) | Factory | 2 |
| 4 | Saved questions, on the daemon (I8–I12) | Factory | 3 |
| 5 | Reading issues and their comments, and closing them (I19, I21, I22) | Factory | 4 |
| 6 | The recipe by hand, on the daemon (I13, I16–I20) | Factory | 5 |
| 7 | The review page and the picker (I1, I4–I7) | Sonnet | 1, 2 |
| 8 | The summary, the decisions and the questions on screen | Sonnet | 3, 4, 7 |
| 9 | The Issues page and the recipe's settings (I23) | Sonnet | 6, 8 |
| 10 | Starting by label and by schedule (I14, I15) | Factory | 9, and a trial on about five real issues |

## 7. Not included

- Approving, merging or building anything without a person.
- Writing to an issue beyond the one note I21 allows.
- Choosing for the person when a question stays unanswered.
