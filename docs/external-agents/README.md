# External agents

Date: 2026-12-01. Plans 1, 2, 3 and 5 of [design.md](design.md). An agent is
named in the user config by hand, as below, or added from the Studio's
Settings › External agents, which writes the same entry for you. [hands-on.md](hands-on.md)
is the run a person makes in a real Studio to check what this page and plans 2,
3 and 5 promise.

## What it is

`[external_agents.<name>]` in the user config names a program that speaks ACP v1
on its standard input and output. A session created with that name runs its
turns on the program: its text, reasoning, tool calls, plan, questions,
permission requests and final answer appear where a Marshal agent's do, so
every existing client shows and answers them (`internal/extagent/`). The
session's binding — the agent, and the agent's own session id — is kept in the
session row, so `session/load` and `session/resume` come back to the same agent
(D3).

Marshal's own models stay available for titles, `/review`, custom agents and
swarms when a provider is configured, and a machine with no provider at all can
still run an external agent (D10). Exit analysis refuses for such a session: it
grants temporary access to a runner Marshal controls, and an external agent is
not one.

The table is user-global, as `[providers]` is. `internal/app/config` clears it
from a project file before the merge, leaves the text on disk and reports
`[external_agents] in the project config is ignored; it belongs in the user
config` (`internal/app/config/layers.go`, `diagnostics.go`). A repository must
not choose a program that runs on the user's machine (D2).

## Plan first

"Plan first" in the composer starts a **planning thread** on the project's
agent: the agent a project's own settings name as its default, Marshal's own
`marshal` when they name none, or the one the composer's Agent chip names. It is
an ordinary agent in every other way — its own session, its own worktree when
the project can have one, listed, resumed, answered in Needs you and steered as
any other thread — and differs in three things:

- **It starts in Ask**, so it changes nothing until the person changes the mode
  in the thread. Its first prompt asks it to plan and to touch nothing
  (`web/bridge/plan_prompt.go`).
- **What the person typed is the request, and the thread's title.** The first
  prompt is a fixed preamble — plan the work; ask rather than assume a decision
  that is the person's; answer with the complete plan and nothing else, under
  `## Task 1: …` headings — then a blank line, then that request.
- **It is isolated when the project can be.** The worktree is the project's own,
  under `.marshal/worktrees`, and an agent's files are read from the commit that
  worktree started from, not `HEAD`, so a commit the agent makes does not change
  what a handoff sees. A project that cannot have a worktree — no `.git` at its
  root, or no git on the bridge's host — plans in place, and only documents can
  be handed off from it.

**Hand to the factory** in a planning thread's header, and in the thread's menu
on a narrow window, opens *Hand to the factory*: the plan as the agent last
answered it, editable, with one line of summary under it; an optional
specification; and, when the thread has a worktree with changes, the files it
changed with each one's added and removed lines. None is selected. **Freeze and
review** sends exactly that text and those paths to
`POST /api/agents/{id}/plan/snapshots`, and a path the capture refuses is named
with its reason, with **Review without them** or **Back** — nothing is dropped
silently. The handoff review that already exists then opens bound to what was
frozen, and approving it creates the work item. The planning thread stays as it
is, and can be handed off again.

- **A handoff with no files carries no snapshot.** Its text is bound by the
  approval's own hash, so anything merged in the meantime does not stale it.
- **A handoff with files is refused at once** — `409`, code `plan_base_moved` —
  when the target branch's head is no longer the commit those files were read
  from: `These files were changed against <commit>, and <branch> is now at
  <commit>. Bring the thread up to date and freeze it again, or hand off the
  plan without files.` The review offers **Hand off without files**, which
  freezes the same text with none and opens it again.
- **The plan the review shows is the frozen text**, never the field's later
  text. A newer answer is offered — *The agent has answered again.* with *Use
  its latest answer* — and never taken over an edit by itself.

### The planner this replaced

Before plan 5 a plan came from a planner: a program the bridge started beside
its agents, with its own routes, its own transcript and an environment variable
an installed service did not carry. It is removed, because a planning thread is
an ordinary agent and needs none of it. What it left on disk stays, and Marshal
never deletes it:

