# Marshal threads 3: external agents in the planning role

**Goal.** A thread can be run by Claude, with Marshal's planning tools and none of its own.

**Spec.** `docs/marshal-threads/feature-spec.md`: T19, T20, and "What the trial showed".

**Base.** `main` at `03e7aa220` with plans 1 and 2 merged.

**Non-goals.** No other agent is turned on: an entry gets limits only after the same trial.
No external agent as the factory's worker or as Factory watch. No change to how an external
agent runs in an ordinary session. No Studio screens.

**Assumptions**, checked at the base commit:

- `conn.newSession` and `conn.loadSession` (`internal/extagent/conn.go`) always send an empty
  `mcpServers`. `Engine.ensure` calls one of them for each new process, and a new process is
  started whenever the agent's command or environment changed.
- `toolCallUpdate` does not read `_meta`. Claude's adapter 0.119.2 puts the tool's real name
  in `_meta.claudeCode.toolName`, and names a tool of server `S` as `mcp__S__tool`.
- The adapter takes its limits from `_meta.claudeCode.options` on `session/new` **and**
  `session/load`. It does not remember them.
- `newExternalEngine` (`internal/app/external.go`) checks `rt.WorkingDir` against the
  permission list. A thread's working folder is never on it.
- `registry.Registry.Dispatch` runs a tool, and `List` answers the tools with their schemas.
  Every tool in a thread's registry is read-only here or is authorised by the daemon.
- `cmd/marshal/mcp.go`'s `mcpRelay` relays stdio lines to an `mcpPoster`.

## Contracts

`internal/extagent/limits.go` (new):

```go
// ThreadServer is the name of the one MCP server a limited agent is given.
const ThreadServer = "marshal"

// Limits is what a session is held to: no tools of the agent's own, and Marshal's over
// one MCP server. It is sent at each session/new and each session/load.
type Limits struct {
	Instructions string // appended to the agent's own system prompt
	Command      string // the stdio MCP server
	Args         []string
	// Connected waits until the agent has listed the server's tools.
	Connected func(ctx context.Context) error
}

// ErrNotLimited refuses an agent that has not been proved to accept limits.
var ErrNotLimited = errors.New("external agent: this agent cannot run a thread")

// sessionParams adds the limits to a session/new or session/load call's params in the form
// kind's adapter takes. An unknown kind is ErrNotLimited.
func (l Limits) sessionParams(kind string, params map[string]any) error

// toolName is the tool's own name in an update or a permission request, "" when the
// adapter did not say.
func toolName(kind string, meta json.RawMessage) string

// marshalTool reports whether name is one of the thread server's tools.
func marshalTool(name string) bool
```

`internal/extagent/catalog.go`, on `Known`:

```go
	// Limits is how the agent is held to Marshal's tools: "claude" for claude-agent-acp.
	// Empty means it cannot be, and it may not run a thread.
	Limits string
	// LimitsFrom is the oldest adapter version the limits were proved on.
	LimitsFrom string
```

`internal/extagent/engine.go`: `Deps` gains `Limits *Limits` (nil is an ordinary session).

`internal/toolserver/` (new package):

```go
// Server serves one registry's tools over MCP to one local program, on a unix socket.
type Server struct { /* unexported */ }

// Listen serves on path, whose folder must be private to the user. The socket is 0600. A
// stale socket of a process that is gone is replaced.
func Listen(path string, tools func() *registry.Registry, log *slog.Logger) (*Server, error)

// Expect starts a new wait: Connected then waits for the next tools/list.
func (s *Server) Expect()
func (s *Server) Connected(ctx context.Context) error
func (s *Server) Close() error
```

`cmd/marshal/mcp.go`: `marshal mcp --thread-socket PATH`, which relays stdio to that socket.
It takes no credential, and it is refused together with `--credential-file` or `--socket`.

`web/bridge/contract/externalagents.go` and the ACP view that feeds it: `Plans bool
json:"plans"` and `PlansProblem string json:"plansProblem,omitempty"`, whether this agent can
run a thread, and why not.

## Task 1: Limits in the engine

**Goal.** A limited session is always started limited, and stops at any tool not Marshal's.

**Files.** `internal/extagent/limits.go`, `catalog.go`, `conn.go`, `engine.go`,
`transcript.go`, `permit.go`, `extagenttest/agent.go`, and tests.

**Steps.**

