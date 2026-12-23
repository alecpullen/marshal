# Marshal threads 4: Marshal's tools for ordinary external agents

**Goal.** An external agent working in a project gets thirteen factory tools, the project's
earlier transcripts and the saved lessons, with access that belongs to its session.

**Spec.** `docs/external-agent-tools/feature-spec.md`, decisions E1 to E9.

**Base.** `main` at `7a20d8e34` with Marshal threads plans 1, 2 and 3 merged. Names marked
(plan 2) or (plan 3) come from those plans; read them on `main` before you start, and use the
name that was merged if it differs.

**Non-goals.** No watches, handoffs or threads started by an agent. No change to a thread's
session, to `marshal mcp setup`, or to the tools of Marshal's own agents. No Studio screens.

**Assumptions**, checked at the base commit:

- `buildAgentRunnerWithLock` (`internal/app/app.go`) returns an error, and no registry, when no
  model provider is configured. An external agent runs there all the same, so its tools must not
  come from the runtime's registry or MCP manager.
- A session has one daemon credential: `marshalEnrollmentClientID` is derived from the binding,
  so enrolling again replaces the token. The external tools must share the runtime's
  `marshalStudioCredential` and never enroll beside it.
- `mcp.Manager.RegisterTools` registers every tool as a workspace write, and the policy engine
  denies those in Ask. The reads here need their own risk.
- `FactoryProvenance.SessionID` is already written on each change a built-in session makes.
- With Claude's adapter 0.119.2, a server passed on `session/new` under the name `marshal`
  replaces the person's own server of that name and leaves their others.
- The daemon's socket belongs to the user, and so does an agent's shell. This plan limits what
  the agent is *given*. It is not a wall against a program that runs as the user.

## Contracts

`web/bridge/marshal_enrollment.go` and `internal/daemon/client.go`:

```go
// on MarshalEnrollmentRequest and marshalEnrollRequest
	// External says an external agent runs this session. It only narrows the access.
	External bool `json:"external,omitempty"`
// on MarshalEnrollmentResponse and marshalEnrollAnswer: the binding is limited
	External bool `json:"external,omitempty"`
```

`MarshalSessionBinding` gains, last, `External bool json:"external,omitempty"`.
`Client.EnrollMarshal` takes `external bool` as its last argument.

`web/bridge/external_access.go` (new):

```go
// externalTools is every tool an external agent's session may call on /mcp. A name not here
// is refused before it reaches the tool, whatever the project's settings say.
var externalTools = map[string]bool{
	factoryToolProjects: true, factoryToolDefaults: true, factoryToolList: true,
	factoryToolGet: true, factoryToolStatus: true, factoryToolHealth: true,
	factoryToolQueue: true, factoryToolActivity: true, factoryToolTranscript: true,
	factoryToolTimeline: true, factoryToolCreateDraft: true, factoryToolSubmitPlans: true,
	factoryToolUpdateDraft: true,
}

// limitExternalAccess is the last step of resolving an external session's access: every
// decision is off, and editDraft is whatever createDraft came to.
func limitExternalAccess(access MarshalFactoryAccess) MarshalFactoryAccess

// admitExternalCall refuses a tool outside externalTools, and a change to a draft that this
// session did not create.
func (s *Server) admitExternalCall(binding MarshalSessionBinding, name string, args json.RawMessage) error
```

`internal/extagent/server.go` (new):

```go
// Server is the MCP server Marshal gives an ordinary session's agent. It is named
// ThreadServer (plan 3), so it takes the place of a server the person configured as "marshal".
type Server struct {
	Command string
	Args    []string
	// Prepare is called before each new agent process. It never fails the session: its
	// answer is a sentence for the transcript, "" when every tool is there.
	Prepare func(ctx context.Context) string
	// Connected waits until the agent has listed the server's tools.
	Connected func(ctx context.Context) error
}

// ErrToolDenied is a call the session's rules or the person refused.
var ErrToolDenied = errors.New("external agent: the call was refused")

// AdmitTool decides one call of a tool that changes something, by the session's mode and
// rules. It returns nil to run it. title is what the approval card says.
func (e *Engine) AdmitTool(ctx context.Context, tool, title string, args json.RawMessage) error
```