| path | what it holds |
|---|---|
| `<state>/planners/<id>.json` | one record per planner: its project, its `workspaceId`, whether it is `active` or `ended`, and the claim its owner holds |
| `<state>/planners/blobs/` | the content-addressed files its captures wrote; the factory's own seed reads them too |
| `<state>/planners/snapshots/` | the frozen snapshots a factory item was approved from |
| `<state>/work/<workspaceId>/` | the checkout that planner worked in |

`<state>` is the daemon's state directory, `$data_dir/daemon/state`
(`docs/dev-loop.md`). A prune keeps the tree of every planner whose record does
not say `ended` — it may hold edits nobody handed off, and no client can reach
it now — and a record it cannot read keeps every tree under `work/` that no
agent owns. The daemon names each kept tree once at startup. Nothing removes
them but the person.

## Adding an agent from the Studio

Settings › External agents on a host does what the rest of this page does by hand, and
writes the same `[external_agents.<name>]` entry (`PUT /api/external-agents`,
`web/bridge/externalagents.go`). It has three groups: **Configured**, the entries
that host holds; **On this machine**, the agents it found on that host's `PATH`;
and **Allowed projects**, D5's permissions.

Adding a found agent is two presses: its row, which opens it as the catalog
describes it, then **Add**. That fills a name, the command and the modes the
catalog knows. **Custom agent** is the same sheet with the fields empty, for a
command of your own. The catalog holds five agents — Claude Agent, Antigravity,
Codex, Gemini CLI and OpenCode — and offers them all pending the live check: a
row belongs there only when rows 3 and 5 of [live-check.md](live-check.md) pass
for it. Antigravity's column records what its trial covered; rows 2 and 5 are
still `not run` there, and no other agent's check has been run.

**Test** starts the agent, opens one session and sends no prompt
(`POST /api/external-agents/probe`, bounded at 60 seconds, one test at a time).
It answers the agent's own name, version and program path, whether it is signed
in, and the modes it offers. The two mode menus are pills until a test has run,
because nothing else asks an agent what modes it has.

An entry's keys are set in the same row: a value goes one way and is never shown
again. Claude takes none — it signs in with your own `claude` (D8) — and its row
says so instead of drawing an empty list.

What each refusal means:

| refusal | what it says | what to do |
|---|---|---|
| a row marked **Needs attention** | `<title> was not found: <command>`, or `<title> needs the <program> program, which is not installed.` | install the program there, or fix the entry's command (`internal/acp/external_agents.go`, `agentProblem`) |
| `agent_unknown` | `<name> is not configured.`, or the entry's own problem in the resolver's words | add it in Settings › External agents; the same words are why a turn would be refused |
| `agent_not_allowed` | `<title> may not run in <project> yet.` | answer the composer's question with **Allow and start**, or run `marshal agents allow` |
| `agent_workspace` | `<title> runs on this machine only. This project's agents run in a workspace.` | start it in a project with no workspace; containers are plan 6 |
| `agent_unsupported` | `This daemon's marshal cannot run external agents yet.` | the host's `marshal` is older than its bridge: update it. Settings › External agents says the same where its rows would be |
| `another test is running` | one test at a time on a host | wait for the first to finish |
| `<title> signs in with its own program, and takes no secret from Marshal` | a key was offered to an agent that needs none | nothing to set; sign in with its own command |
| `<title> needs you to sign in: <message>. Sign in with its own command, then try again.` | a turn failed at the agent's sign-in | sign in with that program, as [Signing in](#signing-in) says |
| `external agent "<name>" is not configured` | a turn on a session whose entry was removed (D3) | add it back under the same name; no other agent takes over |

Where permissions are kept:

- **An agent's entries.** The user config's `[external_agents.<name>]` table
  (`~/.config/marshal/config.toml`, or `MARSHAL_CONFIG_DIR`/`XDG_CONFIG_HOME`).
  Never a project file (D2).
- **A project's permission.** `agent-projects.json` in the data directory beside
  the trust store (`internal/trust/agents.go`): one entry per project root, for
  every external agent. `marshal agents allow`/`revoke` and the composer's
  question (`PUT /api/external-agents/projects`, which takes only a project the
  daemon holds) write it; a trusted project config needs none.
- **An agent's keys.** The OS keychain, service `marshal`, item
  `marshal:agent:<agent>:<NAME>`, or with `[credentials] agent_keys = "file"`
  the file `<data dir>/agent-keys.json` (`internal/extagent/secrets.go`). A value
  never crosses to a client: the Studio writes one and can only ever read a
  name.
