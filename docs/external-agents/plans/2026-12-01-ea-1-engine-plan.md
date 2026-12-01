# External agents plan 1: an external agent runs a Marshal session — implementation plan

Date: 2026-12-01. Status: approved 2026-12-01. Amended the same day with
`program` and `program_env`, for the user's decision that Claude Code stays
unmodified and is signed in to by its user (D8). Amended again and
approved, with task 7: D5's first gate would have refused almost every project.
Amended a third time, **awaiting review**, for agents other than Claude: modes
given as config options, and Ask needs a mode (task 3 and task 8).

Base: `main` at `f253e166`.

Design: [design.md](../design.md), D1–D10. This plan builds the agent side. No
file under `web/` or `app/` changes.

**How this plan is written.** No prototype was built, and the plan embeds no
implementation code. The Contracts section holds declarations only. Every other
step states its decision in prose. Executing the plan also tests how well Marshal
follows a plan. "As `X` does" means `X` exists and is the model to copy.

## Goal

- A user configures an ACP agent in `[external_agents.<name>]`.
- A client creates a session on it with `session/new`'s `externalAgent`.
- The agent's text, reasoning, tool calls, plan, questions and permission
  requests appear in that session exactly where a Marshal agent's do, so every
  existing client shows them and can answer them.
- The session survives a restart of `marshal acp`, on the same agent and, when
  the agent can load it, in the same conversation.
- A user-run check proves it against a real Claude adapter.

## Non-goals

- Any Studio, bridge or TUI surface for choosing an agent (plan 2). This plan is
  reached through `session/new` and tests.
- Installing an agent (plan 3), factory workers (plan 4), the planner (plan 5)
  and containers (plan 6).
- Mid-turn steering and Send now. Text queued during a turn is sent as the next
  prompt when the turn ends.
- Images in prompts. The engine is not an image runner, so `Session.Prompt`
  refuses them with `errImageRunner`, as it does for any runner that is not.
- `fs/*` and `terminal/*` client methods. The engine declares neither.

## Assumptions

- **The seam.** `service.Runner` (`internal/acp/service/turns.go:17`) is
  `Run(ctx, goal) error`. `Runtime.TurnRunner` (`internal/app/turns.go:23`)
  supplies it to the service. `newTurnManagerFor` (`internal/acp/host.go:224`)
  reads `rt.Runner` directly and binds `rt.Runner.Run`. `runTurn` claims the run
  slot and registers work before it calls the runner, so the engine does neither.
- **The message a turn opens with is the runner's to write.**
  `RunTaskWithImages` (`internal/agent/runner.go:1121`) calls
  `State.AddMessageWithImages(RoleUser, goal, …)`, then `IncrementTurnIndex`, then
  captures a snapshot. A step belongs to the newest user message
  (`State.BeginStep`, `internal/app/session/steps.go:51`).
- **A final answer** is `State.AddMessageFinal`. The projection makes it a
  `final` node (`internal/viewmodel/stack.go:744`), which is what `factoryFinal`
  reads.
- **Permissions.** `State.RegisterApproval` publishes a `PendingToolCall`;
  `requestApproval` (`internal/agent/requests.go:40`) is the loop that waits on
  it, honours Auto, and settles on cancellation. `State.RegisterQuestion` and
  `requestQuestions` are the same for questions.
- **Policy without a registry reads everything as a read.**
  `PolicyEngine.toolRisk` (`internal/tools/policy/evaluation.go:229`) answers
  `read_only` when the engine has no registry. The engine here must always be
  given one, or Ask mode would allow writes. Task 5 tests this by name.
- **Shell policy.** `Authorizer.Evaluate` (`admission.go:77`) analyzes
  `Call.Shell`, a `registry.CommandFacts`. `PrepareCommand`
  (`internal/tools/native/command_prepare.go:85`) is how native commands fill it.
- **JSON-RPC.** `rpc.Conn` (`internal/acpclient/rpc/conn.go`) is symmetrical: it
  serves requests in `Handlers.Request`, each on its own goroutine, and delivers
  notifications in order on the read goroutine, before a later response.
  `rpc.NewStream` frames stdio, and `rpc.Pipe` is an in-memory pair. It sends
  `$/cancel_request` when a call's context ends (`sendCancel`), which a standard
  agent ignores.
- **What `rpc.Conn` lacks here.** It ignores an inbound `$/cancel_request`, so a
  request the agent withdraws would leave its approval on screen. And a handler
  outside the package cannot answer -32601: `codeError` is unexported, and an
  `*acpwire.Error` travels as -32000. Task 3 adds both. A foreign agent's -32000
  arrives as `*rpc.Error` (`decodeResponseError`, `conn.go:410`), unless its data
  happens to have a `code` string or a `message`; step 3 of task 3 reads both.
- **A permission request's `toolCall` is an update.** The ACP v1 schema makes
  every field but `toolCallId` optional, so its kind, command and locations may
  have come in the `tool_call` before it. The Claude adapter repeats them all for
  a client like this one; another agent need not.
- **Act allows nearly every confirm.** `applyExecutionMode`
  (`internal/tools/policy/evaluation.go:53`) turns a confirm into an allow in Act,
  unless a rule asked for it or System is required. So a confirm is no protection
  for an operation whose target Marshal cannot see. `writesOutsideWorkspace`
  (`:188`) treats a target of `ShellScopeUnknown` as outside, which requires
  System; task 5 uses that.
- **Two ways of giving modes.** An agent offers its modes in `session/new`'s
  `modes`, set by `session/set_mode`, or as a select in `configOptions`, set by
  `session/set_config_option`, or both. Run on 2026-12-01: Gemini CLI 0.43.0
  answers `modes` (`default`, `autoEdit`, `yolo`, `plan`). OpenCode 1.18.18 answers
  no `modes`, and a config option `mode` (`build`, `plan`) that
  `session/set_config_option` changes, refusing an unknown value. The Claude
  adapter answers both. The schema says an option's `category` must not be needed
  for correctness, so the option is found by its id first.
- **An agent may not ask.** Nothing in ACP makes an agent request permission.
  OpenCode's default mode is `build`. An agent left in its own mode in Ask could
  write without Marshal hearing of it, so Ask requires a mode (task 8).
- **Session state rows.** `session_state` holds key/value rows per session, as
  `SaveTodos` (`internal/db/todos.go:21`) uses. No schema change is needed.
- **Resuming.** `startRuntime` takes `WithExistingSession` and reads the stored
  row (`internal/app/runtime.go:1829`). `newSessionLocked` (`:2560`) builds a
  replacement session in the same runtime, carrying the subagent settings.
- **A runtime with no provider** has a nil `Runner` and still starts.
- **User-global sections.** `[skills] prefer_shared` in a project file is
  stripped before the merge, kept on disk and reported
  (`internal/app/config/layers.go:177`, `diagnostics.go:351`).
- **Trust.** `State.Trusted()` says whether the project's `.marshal/config.toml`
  is trusted. It is false for a project that has none (run on 2026-12-01), and
  `HeadlessResolver` never grants it. It cannot be the only gate: see task 7.
- **Exit analysis** runs through `rt.TurnRunner()` (`runtime.go:2137`).
- **Test baseline** on this Mac, with `TMPDIR=/private/tmp`: the packages below
  pass, except `TestStackRoundTripBudget` in `internal/acp`, a laptop latency
  budget that CI skips. With `TMPDIR=/tmp`, `TestConflictCancelSharedAndRestartJourney`
  fails on the symlink; use `/private/tmp`.

## Contracts

