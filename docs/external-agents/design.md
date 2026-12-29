# External agents — design

Date: 2026-12-01. Status: approved 2026-12-01, with plan 1 and the choices under
[Decided by the user](#decided-by-the-user).

Authored against `main` at `f253e166`.

Plans:

| # | Plan | Status | Needs |
|---|---|---|---|
| 1 | [An external agent runs a Marshal session](plans/2026-12-01-ea-1-engine-plan.md) | approved 2026-12-01 | — |
| 2 | [Agents in Studio: Settings, the picker, the thread](plans/2026-12-01-ea-2-studio-plan.md) | approved 2026-12-01 | 1, and its live check |
| 3 | [Install from the ACP registry](plans/2026-12-01-ea-3-registry-plan.md) | approved 2026-12-01 | 2 |
| 4 | External agents as factory workers | to write, after the factory-ready plan's first real run | 2 |
| 5 | [Plan first is a thread; the planner is retired](plans/2026-12-01-ea-5-plan-first-plan.md) | approved 2026-12-01 | 2, and the factory-ready plan |
| 6 | External agents in workspace containers | to write, after the live check | 2 |
| 7 | Mid-turn steering, and images in prompts | to write, after the live check | 2 |

Plans 3 to 7 do not depend on each other.

## The gap

A user cannot add an ACP agent to Marshal, or run one, from the Studio.

- **No registry.** The one hook is `MARSHAL_CLAUDE_ACP_ADAPTER`
  (`web/bridge/planner_service.go:37`, deleted by plan 5): one absolute path per
  daemon, with no arguments. `daemonEnv` (`cmd/marshal/daemon.go:698`) does not
  carry it into the installed service.
- **No sessions.** A spawn (`contract.SpawnRequest`) names no agent, and every
  session is a `marshal acp` child.
- **No factory workers.** `SpawnFactoryWorker` (`web/bridge/factory_workers.go:52`)
  starts a Marshal agent.
- **A planner nobody can return to.** There is no list route, the Studio holds
  planners in memory (`shell.dart`, `_planners`, deleted by plan 5), and resume
  is not built.

## Decided by the user

On 2026-12-01 the user chose:

1. **An external agent runs inside a Marshal session**, not in the bridge. This
   revises the [2026-11-15 worker design](../studio-fleet-factory/claude-acp-worker-design.md),
   which put it behind the bridge's `WorkerBackend`.
2. **The planner becomes a normal thread.** Its snapshots and factory handoff
   stay. Its conversation half and the environment variable are retired.
3. **Adding an agent** offers three ways: agents detected on the host, a custom
   command, and install from the public ACP registry.
4. **The live check is a plan task.** Nothing has run against a real Claude
   adapter. Plan 1 ends with a check the user runs.
5. **Claude Code stays unmodified, and users sign in to it themselves.** Marshal
   takes no part in an agent's sign-in (D8).

## Why inside a session

The bridge reads a worker through a session's own surfaces. A factory turn, for
example, reads `session/stack` before and after the prompt and takes the last
`final` node as the report (`factoryFinal`, `factory_workers.go`). Threads,
permissions, questions, diffs, worktrees, merge, resume and the TUI do the same.
`WorkerBackend` has none of these, so the 2026-11-15 design would have needed a
second version of each.

All of them read `session.State`, and one interface fills it: `service.Runner`
(`internal/acp/service/turns.go:17`), whose only required method is
`Run(ctx, goal) error`. Two places choose it: `Runtime.TurnRunner`
(`internal/app/turns.go:23`) and `newTurnManagerFor` (`internal/acp/host.go:224`).

So an external agent is a second `service.Runner`. It drives the agent over ACP
and writes the agent's work into the session. The bridge, the Studio and the TUI
need to know only which agent a session uses.

```
Studio / TUI / factory
        │  Marshal's ACP (unchanged)
   marshal acp ── session.State, worktree, permissions, transcript
        │  service.Runner
   internal/extagent.Engine
        │  standard ACP v1 over stdio
   claude-agent-acp · codex-acp · gemini · opencode · any command
```

## Evidence

Gathered on 2026-12-01. What was read and what was run are kept apart.

**Read: the official Claude adapter.** `@agentclientprotocol/claude-agent-acp`
0.113.0, from its published package. It was not run.

- It serves ACP v1 to a v1 client, and v2 only when asked.
- Its releases attach standalone executables that need no Node.js, with the
  Claude CLI beside them. `CLAUDE_CODE_EXECUTABLE` selects another CLI.
- It advertises `loadSession`, and `close`, `delete`, `fork`, `list` and
  `resume` under `sessionCapabilities`.
- Its modes are `default`, `acceptEdits` and `plan`, then `auto` and
  `bypassPermissions` only when they are allowed. The bridge's planner requires
  `bypassPermissions` or `default` by name, so it cannot drive another agent.
- It asks `session/request_permission` with options whose `kind` is
  `allow_once`, `allow_always` or `reject_once`.
- **It asks its questions only of a client that declares form elicitation.** The
  bridge's planner sends empty `clientCapabilities`
  (`worker_acp.go`, `handshake`, deleted by plan 5), so it would never be asked
  one.
- Mid-turn steering is an extension, `_session/steering`.
- Without a client terminal capability, it advertises no login method.
- It runs the program `CLAUDE_CODE_EXECUTABLE` names before any other
  (`claude-cli.js`), and says it may be installed with `--omit=optional`, which
  leaves out the SDK's copy of the Claude CLI. A program named this way gets a
  session's settings on its command line, and must be recent enough for the SDK
  it is driven by: an old one fails at the start of a session.
- It has a `--hide-claude-auth` flag, described in its source as for an
  integration that "must never bill a claude.ai subscription, except a Claude
  Enterprise plan". Some integrators therefore run it without subscriptions.

**Run: OpenCode.** `opencode acp` 1.18.18, already installed here, with a
throwaway home. `initialize` and `session/new`, with no prompt. It answered protocol 1,
`loadSession`, `promptCapabilities`, and `close`, `fork`, `list` and `resume`. It
opens a session signed out, offers no `modes`, and offers `build` and `plan` as a
config option.

**Run: Gemini CLI.** `gemini --acp` 0.43.0, the same way. Signed out, `session/new`
fails with -32000, `Gemini API key is missing or not configured.` With a made-up
`GEMINI_API_KEY` in its environment it opens a session, and needs no
`authenticate`. Its modes are `default`, `autoEdit`, `yolo` and `plan`. So an agent
other than Claude can need a key in its environment (plan 2).

**Read: the ACP registry.**
`https://cdn.agentclientprotocol.com/registry/v1/latest/registry.json`,
version 1.0.0, lists 46 agents, each by `binary`, `npx` or `uvx`. The Claude
entry's binaries carry a `sha256` per platform.

**Read: Anthropic's terms.**

- [Agent SDK overview](https://code.claude.com/docs/en/agent-sdk/overview):
  "Unless previously approved, Anthropic does not allow third party developers
  to offer claude.ai login or rate limits for their products, including agents
  built on the Claude Agent SDK." Menus may say "Claude Agent", or "Claude" in a
  menu labelled "Agents". "Claude Code" is not permitted.
- [Legal and compliance](https://code.claude.com/docs/en/legal-and-compliance):
  developers may not collect, store or intermediate Claude.ai credentials. The
  page also says the rules do not prevent "an end user from signing in to the
  unmodified Claude Code binary with their own Claude subscription, including
  where a platform hosts Claude Code".
- The same page, on products that preinstall or run Claude Code: it "must be
  installed and run as published by Anthropic, and customers may not remove,
  disable, or restrict any authentication method built into it", each end user
  authenticates with their own credential, and doing so "requires agreeing to our
  Commercial Terms of Service", unless agreed otherwise. It says nothing about
  one program starting a user's own installed copy.

D8 follows from these. They are quoted, not interpreted by a lawyer; see
[Open questions](#open-questions).

## Decisions

### D1. The engine is agent-side

`internal/extagent` holds the ACP client, the process and the engine. It lives
in the agent. `web/` stays standard library only and never spawns an external
agent. An external agent's process is the child of the `marshal acp` that holds
its session, and ends with it.

### D2. Agents are user-global configuration

`[external_agents.<name>]` in the user's config holds a command, arguments, an
environment and its modes. A project file never sets it: a repository must not
choose a program that runs on the user's machine. A project file that has the
table keeps it on disk and gets a diagnostic, as `[skills] prefer_shared` does.

The name is `external_agents` because `agents` and `custom_agents` already mean
model bindings for roles.

### D3. A session's agent is fixed when it is created

`session/new` takes `externalAgent`. The session row records it, with the
agent's own session id, so `session/load` and `session/resume` come back to the
same agent. `/new` inside a runtime keeps the agent and starts a fresh
conversation with it. An agent that is no longer configured refuses the turn and
names itself; no other agent takes over.

### D4. Marshal answers the agent's permission requests

The agent is kept in a mode where it asks, and Marshal decides.

- Each request is translated into a policy call, and the session's own rules
  answer it: a deny rejects, an allow allows once, and a confirm becomes an
  ordinary approval. Auto approves what it approves for a Marshal agent.
- Marshal answers with `allow_once` and `reject_once` only. A standing answer
  lives in Marshal's rules, not in the agent's.
- Ask mode rejects every write and every command that is not a proven read.
- The user's denylist applies to commands an agent asks about.
- An operation whose target Marshal cannot see is treated as outside the
  workspace, so Act does not allow it silently.
- **Ask needs a mode.** Nothing in ACP makes an agent ask, so an agent with no mode
  configured for asking first does not run in Ask.
- An agent's modes are read from `modes` or from a config option, whichever it
  gives.
- A request to change the agent's own mode is refused. Claude offers its
  `bypassPermissions` mode this way.

**What this does not do.** It is not a sandbox. An agent asks only about what its
own configuration makes it ask about: a user's own `allow` rules in
`~/.claude/settings.json` act without asking. And Marshal reads a command as if it
runs at the workspace root, where an agent's shell may have moved since. The
Studio says this where an agent is added (plan 2), and only a workspace container
(plan 6) confines one.

### D5. The user allows external agents in each project

Amended 2026-12-01, and approved again. The first text gated a turn on
`State.Trusted()`. That is wrong: it reports whether the project's
`.marshal/config.toml` is trusted, so it is false for every project that has none,
and a headless session can never change it. The engine would have refused almost
everywhere.

An external agent loads the project's own settings and hooks, and one driven by a
program does not ask its own "do you trust this folder?" question first. So
Marshal asks it.

- A project is allowed when its `.marshal/config.toml` is trusted, or when the
  user has allowed external agents there. Otherwise the turn is refused, naming
  the command that allows it.
- The permission is one per project root, for every external agent, kept in
  `agent-projects.json` beside the trust store. It lets an agent run. It does not
  apply the project's Marshal config, hooks or plugins, and trust still does not
  come from the Studio.
- It is given by `marshal agents allow [dir]`, and from plan 2 by the Studio,
  where starting an agent in a project for the first time asks. A person in the
  Studio can already open a shell there, so the permission adds no power to the
  one who gives it. No agent, MCP client or container can give it.
- A worktree of the project is the project. A checkout the bridge makes for a
  registered repository is not, until plan 4 says whose permission covers it.

### D6. A turn is never sent twice

A turn whose process died is reported with an unknown outcome and is not resent.
The next turn starts the process again and loads the agent's session. An agent
that cannot load one starts a new conversation, and the transcript says that the
agent does not remember what came before.

### D7. The environment is chosen, not inherited

An external agent gets a short list of ordinary variables (`PATH`, `HOME`, the
locale, the temporary directory, XDG and the SSH agent), the names in
`env_pass`, and the values in `env`. `ANTHROPIC_API_KEY` is not on the list, so a
key exported for Marshal's own use does not quietly change how the agent bills.
The Studio names variables to pass, and can neither read nor write a value.
A value an agent needs, such as an API key, is kept in the keychain (plan 2), given
to that agent's process alone, and never answered to a client. The Claude entry
has none: it signs in with the user's own `claude` (D8). A user who wants no
keychain can choose a file only they can read; Marshal never chooses it for them.

### D8. The user's own Claude Code, unmodified, signed in by the user

- **The program is the user's.** The Claude adapter's release carries a copy of
  the Claude CLI beside it. Marshal never runs that copy. The `claude` entry sets
  `program = "claude"` and `program_env = "CLAUDE_CODE_EXECUTABLE"`: the engine
  finds the user's installed `claude`, hands the adapter its path, and refuses the
  turn when there is none. It never falls back to another copy.
- **Marshal ships no Claude Code.** It does not download, bundle, copy, patch,
  wrap or update it. Plan 3 does not install the Claude entry.
- **The user signs in with `claude` itself**, in their own terminal. Marshal
  offers no login, opens no login page, stores and reads no token, and declares
  no login capability to the agent.
- **Nothing is restricted.** Marshal never sets a variable or a flag that hides or
  disables a way of signing in. D7 leaves `ANTHROPIC_API_KEY` out only so a key
  meant for Marshal is not used by surprise; a user who wants it names it in
  `env_pass`, and every sign-in `claude` has keeps working.
- **No usage is paid for or passed on.** The agent bills whoever signed in.
- When an agent answers that it needs signing in, the turn fails with the agent's
  own words and the program to run.
- The Studio labels the entry "Claude Agent", in plain text, with no logo.

Another agent signs in with its own program too, or takes a key the user gives it
(D7). Marshal starts no agent's login, and never calls `authenticate`.

### D9. Tool rows keep their own names

An external agent's tool calls are recorded as `ext.<kind>` (`ext.execute`,
`ext.edit`, …), so an audit never claims that Marshal's own tool ran. The
transcript's projection knows these names, and `ext.execute` reads as a command.

### D10. Marshal's own models stay available

A session with an external agent still holds a Marshal runner when a provider is
configured. Titles, `/review`, custom agents and swarms keep using it. A machine
with no provider at all can still run external agents.

Exit analysis refuses: it grants temporary access to a runner Marshal controls,
and an external agent is not one.

## What each later plan decides

Scope only. Each is written once the plan before it has been approved, because it
names what that plan creates.

### Plan 2 — Agents in Studio

[Written](plans/2026-12-01-ea-2-studio-plan.md). It settled that an agent's key is
kept in the keychain and Claude takes none, that a fixed set of agents is known
(five since Antigravity was added), that a test opens a session and sends no prompt, that the composer asks D5's
question, and that only a person's own start uses an external agent.

Implemented: the five `config/*` methods and the six `/api/external-agents`
routes, spawning on an agent, Settings › Agents, the composer's Agent chip and
D5's question, thread headers and project defaults, and `scripts/dev-sign.sh`.
Its hands-on run has not been made — no external agent was installed on the
machine it was written on — and is [hands-on.md](hands-on.md), the Studio's
counterpart of plan 1's [live-check.md](live-check.md). Because rows 3 and 5 of
that check decide whether an agent asks before it acts, the catalog's four
agents are all offered pending it; a row that fails is recorded as a result and
the catalog corrected.

### Plan 3 — Install from the registry

[Written](plans/2026-12-01-ea-3-registry-plan.md). It settled that only a binary with
a checksum installs, that Claude and any archive that carries `claude` do not, that
nothing is fetched until a person asks, that a person confirms one exact version,
address and checksum, and that the previous version is kept.

Implemented: `internal/agentregistry` (the registry, its cache, this machine's
platform, the download and unpack, and the installed versions), the five
`config/*` methods in `internal/acp/agent_registry.go`, the six
`/api/external-agents/registry…` routes and their client methods, and the audit
events `external_agent_installed`, `external_agent_rolled_back` and
`external_agents_changed`. Installed agents live in
`<data dir>/agents/<id>/<version>/`, and the registry is cached in
`<data dir>/agents/registry.json`. The Studio's `Browse agents` sheet is task 9.
Its hands-on run has not been made either, and is rows 14 to 25 of
[hands-on.md](hands-on.md).

### Plan 4 — Factory workers

Superseded in part by [the external-agent implementer
spec](../external-agent-implementer/feature-spec.md) (D1, D7) and [the
external-agent reviewer spec](../external-agent-reviewer/feature-spec.md)
(V1–V8). Both the implementer and the reviewer are built.

- The agent is a route, not a field of its own (D1):
  `{"agent": "claude", "options": {"model": "haiku"}}` in `implementerRouting`,
  `reviewerRouting` or `followUpReviewerRouting`, set on a work item its draft, a
  retry or `set_route`, and carried, compared and journalled as any route is. The
  item names an entry of the user's own config, as a conversation does; nothing
  freezes the agent's command into the approval. Project defaults, an escalation
  fallback and the bulk change refuse an agent (D2, D3).
- `SpawnFactoryWorker` passes the agent and its options, and the project root its
  checkout works for, for either role. A reviewer on an agent needs a mode for
  asking first and runs in Ask with the build-and-test grant; report parsing,
  revision checks and the dirty-reviewer refusal are unchanged, because they read
  the session. The check a start makes runs again at the worker's start (D4), and
  changing the route starts a new worker (D9); a parked reviewer is reused only on
  the agent the next review's route names (V8).
- Marshal's subagent settings do not reach an external agent's worker: none are
  sent to it and its prompt has no delegation section (D7), and preflight does not
  ask for the snapshot a Marshal worker binds. Report structuring still runs on a
  Marshal model (V7, D8): the implementer's approved pool or route, the reviewer's,
  then the follow-up reviewer's, asked in that order. External agents are passed
  over, a model named twice is asked once, and a provider with no usage left moves
  the report to the next model at once; when none names a model, the host's own
  implementer slot answers, then its default model.

### Plan 5 — Plan first is a thread

[Written](plans/2026-12-01-ea-5-plan-first-plan.md). It settled that a planning thread
is an ordinary agent in Ask, in its own worktree when the project can have one; that
the plan is the agent's last answer, edited and frozen by the person; that a handoff
without files binds no base commit and one with files is refused when the branch has
moved; and that the planner is removed, its blobs and unfinished trees kept.

Implemented: `plan: true` on a spawn starts a planning thread on the project's agent
or the one chosen, in Ask whatever the project's defaults are, isolated when
`isolationSupport` says the project can host a worktree; its first prompt is
`web/bridge/plan_prompt.go`'s preamble and then what the person typed, which is also
the thread's title. `web/bridge/plan_snapshot.go` captures the plan the person edited
and the files they selected against the worktree's recorded starting commit, and hands
that record to the factory: `POST /api/agents/{id}/plan/snapshots`, its `GET`, and
`…/{snapshotId}/handoff`. A handoff with no files carries no snapshot, and one with
files is refused at once — 409, `plan_base_moved` — when the target branch has moved.
The Studio's model is `app/lib/src/model/plan_handoff_model.dart`, its sheet
`app/lib/src/ui/thread/plan_handoff_sheet.dart`, and the header's control in
`app/lib/src/ui/thread/thread_header.dart`. The planner is removed; its snapshots,
its blobs and the working trees its records do not call `ended` stay, and nothing but
the person removes them. Its hands-on run has not been made, and is rows 26 to 37 of
[hands-on.md](hands-on.md).

### Plan 6 — Containers

- An agent's binary comes from the workspace image. Its credentials reach the
  container through the workspace's own secrets, never by mounting the host's
  home.
- Egress rules name the hosts an agent needs.

### Plan 7 — Steering and images

- A queued message reaches a running turn where the agent supports it. Claude's
  is the extension `_session/steering`.
- Images, where `promptCapabilities.image` is advertised.

## Non-goals

- Rendering an agent's own nested subagents as Marshal subagents.
- An external agent as a role inside a swarm or an `/sdd` run.
- Passing Marshal's MCP servers, skills or memories to an external agent. It
  reads the repository's own instructions.
- ACP v2, which its own documentation calls a preview.
- Exposing `marshal acp` to other editors, which exists and is unchanged.

## Open questions

1. **Anthropic's terms, what is left.** D8 keeps Marshal on the side of the line
   that the published pages describe as allowed. Two things they do not answer are
   recorded, not resolved: the adapter is built on the Agent SDK, whose own page
   restricts offering claude.ai login or limits in "agents built on the Claude
   Agent SDK"; and the Commercial Terms condition above is written for products
   that run Claude Code. The adapter's `--hide-claude-auth` flag shows that at
   least one integrator reads the first as excluding subscriptions; D8's rule
   against restricting a way of signing in keeps Marshal from setting it. Neither
   blocks a plan. They matter to a user who
   distributes Marshal or runs it for other people, and a written answer from
   Anthropic is the only thing that settles them.
2. **What real Claude turns look like.** Plan 1's live check answers it: tool-call
   shapes, whether questions arrive, whether `session/load` restores a session
   after the process is killed, and how usage is reported.
3. **Cost.** An agent's reported usage is shown, but a subscription has no price
   per token. Whether budgets should count it is plan 2's to propose.