- **A project's default agent.** The project's own settings document, which the
  Studio's project page writes (Project › Defaults › Agent, "The program a new
  agent starts on"). The composer's Agent chip opens on it, and
  Marshal's own is `marshal`, which overrides any default.

## Installing from the ACP registry

Settings › External agents has **Browse agents**, which lists what the ACP registry
publishes and installs one on the host whose Settings are open (D1, D2, plan 3).
The registry is
`https://cdn.agentclientprotocol.com/registry/v1/latest/registry.json`. It is run
by the protocol's maintainers, not by Marshal, and Marshal reads it through that
host's daemon (`GET /api/external-agents/registry`,
`web/bridge/externalagents.go`).

What Marshal installs, and what it does not:

- **A binary with a checksum for this machine.** That is the only kind that
  installs. Its files are unpacked under the data directory, and an ordinary
  `[external_agents.<name>]` entry is written for it — the same table this page
  writes by hand, so nothing in the config marks it as installed. The name is the
  registry's name lower-cased, with `-2` and so on when it is taken. Its modes
  are the catalog's when Marshal knows the agent; otherwise it has none, and Ask
  refuses until you test it and choose.
- **`npx` or `uvx` only: run by hand.** Marshal neither runs nor installs one,
  because such an entry resolves code from the network every time it starts. The
  sheet gives you `npm install -g <package>` or `uv tool install <package>` to
  copy, and **Custom agent** adds the program afterwards.
- **No checksum for this machine: not installed.** The sheet says the registry
  gives none, so Marshal cannot tell that it got the right file, and names the
  repository.
- **Claude: never installed** (D8). Its release carries a copy of the Claude CLI,
  and Marshal runs the copy you installed and signed in to. An archive that
  carries its own `claude`, whatever its entry is called, is refused for the same
  reason — checked on the files it unpacks, not on the name.
- **Nothing built for this machine: not installed.** The sheet lists the
  platforms it does have.

**Test** is on the new agent's row as soon as it is installed, and behaves as it
does for any agent.

### What the checksum proves

It comes from the same file as the address, so it says one thing: the bytes are
the ones the registry named. It catches a download that is not that file — a
release that changed after it was listed, a transfer that broke, a download host
that was compromised. It does not catch a compromised registry: whoever changes
an address there changes its checksum with it. And it says nothing about what the
program does. The sheet's words therefore never say "verified" or "safe": they
say that Marshal checked the download is the one the registry lists, that it has
not checked what the program does, and that it will run on that host as you.

No publisher signature is checked and nothing is scanned. An entry Marshal cannot
check is listed with what to do by hand, not installed.

### Nothing is fetched until you ask

Marshal makes one request of its own: a `GET` of the registry's address, carrying
`User-Agent: marshal` and, when it already has a copy, `If-None-Match` with that
copy's ETag. No cookie, no other header, and no redirect followed; 30 seconds and
4 MiB at most (`internal/agentregistry/registry.go`). The registry's host answers
it, and learns what any web server learns from a request: that this machine's
Marshal asked, and when. A download is a separate request, made only for a
version you confirmed, to the address the sheet showed you.

Opening Settings › External agents, or the sheet, sends nothing. There is no background
refresh and no update check at startup; **Show the registry**, and **Refresh**
after it, are the requests that fetch.

### Where the files are

`<data dir>` is `MARSHAL_DATA_DIR`, or `$XDG_DATA_HOME/marshal`, or
`~/.local/share/marshal` (`internal/app/config/locations.go`).

| path | what it holds |
|---|---|
| `<data dir>/agents/<id>/<version>/` | one installed version: the unpacked files, and `marshal-install.json` |
| `marshal-install.json` in it | the id, version, address and checksum that were confirmed, the command inside the tree, the checksum of the program as it was unpacked, and when it was installed |
| `<data dir>/agents/registry.json` | the last registry fetched, with its ETag; `0600` |
| `<data dir>/agents/.staging` | a download in flight; the next install clears it |
| `<data dir>/agents/install.lock` | one install at a time on this machine |