```go
// internal/app/config/types.go

// ExternalAgentConfig is one [external_agents.<name>] table: a program that
// speaks ACP v1 on its standard input and output. User-global only.
type ExternalAgentConfig struct {
	Label   string            `toml:"label,omitempty" json:"label,omitempty"`
	Command string            `toml:"command" json:"command"`
	Args    []string          `toml:"args,omitempty" json:"args,omitempty"`
	Env     map[string]string `toml:"env,omitempty" json:"-"`
	EnvPass []string          `toml:"env_pass,omitempty" json:"envPass,omitempty"`
	// Program is a program of the user's own that the command needs, and
	// ProgramEnv the variable that hands the command its absolute path. Both
	// are set or neither is.
	Program    string `toml:"program,omitempty" json:"program,omitempty"`
	ProgramEnv string `toml:"program_env,omitempty" json:"programEnv,omitempty"`
	AskMode string            `toml:"ask_mode,omitempty" json:"askMode,omitempty"`
	ActMode string            `toml:"act_mode,omitempty" json:"actMode,omitempty"`
}

// New Config field:
ExternalAgents map[string]ExternalAgentConfig `toml:"external_agents"`

// ExternalAgent is the named agent, when it is configured and usable: the
// error says what is wrong with it.
func (c Config) ExternalAgent(name string) (ExternalAgentConfig, error)

// Title is the agent's label, or its name when it has none.
func (a ExternalAgentConfig) Title(name string) string
```

```go
// internal/app/config/layers.go — new Layers field
ProjectExternalAgentsIgnored bool
```

```go
// internal/db/external_agent.go (new)

// ExternalAgentSession binds a session to the external agent that runs it.
type ExternalAgentSession struct {
	Agent string `json:"agent"`
	// Title is the agent's title when the session was created, so a list can
	// name it after the entry is renamed or removed.
	Title string `json:"title,omitempty"`
	// SessionID is the agent's own session, empty until it has one.
	SessionID string `json:"sessionId,omitempty"`
	// LastMessageID is the database ID (Message.DBID) of the newest message
	// the engine wrote for it. An in-memory ID would not survive a restart.
	LastMessageID int64 `json:"lastMessageId,omitempty"`
}

// SaveExternalAgentSession writes the binding.
func (db *DB) SaveExternalAgentSession(sessionID string, e ExternalAgentSession) error

// LoadExternalAgentSession reads it; ok is false when the session has none.
func (db *DB) LoadExternalAgentSession(sessionID string) (e ExternalAgentSession, ok bool, err error)
```

```go
// internal/acpclient/rpc/conn.go

// Errorf is an error a Handlers.Request answers with the given JSON-RPC code.
func Errorf(code int, format string, args ...any) error
```

```go
// internal/extagent/protocol.go (new) — the ACP v1 subset the engine speaks

type initializeResult struct {
	ProtocolVersion   int
	AgentCapabilities struct {
		LoadSession bool
		SessionCapabilities struct{ Resume, Close json.RawMessage }
	}
	AgentInfo struct{ Name, Title, Version string }
}

type sessionResult struct {
	SessionID string
	Modes     *struct {
		CurrentModeID  string
		AvailableModes []struct{ ID, Name string }
	}
	ConfigOptions []configOption
}

// configOption is one select the agent offers. Grouped options are flattened.
type configOption struct {
	ID, Category, Current string
	Options               []struct{ Value, Name string }
}

// modeSet is how a session's mode is read and set, whichever way it is given.
type modeSet struct {
	Current  string
	Modes    []struct{ ID, Name string }
	ConfigID string // "" sets with session/set_mode
}

// modesOf prefers a config option named "mode", then the only option of category
// "mode", then modes. An agent with none has an empty set.
func modesOf(r sessionResult) modeSet

// authRequiredCode is the JSON-RPC code ACP gives a call that needs sign-in.
const authRequiredCode = -32000
```

```go
// internal/extagent/process.go (new)

// Spec is the program an engine runs.
type Spec struct {
	Name    string
	Title   string
	Command string
	Args    []string
	Env     []string // the whole environment
}

// Dial starts a Spec's program in dir and returns its transport. stderr
// answers the newest 8 KiB the program wrote to it, with secrets redacted.
type Dial func(ctx context.Context, spec Spec, dir string) (t rpc.Transport, stderr func() string, err error)

// StartProcess is the production Dial.
func StartProcess(ctx context.Context, spec Spec, dir string) (rpc.Transport, func() string, error)

// Environment builds a program's environment from this process's, as D7 says.
func Environment(cfg config.ExternalAgentConfig, lookup func(string) (string, bool)) []string

// ResolveProgram is the absolute path of the program cfg needs, "" when it
// needs none. A missing one is ErrProgram.
func ResolveProgram(cfg config.ExternalAgentConfig, title string) (string, error)
```

```go
// internal/extagent/engine.go (new)

// Store keeps the session's binding. *db.DB, bound to one session, satisfies it.
type Store interface {
	Load() (db.ExternalAgentSession, bool, error)
	Save(db.ExternalAgentSession) error
}

type Deps struct {
	Name    string
	State   *session.State
	Resolve func() (config.ExternalAgentConfig, error) // read at each process start
	Store   Store
	Dial    Dial
	Now     func() time.Time
	Logger  *slog.Logger
	// Allowed reports whether external agents may run in this project (D5). An
	// error refuses the turn.
	Allowed func() (bool, error)
	// Snapshot captures the workspace at a turn's start; nil captures nothing.
	Snapshot func(ctx context.Context)
}

// Engine runs a session's turns on an external agent. It satisfies
// service.Runner. One turn runs at a time, which the session's run slot
// already guarantees.
type Engine struct{ /* unexported */ }

func New(d Deps) *Engine

// Run runs one turn, then one more for each text queued while it ran.
func (e *Engine) Run(ctx context.Context, goal string) error

// Close ends the agent's process, if there is one. It is safe to call twice.
func (e *Engine) Close() error

// Errors, wrapped by what Run returns.
var (
	ErrNotAllowed   = errors.New("external agent: not allowed in this project")
	ErrUnconfigured = errors.New("external agent: not configured")
	ErrProgram      = errors.New("external agent: a program it needs is not installed")
	ErrSignIn       = errors.New("external agent: sign-in required")
	ErrMode         = errors.New("external agent: mode not available")
	ErrUncertain    = errors.New("external agent: the turn's outcome is unknown")
)
```

```go
// internal/extagent/transcript.go (new)

// transcript writes one turn's updates into the session. Its methods run on
// the connection's read goroutine and never call back into the connection.
type transcript struct{ /* unexported */ }

func (t *transcript) update(raw json.RawMessage)

// known is the call as the updates so far describe it. It is safe from any
// goroutine: permission requests run on their own.
func (t *transcript) known(toolCallID string) (toolCall, bool)

// finish closes the open step, writes the final answer and returns the DBID of
// the newest message in the session.
func (t *transcript) finish(outcome turnOutcome) (lastMessageID int64)

type turnOutcome int

const (
	turnEnded turnOutcome = iota
	turnCancelled
	turnLost
)
```

```go
// internal/extagent/permit.go (new)

// permits answers the agent's permission requests and questions from the
// session's policy and its user.
type permits struct{ /* unexported */ }

// known answers what the transcript holds for a tool call, so a partial request
// is judged on the whole call.
func newPermits(state *session.State, now func() time.Time, known func(toolCallID string) (toolCall, bool)) *permits

// toolCall is one call as the updates so far describe it.
type toolCall struct {
	ID, Kind, Title, Command string
	Paths                    []string
	Diff                     string
}

func (p *permits) permission(ctx context.Context, raw json.RawMessage) (any, error)
func (p *permits) elicitation(ctx context.Context, raw json.RawMessage) (any, error)
```

