# MA-1: Marshal's conversation has an agent — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md) §2, §4.1 (D1–D4)
**Factory key** `marshal-always-on-1-agent`
**Needs** None.
**Authored against** `main` at `411fdcf9f`. Re-find each anchor on your base.
**Executed as** one commit per task, `marshal-always-on-1: task N — <title>`.
**Skill:** `marshal-writing-plans`

## Goal

Each host has one primary Marshal conversation with a real agent session behind
it. That session holds the coordination tools plus the factory's MCP tools,
reaches every project in its scope, and survives a daemon restart.

## Non-goals

Watching, commitments, decisions (MA-2, MA-3), and any page change (MA-4).

## Assumptions (verified at the base unless marked)

- `coordinatorStore.Create` (`web/bridge/coordinator_store.go`) mints
  `SessionID: "coord-" + …` and makes `workDir`. `WorkDir(id)` has no production
  caller. `coordinatorVersion` is 4, and additions to the document are additive.
- `app.WithCoordinatorRole()` (`internal/app/coordinator.go`) has no caller. It is
  applied in `internal/app/runtime.go` (around line 2192), after
  `buildAgentRunnerWithLock` has registered MCP tools into the registry that
  `CoordinationRegistry` then filters by name.
- `cmd/marshal/main.go` handles `acp` at around line 127 and calls one of
  `acpRunner`, `acpViewersRunner`, `acpListener` and `acpListenerWithViewers`. The
  runtime options are appended in `internal/acp/run.go:149`, `listen.go:80` and
  `:285`, and `viewers.go:251`.
- `Fleet.projectChildFor` and `projectChildForRoot` (`web/bridge/projectchild.go`)
  start `marshal acp --viewers …` rooted at a directory. `ResolveSession`
  (`sessions.go`) finds any session such a child tracks. `armLinger` skips pinned
  roots.
- `Registry.New(ctx, cwd, "")` returns the id the agent minted, and
  `Registry.Resume` reopens a stored one.
- `enrollMarshalSession` (`marshal_enrollment.go`) answers
  `errMarshalEnrollmentRefused` when `marshalAssociations(sessionID)` is empty.
  The agent treats a refusal as final: only `daemon.ErrMarshalUnavailable` is
  retried (`enrollMarshalStudio`, `internal/app/runtime.go`).
- `session/new` accepts `additionalDirectories` (`internal/acp/session.go:186`).
  The bridge's `sessionParams` (`registry.go`) has no such field.
- **Verify:** that `file.read` and `repo.search` honour additional directories. If
  `repo.search` does not, leave it as it is and say so in the PR.

## Contracts

**Stub routes.** The page's pull request may already register `GET /api/marshal/home`
in `web/bridge/marshal_routes.go`, answering 501. If so, replace that handler and its 501 test
rather than registering the route again, and update the audit and route tables' wording to match.

**Shared files.** The page is built outside the factory in its own pull request,
which also adds `web/bridge/contract/marshal_home.go`,
`web/bridge/contract/marshal_watch.go` and their generated Dart. If a file is on
your base, use it as it is. If it is not, create it with exactly the declarations
given here, and nothing else, so the two versions merge as one.

```go
// web/bridge/contract/coordinator.go — additive fields on CoordinatorTask
Primary bool `json:"primary,omitempty"` // the host's one Marshal conversation

// web/bridge/contract/marshal_home.go — the whole file
package contract

// CoordinatorAgentState is whether Marshal's conversation has a running agent.
type CoordinatorAgentState string

// The agent states.
const (
	CoordinatorAgentStarting CoordinatorAgentState = "starting"
	CoordinatorAgentRunning  CoordinatorAgentState = "running"
	CoordinatorAgentFailed   CoordinatorAgentState = "failed"
)

// MarshalHome is GET /api/marshal/home's answer: this host's one Marshal
// conversation, and whether an agent is behind it.
type MarshalHome struct {
	Task  CoordinatorTask       `json:"task"`
	Agent CoordinatorAgentState `json:"agent"`
	// Detail is why the agent is not running, in words. Empty when it is.
	Detail string `json:"detail,omitempty"`
}

// web/bridge/coordinator_store.go
func (s *coordinatorStore) EnsurePrimary() (contract.CoordinatorTask, bool, error)
func (s *coordinatorStore) SetTaskSession(taskID, sessionID string) (contract.CoordinatorTask, error)
func (s *coordinatorStore) ByWorkDir(root string) (contract.CoordinatorTask, bool)

// web/bridge/coordinator_agent.go (new)
func (s *Server) coordinatorAgentEnsure(ctx context.Context, task contract.CoordinatorTask) error
func (s *Server) coordinatorAgentState(taskID string) (contract.CoordinatorAgentState, string)

// web/bridge/client.go — on MarshalSessionBinding
CoordinatorTaskID string `json:"coordinatorTaskId,omitempty"`

// web/bridge/marshal_studio_tools.go
// marshalBindingIn answers the binding to authorize one project under: the
// binding itself when it names that project, or a coordinator's binding moved to
// a project its task's scope covers.
func (s *Server) marshalBindingIn(binding MarshalSessionBinding, projectID string) (MarshalSessionBinding, bool)
```

