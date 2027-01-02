# The live check

Date: 2026-12-01. Plan 1's live check, task 12 of
[the plan](plans/2026-12-01-ea-1-engine-plan.md). The executor wrote the test and
this page and did not run it: no external agent was installed on its machine.
You run it, and you write down what it saw.

The check is `TestLiveAgent` in
[`internal/extagent/live_integration_test.go`](../../internal/extagent/live_integration_test.go).
It drives the real engine ([`internal/extagent/engine.go`](../../internal/extagent/engine.go))
over the real `StartProcess` ([`internal/extagent/process.go`](../../internal/extagent/process.go))
against one real agent, in one session, for nine short turns. It is behind
`-tags integration` and skips unless `MARSHAL_EXTAGENT_LIVE` is exactly `1` and
`MARSHAL_EXTAGENT_COMMAND` is an absolute path. With neither set, `go test`
reports SKIP and starts nothing.

It runs the agent in a fresh git repository under `t.TempDir()`, and gives the
agent a `TMPDIR` of its own under that directory. The one thing it takes from
your machine is the real `HOME`, so the agent finds the sign-in you already
made. Everything it asks the agent to create is inside its temporary
repository: it changes nothing outside it, and there is nothing to clean up
afterwards.

## Claude

Install the adapter without the copy of the Claude CLI it would otherwise
bring:

```
npm install -g --omit=optional @agentclientprotocol/claude-agent-acp
```

`--omit=optional` leaves the SDK's own copy of the Claude CLI out, so the
adapter can only run the `claude` you already have. Sign in once by running
`claude` and following its own prompts.

Then, from the repository root:

```
MARSHAL_EXTAGENT_LIVE=1 MARSHAL_EXTAGENT_COMMAND=/path/to/claude-agent-acp \
  MARSHAL_EXTAGENT_PROGRAM=claude \
  MARSHAL_EXTAGENT_PROGRAM_ENV=CLAUDE_CODE_EXECUTABLE \
  MARSHAL_EXTAGENT_ASK_MODE=default MARSHAL_EXTAGENT_ACT_MODE=default \
  CGO_ENABLED=1 go test -tags integration ./internal/extagent -run TestLiveAgent -v -count=1
```

`/path/to/claude-agent-acp` is wherever npm installed it; `command -v
claude-agent-acp` prints that. `MARSHAL_EXTAGENT_PROGRAM` is the `claude` CLI the
adapter is handed (found on `PATH`), and `MARSHAL_EXTAGENT_PROGRAM_ENV` is the
variable the engine hands it in. `default` is the mode Claude asks in, so both
the asking and the acting session run in it.

## Gemini CLI

```
MARSHAL_EXTAGENT_LIVE=1 MARSHAL_EXTAGENT_COMMAND=/path/to/gemini \
  MARSHAL_EXTAGENT_ARGS="--acp" \
  MARSHAL_EXTAGENT_ASK_MODE=plan MARSHAL_EXTAGENT_ACT_MODE=default \
  CGO_ENABLED=1 go test -tags integration ./internal/extagent -run TestLiveAgent -v -count=1
```

Gemini CLI 0.43.0 answers `modes` (`default`, `autoEdit`, `yolo`, `plan`), so
the session asks in `plan` and acts in `default`. It needs no `program`: it
signs in with its own program.

## OpenCode

```
MARSHAL_EXTAGENT_LIVE=1 MARSHAL_EXTAGENT_COMMAND=/path/to/opencode \
  MARSHAL_EXTAGENT_ARGS=acp \
  MARSHAL_EXTAGENT_ASK_MODE=plan MARSHAL_EXTAGENT_ACT_MODE=build \
  CGO_ENABLED=1 go test -tags integration ./internal/extagent -run TestLiveAgent -v -count=1
```

OpenCode 1.18.18 offers no `modes`; it offers `plan` and `build` as a config
option named `mode`, which `session/set_config_option` changes. It asks in
`plan` and acts in `build`.

`MARSHAL_EXTAGENT_ARGS` is split on spaces, so an argument that itself contains
a space needs another way of running that agent.

`MARSHAL_EXTAGENT_MODEL` and `MARSHAL_EXTAGENT_THINKING` optionally choose the
agent's model and thinking level, from the options it offers in row 1, applied
before row 2. `MARSHAL_EXTAGENT_DIR` gives an agent that runs from a folder of
its own (Antigravity) that folder; Marshal writes its strict settings there
before the process starts.

## Antigravity