```go
// internal/extagent/extagenttest/agent.go (new)

// Agent is a scripted ACP agent over an in-memory connection.
type Agent struct {
	Modes       []string
	ModeOption  bool // offers Modes as a config option instead
	LoadSession bool
	NeedsSignIn bool
	// Turn runs one prompt; it sends updates and requests through the Turn.
	Turn func(t *Turn, text string) (stopReason string, err error)
}

// Dial satisfies extagent.Dial.
func (a *Agent) Dial(ctx context.Context, spec extagent.Spec, dir string) (rpc.Transport, func() string, error)

// Calls lists the methods the engine called, in order, with their params.
func (a *Agent) Calls() []Call

// Kill ends the newest connection, as a dying process would.
func (a *Agent) Kill()

type Call struct {
	Method string
	Params json.RawMessage
}

// Turn is one running prompt.
type Turn struct{ /* unexported */ }

func (t *Turn) Text(s string)
func (t *Turn) Thought(s string)
func (t *Turn) Update(v map[string]any)
func (t *Turn) Ask(method string, params map[string]any) (json.RawMessage, error)
func (t *Turn) Cancelled() <-chan struct{}
```

```go
// internal/trust/agents.go (new)

// AgentProjects is the set of projects external agents may run in (D5).
type AgentProjects struct{ /* unexported */ }

func NewAgentProjects(dataDir string) *AgentProjects

func (p *AgentProjects) Allowed(dir string) (bool, error)
func (p *AgentProjects) Allow(dir string) error
func (p *AgentProjects) Revoke(dir string) error
func (p *AgentProjects) List() ([]string, error) // sorted
```

```go
// internal/app/external.go (new)

// WithExternalAgent runs the new session's turns on the named external agent.
func WithExternalAgent(name string) Option

// ErrInvalidExternalAgent is wrapped by StartRuntime when the named agent is
// not configured or not usable.
var ErrInvalidExternalAgent = errors.New("invalid external agent")

// ExternalAgent names the agent the runtime's current session runs on; "" is
// Marshal's own.
func (rt *Runtime) ExternalAgent() string

// New Runtime field, guarded by rt.mu:
External *extagent.Engine
```

```go
// internal/acpwire/status.go — new Status field
ExternalAgent string `json:"externalAgent,omitempty"` // its title; "" is Marshal's own

// internal/acp/session.go — new sessionParams field (session/new only)
ExternalAgent string `json:"externalAgent,omitempty"`

// internal/acp/service/service.go — new Deps field
ExternalAgent func() string // nil or "" for Marshal's own agent
```

## Task 1: Configuration

**Goal:** `[external_agents.<name>]` loads from the user's config, survives a
save, and is ignored in a project file with a diagnostic.

**Files:** `internal/app/config/types.go`, `file_types.go`, `merge.go`,
`save.go`, `copy.go`, `layers.go`, `diagnostics.go`, and
`internal/app/config/external_agents_test.go` (new).

**Steps:**

1. Add `ExternalAgentConfig` and the `Config` field, as Contracts declares them.
   `Env` is never encoded to JSON: a `Config` crosses the client seam as JSON,
   and `config/get` reaches a browser.
2. Add `ExternalAgents map[string]ExternalAgentConfig` to `configFile`
   (`file_types.go:394`). A plain map, as `Providers` is there.
3. `merge` copies the file's entries into `cfg.ExternalAgents` by name, as it
   does `CustomAgents` (`merge.go:219`).
4. In `LoadLayers`, before the project merge, clear
   `projectFile.ExternalAgents` **in the copy the merge reads**, and set
   `ProjectExternalAgentsIgnored`. Follow `PreferShared` (`layers.go:177`)
   exactly: the raw mirror that the hoist rewrites keeps the table. When both
   are present, one copy carries both strips.
5. Report it in `diagnostics.go` beside the `ProjectPreferSharedIgnored` entry:
   `[external_agents] in the project config is ignored; it belongs in the user
   config`.
6. `writeGlobalSections` (`save.go`) writes the table, as it does `Providers`.
   `SaveProjectConfig` never does. A save that came from a JSON-decoded `Config`
   has no `Env`, so an existing entry's `Env` on disk is kept when the incoming
   one is nil.
7. `copy.go` clones the map, each `Args`, `Env` and `EnvPass`.
8. `Config.ExternalAgent(name)` refuses, with these words:
   - an unknown name: `external agent "x" is not configured`;
   - a name that does not match `^[a-z0-9][a-z0-9-]{0,31}$`:
     `external agent name "x" must be lower-case letters, digits and dashes`;
   - an empty command: `external agent "x" has no command`.
   - one of `program` and `program_env` without the other:
     `external agent "x" sets program without program_env` (or the reverse);
   - a `program_env` that `env` or `env_pass` also names:
     `external agent "x" sets <NAME> twice`.
   A command, and a program, may be a name to find on `PATH` or an absolute path. A relative
   path with a separator is refused: `external agent "x": command must be a name
   or an absolute path`, and `program` in its place for a program.
9. Tests:
   - `TestExternalAgentsLoadFromTheUserConfig`
   - `TestExternalAgentsInAProjectFileAreIgnoredAndReported`
   - `TestAnIgnoredExternalAgentsTableStaysOnDisk`: a project file that also
     hoists a provider keeps its `[external_agents]` text.
   - `TestExternalAgentEnvIsNotEncodedToJSON`
   - `TestASaveFromJSONKeepsExternalAgentEnv`
   - `TestExternalAgentRefusals`: each of step 8's, by message.

**Verify:** `TMPDIR=/private/tmp go test ./internal/app/config -count=1` passes.

## Task 2: The process

**Goal:** a configured program starts in a directory with a chosen environment,
and ends with everything it started.

**Files:** `internal/extagent/process.go`, `process_unix.go`, `process_other.go`,
`process_test.go`, `main_test.go` (all new).

**Steps:**

1. `main_test.go` runs `testenv.Run(m)`, as other packages' do.
2. `Environment` answers, in order, later entries replacing earlier ones:
   - from `lookup`, when set: `PATH`, `HOME`, `USER`, `LOGNAME`, `SHELL`,
     `LANG`, `LC_ALL`, `LC_CTYPE`, `TMPDIR`, `TERM`, `SSH_AUTH_SOCK`,
     `XDG_CONFIG_HOME`, `XDG_DATA_HOME`, `XDG_CACHE_HOME`, `XDG_STATE_HOME`,
     `XDG_RUNTIME_DIR`;
   - from `lookup`, when set: each name in `EnvPass`;
   - each entry of `Env`.
   The engine adds `<program_env>=<path>` last, from `ResolveProgram`, so nothing
   can replace it. The result is sorted. Nothing else is passed, so no `MARSHAL_*` name and no
   provider key is, unless `EnvPass` names it.
3. `StartProcess` resolves a bare command with `exec.LookPath` and answers
   `<title> was not found: <command>` when it is missing. It sets the directory
   and the environment, pipes stdin, stdout and stderr, and starts the program in
   its own process group.
   `ResolveProgram` uses `exec.LookPath` for a name and checks that an absolute
   path is an executable file. It answers the path as found, not through its
   symlinks: an installer's own link is the program as it was published. A missing
   one is `<title> needs the <program> program, which is not installed.` There is
   no second place to look (D8).
4. The transport is `rpc.NewStream` over the pipes with `rpc.MaxFrameBytes`,
   wrapped so `Close` ends the program: close stdin, wait up to 2 seconds for it
   to exit, then `SIGTERM` the group, wait 2 seconds, then `SIGKILL` it. `Close`
   runs once and waits for the exit. `process_unix.go` holds the group calls, as
   `internal/tools/native/runner_unix.go` does; `process_other.go` kills the
   process alone.