An install is all or nothing: a wrong checksum, a connection that broke, a
cancelled install or a daemon that quits leaves nothing under
`<data dir>/agents/<id>`. One install runs at a time, so a second press while one
is running is refused rather than queued. A download is bounded at 1 GiB and half
an hour, what it unpacks to at 3 GiB and 50 000 files, and it is refused before
any byte when the disk would be left with less than 1 GiB free
(`internal/agentregistry/install.go`).

### Updates, and going back

An update is offered and never applied by itself: the row says **Update to
<version>**, and the press keeps what you set for the agent — its label, modes,
keys and variables — and keeps the version you had. **Go back to <version>**
returns to it in one press.

Several agents update themselves, which Marshal cannot stop. When an installed
program is no longer the one Marshal put there, the agent's row and its detail
say so, and **Test** reports it in the first line of what it found
(`This program has changed since Marshal installed it.`). The files are still the
agent's own; reinstalling is the answer if you did not expect the change.

### Removing one by hand

**Remove** in Settings › External agents deletes the entry, and deletes its installed
versions unless another entry's command is in one of them. Without the Studio,
delete the entry's `[external_agents.<name>]` table from the user config, then
delete its directory:

```
rm -rf "<data dir>/agents/<id>"
```

Nothing else refers to that directory: the entry is what makes the agent
configured, and a session bound to a removed agent refuses its turns by name
(D3). `<data dir>/agents/registry.json` can be deleted too — it is a cache, and
the next **Show the registry** writes a fresh one. The entry itself is in
`~/.config/marshal/config.toml`, or `MARSHAL_CONFIG_DIR`/`XDG_CONFIG_HOME` when
they relocate it.

## Choosing its model and effort

The adapter offers config options; Marshal reads the two whose category is
`model` or `thought_level` and calls them agent options. The permission mode is
not one of them: the agent option never changes the mode, and the mode stays
Marshal's own setting.

A choice belongs to one session and is stored with it, under its own key in
`session_state`, so a running turn never overwrites it. It is applied to the
agent before the next prompt, in the order the agent lists its options, and what
the agent answers after each change is what the next one is checked against — a
model can change which effort levels exist. A choice made while a turn runs
applies from the next one, and a session with no choice runs on the agent's own
settings. A choice the agent stops offering does not stop the turn: the turn
runs on what the agent has and a system message says so by name.

Marshal remembers the options each configured entry last offered in
`<data dir>/agent-options.json` (no secret and no account detail), so a
conversation can be started with a choice before the agent has run. The record
comes from the entry's last session or last test, and is forgotten when the
entry's command or arguments change or the entry is removed.

A session on an external agent names the agent's model, and its effort when it
has one, wherever Marshal shows the route it answers on; Marshal's own route is
never shown for it, and nothing is named before the agent has said. The ACP
methods are `session/agent_options` and `session/set_agent_option`; the Studio
reaches them through `GET` and `POST /api/sessions/{id}/agent-options`, and a
start's first choices travel as `agentOptions` on `POST /api/agents`. The two
methods also serve a session on Marshal's own agent
(`docs/session-model-choice/`): one `model` option and, when the current model
has an effort control, one `effort` option whose `""` value is Default. A
factory work item's session answers an empty list and refuses the POST with 409
because its item decides its model; an option or value the session does not
offer is refused naming it, and a daemon too old to know the call answers
unsupported.

## The table

| key | meaning |
|---|---|
| `label` | the name a client shows; the agent's own name when it has none |
| `command` | the program: a name found on `PATH`, or an absolute path |
| `args` | its arguments |
| `env` | values given to this agent's process alone, kept in the user config |
| `env_pass` | names in Marshal's own environment that this agent's process is given |
| `program`, `program_env` | a program of the user's own that `command` needs, and the variable that hands it the absolute path; both are set or neither is |
| `ask_mode`, `act_mode` | the agent's mode when the session is asking first, and when it is acting |

A name is lower-case letters, digits and dashes, at most 32 characters
(`^[a-z0-9][a-z0-9-]{0,31}$`). `command` and `program` are a name or an absolute
path; a relative path with a separator is refused, so an entry never depends on
the directory Marshal was started from. `Config.ExternalAgent`
(`internal/app/config/types.go`) names what is wrong with an entry, and a turn
that uses one is refused with those words.

