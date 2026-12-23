# Writing plans for the factory

A plan is built by a worker that has the repository, the plan and the spec, and nothing else from this conversation.
It cannot ask you what you meant.

## Split the work

- **One plan is one pull request.** It leaves the project working and can be reviewed alone.
- Prefer a few whole plans over many thin ones. Each plan costs a build, a review and a merge.
- **Needs:** a plan that uses another's work names it, and starts from it. Do not add a need only to keep an order.
- **Not alongside:** two plans that would rewrite the same code should not run together. Say so, or join them.
- Keep one kind of work in each plan. A server change and the screen that shows it are usually two.
- Large visual work needs its mock-ups in the spec, and a task that looks at the rendered screens.

## Shape of a plan

Write each to a file beside the spec, for example `docs/<feature>/plans/<date>-<key>-plan.md`:

- **Header:** goal, spec, key, needs, and the commit you checked it against.
- **Non-goals.**
- **Assumptions:** each existing file and symbol the plan relies on, and what it does today.
- **Contracts:** every new or changed function, method, type and constant, with its signature.
- **Tasks,** in order. Each has a goal, its files, its steps, its tests by name with what each proves, and a command
  that verifies it. A task touches one package or module.
- **Final verification:** the repository's own format, lint, build and test commands.

## How much code to write

Write the least that leaves the executor nothing to decide. There are three
levels:

- **Signature** — always, for everything new. It goes in Contracts. A name
  alone leaves the executor to guess arguments, results and error behavior,
  and that is where a correct-looking plan gets built wrong.
- **Prose with verified anchors** — the default for the body of a change. Name
  the function to edit, the distinctive text or symbol to edit beside, and
  what the code does afterwards. Confirm each anchor by searching the code before you write it into the plan.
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

## Check it before you submit

- Does every named file and symbol exist at the commit in the header, or is it something the plan creates? Look each
  one up on the target branch, not in a checkout with other work in it.
- Could a worker finish each task without making a design decision?
- Does each test state the input that matters, and would it fail without the change?
- Is every decision in the spec covered by a task in some plan?
- Do the verification commands run here?
