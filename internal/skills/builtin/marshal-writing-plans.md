---
name: marshal-writing-plans
description: Author a written implementation plan for inline (non-SDD) execution from an approved spec — decompose the design into ordered, self-contained tasks with exact files, a signature for every new declaration, exact code only where placement or order matters, prose with verified anchors for the rest, and verification commands. Use after brainstorming approves a spec, when not using the /sdd pipeline. The plan is executed task-by-task with marshal-executing-plans after user approval.
risk: read_only
---

# Marshal Plan Writing (non-SDD)

Use this skill after `brainstorming` has produced an approved spec (in the
repo's spec location, default `docs/specs/`) and the work will be executed inline rather than through the
`/sdd` pipeline. You are authoring a plan, not implementing source changes.
The output is a plain Markdown plan that `marshal-executing-plans` — or a
human — executes task-by-task.

## Required workflow

1. Read the approved spec first (repo's spec location, default `docs/specs/`). The design must be
   locked before a plan is written — never propose a plan before the design
   is approved.
2. Inspect the repository before naming files, symbols, tests, or commands.
   Never invent an anchor: every path, symbol, and verification command in
   the plan must be verified to exist (or be something the plan creates).
   Check each one on the branch the work will start from, at the commit the
   header names, not in whatever checkout you happen to be in. When the plan
   builds on work that has not merged, check that work's commit and name it
   in the header.
3. Decompose the approved design into self-contained `## Task N: <title>`
   sections, ordered so dependency-defining tasks come first (see
   `work-decomposition` for finding the seams).
4. Give every task the same shape:
   - **Goal** — one sentence: what exists when this task is done.
   - **Files** — the exact paths touched.
   - **Steps** — the concrete edits, in order, at the level of detail
     "How much code to write" gives.
   - **Verify** — the exact command(s) that prove it, and the expected
     outcome. A task without a runnable verification is not a task.
5. Keep tasks independently verifiable and committable: the executor runs
   one task's verification and commits it before starting the next
   (`<plan-slug>: task N — <task title>`). A task is one reviewable unit.
   Tasks run sequentially by default. Mark a task `Parallel-safe with: Task
   N` only when the two share no files and neither consumes the other's
   output.
6. Header the plan with the goal, non-goals, assumptions, the base branch
   or commit it was authored against, and a link to the spec file. Add a
   **Contracts** section that declares every new function, method, type,
   interface and constant the plan creates, unexported ones included, as real
   declarations in the project's language, not prose. Give each one a doc
   comment that says what it answers and what it does when it cannot, and the
   file it lives in. Declare a changed signature the same way. Test functions
   are named in their task instead. Each task can then be briefed with only
   its own section plus the contracts it uses.
7. Tail the plan with a final full-project verification using the
   repository's own build, test, lint and format commands (from AGENTS.md
   or equivalent) and integration notes.
8. Write the plan to the plan location named in the repo instructions, defaulting to `docs/plans/YYYY-MM-DD-<topic>-plan.md`. By default,
   do NOT commit it — the plan is a durable local artifact. Only commit it
   if the repo's own conventions (AGENTS.md, `.gitignore`) explicitly say
   such artifacts are committed; check those conventions first, and never
   `git add -f`. A plan that lives only in chat dies with the context.
9. Self-review the plan against the checklist below, then present it for
   user approval before any execution.

## How much code to write

Write the least that leaves the executor nothing to decide. There are three
levels:

- **Signature** — always, for everything new. It goes in Contracts. A name
  alone leaves the executor to guess arguments, results and error behavior,
  and that is where a correct-looking plan gets built wrong.
- **Prose with verified anchors** — the default for the body of a change. Name
  the function to edit, the distinctive text or symbol to edit beside, and
  what the code does afterwards. Confirm each anchor via `symbols` (find /
  definition / hover) or `repo.search` before you write it into the plan.
- **Exact code** — only where the exact text carries a decision that prose
  would lose:
  - order matters: a check that must come before another, a lock and what it
    covers, steps that must survive a crash between them;
  - placement matters: one branch of a long function, and why not the next;
  - the text is itself the contract: a wire field, a config key, a SQL
    migration, a regular expression, a message a test or a person reads.

  Give the few lines that carry the decision, not the function around them.

Do not write code for simple edits, wiring, boilerplate, or test bodies. It
takes longer to write and review than it saves, and it goes stale when the
base moves.

The executor applies exact code verbatim; prose steps may be adapted to the
actual file contents.

### Prose steps are instructions, not design

The executor — often a subagent with a cold context, sometimes on a less
capable model — implements prose steps; it does not decide them. A prose
step still states the decision:

- **Name the change.** Say which function changes, what it does after the
  change, and which new helpers it gains, with their signatures. "Replace the
  separate paths with one managed launch" is design. "In `runShellCommand`,
  call `JobManager.Launch(ctx, spec)` and return
  `continuationResult(info)` when `WaitForeground` reports `WaitEndExpired`"
  is an instruction.
- **Name the tests.** List each new test function and the one behavior it
  asserts, with the input that matters. "Cover startup, reload and resume"
  is not a test list. Leave the body to the executor, and name an existing
  fixture to reuse when there is one.
- **Keep it small.** A prose task touches one package (or module) and its tests, plus
  at most a wiring line elsewhere. Split anything larger. The executor stops
  for user input whenever a prose task spans packages without pinned
  decisions.
- **Audits are not implementation.** Steps such as "audit…", "ensure…",
  "inspect and document…", or "record evidence…" have no concrete output.
  Do the audit while authoring and write its result into the plan as
  concrete edits, or move it to the final verification task.

This is the difference from `marshal-sdd-plan-authoring`, which encodes
exact `marshal.patch` / `marshal.run` operations for the `/sdd` pipeline.
Choose the pipeline up-front: if the whole plan is exact-patch mechanical,
route to `marshal-sdd-plan-authoring`; if it needs model judgment, prose
steps are the point.

## Plan self-review

Before presenting the plan, run this checklist:

- Every task self-contained and independently verifiable?
- Cold-executor test: could an agent given only this task's section, the
  Contracts section, and the repository finish it without making a design
  decision? If not, make the decision in the plan.
- Every new or changed function, method, type and constant declared in
  Contracts, with its signature?
- Every block of exact code there because order, placement or the text itself
  matters? Cut the others down to prose.
- Every `Parallel-safe with` marker true (no shared files, no consumed
  output)? Unmarked tasks run sequentially.
- Every anchor verified to exist at the base commit the header names?
- Declarations and code blocks valid in the project's language?
- Verification commands correct per AGENTS.md?
- No placeholders or TBDs?
- Contradicts nothing in the spec?

Fix any finding before proceeding.

## User approval gate

Present the written plan for review. Only after a "yes" from the user, hand
off to `marshal-executing-plans` — or stop if the user wants to execute
later or manually. Never start executing before the plan is approved.

## Red flags

- "Task 3: implement the feature" — steps must be concrete enough that a
  fresh context could execute them without re-deriving the design.
- A task with 10+ files and two lines of code. That is a design summary;
  split it and pin its decisions.
- Steps that tell the executor what to consider, audit, or ensure rather
  than what to write.
- Later tasks that depend on "the API Task 2 introduces" without
  Contracts spelling it out.
- Invented symbols, test names, or commands. Verify or cut.
- Tasks that cannot be verified alone ("builds on task 2's untested state").
- One giant task — that is not a plan, it is a todo list with extra steps.
- Starting implementation because "it's quicker now". The plan is the
  artifact; execution is a separate, gated step.
- A new helper named in a step but missing from Contracts.
- Whole functions, simple edits or test bodies written out in the plan.
- Prose anchors that were not checked before being written into the plan.
- Tasks with neither verification commands nor clear done-criteria.