An entry's `env` values are user-global config and are not exposed to the
Studio: `Env` is never encoded to JSON, so no client and no browser is given a
value to read or write. The Studio names variables to pass, and can neither read
nor write a value (D7, plan 2).

## Claude

```toml
[external_agents.claude]
label = "Claude Agent"
command = "claude-agent-acp"
program = "claude"
program_env = "CLAUDE_CODE_EXECUTABLE"
ask_mode = "default"
act_mode = "default"
```

`claude-agent-acp` is the ACP adapter. `program` and `program_env` are D8: they
hand the adapter the user's own installed `claude`, and the turn is refused when
there is none. `default` is the mode Claude asks in, so both the asking and the
acting session run in it; Marshal's policy is what decides each request (D4).

The entry has no `env`: Claude signs in with the user's own `claude`, not with a
key Marshal holds.

## OpenCode

```toml
[external_agents.opencode]
label = "OpenCode"
command = "opencode"
args = ["acp"]
ask_mode = "plan"
act_mode = "build"
```

OpenCode `1.18.18` offers no `modes`; it offers `build` and `plan` as a config
option named `mode`, and `session/set_config_option` changes it. `plan` is the
mode it asks in and `build` the one it acts in.

## Antigravity

```toml
[external_agents.antigravity]
label = "Antigravity"
command = "agy"
args = ["acp"]
ask_mode = "default"
act_mode = "default"
dir = "/home/you/.local/share/marshal/agent-accounts/antigravity/main"
```

`agy` speaks ACP v1 itself. Marshal runs it from a folder of its own (G1),
`<data dir>/agent-accounts/antigravity/main`, never from the person's folder,
so none of their rules, skills, servers or settings reach it. Adding it in
Settings › External agents gives it that folder; sign in once with `marshal
agents login antigravity`, which prepares the folder and runs
`agy acp --login --gemini-dir <dir>/.gemini`. An account of it uses its own
folder the same way, and cannot be named `main`.

Before every start Marshal writes the folder's strict settings (G2), keeping any
other key: `"toolPermission": "strict"`, `"allowNonWorkspaceAccess": false` and
an empty `"permissions"` (a saved `allow` is removed). Marshal never runs it in
`auto` or with `--dangerously-skip-permissions`, and refuses an entry whose args
set `--gemini-dir`, `--app-data-dir` or that flag. Its tool calls are judged by
Marshal's rules: the command is read from `CommandLine`, its steps become the
session's plan, and its MCP calls are told apart from another server's. Marshal
gives it its tool server under a name of its own (`marshal-` and eight random
hexadecimal digits), because Antigravity renames the client's server when a
project or the person already has one called `marshal`.

It is not fenced: servers in a project's own `.agents/mcp_config.json` start
with the session, whatever the settings say. Allow it only in a project whose
files are trusted (G7).

`dir` is set by Marshal; a value a client sends is ignored.

Google's terms do not let people share one account, so a new entry is limited
to its owner from the moment it is added (G3): only that person can start it or
send messages on it, and the owner may turn the limit off as for any
sign-in. Added where Marshal cannot tell who is asking, it has no limit. Its
Claude and GPT models are listed with the others in every picker and are never
suggested, recommended or a default for factory work (G4). Its two quotas are
kept apart (G5): using up the Claude and GPT windows does not hold Gemini work.
An allowed project's own `.agents/mcp_config.json` servers start with it (G7).

## Accounts

One agent can hold several sign-ins: an account is a name, the person it belongs
to and a folder of its own under `<data dir>/agent-accounts/<agent>/<account>`.

```
marshal agents account add claude sam --label Sam --person sam@example.com
marshal agents login claude sam
```

`login` runs the agent's own sign-in program in this terminal with
`CLAUDE_CONFIG_DIR` set to the account's folder and passes no arguments. Each
account is listed after its agent as `claude@sam` and works wherever an agent is
named. `marshal agents account remove claude sam` stops offering it and keeps
its folder, because it holds a person's sign-in and conversations;
`marshal agents list` shows each account under its agent.

Three limits can be turned on; all are off by default. They keep people apart in
normal use and are not a lock: everything runs as one user on this machine, so
anyone who can use the Studio could reach another person's sign-in on purpose.