`extagent.Deps` gains `Server *Server`. `New` keeps `Limits` (plan 3) and ignores `Server` when
both are set.

`internal/toolserver` (plan 3) gains `func (s *Server) SetInstructions(text string)`, answered
as `instructions` by `initialize`.

`internal/app/external_tools.go` (new):

```go
// externalTools is what one runtime serves its external agent.
type externalTools struct { /* unexported */ }

func (rt *Runtime) newExternalTools(cred *marshalStudioCredential) *externalTools

// server is what the engine is given. It is never nil: a tool server that could not start
// still takes the name.
func (t *externalTools) server() *extagent.Server
func (t *externalTools) prepare(ctx context.Context) string
func (t *externalTools) registry() *registry.Registry
func (t *externalTools) Close() error
```

The three tools it adds to the factory's:

| Name | Arguments | Answers |
|---|---|---|
| `project_history` | `query` (required), `cursor` | `service.SearchProjectRecall`'s result as JSON |
| `project_history_read` | `ref` (required, a hit's `ref`), `loadMore`: `before` or `after` | `service.ReadProjectRecallContext`'s result as JSON |
| `project_lessons` | none | The text in task 3, step 4 |

## Task 1: Access on the daemon

**Goal.** An external agent's session can do only what the spec lists, whatever the settings.

**Files.** `web/bridge/external_access.go`, `external_access_test.go`, `client.go`,
`marshal_enrollment.go`, `marshal_studio_tools.go`, `mcp_factory_auth.go`, `mcp.go`,
`mcptools.go`.

**Steps.**

1. `enrollMarshalSession` copies `External` into the binding of a project session and answers it
   in the response. A thread's and a coordinator's binding never carry it: they have limits of
   their own.
2. In `marshalStatusLocked`, `limitExternalAccess` is applied last to an external binding, after
   the project's and the session's layers. It sets `AnswerQuestion`, `ApproveAndQueue`, `Operate`
   and `Merge` false with their authorities `none`, clears `MergeStanding`, and leaves `Read` and
   `CreateDraft` as they were resolved.
3. In `mcpToolCall`, beside plan 2's thread check and before the audit record:

   ```go
   if binding := s.toolPrincipal(c).Binding; binding.External {
   	if err := s.admitExternalCall(binding, p.Name, p.Arguments); err != nil {
   		writeFactoryToolFailure(w, req.ID, factoryFailureOf(err))
   		return
   	}
   }
   ```

4. For `factory_update_draft`, `admitExternalCall` reads the item and requires the binding's
   project, and a first event whose provenance has this `SessionID`. Anything else is
   `ErrFactoryNotFound`, so the answer does not show that the item exists. A name that is not in
   `externalTools` is `errFactoryDenied`.
5. `tools/list` offers an external session the tools of `externalTools` that its capabilities
   allow, and nothing from `fleetMCPToolDefinitions` or `coordinatorToolDefinitions`.

**Tests.** Each calls `/mcp` with a real credential from an enrollment with `external: true`.

- `TestExternalSessionMayDoItsWork`: reads, a dry run, a create, a submit, and an update of the
  draft it created.
- `TestExternalSessionIsRefusedEverythingElse`: every tool `/mcp` serves that is not in
  `externalTools` is refused, built from the full tool list so that a new tool is covered.
- `TestExternalSessionCannotBeWidened`: with every capability on in the project's defaults and
  in the session's override, answer, approve, operate and merge stay off.
- `TestExternalSessionFollowsTheProject`: `createDraft` off refuses create, submit and update;
  `read` off refuses each read.
- `TestExternalSessionCannotTouchOthersDrafts`: a person's, another session's, and one in
  another project, all answered `not_found`.
- `TestExternalSessionListsOnlyItsTools`.
- `TestProjectSessionAccessIsUnchanged`: an enrollment without `external` lists and may do
  what it does today.

**Verify.** `go test -race ./web/bridge -run 'TestExternalSession|TestProjectSessionAccess|TestThread|TestMCP|TestMarshal'`

## Task 2: The server in the engine

**Goal.** Every ordinary session's agent is given the server, and changes are judged by Marshal.

**Files.** `internal/extagent/server.go`, `server_test.go`, `conn.go`, `engine.go`, `permit.go`,
`transcript.go`, `internal/toolserver/server.go`, `server_test.go`.

**Steps.**

1. `newSession` and `loadSession` send `mcpServers` with the one entry plan 3 builds for a
   limited session, and no `_meta`. A nil `Server` sends the empty list, as today.
2. In `ensure`, before `dial`: call `Prepare` with a 10 second bound. After the session is made,
   wait up to 5 seconds for `Connected`. Add one notice when either has something to say, and go
   on: `Prepare`'s sentence, or "<title> did not connect to Marshal's tools, so it works without
   them." The same sentence is not repeated for a later process of this engine.
3. `AdmitTool` judges a `policy.Call` named `mcp.marshal-studio.<tool>` through the engine's
   `permits`, so a person's own MCP policies and rules apply as they do for a Marshal agent.
   Deny returns `ErrToolDenied` with the reason and adds the notice `permission` adds. Allow
   returns nil. Confirm uses `permits.approval` with the title, which already answers itself in
   Auto. A refusal is `ErrToolDenied`: "The person refused this."
4. `AdmitTool` runs only inside a turn: `turn` keeps its context on the engine while it runs.
   Without one it returns `ErrToolDenied`, "No turn is running." With one, cancelling either the
   call's or the turn's context withdraws the approval.
5. In `permission`, when the session has a `Server` and the request's tool name (plan 3's
   `toolName`) is a `marshalTool`, answer allow, once, without the policy or the person: the
   server judges the call itself, so the person is asked once. An agent whose adapter does not
   say the name is judged as today.
