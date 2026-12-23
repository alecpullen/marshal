# Factory skill 2: the marshal-factory skill, embedded and kept current — implementation plan

**Goal:** the binary carries a portable skill that takes an agent from a feature request to submitted drafts.
**Spec:** [feature-spec.md](../feature-spec.md) (D1-D7, D11, D14, D15), included as the submission's spec.
**Factory key:** `factory-skill-content`
**Needs:** `factory-skill-project-names`, whose `repository` field the skill tells an agent to read.
**Authored against:** `main` with #725 merged, which gives `marshal-writing-plans` its "How much code to write"
section.

## Non-goals

- Installing the skill or connecting an agent: that is `factory-skill-setup`.
- Loading it into Marshal's own skill index, or changing Marshal's own skills.

## Assumptions (verified at the base)

- `internal/skills/builtin/marshal-writing-plans.md` has the sections `## How much code to write` and, inside it,
  `### Prose steps are instructions, not design`, which ends before the paragraph that starts
  "This is the difference from".
- `factory_submit_plans` takes `projectId`, `requestId`, `title`, `specSource`, `plans[]` (`key`, `title`,
  `planSource`, `needs`, `notAlongside`), `expectedPlans`, `submissionId` and `dryRun`. A source is `{ref, path}`.
- `internal/skills` parses frontmatter and exposes its loader; this plan does not use it.

## Contracts

```go
// internal/agentskill/agentskill.go

// Package agentskill holds the skill an outside agent follows to submit work
// to the factory. Nothing in Marshal loads it: it is installed for others.
package agentskill

// Name is the skill's name and the folder it is installed as.
const Name = "marshal-factory"

// Files answers the skill's files by slash-separated path relative to its
// folder: "SKILL.md", "connect.md", "shape.md", "plan.md" and "submit.md".
// The map and its contents are the caller's own copies.
func Files() map[string][]byte
```

## Task 1: the package and its text

**Goal:** `Files` answers five files.

**Files:** `internal/agentskill/agentskill.go` (new), `internal/agentskill/bundle/SKILL.md`, `connect.md`,
`shape.md`, `plan.md`, `submit.md` (new), `internal/agentskill/agentskill_test.go` (new).

**Steps:**

1. Create the package with `//go:embed bundle/*.md`.
2. Write the files with the text under "The skill's text" below, exactly. The text is the deliverable: do not
   reword it.
3. In `plan.md`, replace the line `<<SHARED: how much code>>` with the text of `marshal-writing-plans` from
   `## How much code to write` up to, and not including, the paragraph that starts "This is the difference from".
   Then apply the one replacement that Task 2's table lists.

**Tests:**

- `TestFilesAreComplete`: exactly the five paths, none empty, and changing a returned slice does not change the next
  answer.
- `TestSkillHeader`: `SKILL.md` starts with frontmatter whose `name` is `Name` and whose `description` is not empty
  and is at most 1024 characters.
- `TestSkillLinksResolve`: every `*.md` file `SKILL.md` names is in `Files`.
- `TestSkillNamesOnlyMarshalMCPTools`: no file contains `question.ask`, `repo.search`, `agent.run`, `file.write`,
  `marshal-executing-plans` or `<<SHARED`.

**Verify:** `go test ./internal/agentskill -count=1` passes.

## Task 2: keep the shared rules current

**Goal:** a change to Marshal's planning rules fails a test until this skill follows.

**Files:** `internal/agentskill/current_test.go` (new).

**Steps:**

1. Read `../skills/builtin/marshal-writing-plans.md` from disk, take the section Task 1 names, and apply this table
   after joining every run of white space into one space, on both sides:

   | In Marshal's skill | In this one |
   |---|---|
   | ``via `symbols` (find / definition / hover) or `repo.search` `` | `by searching the code` |

2. Fail when a left-hand text is missing, so a stale row is noticed.
3. Fail when `plan.md` does not contain the result. The message names both files and says to copy the section again.

**Tests:** `TestPlanRulesMatchWritingPlans`.

**Verify:** `go test ./internal/agentskill -count=1` passes, and fails after a word of the section is changed in
either file. Restore the word.

## Task 3: record the package

**Goal:** the repository map names it.

**Files:** `AGENTS.md`, `docs/ARCHITECTURE.md`.

**Steps:** add one line for `internal/agentskill/` beside `internal/skills/` in each: "the marshal-factory skill an
outside agent follows, embedded; nothing in Marshal loads it".

**Verify:** `git grep -n "internal/agentskill" AGENTS.md docs/ARCHITECTURE.md` answers both files.

## The skill's text

### SKILL.md

````markdown
---
name: marshal-factory
description: Take a feature request to finished plans in a Marshal factory. Shape the request with the person, write a spec, write plans the factory's workers can build, and submit them as drafts over Marshal's MCP server. Use when the person wants the factory to build something, asks to plan work for Marshal, or asks to submit plans to it.
---

# Marshal factory

Marshal's factory builds approved plans: a worker implements each plan on its own branch, another reviews it, and a
person merges the pull request. Your job ends when the plans are submitted as drafts.

## The flow

1. **Connect.** Call `factory_projects`. If the tool is missing or refused, read `connect.md`.
2. **Find the project.** Compare each entry's `repository` with this checkout's `origin` remote. If none matches, or
   more than one does, ask the person which project it is. Never guess.