- **Only the owner sends messages on an account.** Antigravity is added with
  this on, limited to the person who added it. Set `ownerOnly` with
  `marshal agents account add ... --person LOGIN --owner-only`, or on a sign-in
  through the account and owner routes (including the agent's own sign-in,
  `PUT /api/external-agents/{name}/owner`). Others can still read the
  conversation, and the owner is matched without case. Marshal's own turns
  ignore the limit. Limiting needs a trusted identity header; otherwise it is
  refused, because nobody could send. Approval of work whose implementer or
  reviewer names a limited sign-in is allowed only to its owner; a pool leaves
  such a route out for work its owner did not approve, and approved work keeps
  going if the limit is turned on later.
- **A provider takes only some people's work.** `people` in a provider budget
  (`[factory]` host settings) lists the logins whose approved work may use that
  provider. Empty is everyone's. It is applied when work is approved: routes to
  that provider are skipped, a pool left with no route is refused, and a pinned
  route to it is refused. Work already approved keeps the routes it froze, and
  the daemon's own socket (the owner) uses every provider.
- **A project's Claude work uses the approver's account.** Setting a project's
  `agentAccount` to `approver` moves each external agent route to an account of
  that agent that belongs to the person approving: the account named when it is
  theirs, else the agent's own sign-in when it is theirs, else their first
  account by name. Options are kept. An approver with no account there is told
  so and nobody else's account is used. A hand-chosen route change keeps the
  account it names, and the draft keeps the account it stated.

## Allowing a project

An external agent loads the project's own settings and hooks, and one driven by
a program does not ask its own "do you trust this folder?" first. So Marshal
asks it (D5):

```
marshal agents allow [dir]
```

`dir` defaults to the working directory and is resolved to its repository's
root, canonicalized, so a project reached through a symlink is the project that
was allowed, and a worktree of the project is the project. The command prints
the root it allowed. `marshal agents revoke [dir]` takes it back, and
`marshal agents list` prints the projects external agents may run in. Both verbs
are idempotent; an unknown verb prints the usage and exits 2
(`cmd/marshal/agents.go`).

The permission is one per project root, for every external agent, kept as
`agent-projects.json` in the data directory beside the trust store
(`internal/trust/agents.go`). A project whose `.marshal/config.toml` is trusted
needs no permission. The permission lets an agent run; it does not apply the
project's Marshal config, hooks or plugins, and trust still does not come from
the Studio. No agent, MCP client or container can give it.

From the Studio, the first start on an external agent in a project asks instead
(`Allow and start` / `Not now`, EA-2 task 11), and Settings › External agents lists the
projects that are allowed, with **Stop allowing**. Either way the same file
changes: `PUT /api/external-agents/projects` takes only a project this daemon
holds, so a browser cannot permit a directory nobody added.

A turn in a project that is not allowed is refused before anything starts, with
`marshal agents allow <project root>` in the message.

## Building with one in the factory

The factory can build a work item on an external agent: the implementer route
names one instead of a model.

```json
{"agent": "claude", "options": {"model": "haiku", "effort": "low"}}
```

`agent` is an entry of your own `[external_agents]` table, as a conversation
names one, and `options` are the agent's own first options for the worker's
session (option id to value). A route names an agent or a model, never both.
It is set per work item: in a draft's `config.implementerRouting`, on a retry,
or with `set_route` (`factory_act`). A project's factory defaults, an escalation
fallback route and the bulk change that re-points every item in flight refuse an
agent.

A work item can also be reviewed by an external agent: its two reviewer routes,
`reviewerRouting` and `followUpReviewerRouting`, each take a model or an external
agent in the same shape, chosen the same way and independently, so the first
review can run on Claude and the later ones — or the reverse — on a model. A
reviewer agent must have a mode for asking first; an agent without one is refused
before approval and again at the start. It runs in Ask with the build-and-test
grant: tests, builds and scripts that write outside the checkout run without
asking, while edits, commands that write into the checkout and requests to change
mode are refused. An agent acts without asking on what its own settings allow — a
person's own `allow` rules in `~/.claude/settings.json`, for example — which is
why the checkout is checked afterwards as it is for any reviewer: a review whose
checkout moved to another commit is invalid, and files the review changed are
named in its summary and reset. A parked reviewer is reused only when it runs on
the agent the next review's route names; otherwise a new reviewer starts.