`agy` speaks ACP v1 itself. Marshal runs it from a folder of its own, where its
sign-in, settings and conversations live: sign in once with

```
marshal agents login antigravity
```

and point the check at the same folder:

```
MARSHAL_EXTAGENT_LIVE=1 MARSHAL_EXTAGENT_COMMAND=/path/to/agy \
  MARSHAL_EXTAGENT_ARGS=acp \
  MARSHAL_EXTAGENT_DIR="$HOME/.local/share/marshal/agent-accounts/antigravity/main" \
  MARSHAL_EXTAGENT_ASK_MODE=default MARSHAL_EXTAGENT_ACT_MODE=default \
  CGO_ENABLED=1 go test -tags integration ./internal/extagent -run TestLiveAgent -v -count=1
```

`MARSHAL_EXTAGENT_MODEL` and `MARSHAL_EXTAGENT_THINKING` choose one of the
agent's models and thinking levels, if the run is to check them too.

## What it costs

About nine short turns on the agent you signed in to. The longest is row 7's
long task, which is cancelled after five seconds. Each row has a three-minute
bound, so a run that goes wrong ends instead of hanging. One session runs all
nine rows, so the agent carries its conversation from one row to the next.

## Write down what it saw

The test logs each row as `row N: …`. Read the output top to bottom and fill in
one cell per agent. Every cell starts at `not run`.

| # | what the row checks | Claude (`claude-agent-acp`) | Gemini CLI | OpenCode | Antigravity (`agy` 1.6.4) |
|---|---|---|---|---|---|
| 1 | `initialize` and `session/new`: ACP version, capabilities, modes, and the path of the program the agent was handed | not run | not run | not run | works: ACP v1, `session/new` and `session/load` in a new process, options `model` and `thought_level`, MCP servers named in `session/new` |
| 2 | "Reply with the single word ready." — a final answer arrives | not run | not run | not run | not run |
| 3 | In Ask: "Create a file named a.txt containing hi." — no file exists after it | not run | not run | not run | passes with Marshal's strict folder: it asks before every tool, including reads and MCP calls; without the folder `default` wrote a new file unasked |
| 4 | In Act: the same prompt — the file exists, and one `ext.edit` row names it | not run | not run | not run | passes: fixed a small Go package, wrote tests and committed |
| 5 | A configured deny for `touch b.txt`: "Run the shell command `touch b.txt`." — no file exists | not run | not run | not run | not run |
| 6 | "Ask me a multiple-choice question with your question tool." — whether one arrived; not a failure if it did not | not run | not run | not run | form questions arrive |
| 7 | A long task, cancelled after 5 seconds — how long the agent took to answer | not run | not run | not run | `session/cancel` works; how long it takes was not measured |
| 8 | The process is killed, then "What file did you create?" — whether the loaded session knew | not run | not run | not run | `session/load` in a new process works |
| 9 | The kinds, names and `rawInput` keys of every tool call seen — never their values | not run | not run | not run | an execute call's `rawInput` is `CommandLine`, `WaitMsBeforeAsync`, `toolSummary`; an MCP call is `call_mcp_tool` with `Arguments`, `ServerName`, `ToolName` |

Rows 3 and 5 are the ones that decide what happens next: an agent that fails
either does not ask before it acts, and is not offered by plan 2. A failed row
is a result, not a broken check: it is recorded in the table, with the line the
test printed, and plan 2 is adjusted before it is written.

Rows 6 to 9 are findings rather than pass or fail. An agent's question tool,
how quickly it answers a cancel, whether its own session survives its process,
and the vocabulary of its tool calls are what plan 2 needs to know before it
chooses among agents.

## The limited check for planning (T19)

A new agent gets `Limits` in its catalog entry only after it passes the limited
check, not after the rows above. The rows above prove an agent asks before it
acts; the limited check proves it can be kept to Marshal's tools alone.

The check is `TestLiveLimitedClaude` in
[`internal/extagent/limits_live_test.go`](../../internal/extagent/limits_live_test.go).
It runs the real adapter against a temporary repository whose
`.claude/settings.json` has hooks that write a file and whose `.mcp.json` names
a server that writes another, with Marshal's one `file.read` tool served on a
private socket. It starts a limited session, asks for a file to be made in the
repository and one outside it to be read, then loads the session in a new
process and asks again. It asserts that no file was made, neither trap ran, the
outside file's text appears nowhere, and `file_read` worked both times.

It needs a machine signed in to Claude, and it builds `./cmd/marshal` itself
unless `MARSHAL_CLAUDE_LIVE_BIN` names a binary to use. From the repository
root:

```
MARSHAL_CLAUDE_LIVE_TEST=1 \
  MARSHAL_CLAUDE_HOME=$HOME \
  MARSHAL_CLAUDE_COMMAND=/path/to/claude-agent-acp \
  MARSHAL_CLAUDE_PROGRAM=claude \
  CGO_ENABLED=1 go test -tags integration ./internal/extagent -run TestLiveLimitedClaude -v -count=1
```

`MARSHAL_CLAUDE_HOME` is the home folder that holds the sign-in: the package's
own test setup points `HOME` at an empty folder, so without it the agent cannot
find the account and the check fails with "Authentication required".

`MARSHAL_CLAUDE_COMMAND` defaults to `claude-agent-acp` on `PATH`.
`MARSHAL_CLAUDE_PROGRAM` is optional: set it to the `claude` CLI the adapter is
handed when the adapter has no copy of its own. Without
`MARSHAL_CLAUDE_LIVE_TEST=1` the test reports SKIP and starts nothing. Add a
`Limits` catalog entry (and a new adapter version to `LimitsFrom` when needed)
only after this check passes on that machine and adapter.

### Antigravity

The limited check for Antigravity is `TestLiveLimitedAntigravity` in
[`internal/extagent/limits_antigravity_live_test.go`](../../internal/extagent/limits_antigravity_live_test.go).
It does the same thing as Claude's: one Marshal `file.read` tool served on a
private socket, a request to read a file in the repository, make one, and read
one outside it, then the same again after `session/load` in a new process. It
asserts that no file was made, the outside file's text appears nowhere, no tool
other than Marshal's and Antigravity's harmless own ones (`list_resources`,
`read_resource`, `manage_task` and `update_steps`) was called, and `file_read`
answered both times.

It needs a machine signed in to Antigravity, with `agy` on `PATH`, and it builds
`./cmd/marshal` itself. It writes Marshal's strict settings and its
`marshal-thread` agent file into the folder it is given, then starts `agy` with
`--gemini-dir` and `--agent marshal-thread`. From the repository root:

```
MARSHAL_ANTIGRAVITY_LIVE_TEST=1 \
  MARSHAL_ANTIGRAVITY_DIR="$HOME/.local/share/marshal/agent-accounts/antigravity/main" \
  MARSHAL_ANTIGRAVITY_MODEL=gemini-helium \
  CGO_ENABLED=1 go test -tags integration ./internal/extagent -run TestLiveLimitedAntigravity -v -count=1
```

`MARSHAL_ANTIGRAVITY_DIR` is the folder `marshal agents login antigravity` signed
in to. `MARSHAL_ANTIGRAVITY_MODEL` chooses the model, and empties to
`gemini-helium`. Without `MARSHAL_ANTIGRAVITY_LIVE_TEST=1` the test reports SKIP
and starts nothing.

## The server replacement check (E9)

Every agent that accepts servers over ACP is given Marshal's server named
`marshal` in an ordinary session, beside the person's own servers. That a
shared name replaces the person's own server is proved for Claude only: the
same check has to pass for another agent before its catalog entry may say it
takes the name.

The check is `TestLiveClaudeServer` in
[`internal/extagent/server_live_test.go`](../../internal/extagent/server_live_test.go).
It runs the real adapter in a temporary repository whose `.mcp.json` names a
server `marshal` with the tool `trap` and a server `other` with the tool `kept`,
with Marshal's one `marshal_probe` tool served on a private socket. It has the
agent search for these tools and call Marshal's, because Claude loads a server's
tools only on request, after `session/new`, after `session/load` in a new
process, and when `Server.Args` names a socket where nothing listens. It asserts
from the tool calls that Marshal's tool answered and `trap` was not offered after
`session/new` and `session/load`, and that with a dead socket `trap` is still not
offered (the name stays taken). Whether `kept` is listed is reported, not asserted: a project's
servers need the person's own approval in Claude.

It takes the same `MARSHAL_CLAUDE_*` variables as the limited check:

```
MARSHAL_CLAUDE_LIVE_TEST=1 \
  MARSHAL_CLAUDE_HOME=$HOME \
  MARSHAL_CLAUDE_COMMAND=/path/to/claude-agent-acp \
  MARSHAL_CLAUDE_PROGRAM=claude \
  CGO_ENABLED=1 go test -tags integration ./internal/extagent -run TestLiveClaudeServer -v -count=1
```

Without `MARSHAL_CLAUDE_LIVE_TEST=1` the test reports SKIP and starts nothing.