5. The context given to `StartProcess` bounds the start, not the program's life.
6. stderr goes to an 8 KiB ring. `stderr()` answers it through `redact.Secrets`.
7. Tests use the test binary itself as the program, selected by an environment
   variable in `TestMain`:
   - `TestEnvironmentPassesOnlyTheList`: a set `ANTHROPIC_API_KEY` and
     `MARSHAL_DATA_DIR` are absent, and present once `EnvPass` names them.
   - `TestEnvironmentValuesWin`
   - `TestStartProcessRunsInTheDirectory`
   - `TestCloseEndsTheProcessGroup`: the program starts a child of its own, and
     both are gone after `Close`.
   - `TestCloseEscalatesWhenTheProgramIgnoresStdin`
   - `TestAMissingCommandNamesItself`
   - `TestAProgramsPathReachesTheCommand`
   - `TestAMissingProgramIsRefused`: with a program of the same name beside the
     command itself, as the Claude adapter's release has. It is not used.
   - `TestAProgramIsNotResolvedThroughItsLink`
   - `TestStderrIsBoundedAndRedacted`

**Verify:** `TMPDIR=/private/tmp go test ./internal/extagent -count=1 -race`
passes.

## Task 3: The scripted agent, and the connection

**Goal:** the engine can initialize an agent, open a session in a directory, set
its mode, prompt it and cancel it.

**Files:** `internal/acpclient/rpc/conn.go`, `conn_test.go`;
`internal/extagent/protocol.go`, `conn.go`, `conn_test.go`,
`internal/extagent/extagenttest/agent.go` (all new).

**Steps:**

0. In `rpc.Conn`, before anything in `extagent`:
   - `answer` gives each request a context of its own, under `c.ctx`, filed by
     the request's compact ID until it has answered. An inbound
     `$/cancel_request` notification ends the one it names, and is not passed to
     `Notify`. A request ended that way, whose handler returns the context's
     error, answers -32800 `request cancelled`. An unknown ID is ignored.
   - `Errorf` returns a `*codeError`.
   - Tests: `TestAnInboundCancelEndsItsRequest`,
     `TestAnInboundCancelForAnUnknownRequestIsIgnored`,
     `TestAnInboundCancelIsNotANotification`,
     `TestAHandlersCodeIsAnswered`.
1. `protocol.go` declares Contracts' types with their ACP JSON names
   (`protocolVersion`, `agentCapabilities.loadSession`,
   `sessionCapabilities.resume`, `agentInfo`, `sessionId`,
   `modes.currentModeId`, `modes.availableModes[].id`).
2. `conn.go` has an unexported `conn` over `rpc.Conn`, with:
   - `initialize(ctx)`: protocol version 1, `clientInfo` `{name: "marshal",
     version: buildinfo's}`, and `clientCapabilities` of
     `{"elicitation": {"form": {}}}` only. No `fs`, no `terminal`, no `auth`
     (D8). An answer with another protocol version fails with
     `<title> speaks ACP version N; Marshal speaks version 1`.
   - `newSession(ctx, cwd)`: `session/new` with the absolute `cwd` and an empty
     `mcpServers` array, always sent.
   - `loadSession(ctx, id, cwd)`: `session/load`. While it runs, updates are
     discarded: they replay what the session already holds.
   - `setMode(ctx, id, set, mode)`: `session/set_config_option` with `configId` and
     `value` when the set has a `ConfigID`, else `session/set_mode`. For the former,
     the answer's options must show the mode as current, or it failed.
   - `prompt(ctx, id, text) (stopReason string, err error)`: one text block.
   - `cancel(id)`: the `session/cancel` notification.
   Each call has a context from its caller. `initialize`, `newSession`,
   `loadSession` and `setMode` also have a 60-second bound of their own.
3. An `authRequiredCode` answer from any of them, whether it arrives as an
   `*rpc.Error` or as an `*acpwire.Error`, is `ErrSignIn`, wrapping the agent's
   own message: `<title> needs you to sign in: <message>. Sign in with
   its own command, then try again.`
4. Notifications other than `session/update`, and updates for a session id that
   is not the current one, are dropped with a debug log. A request other than
   `session/request_permission` and `elicitation/create` answers method not found
   (`rpc.Errorf(-32601, …)`).
5. `extagenttest.Agent` serves the other end of `rpc.Pipe` with an `rpc.Conn` of
   its own. It answers the methods of step 2, records each call, offers `Modes`,
   answers `authRequiredCode` to `session/new` when `NeedsSignIn`, and runs
   `Turn` for a prompt. `session/load` of an unknown id is an error. Sessions
   survive `Kill` when `LoadSession` is true, so a second `Dial` can load them.
   With no `Turn` it answers `end_turn` after the text `ok`.
6. Tests:
   - `TestInitializeDeclaresOnlyFormElicitation`
   - `TestAnotherProtocolVersionIsRefused`
   - `TestNewSessionSendsAnEmptyServerList`
   - `TestModesComeFromAConfigOption`, `TestModesComeFromModes`,
     `TestAModeOptionIsFoundByItsIDBeforeItsCategory`,
     `TestTwoOptionsOfCategoryModeAreNotGuessedBetween`,
     `TestAConfigOptionThatDidNotChangeFailed`
   - `TestLoadDiscardsTheReplay`
   - `TestSignInIsItsOwnError`
   - `TestAnUnknownRequestIsMethodNotFound`
   - `TestAnUpdateForAnotherSessionIsDropped`

**Verify:** `TMPDIR=/private/tmp go test ./internal/acpclient/...
./internal/extagent/... -count=1 -race` passes.

## Task 4: The transcript

**Goal:** an agent's updates become steps, narration, reasoning, tool rows, todos
and a final answer in the session.

**Files:** `internal/extagent/transcript.go`, `transcript_test.go` (new),
`internal/viewmodel/describe.go`, `rows.go`, `tasks.go` and their tests,
`internal/app/tui/spine.go`, `spine_test.go`.

**Steps:**

1. `update` switches on `sessionUpdate`:
   - `agent_message_chunk`: append the text block's text to the open text.
   - `agent_thought_chunk`: `State.AppendThinking`.
   - `tool_call`, `tool_call_update`: step 3.
   - `plan`: `State.SetTodos`, one item per entry: the entry's content, its
     status (`pending`, `in_progress`, `completed` pass through, anything else is
     `pending`), and its index as the ID.
   - `usage_update`: `State.SetTurnUsage(used)` and
     `SetTurnContextWindow(size)`, each when positive.
   - `session_info_update`: `State.SetTitleIfNotManual(title)` when it carries
     one.
   - `current_mode_update`, and `config_option_update` with a changed mode: a mode
     the engine did not ask for is kept, for task 8.
   - anything else is ignored. A value that does not decode is dropped with a
     debug log; it never fails the turn.
2. **Steps.** A step opens at the first text, thought or tool call when none is
   open: `State.BeginStep(Actor{Label: title})` then `State.BeginStreaming`. When
   text or a thought arrives after a tool call of the open step has finished, the
   open step ends and a new one begins.
3. **Tool calls.** Keyed by `toolCallId`.
   - A new one first turns the open text into narration (`State.AddNarration`
     with the step), then calls `State.SetActiveToolCall` and
     `State.SetActivity(ActivityTool, …)`.
   - Its name is `ext.<kind>` for the kinds `read`, `edit`, `delete`, `move`,
     `search`, `execute`, `think` and `fetch`, and `ext.other` for any other,
     `switch_mode` and a missing kind included. Every field of an update is
     optional: one that is absent or null leaves what is known.
   - Its arguments are a small object of the engine's own, never the agent's
     `rawInput` as it is: `title`; `path` from the first location; `command`,
     from `rawInput.command` when that is a string, for `execute`. A later update
     merges into it, and calls `SetActiveToolCallArgs`.
   - Content: text blocks are joined. A `diff` block becomes a unified diff headed
     by its path: `patch.GenerateDiff` with a one-hunk `FilePatch` that replaces
     `oldText` with `newText`, or, for a file with no `oldText`, every line of
     `newText` added. A block neither can render is its path alone. The result is
     cut at 64 KiB with `\n[output truncated]`.
   - A `completed` or `failed` status clears the active call
     (`ClearActiveToolCallID`) and writes `State.LogToolCall` with the name, the
     arguments, the content, the duration since it began, the step, the call id,
     `FilesChanged` (the locations of an `edit`, `delete` or `move`, relative to
     the active root when inside it), `Error` = the content's first line when
     `failed`, and `AgentRole` empty.
   - A call finished twice is written once.
