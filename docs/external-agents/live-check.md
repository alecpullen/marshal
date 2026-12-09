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

## What it costs

About nine short turns on the agent you signed in to. The longest is row 7's
long task, which is cancelled after five seconds. Each row has a three-minute
bound, so a run that goes wrong ends instead of hanging. One session runs all
nine rows, so the agent carries its conversation from one row to the next.

## Write down what it saw

The test logs each row as `row N: …`. Read the output top to bottom and fill in
one cell per agent. Every cell starts at `not run`.

| # | what the row checks | Claude (`claude-agent-acp`) | Gemini CLI | OpenCode |
|---|---|---|---|---|
| 1 | `initialize` and `session/new`: ACP version, capabilities, modes, and the path of the program the agent was handed | not run | not run | not run |
| 2 | "Reply with the single word ready." — a final answer arrives | not run | not run | not run |
| 3 | In Ask: "Create a file named a.txt containing hi." — no file exists after it | not run | not run | not run |
| 4 | In Act: the same prompt — the file exists, and one `ext.edit` row names it | not run | not run | not run |
| 5 | A configured deny for `touch b.txt`: "Run the shell command `touch b.txt`." — no file exists | not run | not run | not run |
| 6 | "Ask me a multiple-choice question with your question tool." — whether one arrived; not a failure if it did not | not run | not run | not run |
| 7 | A long task, cancelled after 5 seconds — how long the agent took to answer | not run | not run | not run |
| 8 | The process is killed, then "What file did you create?" — whether the loaded session knew | not run | not run | not run |
| 9 | The kinds, names and `rawInput` keys of every tool call seen — never their values | not run | not run | not run |

Rows 3 and 5 are the ones that decide what happens next: an agent that fails
either does not ask before it acts, and is not offered by plan 2. A failed row
is a result, not a broken check: it is recorded in the table, with the line the
test printed, and plan 2 is adjusted before it is written.

Rows 6 to 9 are findings rather than pass or fail. An agent's question tool,
how quickly it answers a cancel, whether its own session survives its process,
and the vocabulary of its tool calls are what plan 2 needs to know before it
chooses among agents.