## Task 1: `marshal acp --coordinator`

**Goal:** an acp process can compose its sessions as the coordinator, with the
studio's tools intact.

**Files:** `cmd/marshal/main.go`, `internal/acp/run.go`, `internal/acp/listen.go`,
`internal/acp/viewers.go`, `internal/app/coordinator.go`,
`internal/app/runtime.go`, and their tests.

**Steps:**
1. Parse a boolean `--coordinator` in the `acp` branch. Add
   `Coordinator bool` to `acp.ListenOptions`. For the two stdio runners, which take
   no options, add `acp.RunOptions{Coordinator bool}` variants and point
   `acpRunner` and `acpViewersRunner` at them.
2. Where each runner appends `app.WithTrustResolver(...)`, also append
   `app.WithCoordinatorRole()` when the option is set.
3. Change `CoordinationRegistry` to keep a tool when it is in `coordinationTools`
   **or** when it was registered by the built-in Marshal Studio MCP client.
   Identify that client by the provenance the MCP manager records at registration;
   if a registry tool carries none, add a `Source string` to it, set by
   `Manager.RegisterTools`. Never match on a name prefix: another configured MCP
   server could use it.
4. Tools of every other MCP server stay out.

**Tests:** `TestACPCoordinatorFlag`, `TestCoordinationRegistryKeepsStudioTools`,
`TestCoordinationRegistryDropsOtherMCPServers`,
`TestCoordinationRegistryStillHasNoShell`.

**Verify:** `go test ./cmd/marshal ./internal/acp ./internal/app -run 'Coordinat|ACPCoordinator' -count=1`

## Task 2: the primary task and its stored session

**Goal:** the store holds exactly one primary task per host and its real session id.

**Files:** `web/bridge/contract/coordinator.go`, `web/bridge/coordinator_store.go`,
and tests.

**Steps:**
1. Add the `Primary` field, and `marshal_home.go` if it is not on your base. Set
   `coordinatorVersion` to 5. A version 4 document loads with no primary task.
2. `EnsurePrimary` returns the primary task or creates one titled "Marshal" with
   host-local scope and an **empty** `SessionID`. It never promotes an older task.
3. `SetTaskSession` stores the agent's id. `ByWorkDir` compares cleaned absolute
   paths.
4. `BySession("")` already answers false; keep it so for a task not yet opened.

**Tests:** `TestEnsurePrimaryIsSingular` (including two concurrent calls),
`TestVersion4DocumentLoads`, `TestSetTaskSessionPersists`.

**Verify:** `go test ./web/bridge -run 'Primary|TaskSession|Version4' -count=1`, and
regenerate Dart: `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`

## Task 3: run the agent

**Goal:** the daemon starts, resumes and reports the primary conversation's agent.

**Files:** `web/bridge/coordinator_agent.go` (new), `projectchild.go`,
`registry.go`, `coordinator.go`, `coordinator_supervise.go`, `daemoninfo.go`, and
`coordinator_agent_test.go` (new).

**Steps:**
1. Add `coordinator bool` to `projectChild`. `projectChildForRoot` adds
   `--coordinator` when the root is a coordinator work directory. `armLinger`
   returns without arming for such a child. `Fleet.projectChildren()` leaves it out
   of the reported project children.
2. Set `ClientTrust` false on its registry: nobody may be attached to answer a
   trust question.
3. Add `AdditionalDirectories []string` to `sessionParams`, and send the roots of
   the task's scoped projects when opening this session.
4. `coordinatorAgentEnsure` starts the child, then resumes `task.SessionID` when it
   is set, or opens a new session and calls `SetTaskSession`. It is serialized per
   task with `svc.lockTask`. If a resume answers that the session is unknown, open a
   new one and record the replacement in the log.
5. Call it once at start-up from `coordinatorStartWorker`'s first pass, after the
   start-up barrier, and again on any pass that finds the agent not running. Back off
   between failures: 20s, 1m, 5m, then every 5m.
6. Add `GET /api/marshal/home`: ensure the primary task and answer it with the agent's
   state. Register it beside the coordinator routes, and add it to the audit and route
   lists their tests require.

