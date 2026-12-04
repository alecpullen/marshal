# External agents

Date: 2026-12-01. Plan 1 of [design.md](design.md). This document configures an
agent by hand. Plan 2 adds the Studio's picker, settings and thread; until then
an agent is reached through `session/new`'s `externalAgent`
(`internal/acp/session.go`).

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
  when they relocate it). A session bound to it then refuses its turns and names
  the agent; no other agent takes over (D3). Its history still reads.
- **A project's permission.** `marshal agents revoke [dir]`. A project whose
  `.marshal/config.toml` is trusted needs no permission, and revoking does not
  take that trust away: trust is given and withdrawn in Marshal itself.
- **A value given to an agent.** Delete it from that entry's `env` or
  `env_pass`; it is kept only in the user config.
- **A session's binding.** It is stored with the session, and deleting the
  session deletes it (`internal/db/external_agent.go`).
- **An agent's sign-in.** Sign out with the agent's own command. Marshal holds
  no credential, so it has none to withdraw.
