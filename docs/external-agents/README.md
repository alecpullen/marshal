# External agents

Date: 2026-12-01. Plans 1, 2 and 3 of [design.md](design.md). An agent is named
in the user config by hand, as below, or added from the Studio's Settings ›
Agents, which writes the same entry for you. [hands-on.md](hands-on.md) is the
run a person makes in a real Studio to check what this page and plans 2 and 3
promise.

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

## Adding an agent from the Studio

Settings › Agents on a host does what the rest of this page does by hand, and
writes the same `[external_agents.<name>]` entry (`PUT /api/external-agents`,
`web/bridge/externalagents.go`). It has three groups: **Configured**, the entries
that host holds; **On this machine**, the agents it found on that host's `PATH`;
and **Allowed projects**, D5's permissions.

Adding a found agent is two presses: its row, which opens it as the catalog
describes it, then **Add**. That fills a name, the command and the modes the
catalog knows. **Custom agent** is the same sheet with the fields empty, for a
command of your own. The catalog holds four agents — Claude Agent, Codex, Gemini
CLI and OpenCode — and offers all four pending the live check: a row belongs
there only when rows 3 and 5 of [live-check.md](live-check.md) pass for it, and
that check has not been run.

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
| `agent_unknown` | `<name> is not configured.`, or the entry's own problem in the resolver's words | add it in Settings › Agents; the same words are why a turn would be refused |
| `agent_not_allowed` | `<title> may not run in <project> yet.` | answer the composer's question with **Allow and start**, or run `marshal agents allow` |
| `agent_workspace` | `<title> runs on this machine only. This project's agents run in a workspace.` | start it in a project with no workspace; containers are plan 6 |
| `agent_unsupported` | `This daemon's marshal cannot run external agents yet.` | the host's `marshal` is older than its bridge: update it. Settings › Agents says the same where its rows would be |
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
  Studio's project page writes (Project › Defaults › Agent, "The agent a new
  conversation starts on"). The composer's Agent chip opens on it, and
  Marshal's own is `marshal`, which overrides any default.

## Installing from the ACP registry

Settings › Agents has **Browse agents**, which lists what the ACP registry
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

Opening Settings › Agents, or the sheet, sends nothing. There is no background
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

**Remove** in Settings › Agents deletes the entry, and deletes its installed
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
(`Allow and start` / `Not now`, EA-2 task 11), and Settings › Agents lists the
projects that are allowed, with **Stop allowing**. Either way the same file
changes: `PUT /api/external-agents/projects` takes only a project this daemon
holds, so a browser cannot permit a directory nobody added.

A turn in a project that is not allowed is refused before anything starts, with
`marshal agents allow <project root>` in the message.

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
  when they relocate it), or press **Remove** in Settings › Agents, which writes
  the same deletion and drops its keys. A session bound to it then refuses its
  turns and names the agent; no other agent takes over (D3). Its history still
  reads.
- **A project's permission.** `marshal agents revoke [dir]`, or **Stop allowing**
  on its row in Settings › Agents. A project whose `.marshal/config.toml` is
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