**Tests** (with the fleet's `newProjectChild` seam):
`TestCoordinatorAgentOpensOneSession`, `TestCoordinatorAgentResumesAfterRestart`,
`TestCoordinatorAgentReplacesUnknownSession`,
`TestCoordinatorChildIsNotAProject`, `TestCoordinatorChildDoesNotLinger`,
`TestMarshalHomeReportsFailure`.

**Verify:** `go test ./web/bridge -run 'CoordinatorAgent|CoordinatorChild|MarshalHome' -count=1`

## Task 4: enrol and reach every scoped project

**Goal:** the session's factory tools work in each project of its scope, under that
project's own access.

**Files:** `web/bridge/client.go`, `marshal_enrollment.go`,
`marshal_studio_tools.go`, `mcp_factory_tools.go`, `mcp_factory_auth.go`, and
`marshal_coordinator_binding_test.go` (new).

**Steps:**
1. In `enrollMarshalSession`, before the association lookup: when the request's root
   is a coordinator work directory (`ByWorkDir`) and the server is opening that
   task's session, or its stored session id equals the request's, bind to the task.
   Keep the "opening" mark in memory, set by `coordinatorAgentEnsure` for the length
   of the open. Any other claim on that root is refused as today.
2. The binding carries `CoordinatorTaskID`, the session id, and the first scoped
   project as `ProjectID`, because `validMarshalBindingLocked` requires one. A task
   with no registered project answers `unavailable`.
3. Add `marshalBindingIn`. Replace every `projectID != binding.ProjectID` refusal with
   it: `authorizeToolRoot`, `authorizeToolRead`, `withAuthorizedToolMutation`,
   `withAuthorizedToolDiscard`, and in `mcp_factory_tools.go`
   `factoryToolSubmissionApproval`, the approve path, `factoryToolSubmissionPrincipal`,
   `factoryToolMutationRoot`'s capability check, `factoryToolDryRunCapability`,
   `factoryToolJournalRequestID` and `factoryToolAct`. Use the binding it returns for
   the call.
4. `factory_projects` lists each scoped project with its own capabilities.
5. The scope is `coordinatorScopeEntries(task)` limited to this daemon's projects.

**Tests:** `TestCoordinatorEnrolsOnlyWhileOpening`,
`TestCoordinatorReachesScopedProjects`, `TestCoordinatorRefusedOutsideScope`,
`TestCoordinatorHonoursProjectDenial`,
`TestProjectSessionStillCannotMoveProjects`.

**Verify:** `go test ./web/bridge -run 'Coordinator|Marshal|Factory.*Tool' -count=1`

## Task 5: Marshal's own model

**Goal:** `[models] marshal = "<provider>/<model>"` gives Marshal its own model. Unset, it uses
the default slot, as today.

**Files:** `internal/llm/routing/` (`types.go` and the resolver that reads `ReviewerModel`),
`internal/app/coordinator.go`, `internal/app/config/`, `internal/acp/config.go`,
`internal/acpwire`, and tests.

**Steps:**
1. Declare `RoleCoordinator AgentRole = "coordinator"` in `routing/types.go`, outside
   `AllRoles`, with a comment in the style of `RoleFast`'s. Make `app.CoordinatorRole` equal
   to it.
2. Add a fourth flat slot, `Marshal`, beside `Default`, `Fast` and `Reviewer`. It copies
   `Reviewer` at every place that names the slot. At the base these are, in
   `internal/app/config/`: `types.go` (`ModelsConfig`), `file_types.go` (`fileModels`),
   `merge.go:163`, `layers.go:268`, `diagnostics.go:410`, `rename.go:43`, `routing.go:35`
   and `save.go:766`, `:779` and `:1175`; and in `internal/acp/config.go`, `:353` and `:595`,
   with its wire field. Skip `legacy.go` and `migrate.go`: no older config has this slot.
   The slot is user-global only, exactly as `reviewer` is. `[models.overrides]` is keyed by
   model, not by role, so it has no part in this.
3. In the routing resolver, `RoleCoordinator` takes `MarshalModel` when it is set, then falls
   back to the default model, the way a role in `ReviewerRoles` falls back. No other role
   reads the new slot.
4. Do not add a TUI or Studio settings row here.

**Tests:** `TestCoordinatorUsesMarshalSlot`, `TestCoordinatorFallsBackToDefault`,
`TestMarshalSlotLeavesOtherRoles`, `TestMarshalSlotRoundTrips`,
`TestMarshalSlotIsUserOnly`.

**Verify:** `go test ./internal/llm/routing ./internal/app/... ./internal/acp/... -run 'Coordinator|MarshalSlot' -count=1`

## Final verification

```bash
gofmt -l cmd internal web | (! grep .)
go vet ./...
scripts/test.sh
```

Then, on a development daemon: `GET /api/marshal/home` answers `running`, a prompt to
its session is answered, and "list the factory's items" uses `factory_list`.