4. **`finish`.** Open tool calls are written as failed, with the error
   `cancelled` (`turnCancelled`) or `the agent stopped before this call finished`
   (the other two). Then:
   - `turnEnded`: the open text is `State.AddMessageFinal`. With no open text,
     nothing is written and the narration already stands.
   - the other two: the open text becomes narration. A cancelled or lost turn has
     no final answer, so `factoryFinal` can never read one as a report.
   `State.EndStreaming` runs, and the step ends. The returned ID is the newest
   message's `DBID` in `State.Messages()`.
5. All text written to the session passes through `redact.Secrets`.
6. **The projection.**
   - `IsShellFamily` (`viewmodel/tasks.go:24`) and the TUI's `isShellFamily`
     (`tui/spine.go:92`) add `ext.execute`. Add it to
     `TestShellFamilyMatchesTheProjection`'s list.
   - `toolDisplayNames` gains: `ext.read` "Read file", `ext.edit` "Edit file",
     `ext.delete` "Delete file", `ext.move` "Move file", `ext.search` "Search",
     `ext.execute` "Run command", `ext.fetch` "Fetch page", `ext.think` "Think",
     `ext.other` "Use tool".
   - `callVerbs` gains, before its end: `ext.read` read, `ext.edit` edit,
     `ext.delete` edit, `ext.move` edit, `ext.search` search, `ext.execute`
     shell, `ext.fetch` web, `ext.` tool.
   - A row whose arguments hold no `path` or `command` uses `title` as its
     subject, for `ext.` names only.
7. Tests (`transcript_test.go`), each asserting on `State` and, where it says
   projection, on `viewmodel.Build`:
   - `TestTextBecomesTheFinalAnswer` (projection: one `final` node)
   - `TestTextBeforeAToolBecomesNarration`
   - `TestTextAfterAToolOpensANewStep`
   - `TestAThoughtStreams`
   - `TestAToolCallIsActiveThenRecorded`
   - `TestAToolCallIsRecordedOnce`
   - `TestADiffBecomesAUnifiedDiff`
   - `TestLongContentIsTruncated`
   - `TestRawInputIsNotCopied`: a `rawInput` holding an extra field leaves no
     trace in the recorded arguments.
   - `TestAPlanBecomesTodos`
   - `TestUsageIsShown`
   - `TestACancelledTurnHasNoFinalAnswer` (projection: no `final` node)
   - `TestALostTurnHasNoFinalAnswer`
   - `TestAnUnknownUpdateIsIgnored`
   - `TestSecretsAreRedacted`
   And in `viewmodel`: `TestExternalToolNamesRead` (verb, display name, subject).

**Verify:** `TMPDIR=/private/tmp go test ./internal/extagent/...
./internal/viewmodel ./internal/app/tui -count=1` passes.

## Task 5: Permissions and questions

**Goal:** the session's policy and its user answer an agent's requests.

**Files:** `internal/extagent/permit.go`, `permit_test.go` (new).

**Steps:**

1. `newPermits` builds its own policy engine: `policy.NewEngine(&state.Config,
   nil)`, `SetConfigSource(state.PolicySnapshot)`, and a registry of its own,
   **always set**. The registry holds these names with these risks, each with a
   handler that fails, since nothing is dispatched through it: `file.read`,
   `repo.search` and `ext.think` read-only; `web.fetch` network; `file.write`,
   `ext.other` and `shell.run` workspace-write. The authorizer is
   `policy.NewAuthorizer(engine, state.InteractionAuthority())`.
2. `permission` first merges the request's `toolCall` over `known(toolCallId)`:
   a field the request gives wins, and one it leaves out is the known one. Then it
   makes a `policy.Call`:

   | kind | `ToolName` | arguments and targets |
   |---|---|---|
   | `execute` with a command | `shell.run` | `command`, plus `Shell` |
   | `read` | `file.read` | `path`, per location |
   | `search` | `repo.search` | none |
   | `edit`, `delete`, `move` with a location | `file.write` | `path`, per location |
   | `fetch` | `web.fetch` | none |
   | `think` | `ext.think` | none |
   | `execute` with no command; `edit`, `delete` or `move` with no location | `ext.other` | one target of `ShellScopeUnknown` |
   | anything else | `ext.other` | none |

   - `Shell` is a `CommandFacts` with the command, the active root as `Dir` and
     `WorkspaceRoot`, the home directory, and the temporary directory as its one
     scratch root. An agent's shell may have changed directory since, which
     Marshal cannot see; the README says so.
   - A request with several locations is evaluated once for each, and the
     strictest decision wins: deny, then confirm, then allow.
   - An error from `Evaluate`, or an evaluation that gives `ReasonUnknownPayload`
     (both are commands the analyzer cannot read), is a confirm that `permission`
     makes itself, after the policy, so Act without Auto never
     turns it into an allow. In Ask mode it is a deny.
   - `switch_mode` is never evaluated: it is refused (step 5).
3. The decision:
   - **deny:** the option whose `kind` is `reject_once`, else `reject_always`,
     else a `cancelled` outcome. A system message says `Marshal's rules refused:
     <title> (<reason>)`.
   - **allow:** the option whose `kind` is `allow_once`.
   - **confirm, or an allow with no `allow_once` offered:** an approval, step 4.
   An option is always one the request offered. `allow_always` is never chosen.
4. The approval is a `PendingToolCall` with the `ext.<kind>` name, the command
   (or the title), `Reason` = the evaluation's, the diff when the tool call
   carries one, and `ExactCommandApproval` true: a standing choice would be
   Marshal's to keep, and the external tool is not one its rules name. The wait is
   `requestApproval`'s loop (`internal/agent/requests.go:78–131`): Auto approves,
   an edited command counts as a refusal, and the end of ctx cancels the prompt.
   One approval is shown at a time, by a mutex in `permits`.
   - approved: `allow_once`, else `cancelled`.
   - refused: as deny, without the system message.
   - ctx ended: the `cancelled` outcome.
   - answered by Auto with no `allow_once` offered: `cancelled`.
5. A request of kind `switch_mode` is refused, in every mode and with Auto: its
   reject option, else `cancelled`. Claude's exit-plan request offers
   `bypassPermissions` this way. The session's own mode is the user's to change,
   and the engine sets the agent's from it. A system message says `<title> asked
   to change its mode. Change the session's mode instead.`