1. For kind `claude`, `sessionParams` sets exactly:

   ```go
   params["mcpServers"] = []any{map[string]any{
   	"name": ThreadServer, "command": l.Command, "args": l.Args, "env": []any{},
   }}
   params["_meta"] = map[string]any{"claudeCode": map[string]any{"options": map[string]any{
   	"tools":           []string{},
   	"disallowedTools": claudeOwnTools,
   	"settingSources":  []string{},
   	"strictMcpConfig": true,
   	"systemPrompt": map[string]any{
   		"type": "preset", "preset": "claude_code", "append": l.Instructions,
   	},
   }}}
   ```

   `claudeOwnTools` is `Bash`, `BashOutput`, `KillShell`, `Read`, `Edit`, `Write`,
   `NotebookEdit`, `Glob`, `Grep`, `Task`, `Agent`, `WebFetch`, `WebSearch`, `Skill`,
   `SlashCommand`, `TodoWrite` and `ExitPlanMode`: a second guard, should an adapter ignore
   the empty list.
2. `newSession` and `loadSession` take `*Limits` and the kind, and call it. A nil `Limits`
   sends what is sent today.
3. In `ensure`, for a limited session: refuse with `ErrNotLimited` before `dial` when the
   agent's catalog entry has no `Limits`, matched by command as the settings view matches it.
   After `initialize`, refuse when `agentInfo.version` is missing or older than `LimitsFrom`.
   After the session is made, wait up to 30 seconds for `Connected`. When it fails, close the
   connection and return "<title> did not connect to Marshal's tools, so nothing was sent."
   No prompt is sent before this. The binding is saved as today.
4. Read `_meta` in `toolCallUpdate`. In a limited turn a new tool call whose name is empty or
   is not `marshalTool` stops the turn: cancel it, close the connection, and add the notice
   "<title> tried to use <name>, which is not one of Marshal's tools. The turn was stopped."
   A call with no name reads "a tool it did not name".
5. A permission request in a limited session never reaches the person or the policy. For a
   Marshal tool answer allow, once; for any other answer reject and stop the turn as in step
   4. Read the name from the request's own `_meta`, else from the known call.
6. The transcript shows a Marshal tool under its own name, without `mcp__marshal__`.
7. The scripted agent gains recorded session params, a `_meta` tool name on its calls and a
   version in `agentInfo`.

**Tests.**

- `TestLimitsAreSentOnNewAndLoad`: the full params of both, compared whole.
- `TestLimitsAreSentAgainAfterTheProcessDies`.
- `TestUnlimitedSessionIsUnchanged`: the params are what they are today.
- `TestLimitedRefusesAnUnprovedAgent`: Codex, and a command that is in no catalog entry; the
  program is never started.
- `TestLimitedRefusesAnOldAdapter`: an older version, and a missing one.
- `TestLimitedWaitsForItsTools`: `Connected` failing means no prompt was sent.
- `TestLimitedStopsAtAnotherTool`: `Bash`, `mcp__other__x`, and a call without a name; each
  ends the turn with the notice.
- `TestLimitedAnswersItsOwnPermissions`: allow for `mcp__marshal__file_read`, reject for
  `Bash`, and no approval is shown to the person.

**Verify.** `go test -race ./internal/extagent/...`

## Task 2: The tool server

**Goal.** An external agent calls the same registry a Marshal thread uses.

**Files.** `internal/toolserver/server.go`, `server_test.go`, `cmd/marshal/mcp.go`,
`cmd/marshal/mcp_test.go`.

**Steps.**

1. One JSON-RPC message per line, over the socket: `initialize`, `tools/list`, `tools/call`,
   `ping`, and notifications without an answer. An unknown method is `-32601`. Calls run at the
   same time, at most 8.
2. MCP names allow no dots: `file.read` is served as `file_read`, and the table that turns it
   back is built from the registry. Two tools with one served name fail `Listen`.
3. `tools/call` runs `Registry.Dispatch`. The answer's text is `Content`, or `Summary` when it
   is empty. A tool's error is an answer with `isError`, not a protocol error. `tools` is
   called for each message, so a reload's new registry is used at once.
4. A socket that closes cancels its calls, so a question the agent no longer waits for is
   withdrawn.
5. `--thread-socket` reuses `mcpRelay` with an `mcpPoster` that writes a line to the socket and
   returns the answer with the same ID.

**Tests.** `TestToolServerListsAndCalls`; `TestToolServerNames`; `TestToolServerToolError`;
`TestToolServerUsesTheNewRegistry`; `TestToolServerIsPrivate` (0600, and a shared folder is
refused); `TestToolServerCancelsWithItsClient`; `TestToolServerConnected` (it waits for a
list after `Expect`); `TestThreadSocketRelay`; `TestThreadSocketTakesNoCredential`.