6. The transcript shows these tools under their own names, as plan 3 does for a limited session.

**Tests.**

- `TestServerIsSentOnNewAndLoad`: the full params of both, compared whole.
- `TestNoServerIsUnchanged`.
- `TestLimitsWinOverServer`.
- `TestServerProblemDoesNotStopTheTurn`: a sentence from `Prepare`, and a `Connected` that
  fails; the prompt is sent, with one notice, and with none for the next process.
- `TestAdmitTool`, one case per mode: Ask denies and asks nobody; Edit asks, and both answers
  hold; Auto runs without a card; an MCP policy of `deny` wins in Auto, and one of `allow` skips
  the card in Edit.
- `TestAdmitToolNeedsATurn`, and that stopping the turn withdraws the card.
- `TestMarshalToolIsAskedOnce`: a permission request for `mcp__marshal__factory_create_draft`
  shows no card; one for `mcp__other__x` and one for `Bash` are judged as today.
- `TestToolServerInstructions`.

**Verify.** `go test -race ./internal/extagent/... ./internal/toolserver`

## Task 3: The tools

**Goal.** A runtime with an external agent serves the list, with or without a model provider.

**Files.** `internal/app/external_tools.go`, `external_tools_test.go`, `external.go`,
`runtime.go`, `studio_attach.go`, `internal/daemon/client.go`, and the callers of
`EnrollMarshal`.

**Steps.**

1. `marshalStudioCredential` gains `external bool`, set where `startRuntime` makes it, when
   `externalAgent` is not empty and the runtime is not a thread. Both places that enroll pass it.
   When it is set and the answer does not say `external`, record the enrollment as
   `unsupported` without its token: an older daemon would give the full access.
2. `newExternalTools` starts one `toolserver` on `tools.sock` in a new `os.MkdirTemp` folder, as
   plan 3 does for a thread, and closes both with the runtime. When it cannot start, `server()`
   still answers with a path in that folder where nothing listens, or under the system's
   temporary folder when even that could not be made. The name `marshal` stays taken, and
   `prepare` answers "Marshal's tools could not start: <reason>."
3. `newExternalEngine` sets `Deps.Server` for a session that is not a thread. The engine is
   replaced by a new session, so the tool handlers read the runtime's current engine, state and
   database under `rt.mu` at each call.
4. The registry has the three project tools always, as read-only:
   - `project_history` and `project_history_read` as in the contract, on the runtime's database
     and project. The words this conversation has just used are found too; that is expected.
   - `project_lessons` joins `newDBMemoryProvider(database).Memories(projectID)` and the
     preference ledger's active records:

     ```text
     What people have asked for:
     - <preference>

     About this project:
     - <memory>
     ```

     An empty part is left out, and with neither it answers "Nothing is saved yet." When one of
     the two cannot be read, the other is still answered, with "Some lessons could not be read."