The structuring of a report still runs on a Marshal model: the first of the
implementer's, reviewer's and follow-up reviewer's routes that names one, with
that role named, and when none does the host's implementer slot and then its
default model. An item is refused when none of these exists.

The project must be trusted or allowed for external agents (see above), and the
item must run natively on this machine; an agent is refused in a workspace, and
an option the agent has listed and does not offer is refused by name. The same
check runs again when the worker starts, because a permission can be withdrawn
in between. A worker runs in a checkout under the daemon's state directory: its
session is told which project it works for, and the project's permission is what
lets the agent run there, so nobody is asked to allow the checkout.

Marshal's subagent settings do not apply to an external agent's worker: none are
sent to it, and its prompt has no delegation section. Every implementer runs in
Act without Auto, on an agent and on a Marshal model alike: work in its checkout
needs no answer, and work outside it asks a person. A route change never turns
Auto on. This is a check of commands, not a sandbox: a shell command that writes
outside the checkout in some other way is not noticed. A change to the agent or
its options starts a new worker, as a route change already does.

A host's pool, the priority lists on the Order page, may also hold an agent
route such as `agent:claude/haiku`, with `thinking` as the agent's effort. This
is for builds only: an implementer's start chooses the agent when the pool
offers it and it has room, and keeps that worker on it for its life. When the
agent runs out, a new implementer on another route takes the round, and the
unfinished commits and changes in the first worker's checkout are carried into
its checkout. A project must be trusted or allowed for the route to be used;
otherwise the route is left out of the approval, and the pool's other routes
stand. See
[`docs/provider-lists/feature-spec.md`](../provider-lists/feature-spec.md).

A Claude worker loads the repository's own `CLAUDE.md`, settings and skills, and
not the person's own settings, plugins, hooks, memory or MCP servers, because
nobody is there to answer for a tool Marshal cannot see into. What a worker
needs belongs in the repository.

## What answering its requests does and does not protect

The agent is kept in a mode where it asks, and Marshal decides, from the
session's own policy (D4):

- Each request is translated into a policy call, and the session's rules answer
  it: a deny rejects, an allow allows, and a confirm becomes an ordinary
  approval that you see and answer. Auto approves what it approves for a
  Marshal agent.
- Marshal answers `allow_once` and `reject_once` only. A standing answer lives in
  Marshal's rules, not in the agent's.
- Ask mode rejects every write and every command that is not a proven read.
- Your denylist applies to commands an agent asks about.
- An operation whose target Marshal cannot see is treated as outside the
  workspace, so Act does not allow it silently.
- An agent with no `ask_mode` does not run in Ask at all: nothing in ACP makes an
  agent ask, so the mode is what makes asking happen.
- A request to change the agent's own mode is refused in every mode, with Auto.
  Claude offers its `bypassPermissions` mode this way.

It is not a sandbox:

- An agent asks only about what its own configuration makes it ask about. A
  user's own `allow` rules — in `~/.claude/settings.json`, for example — act
  without asking, and Marshal never hears of them.
- Marshal reads a command as if it runs at the workspace root. An agent's shell
  may have changed directory since, which Marshal cannot see.
- The agent's process is your user's process, with your files and your network.
  Only a workspace container confines one (plan 6).

## Marshal's tools

An ordinary session's agent is given one MCP server, named `marshal`, beside the
person's own servers, plugins and skills (`internal/app/external_tools.go`). It
carries what an agent cannot do for itself:

| Tools | For |
|---|---|
| `factory_projects`, `factory_defaults`, `factory_list`, `factory_get`, `factory_status`, `factory_health`, `factory_queue`, `factory_activity`, `factory_transcript`, `factory_timeline` | What is being built, and why something stopped |
| `factory_create_draft`, `factory_submit_plans`, `factory_update_draft` | Turning what it found into work for the factory |
| `project_history`, `project_history_read` | Searching this project's earlier transcripts |
| `project_lessons` | The saved lessons: what people have asked for and what is known about this project |

It is not given file, search, shell, Git, todo or question tools: its own do
those. The server's own instructions tell it to read the lessons before
starting, to search the project's history, and to offer large work to the
factory; `factory_create_draft` with `dryRun: true` checks a plan first. A
factory worker's agent does not have the person's own servers, plugins and
skills (see *Building with one in the factory*).