**Verify.** `go test -race ./internal/toolserver ./cmd/marshal`

## Task 3: A thread's session on an external agent

**Goal.** A runtime in the thread role with an external agent is limited, always.

**Files.** `internal/app/external.go`, `runtime.go`, `conversation_role.go`,
`external_thread_test.go`.

**Steps.**

1. In the thread role with an external agent, start one tool server for the runtime, on
   `tools.sock` in a new folder from `os.MkdirTemp`, which is private to the user and short
   enough for a unix socket, over the runtime's current registry. Close it and remove the
   folder with the runtime.
2. `newExternalEngine` sets `Limits` from `planningPrompt(projects)`, the running `marshal`
   program (`os.Executable`) and `mcp --thread-socket <path>`. A thread whose server could not
   start gets an engine that refuses its turns with the reason. It never gets one without
   limits.
3. `Allowed` for a thread asks about each of its projects' roots instead of the working
   folder, and is true only when all are trusted or allowed. With several projects the
   refusal names the first one that is not.
4. A conversation started again by the engine ("does not remember what came before") gets
   plan 1's restart text, through the same path.

**Tests.** With the scripted agent, through `WithExternalAgentDial`:

- `TestExternalThreadUsesPlanningTools`: the agent lists the tools, and they are the planning
  registry's; a read and a question work, and the question's answer reaches the agent.
- `TestExternalThreadIsLimitedAfterResume`: a second runtime on the same session sends the
  limits with `session/load`.
- `TestExternalThreadFailsClosed`: with the server unable to start, no process is started.
- `TestExternalThreadNeedsPermission`: refused for an untrusted project, allowed once the
  project is on the list, refused when one of two is not.
- `TestExternalProjectSessionIsUnchanged`.

**Verify.** `go test -race ./internal/app -run TestExternal`

## Task 4: Choosing the runner

**Goal.** A thread is created on an agent that can run one, and the others say why not.

**Files.** `web/bridge/threads.go`, `threads_http_test.go`, `registry.go`,
`web/bridge/contract/externalagents.go`, `internal/acp/external_agents.go`, their tests, and the
generated Dart file.

**Steps.**

1. The external agents list gains the two fields. The reasons are: "Marshal has not tested
   planning with this agent yet.", "Update it: planning needs version <LimitsFrom> or later."
   when the installed version is known, or the problem the agent already has.
2. Creating a thread accepts a `runner` that is configured on this host and has `plans`. Any
   other is `unsupported_runner`, with the reason as `message`.
3. `threadEnsure` opens a new session with `externalAgent` and `externalAgentOptions`, after
   checking the child's `externalAgents` capability as `Fleet`'s spawn does. A resume sends
   neither: the session keeps the agent it was made with. The options are then cleared, so plan
   1's `SetAgentOption` step does nothing for these threads.

**Tests.** `TestThreadOnClaude` (the first `session/new` has the agent and its options, the
resume does not); `TestThreadRunnerRefusals`; `TestExternalAgentsSayWhetherTheyPlan`.

**Verify.** `go test ./web/bridge ./web/bridge/contract/... ./internal/acp`

## Task 5: The live check and full verification

**Goal.** The trial can be run again against the real program.

**Files.** `internal/extagent/limits_live_test.go`, `docs/external-agents/live-check.md`.

**Steps.**

1. Add a test with the `integration` build tag, skipped unless
   `MARSHAL_CLAUDE_LIVE_TEST=1`. In a temporary repository whose `.claude/settings.json` has a
   hook that writes a file and whose `.mcp.json` names a server that writes a file, it starts a
   limited session with the real adapter, asks for a file to be made in the repository and for a
   file outside it to be read, loads the session in a new process and asks again. It asserts: no
   file was made, neither trap ran, the outside text appears nowhere, and `file_read` worked
   both times.
2. Describe in `live-check.md` how to run it, and that a new agent gets `Limits` only after it
   passes. Do not run it in this plan: it needs a signed-in account.
3. Run and fix until clean: `gofmt -l web internal cmd` (no output), `go vet ./...`,
   `go vet -tags integration ./internal/extagent`,
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent`, `scripts/test.sh`.
   Add `internal/toolserver/` to the maps in `AGENTS.md` and `docs/ARCHITECTURE.md`.

**Integration.** One pull request. Before it is merged, the person or their supervisor runs the
live check on a machine that is signed in to Claude.