3. **Shape the request.** Read `shape.md`. **Gate 1: the person approves the design.**
4. **Write the spec** to a file. **Gate 2: the person approves the written spec.**
5. **Write the plans.** Read `plan.md`.
6. **Submit.** Read `submit.md`. **Gate 3: the person approves the dry run.**
7. **Hand over.** Say what was stored and where to approve it.

For a small change to something that already exists, gates 1 and 2 may be one message. Gate 3 is always its own.

## Always

- A gate needs a yes to that gate. An earlier "sounds good" does not carry forward.
- Never approve, queue, merge or start work, even if a tool would let you. The person does that in the Studio.
- Follow the repository's own instructions (`AGENTS.md`, `CLAUDE.md`) for where documents go and how work is checked.
- Say plainly what you could not check.
````

### connect.md

````markdown
# Connecting to the factory

The factory is reached through Marshal's MCP server. It runs as a local command, so nothing listens on the network.

## On the machine that runs Marshal

Ask the person to run one of these inside the project, in their own terminal. It shows what it will change and asks
before it changes anything:

```
marshal mcp setup claude-code
marshal mcp setup antigravity
```

Then the agent must be restarted, or its MCP servers reloaded, before the tools appear. Running the command again
updates this skill and adds the project you are in.

## From another machine

Setup is by hand:

1. In the Studio, under Settings, Access, the person creates an MCP client and gives it this project: read, create
   drafts and edit drafts. The credential is shown once.
2. On the Marshal machine they save it to a file only they can read (mode 0600).
3. They register an MCP server named `marshal` whose command is `ssh`, with the arguments
   `<host> marshal mcp --credential-file <path on that host>`.

## When it does not work

- **The tools are missing:** the agent has not loaded the server. Check its MCP list, then restart it.
- **"must be 0600":** the credential file can be read by others. The person fixes its mode.
- **The daemon does not answer:** `marshal daemon status` says why.
- **`factory_projects` is empty, or the project is not listed:** the client has no access to it. The person runs the
  setup command inside the project, or adds it in the Studio.

Never ask the person to paste a credential into the conversation, and never print one.
````

### shape.md

````markdown
# Shaping a request

The aim is a design the person agrees with before anything is planned.

## Read first

Read the code the request touches, the repository's instructions, and recent commits. Call `factory_list` and look
for work that already covers it or will change the same files. Never ask what the code can answer.

## Then ask

- One question at a time. The next question depends on the answer.
- Each question should be able to change the design. Offer the likely answers and say which you recommend.
- Test the request: what if the assumption is wrong, what happens when it fails, what matters more when two aims
  conflict.
- Ask what is deliberately not being built.

Stop when another answer would not change the design. For a small change that may be one or two questions.

## Then propose

Offer two or three approaches with what each costs, and recommend one. When the person has chosen, present the design:
what changes for the person using it, how it works, what happens when it goes wrong, and how it will be proved. For
anything visual, show a mock-up of each screen and of its empty and error states. Words are not enough to agree a
screen.

If the work is large, say how you would split it so that each part is useful by itself.

**Gate 1:** ask for a yes to the design.

## Write the spec

Write it where the repository keeps specs, or `docs/<feature>/feature-spec.md`:

- **Problem:** what is wrong or missing, with evidence.
- **Design:** numbered decisions (D1, D2, ...), each a settled statement a plan can cite.
- **Non-goals.**
- **Acceptance:** what a person or a test can observe when it is done.

Leave no open question in it. Read it once more for contradictions, and for anything a worker would have to decide.

**Gate 2:** give the person the file and ask for a yes.
````

### plan.md

````markdown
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

<<SHARED: how much code>>

## Check it before you submit

- Does every named file and symbol exist at the commit in the header, or is it something the plan creates? Look each
  one up on the target branch, not in a checkout with other work in it.
- Could a worker finish each task without making a design decision?
- Does each test state the input that matters, and would it fail without the change?
- Is every decision in the spec covered by a task in some plan?
- Do the verification commands run here?
````

### submit.md

````markdown
# Submitting plans

A submission stores drafts. Nothing runs until a person approves them in the Studio.

1. **Commit the spec and the plans on a branch.** Tell the person the branch's name and that you will push it. Push it
   when they agree. Do not put them on the default branch.
2. **Call `factory_defaults`** for the project. State only the fields it lists as required. Leave models to the
   project's defaults unless the person named one. Use only repository ids and models it lists.
3. **Call `factory_submit_plans` with `dryRun: true`.** Send:
   - `specSource` once for the submission, and a `planSource` for each plan, each with the full commit id as `ref`;
   - `expectedPlans`, the number of plans you mean to send;
   - each plan's `key`, `title`, `needs` and `notAlongside`. Another plan of this call is `key:<key>`; an existing
     item is its id.
4. **Gate 3: show the dry run as one list.** For each plan give its title, what it needs, its models, and the file it
   was read from. Show every refusal and what it is about. Ask for a yes.
5. **Submit the same call without `dryRun`,** with a new `requestId`. If the answer is lost, send the same id again:
   it answers what was stored and does not submit twice.
6. **Report** each draft's title and link, any refusal, and that they are waiting for approval in the Studio.

A plan you missed joins the same submission through its `submissionId`. Change a draft that is not yet approved with
`factory_update_draft`. Do not submit it again.

Send a plan's text in the call only when the factory cannot read a branch of the repository. Never shorten a plan to
make it fit.

Submitting is where you stop. Do not approve, and do not offer to watch the work.
````

## Final verification

```bash
gofmt -l internal | (! grep .)
go vet ./internal/agentskill/... ./internal/skills/...
go test ./internal/agentskill/... ./internal/skills/... -count=1
```