**Access is the session's.** A credential enrolled for an external agent covers
that session's project, follows the project's Marshal access settings, and ends
with the session. No setting widens it past the list above: answering,
approving, operating and merging are refused by the daemon, and a draft the
session did not create cannot be changed by it. Reads run; creating or changing
a draft follows the session's mode and rules, so in Ask nothing is created and
in Edit the Studio's usual approval card asks first. An older daemon that does
not answer the enrollment with the narrowed access is refused rather than given
the full access.

**A server of the person's own named `marshal` is replaced.** Because the server
Marshal passes on `session/new` carries that name, it takes the place of a
server the person configured as `marshal`, and their other servers stay. That
this works is proved for Claude; another agent's catalog entry says it takes the
name only after the same check passes (`docs/external-agents/live-check.md`).
If Marshal's own tool server cannot start, the name `marshal` is still taken and
a line in the transcript says Marshal's tools are missing, so the machine-wide
credential from `marshal mcp setup` does not come back in an ordinary session.

## What the agent's environment is

An agent is given, in order, later entries replacing earlier ones (D7):

- `PATH`, `HOME`, `USER`, `LOGNAME`, `SHELL`, `LANG`, `LC_ALL`, `LC_CTYPE`,
  `TMPDIR`, `TERM`, `SSH_AUTH_SOCK`, `XDG_CONFIG_HOME`, `XDG_DATA_HOME`,
  `XDG_CACHE_HOME`, `XDG_STATE_HOME`, `XDG_RUNTIME_DIR`, when set;
- each name in `env_pass`, when set;
- each value in `env`.

The program's own path is added last, from `program`, so nothing can replace it.
Nothing else is passed: no `MARSHAL_*` name and no provider key reaches an agent
unless `env_pass` names it. `ANTHROPIC_API_KEY` is therefore not on the list, and
a key exported for Marshal's own use does not quietly change how an agent bills.
A variable an agent needs, such as Gemini CLI's `GEMINI_API_KEY`, is named in
`env` or `env_pass` (`internal/extagent/process.go`).

## Signing in

Marshal starts no agent's login, calls no `authenticate`, opens no login page
and stores no token (D8). It declares no login capability to the agent, and sets
no variable or flag that hides or disables a way of signing in.

For Claude that means:

- The adapter's release carries a copy of the Claude CLI beside it, and Marshal
  never runs that copy. `program = "claude"` names your own installed `claude`;
  it is found on `PATH` or at an absolute path, and its path is handed to the
  adapter as `CLAUDE_CODE_EXECUTABLE`. There is no second place to look.
- Install the adapter without that copy, so the two cannot be confused:
  `npm install -g --omit=optional @agentclientprotocol/claude-agent-acp`.
- Sign in by running `claude` yourself, in your own terminal.

When an agent answers that it needs signing in, the turn fails with the agent's
own words and the program to run: `<title> needs you to sign in: <message>. Sign
in with its own command, then try again.` Another agent signs in with its own
program, or takes a key you give it through `env` or `env_pass`.

## Undoing each of these

- **An agent.** Delete its `[external_agents.<name>]` table from the user config
  (`~/.config/marshal/config.toml`, or `MARSHAL_CONFIG_DIR`/`XDG_CONFIG_HOME`
  when they relocate it), or press **Remove** in Settings › External agents, which writes
  the same deletion and drops its keys. A session bound to it then refuses its
  turns and names the agent; no other agent takes over (D3). Its history still
  reads.
- **A project's permission.** `marshal agents revoke [dir]`, or **Stop allowing**
  on its row in Settings › External agents. A project whose `.marshal/config.toml` is
  trusted needs no permission, and revoking does not take that trust away: trust
  is given and withdrawn in Marshal itself.
- **A value given to an agent.** Delete it from that entry's `env` or
  `env_pass`; it is kept only in the user config.
- **An installed agent's files.** **Remove** deletes them with the entry, or
  `rm -rf "<data dir>/agents/<id>"` does it by hand — see
  [Removing one by hand](#removing-one-by-hand).
- **A session's binding.** It is stored with the session, and deleting the
  session deletes it (`internal/db/external_agent.go`).
- **An agent's sign-in.** Sign out with the agent's own command. Marshal holds
  no credential, so it has none to withdraw.