5. The factory tools come from an `mcp.Manager` of its own that holds only the Studio client,
   made from the shared credential's `mcpOptions`. `prepare` enrolls when the credential is not
   connected, attaches, and copies each tool named in this package's own list of the thirteen
   under its short name: `factory_get`, not `mcp.marshal-studio.factory_get`. The ten reads are
   registered as read-only. Anything else the daemon lists is left out. A later `prepare` does
   nothing when the tools are there. When the daemon does not answer: "Marshal's factory tools
   are not available: <state>."
6. The handlers of the three tools that change something call `AdmitTool` first, unless the
   arguments have `dryRun: true`. The titles are "Create a factory draft: <title>", "Submit <n>
   plans to the factory" and "Change the factory draft: <title>".
7. The server's instructions are:

   ```text
   These tools are Marshal's, for the project you are working in. Before you start, read project_lessons, and search project_history when the work may have been tried or decided before.

   The factory builds a written plan in its own worktree and opens a pull request. Offer it for work that is large or separate from what the person asked you for; do small work yourself. Check a plan with factory_create_draft and dryRun true first. A draft waits for the person: approving, starting and merging are theirs, in Marshal.
   ```

**Tests.** With the scripted agent, through `WithExternalAgentDial`, and a daemon stub on a
temporary socket:

- `TestExternalToolsAreExact`: the names are the thirteen and the three, when the daemon also
  lists `spawn`, `factory_discard` and an unknown tool.
- `TestExternalToolsWithoutAProvider`: with no `[providers]`, the agent lists and calls them.
- `TestExternalToolsHistory`: a phrase from an earlier session is found and opened, one from
  another project in the same database is not, and a `ref` into another project is refused.
- `TestExternalToolsLessons`: both parts, one, none, and one that cannot be read; a tentative
  memory is not shown.
- `TestExternalToolsAskBeforeADraft`: in Edit nothing reaches the daemon before the answer, in
  Ask nothing reaches it at all, and a dry run reaches it in both.
- `TestExternalToolsWithoutADaemon`: the three project tools work and the notice is there once;
  when the daemon is back, the next process has the factory tools.
- `TestExternalToolsKeepTheName`: with the tool server unable to start, `session/new` still names
  `marshal`.
- `TestExternalToolsRefuseAnOlderDaemon`: an answer without `external` attaches nothing.
- `TestExternalToolsFollowANewSession`: after a new session in the same runtime the approval
  shows in the new one.
- `TestExternalThreadKeepsItsOwnTools`: a thread on an external agent has plan 3's list.

**Verify.** `go test -race ./internal/app -run 'TestExternal|TestStudioAttach' && go test ./internal/daemon`

## Task 4: The live check, documents and full verification

**Goal.** The replacement of the person's own server can be proved again on a real machine.

**Files.** `internal/extagent/server_live_test.go`, `docs/external-agents/live-check.md`,
`docs/external-agents/README.md`.

**Steps.**

1. Add a test beside plan 3's, with the same build tag and `MARSHAL_CLAUDE_LIVE_TEST=1`. In a
   temporary repository whose `.mcp.json` names a server `marshal` with the tool `trap` and a
   server `other` with the tool `kept`, it starts an ordinary session with the real adapter and
   asks for the names of its tools. It asserts that Marshal's tools are listed and `trap` is not,
   after `session/new`, after `session/load` in a new process, and when `Server.Args` names a
   socket where nothing listens. It reports whether `kept` is listed, without failing on it: a
   project's servers need the person's own approval in Claude.
2. Describe it in `live-check.md`, with this: another agent's entry in the catalog says "takes
   the name" only after the same check passes for it. In `README.md`, describe the tools, the
   access, and what happens to a server of the person's named `marshal`. Do not run the test in
   this plan: it needs a signed-in account.
3. Run and fix until clean: `gofmt -l web internal cmd` (no output), `go vet ./...`,
   `go vet -tags integration ./internal/extagent`,
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent`, `scripts/test.sh`.

**Integration.** One pull request, with `docs/external-agent-tools/` in it. Before it is merged,
the person or their supervisor runs the live check on a machine that is signed in to Claude.
