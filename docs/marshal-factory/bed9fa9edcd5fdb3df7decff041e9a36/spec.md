# Factory skill for outside agents: from a feature request to submitted plans

Status: approved 2026-12-23.

## Problem

An outside agent such as Claude Code or Antigravity can already reach the factory over MCP. Knowing how to use it
well lives in one long conversation. Someone who wants the same result has to work out four things alone: how to
connect, how to turn a request into a spec, how to write plans the factory's workers can build, and how to submit
them.

Marshal has skills for the middle parts (`brainstorming`, `marshal-writing-plans`, `factory-authoring`). They name
Marshal's own tools and hand off to its own executor, so another agent cannot follow them as they are.

## Outcome

A person tells their agent "let's build X with the factory". The agent asks what it needs to, agrees a design, writes
a spec and plans, and submits them as drafts. The person approves the drafts in the Studio.

## Design

### The skill

- **D1. One skill, `marshal-factory`, in the open `SKILL.md` format.** A short `SKILL.md` gives the flow and its
  gates. Four guides beside it are read when their step is reached: `connect.md`, `shape.md`, `plan.md` and
  `submit.md`. Both agents read this format.
- **D2. It names no agent's own tools.** It says "ask the person one question at a time" or "search the code", and
  each agent uses what it has. The only tools it names are Marshal's MCP tools.
- **D3. The flow has three gates, and each needs the person's yes:** the design, the written spec, and the dry run.
  A small change to something that already exists may join the first two.
- **D4. Shape.** Read the code before asking. Ask one question at a time, only about what the code cannot answer.
  Offer two or three approaches with a recommendation. Say what will not be built. Show screens as mock-ups when the
  work is visual.
- **D5. Plan.** The rules are those of `marshal-writing-plans`: signatures for everything new, exact code only where
  order, placement or the text itself matters, every name checked at the base commit. It adds what the factory needs:
  - one plan is one pull request, and can be reviewed alone;
  - a plan names the plans it needs, and says when two must not run together;
  - every task ends with a command that proves it.
- **D6. Submit by reference.** The spec and plans are committed on a branch and pushed, and the submission names the
  commit. The agent says which branch it will push before it pushes. It then does a dry run, shows the result as one
  list, and submits on the person's yes. Text goes inline only when there is no branch the factory can read.
- **D7. It stops there.** It reports each draft's title, link and any refusal, and points to the Studio for approval.
  It never approves, queues, merges, or steers a worker.

### Connecting

- **D8. `marshal mcp setup claude-code` and `marshal mcp setup antigravity`** do the whole setup from inside a
  project. The command lists what it will change, asks once, and then:
  1. creates an MCP client on the local daemon and grants it this project: read, create drafts and edit drafts;
  2. saves the credential under `~/.config/marshal/mcp/`, readable only by the user;
  3. registers the server with the agent, keeping its other servers;
  4. installs the skill in the agent's own user-level skill folder.
- **D9. The grant holds the line, not the skill's wording.** The client cannot approve, queue, operate or merge,
  whatever an agent decides to try. A person can widen it in the Studio.
- **D10. It is safe to run again.** A second run keeps the credential, adds the current project's grant if it is
  missing, and updates the skill. It never narrows or widens a grant that exists. `--print` shows the steps and
  changes nothing.
- **D11. The skill ships inside the `marshal` binary**, so it matches the factory it was built with. `connect.md`
  says how to update it.
- **D12. It is not installed in `~/.agents/skills`.** Marshal reads that folder too, and would load a second copy of
  its own rules.

### Finding the right project

- **D13. `factory_projects` also answers each project's name and its repository**: the folder's name, and where its
  `origin` remote points, as `github.com/owner/repo`. Today it answers an id and its capabilities, so an agent with
  two projects cannot tell them apart. It never answers a path on the host, or a credential held in a remote's URL.
- **D14. The skill matches the checkout's git remote to a project.** With no match it asks the person, and never
  guesses.

### Keeping it current

- **D15. A test keeps the planning rules in step.** The sections of `plan.md` that come from `marshal-writing-plans`
  must be the same text, apart from a short list of replacements for Marshal's own tool names. A change to one fails
  the test until the other follows.

## Non-goals

- Watching, unsticking or reviewing items after submission. That will be a second skill, and needs controls an
  outside client does not have today.
- Setting up a machine that reaches the factory over SSH. `connect.md` gives the manual steps:
  `ssh box marshal mcp --credential-file PATH` as the server's command.
- A Claude Code plugin or marketplace entry, and other agents. The skill folder is portable, so either can come later.
- Changing Marshal's own skills.

## Acceptance

- On a machine with a daemon, one command connects each agent, and `factory_projects` then names the project.
- Running the command twice changes nothing the second time. An agent's other MCP servers are untouched.
- The new client is refused when it tries to approve or queue.
- In a repository with a small feature request, each agent asks its questions, writes a spec and at least two plans
  with a need between them, does a dry run, waits, and submits. Nothing is submitted without a yes.
- The submitted plans pass the factory's plan check, or name what is missing.

## Delivery

1. `factory_projects` answers names and the repository (D13).
2. The skill, embedded, with its currency test (D1-D7, D11, D14, D15).
3. `marshal mcp setup` (D8-D10, D12). Needs 2.
4. A trial of the whole flow with both agents, and corrections to the skill.