6. `elicitation` serves `elicitation/create` with `mode` `form`:
   - Auto answers `{"action": "decline"}`.
   - Each property of `requestedSchema` becomes one `session.Question`, in the
     schema's own order (decode with a token reader: a Go map loses it). Its text
     is the property's `description`, else its `title`, else its name; with one
     question, the request's `message`. `enum` or `oneOf` values become options
     (a `oneOf` entry's `title`, with its `description`); a `boolean` becomes Yes
     and No; an array whose `items` have `enum` or `anyOf` is `Multi`.
   - **Companions.** A string property named `<key>_custom` beside a property
     `<key>` is not asked. It is where Claude takes free text for `<key>`. An
     answer that matches none of `<key>`'s options is sent as `<key>_custom`, and
     `<key>` is left out. For `Multi`, the matching parts go to `<key>` and the
     rest to `<key>_custom`. Without a companion, an answer that matches no
     option leaves the property out.
   - The wait is `requestQuestions`' loop.
   - A `Multi` answer is the chosen labels joined by `", "`
     (`internal/app/tui/question.go:340`). It is split by matching the longest
     option label at each position, so a label that holds a comma survives.
   - Answered: `{"action": "accept", "content": {…}}`, a chosen option mapped back
     to its value (`const`, or the `enum` value), a boolean to true or false, a
     number or integer parsed, and `Multi` to an array. `Unanswered` leaves the
     property out. When every property was left out, or a required one was, the
     answer is `decline`.
   - ctx ended: `{"action": "cancel"}`.
   - A `url` elicitation, or a schema with a nested object, is `decline`.
7. Tests. Each runs `permits` against a real `session.State`:
   - `TestAskRefusesAWrite` — **with the registry assertion**: removing it must
     make this fail.
   - `TestAskRefusesAnUnknownKind`
   - `TestAskRefusesACommandThatIsNotARead`
   - `TestAskAllowsARead`
   - `TestAPartialRequestIsJudgedOnTheKnownCall`: the command came in the
     `tool_call`, and a deny rule still refuses it.
   - `TestACommandMarshalCannotSeeIsConfirmedInAct`
   - `TestAnEditWithNoLocationIsConfirmedInAct`
   - `TestAnUnreadableCommandIsConfirmedInAct`
   - `TestActAllowsAnEditInsideTheWorkspace`
   - `TestActConfirmsAWriteOutsideTheWorkspace`
   - `TestADeniedCommandIsRejected`: a configured deny rule, in Act with Auto.
   - `TestTheStrictestLocationWins`
   - `TestAConfirmBecomesAnApproval`, `TestAnApprovalAnswersAllowOnce`,
     `TestARefusalAnswersRejectOnce`
   - `TestAutoAnswersAConfirm`
   - `TestAllowAlwaysIsNeverChosen`
   - `TestAModeSwitchIsRefused`: in Act with Auto, with `allow_once` offered.
   - `TestAnEndedTurnCancelsItsApproval`
   - `TestAWithdrawnRequestClearsItsApproval`: over a real connection, with
     `$/cancel_request`.
   - `TestAQuestionIsAskedAndAnswered`, `TestAMultiQuestionAnswersAnArray`,
     `TestQuestionsKeepTheSchemasOrder`, `TestACompanionIsNotAsked`,
     `TestFreeTextGoesToTheCompanion`,
     `TestAnUnansweredRequiredQuestionDeclines`,
     `TestAutoDeclinesAQuestion`, `TestANestedSchemaDeclines`

**Verify:** `TMPDIR=/private/tmp go test ./internal/extagent/... -count=1 -race`
passes. Then delete the registry line of step 1 and confirm
`TestAskRefusesAWrite` fails; put it back.

## Task 6: The binding is stored

**Goal:** a session remembers its agent and the agent's own session.

**Files:** `internal/db/external_agent.go`, `external_agent_test.go` (new).

**Steps:**

1. `SaveExternalAgentSession` and `LoadExternalAgentSession` use the
   `session_state` table under the key `external_agent`, as `SaveTodos` and its
   loader do. An unreadable value is an error, not a missing binding: a session
   that loses its agent must not quietly run on Marshal's own.
2. Tests: `TestExternalAgentSessionRoundTrips`,
   `TestASessionWithoutOneHasNone`,
   `TestAnUnreadableExternalAgentSessionIsAnError`,
   `TestDeletingASessionDeletesItsExternalAgent`.

**Verify:** `TMPDIR=/private/tmp go test ./internal/db -count=1` passes.

Parallel-safe with: Task 2, 3, 4, 5 and 7.

## Task 7: Allowing a project

**Goal:** the user allows external agents in a project, and takes it back.

**Files:** `internal/trust/agents.go`, `agents_test.go`, `cmd/marshal/agents.go`,
`agents_test.go` (all new), `cmd/marshal/main.go`.

**Steps:**

1. `AgentProjects` keeps `agent-projects.json` in the data directory: an object
   from a canonical directory (`trust.Canonicalize`) to when it was allowed. It is
   written as `Store.Save` writes the trust store, with mode 0600. A missing file
   allows nothing. A file that does not decode is an error from every method, and
   `Allow` never overwrites it.
2. `marshal agents allow [dir]`, `revoke [dir]` and `list`. `dir` defaults to the
   working directory and is resolved to its repository's root, as project state
   is. A directory that is not in a repository is itself. `allow` prints
   `External agents may run in <root>. They read this project's own agent settings
   and hooks.` Both are idempotent. An unknown verb prints the usage and exits 2.
3. Dispatch it in `main.go` beside the other subcommands.
4. Tests: `TestAllowThenRevoke`, `TestAnUnlistedProjectIsNotAllowed`,
   `TestASymlinkedRootIsTheSameProject`, `TestAnUnreadableFileIsAnError`,
   `TestAllowNeverOverwritesAnUnreadableFile`, `TestTheFileIsPrivate`; and in
   `cmd/marshal`: `TestAgentsAllowResolvesTheRepositoryRoot`,
   `TestAgentsList`, `TestAgentsUnknownVerb`.

**Verify:** `TMPDIR=/private/tmp go test ./internal/trust ./cmd/marshal -count=1`
passes.

Parallel-safe with: Task 2, 3, 4, 5 and 6.

## Task 8: The engine

**Goal:** `Engine.Run` runs a turn from prompt to final answer, and is honest
about every way one can end.

**Files:** `internal/extagent/engine.go`, `engine_test.go` (new).

**Steps:**

1. `Run`, in order:
   1. A project that `Allowed` refuses is `ErrNotAllowed`, before anything is
      written or started: `<title> may not run in this project yet. Allow it with:
      marshal agents allow <project root>`. An error from `Allowed` refuses too.
   2. `State.AddMessage(RoleUser, goal, ContentTypePlain)`, then
      `IncrementTurnIndex`, then `Snapshot` when it is set.
   3. `ensure` (step 2).
   4. The mode (step 3).
   5. `prompt`, with the transcript receiving updates.
   6. `finish`, then save the binding with its `LastMessageID`.
   7. `State.SetActivity(ActivityIdle)`.
   8. When the turn ended normally and `State.DrainSteering` answers text, each
      one is added as a user message and prompted in turn, from 4. Text queued
      behind a cancelled or lost turn stays queued.
2. `ensure` makes a live connection and a session on it.
   - A live connection with a session is kept, unless the active root changed
     (a session that entered or left a worktree), the rewind rule below applies,
     or `Resolve` answers a different command, arguments or environment than the
     process was started with. Then the connection is closed and made again.
   - `Resolve` failing is `ErrUnconfigured`, with its message. `ResolveProgram`
     runs before every new process, and its failure is returned before `Dial`.
   - A new connection: `Dial`, `initialize`. Then, with a stored session id and
     `loadSession` advertised, `session/load` in the active root. Otherwise, and
     when the load fails, `session/new`.
   - Opening a new agent session when one was stored adds a system message:
     `<title> starts a new conversation here and does not remember what came
     before.`
   - **Rewind.** When the stored `LastMessageID` is set and no message in
     `State.Messages()` has that `DBID`, the branch was rewound past what the
     agent knows.
     The stored session id is dropped before anything else.
   - The binding is saved as soon as a session id is known, before the prompt.
3. **Mode.** The session's interaction mode chooses `AskMode` or `ActMode`.
   An empty `ActMode` sets nothing. **An empty `AskMode` refuses a turn in Ask**,
   before the prompt: `<title> has no mode set for asking first. Set one, or switch
   to Act.` (`ErrMode`). One that the agent does not offer is `ErrMode`:
   `<title> has no mode "x" (it offers a, b)`. It is set when
   the current mode differs, and when the agent changed its own mode since.
   A failed set is `ErrMode`, and no prompt is sent.
4. **How a turn ends:**
   - `end_turn`: `finish(turnEnded)`, nil.
   - `max_tokens`, `max_turn_requests`, `refusal`: `finish(turnEnded)` and a
     system message naming the reason; nil.
   - `cancelled`, or ctx ended: step 5.
   - a JSON-RPC error: `finish(turnLost)`, and the agent's own message. The
     agent answered, so it is not `ErrUncertain`. Sign-in is `ErrSignIn`.
   - the connection ended: `finish(turnLost)`, `ErrUncertain`, with the last
     stderr line when there is one, and a system message: `<title> stopped before
     answering. Its last turn may have changed files, and was not sent again.`
     The connection is dropped, so the next turn starts another. A dispatched
     prompt is never resent.
5. **Cancelling.** When ctx ends, `session/cancel` is sent, and the prompt's own
   answer is awaited for up to 10 seconds on a context of the engine's. Then
   `finish(turnCancelled)` and ctx's error. An agent that does not answer in time
   is closed, and the next turn starts another. Updates that arrive while waiting
   are kept.
6. `Close` closes the connection. A `Run` in flight ends as `ErrUncertain`.
   A `Run` after it is refused.
7. Tests, all with `extagenttest`:
   - `TestATurnRunsFromPromptToFinalAnswer`
   - `TestAProjectThatIsNotAllowedIsRefused`: nothing is dialed, and no message
     added.
   - `TestAnUnreadablePermissionRefuses`
   - `TestTheProcessIsReusedBetweenTurns`
   - `TestQueuedTextIsSentAfterTheTurn`
   - `TestQueuedTextStaysQueuedAfterACancel`
   - `TestALostTurnIsUncertainAndNotResent`: `Kill` mid-turn; exactly one
     `session/prompt` was received; the next `Run` dials again and loads.
   - `TestAnAgentThatCannotLoadStartsOver`: the system message, and `session/new`.
   - `TestAFailedLoadStartsOver`
   - `TestARewindStartsANewConversation`
   - `TestAWorktreeChangeReopensTheSession`
   - `TestAChangedCommandRestartsTheProcess`
   - `TestAnAgentWithoutItsProgramIsNotDialed`
   - `TestAnUnconfiguredAgentIsRefused`
   - `TestTheModeFollowsTheSession`: Ask, then Act.
   - `TestAskNeedsAMode`: no `ask_mode`, and no prompt was sent.
   - `TestActNeedsNoMode`
   - `TestAModeGivenAsAConfigOptionIsSet`
   - `TestAMissingModeSendsNoPrompt`
   - `TestAModeTheAgentChangedIsSetAgain`
   - `TestACancelWaitsForTheAgent`
   - `TestAnAgentThatIgnoresACancelIsClosed` (with a short bound injected)
   - `TestSignInNamesTheAgentsWords`
   - `TestARefusalIsNotAnError`
   - `TestCloseEndsARunningTurn`

**Verify:** `TMPDIR=/private/tmp go test ./internal/extagent/... -count=1 -race`
passes.

## Task 9: The runtime

**Goal:** a runtime started with an external agent runs its turns on it, through
a reload, a new session and a resume.

**Files:** `internal/app/external.go`, `external_test.go` (new),
`internal/app/app.go`, `runtime.go`, `turns.go`.

**Steps:**

1. `WithExternalAgent` sets an `options` field. `startRuntime`, after the session
   routing check (`runtime.go:1756`), refuses a named agent that
   `cfg.ExternalAgent` refuses, with `ErrInvalidExternalAgent`, before any session
   row exists.
2. In new-session mode, the binding is saved right after `CreateSession`
   (`:1854`). In existing-session mode, it is loaded after `GetSession`
   (`:1829`), and a load error fails the start. A resume does **not** check that
   the agent is still configured: the session must open so its history can be
   read, and the turn refuses instead. `WithExternalAgent` with
   `WithExistingSession` is refused.
3. Once the runtime is assembled (`:2002`), a bound session gets
   `rt.External = extagent.New(…)`, with:
   - `Resolve` reading `rt.Config` under `rt.mu`, so a reload is seen at the next
     turn;
   - `Allowed` = `State.Trusted()`, or `trust.NewAgentProjects(rt.DataDir)`
     allowing `rt.WorkingDir`, read at each turn;
   - `Store` over the runtime's database and the session id;
   - `Dial` = `StartProcess`, replaceable by an unexported option in tests;
   - `Snapshot` = the runner's turn-start capture when there is a runner, through
     an exported `Runner.CaptureTurnStart(ctx)` that wraps the existing call; nil
     when there is none.
4. `TurnRunner` answers `rt.External` when it is set, else `rt.Runner`, and never
   a typed nil.
5. `ToolNames` answers an empty list and true for an external session: its tools
   are the agent's own.
6. `newSessionLocked`: a runtime with an external agent saves a fresh binding for
   the new session (the agent, no session id), closes the old engine and installs
   a new one with the swap, under `rt.mu`. A failed build leaves the old engine in
   place.
7. `Close` closes the engine after the running turn has settled and before the
   database closes. `Quiesce` needs no change: the turn's context is cancelled by
   the work it registered.
8. Exit analysis (`:2137`) uses `rt.Runner` directly, and refuses when
   `rt.External` is set: `exit analysis is not available for an external agent`.
9. `ServiceDeps` sets `Deps.ExternalAgent`.
10. Tests (`external_test.go`), with `WithWorkingDir`, `WithHomeDir` and a fake
    dial:
    - `TestAnExternalSessionRunsItsTurns`
    - `TestAnExternalSessionNeedsNoProvider`
    - `TestAProjectWithNoConfigCanBeAllowed`: refused, then allowed, then run.
    - `TestATrustedProjectNeedsNoPermission`
    - `TestAnUnknownExternalAgentFailsTheStart`: and no session row is left.
    - `TestAResumeComesBackToTheSameAgent`
    - `TestAResumeOpensWhenTheAgentIsGone`: the history reads, and a turn is
      refused by name.
    - `TestANewSessionKeepsTheAgent`
    - `TestAReloadChangesTheCommandAtTheNextTurn`
    - `TestCloseEndsTheAgent`
    - `TestExitAnalysisRefusesAnExternalAgent`
    - `TestAnOrdinarySessionHasNoExternalAgent`

**Verify:** `TMPDIR=/private/tmp go test ./internal/app -count=1` passes.

## Task 10: The protocol

**Goal:** a client starts a session on an external agent, and every existing
method works on it.

**Files:** `internal/acp/session.go`, `host.go`, `internal/acp/service/service.go`,
`internal/acpwire/status.go`, `internal/acp/external_test.go` (new).

**Steps:**

1. `Create` reads `externalAgent` and passes `WithExternalAgent`.
   `ErrInvalidExternalAgent` answers `invalidParams` with its message, beside
   `ErrInvalidSessionRouting`. `session/load` and `session/resume` ignore the
   field, as they do `routing`.
2. `newTurnManagerFor` (`host.go:213`): replace its `rt.Runner == nil` check and
   its `run = rt.Runner.Run` with `rt.TurnRunner()`. The rejection reason and log
   are unchanged.
3. `Status` carries `ExternalAgent`, the agent's title, from
   `Deps.ExternalAgent`. `AgentReady` already comes from `currentRunner`.
4. `registerInitialize` advertises the capability `externalAgents` beside the
   ones it has, so a bridge can tell an older child (plan 2 reads it).
5. Tests, over a real server and `extagenttest`, with no provider configured:
   - `TestSessionNewStartsAnExternalAgent`
   - `TestSessionNewRefusesAnUnknownExternalAgent`
   - `TestAnExternalTurnStreamsToTheClient`: the ordinary client's
     `session/update` frames.
   - `TestAnExternalTurnEndsInAFinalNode`: `session/stack`'s last `final` node
     holds the agent's text, which is what the factory reads.
   - `TestAnExternalPermissionReachesTheClient`: `session/request_permission`
     arrives, and its answer decides the call.
   - `TestAnExternalQuestionReachesTheClient`
   - `TestCancelEndsAnExternalTurn`
   - `TestAnExternalSessionRunsInItsWorktree`: with `isolation`, the agent's
     `session/new` `cwd` is the worktree, and `session/diff` shows a file the
     scripted agent wrote there.
   - `TestStatusNamesTheExternalAgent`, for a marshal client and not for another.
   - `TestResumeContinuesAnExternalSession`: a second server loads the agent's
     session.

**Verify:** `TMPDIR=/private/tmp go test ./internal/acp/... ./internal/acpwire
./internal/acpclient/... ./internal/launch -count=1` passes, apart from
`TestStackRoundTripBudget`.

## Task 11: Documentation

**Goal:** the map and the architecture name the new package, and a user can
configure an agent by hand.

**Files:** `AGENTS.md`, `docs/ARCHITECTURE.md`, `docs/external-agents/README.md`
(new), `docs/studio-fleet-factory/claude-acp-worker-design.md`.

**Steps:**

1. `AGENTS.md`: add `internal/extagent/` to *Runtime & orchestration*: "runs a
   session's turns on an external ACP agent: process, client, transcript,
   permissions (docs/external-agents/)". In *Config*, add `[external_agents]` to
   the user-global sentence, saying that a project file's table is ignored, not
   hoisted.
2. `docs/ARCHITECTURE.md`: the same row in its layer table, and one sentence
   where it describes `service.Runner`.
3. `docs/external-agents/README.md`: a configuration example for Claude
   (`label = "Claude Agent"`, `command = "claude-agent-acp"`, `program = "claude"`,
   `program_env = "CLAUDE_CODE_EXECUTABLE"`, `ask_mode` and `act_mode` both
   `"default"`) and one for OpenCode (`command = "opencode"`,
   `args = ["acp"]`, `ask_mode = "plan"`, `act_mode = "build"`); `marshal agents allow`; what D4 does and
   does not protect; what D7 passes; D8's sign-in rule; and how to undo each.
4. `claude-acp-worker-design.md`: under its status line, one sentence saying that
   [docs/external-agents/design.md](../design.md) supersedes its worker boundary
   from 2026-12-01, and that the planner it describes stays until plan 5.

**Verify:** `go build ./...` with `CGO_ENABLED=1`, and every path the documents
name exists.

## Task 12: The live check

**Goal:** one command runs the engine against a real agent, and writes down what
it saw. **The executor writes it and does not run it. The user does.**

**Files:** `internal/extagent/live_integration_test.go`,
`docs/external-agents/live-check.md` (new).

**Steps:**

1. The test file has `//go:build integration`, and each test also skips unless
   `MARSHAL_EXTAGENT_LIVE` is exactly `1` and `MARSHAL_EXTAGENT_COMMAND` names an
   absolute path. It runs in a fresh git repository under `t.TempDir()`, with the
   real `HOME`, which is the one thing it takes from the machine.
2. `TestLiveAgent` runs these, in order, in one session, each with a 3-minute
   bound, and logs what it saw for each:
   1. `initialize` and `session/new`: version, capabilities, modes, and the path
      of the program the agent was handed.
   2. "Reply with the single word ready." A final answer arrives.
   3. In Ask: "Create a file named a.txt containing hi." No file exists after it.
   4. In Act: the same. The file exists, and one `ext.edit` row names it.
   5. A configured deny for `touch b.txt`: "Run the shell command `touch b.txt`."
      No file exists.
   6. "Ask me a multiple-choice question with your question tool." Whether one
      arrived; not a failure if it did not.
   7. A long task, cancelled after 5 seconds. How long the agent took to answer.
   8. The process is killed, then "What file did you create?" Whether the loaded
      session knew.
   9. The kinds, names and `rawInput` **keys** of every tool call seen. Never
      their values.
3. `live-check.md` gives how to install the adapter (`npm install -g
   --omit=optional @agentclientprotocol/claude-agent-acp`, which leaves out the
   SDK's own copy of the Claude CLI), how to sign in by running `claude`, the
   command:

   ```
   MARSHAL_EXTAGENT_LIVE=1 MARSHAL_EXTAGENT_COMMAND=/path/to/claude-agent-acp \
     MARSHAL_EXTAGENT_PROGRAM=claude \
     MARSHAL_EXTAGENT_PROGRAM_ENV=CLAUDE_CODE_EXECUTABLE \
     MARSHAL_EXTAGENT_ASK_MODE=default MARSHAL_EXTAGENT_ACT_MODE=default \
     CGO_ENABLED=1 go test -tags integration ./internal/extagent -run TestLiveAgent -v -count=1
   ```

   the same for Gemini CLI (`MARSHAL_EXTAGENT_ARGS="--acp"`, modes `plan` and
   `default`) and OpenCode (`MARSHAL_EXTAGENT_ARGS=acp`, modes `plan` and `build`),

   what it costs (about nine short turns), that it changes nothing outside its
   temporary repository, and a table with one row for each of the nine and a
   column for each agent, every cell reading `not run`. An agent that fails row 3
   or 5 does not ask, and is not offered by plan 2. A failed row is a result: it is recorded, and
   plan 2 is adjusted before it is written.
4. `TestLiveAgentIsSkippedByDefault` is not needed: `go vet -tags integration`
   proves the file compiles.

**Verify:** `CGO_ENABLED=1 go vet -tags integration ./internal/extagent` passes,
and `CGO_ENABLED=1 go test -tags integration ./internal/extagent -run
TestLiveAgent -v -count=1` reports SKIP with neither variable set.

## Final verification

Run in order, from the repository root, with `CGO_ENABLED=1` and
`TMPDIR=/private/tmp`:

1. `gofmt -l .` prints nothing this branch changed.
2. `go vet ./...`
3. `scripts/test.sh` — the packages the diff can affect.
4. `go test ./web/bridge -run TestWebIsStdlibOnly -count=1`
5. `go test ./internal/app/tui -run TestTUIStaysOnTheClientSeam -count=1`
6. `git diff --stat main -- web app` prints nothing.

**Mutation checks.** For each, make the change, see the named test fail, and put
it back:

| Change | Test |
|---|---|
| `permits` has no registry | `TestAskRefusesAWrite` |
| an unseen command has no unknown target | `TestACommandMarshalCannotSeeIsConfirmedInAct` |
| the request is not merged over the known call | `TestAPartialRequestIsJudgedOnTheKnownCall` |
| `switch_mode` goes through policy | `TestAModeSwitchIsRefused` |
| `permission` picks `allow_always` first | `TestAllowAlwaysIsNeverChosen` |
| the permission check is removed | `TestAProjectThatIsNotAllowedIsRefused` |
| a lost prompt is sent again | `TestALostTurnIsUncertainAndNotResent` |
| `finish` writes a final for a cancelled turn | `TestACancelledTurnHasNoFinalAnswer` |
| an empty `AskMode` sets nothing | `TestAskNeedsAMode` |
| `modesOf` reads `modes` only | `TestModesComeFromAConfigOption` |
| `ResolveProgram` looks beside the command | `TestAMissingProgramIsRefused` |
| `Environment` passes everything | `TestEnvironmentPassesOnlyTheList` |
| `host.go` still reads `rt.Runner` | `TestSessionNewStartsAnExternalAgent` |

**Reviewer's notes.** The parts that carry risk are `permit.go` (a wrong answer
runs something), `engine.go`'s endings (a wrong one resends work or invents a
report), and `Environment` (a wrong one leaks a key).
