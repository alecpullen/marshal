# The factory's implementer on an external agent: implementation plan

**Goal.** A work item whose implementer route names an external agent, such as Claude Code on
Haiku 5.5, is built by that agent from approval to pull request.

**Spec.** `docs/external-agent-implementer/feature-spec.md` (D1 to D10).

**Base commit.** `8a62e1bfa` on `main`.

**Non-goals.** No external reviewer, no agent picker in the Studio, no agent in project defaults,
no change to what a route naming a model does.

**Assumptions.**

- `web/` is standard library only and must not import `marshal/internal`.
- An item whose implementer route changed gets a new worker (`factoryImplementerRouteChanged`),
  which compares the routes' bytes, so an agent route needs nothing there.
- `session/load` ignores an agent: a session keeps the one it was created with.
- A worker's checkout has no trust record and is not on the allow-list, so today every external
  turn in one is refused.

## Contracts

### The route (`web/bridge/factory_agent_route.go`, new)

```go
// factoryAgentRoute is an implementer route that names an external agent
// instead of a model: {"agent": "claude", "options": {"model": "haiku"}}.
type factoryAgentRoute struct {
	// Agent is the entry's name in the user's [external_agents] table.
	Agent string `json:"agent"`
	// Options are the agent's own options for the worker's session, option id
	// to value. Empty leaves the agent on its own settings.
	Options map[string]string `json:"options,omitempty"`
}

// factoryAgentRouteOf reads the external agent a route names. ok is false for
// a route that is absent, not an object, or names no agent.
func factoryAgentRouteOf(route json.RawMessage) (agent factoryAgentRoute, ok bool)

// label names the agent for a person: "claude", or "claude (haiku, low)" with
// its option values, model first, then effort, then the rest by id.
func (r factoryAgentRoute) label() string

// factoryAgentRouteShape checks an agent route on its own: it may name no
// model, thinking level or profile beside the agent, and an option needs an id
// and a value.
func factoryAgentRouteShape(route json.RawMessage) error

// factoryValidateAgentRoute applies D2 to D4 to one route that names an agent.
func (a *factoryAPI) factoryValidateAgentRoute(ctx context.Context, role, field string, route json.RawMessage, conf FactoryConfig) error
```

### The start check (`web/bridge/externalagents.go`)

```go
// checkExternalAgent answers the named agent's entry, or an ErrSpawnAgent
// refusing it. workspace is the container workspace the start really uses, ""
// for none: unlike checkSpawnAgent it never reads the project's default.
func (f *Fleet) checkExternalAgent(ctx context.Context, root, agent, workspace string) (contract.ExternalAgent, error)
```

### The project a session works for

In `web/bridge/fleet.go`, `SpawnOptions` gains:

```go
	// AgentProject is the project root an external agent's session works for
	// when its working directory is a checkout of it: the session may run the
	// agent when that project may. Read only when Agent names one.
	AgentProject string
```

In `internal/acp/session.go`, `sessionParams` gains:

```go
	// ExternalAgentProject is the absolute root of the project the session
	// works for, when Cwd is a checkout of it. External agents may run in the
	// session when they may run in that project. Honored by session/new only,
	// and only when ExternalAgent names one: the session keeps it.
	ExternalAgentProject string `json:"externalAgentProject,omitempty"`
```

In `internal/app/external.go`:

```go
// WithExternalAgentProject names the project a new session on an external
// agent works for. The agent may run in the session's checkout when it may run
// in that project. It is stored with the session, so a resume keeps it.
func WithExternalAgentProject(root string) Option

// externalProjectAllowed reports whether external agents may run in root: it is
// on the allow-list or permanently trusted.
func (rt *Runtime) externalProjectAllowed(root string) (bool, error)
```

In `internal/db/external_agent.go`, under the `session_state` key `external_agent_project`:

```go
// SaveExternalAgentProject writes the project a session's external agent works
// for, under a key of its own so a running turn's binding write cannot lose it.
func (db *DB) SaveExternalAgentProject(sessionID, root string) error

// LoadExternalAgentProject reads it. A session with none answers "".
func (db *DB) LoadExternalAgentProject(sessionID string) (string, error)
```

### The route as clients read it (`web/bridge/contract/factory.go`)

`FactoryEffectiveRoute` gains, after its existing fields:

```go
	// Agent is the external agent the route names, and Options its options.
	// Model is "" when Agent is set.
	Agent   string            `json:"agent,omitempty"`
	Options map[string]string `json:"options,omitempty"`
```

## Task 1 — A session can work for a project it is a checkout of

**Goal.** An external agent runs in a checkout when, and only when, its project may run one.

**Files.** `internal/db/external_agent.go`, `internal/db/external_agent_test.go`,
`internal/app/app.go`, `internal/app/external.go`, `internal/app/runtime.go`,
`internal/app/external_test.go`, `internal/acp/session.go`, `internal/acp/external_test.go`.

**Steps.**

1. Add the two database functions. Follow `SaveExternalAgentOptions` and `LoadExternalAgentOptions`,
   storing the root as a JSON string.
2. Add `externalAgentProject string` to `options` (`app.go`) and to `Runtime` beside `externalAgent`,
   and add `WithExternalAgentProject`.
3. In `StartRuntime`'s new-session mode, save the project after the agent's options are saved, with
   the same rollback when the save fails. In existing-session mode, load it after the binding is
   read, only when the session has a binding. Set the runtime's field from whichever ran.
4. Where a runtime replaces its session with a new one, it saves
   `newExternalBinding(externalAgent)` for the new row: save the runtime's project there too.
5. In `newExternalEngine`, the ordinary session's `allowed` function keeps its two answers (trusted,
   then `rt.WorkingDir` on the allow-list). When both say no and the runtime has a project, answer
   `externalProjectAllowed(project)`. When that is false, return
   `threadProjectDenied{title: rt.externalAgentTitle(), root: project}` as the error, so the refusal
   names the project and not the checkout. Compute the title inside the function, at each turn.
6. `externalProjectAllowed` asks `trust.NewAgentProjects(rt.DataDir).Allowed(root)`, then
   `trust.Evaluate(trust.NewStore(config.DataDir(rt.HomeDir)), root)`, as `threadAllowed` does.
7. In `SessionManager.Create`, refuse `externalAgentProject` without `externalAgent`
   ("externalAgentProject is only for a session on an external agent") and one that is not absolute
   ("externalAgentProject must be an absolute path"), both as invalid params. Otherwise pass
   `app.WithExternalAgentProject`.

**Tests.**

- `TestExternalAgentProjectRoundTrips` (db): a saved root is read back; a session with none answers "".
- `TestACheckoutRunsItsProjectsAgent`: the checkout is neither trusted nor allowed, the project is on
  the allow-list, and the turn runs.
- `TestACheckoutOfATrustedProjectRunsItsAgent`: the same, with the project permanently trusted.
- `TestACheckoutRefusesWhenItsProjectIsNotAllowed`: the turn fails with `extagent.ErrNotAllowed`, and
  the message names the project's root and not the checkout.
- `TestWithdrawingTheProjectsPermissionStopsTheNextTurn`: one turn runs, the project is revoked, and
  the next is refused.
- `TestAResumedCheckoutKeepsItsProject`: a runtime started again with `WithExistingSession` runs a turn.
- `TestSessionNewRefusesAnAgentProjectWithoutAnAgent` and
  `TestSessionNewRefusesARelativeAgentProject` (acp).

**Verify.** `go test ./internal/db/... ./internal/app/ ./internal/acp/ -run 'External|Checkout|AgentProject|Withdrawing'`

**Commit.** `External agent implementer: Task 1 — a session can work for a project it is a checkout of`

## Task 2 — A route can name an external agent

**Goal.** Every reader of an implementer route understands one that names an agent, and one that
cannot run is refused with the reason before it is approved.

**Files.** `web/bridge/factory_agent_route.go` (new), `web/bridge/factory_agent_route_test.go` (new),
`web/bridge/externalagents.go`, `web/bridge/factory_routing.go`, `web/bridge/factory_defaults.go`,
`web/bridge/factory_defaults_view.go`, `web/bridge/factory_synthesize.go`,
`web/bridge/factory_signals.go`, `web/bridge/contract/factory.go`,
`app/lib/src/client/contract.g.dart` (generated), `web/bridge/mcp_factory_tools.go`.

**Steps.**

1. Write `factory_agent_route.go` to the contract.
2. Move the body of `checkSpawnAgent`, after its Marshal-agent return and its fill of the project's
   workspace, into `checkExternalAgent`. `checkSpawnAgent` calls it and answers the entry's title,
   falling back to the name. No refusal's code or words change.
3. `factoryValidateAgentRoute` refuses, each through `factoryConfigRefusal(field, …, nil)`, in this order:
   - a role other than implementer: `a <role> cannot run on an external agent`;
   - a shape error, in `factoryAgentRouteShape`'s words;
   - `conf.HostID` other than "" or `local`: `an external agent runs on this machine only`;
   - `checkExternalAgent(ctx, conf.ProjectRoot, agent, conf.Workspace)` answering `ErrSpawnAgent`: its
     own message. Any other error is wrapped in `ErrFactoryUnavailable`;
   - when the entry's `Options` is not empty, an option id or value it does not list:
     `<title> does not offer <id> "<value>"`. An entry that has never listed its options is accepted.
4. `factoryValidateRoutes`: in its role loop, after the pool's `continue`, a route that names an agent goes to
   `factoryValidateAgentRoute` with `c` and skips the model rules. The pool rule already refuses a
   pool beside any route.
5. `factoryValidateRouteSelection` (the bulk change) refuses a route that names an agent:
   `an external agent is set on named items with set_route, not on every item in flight`. The
   refusal comes before the model configuration is read.
6. `factoryValidateDefaultRoute` refuses one too: `must name a model; an external agent is chosen on
   the work item`. This covers project defaults and their escalation fallback. In `preflight`'s
   route check, `factoryValidateRoutes`, refuse a `c.Escalation.ImplementerFallback` that names an
   agent, under `config.escalation`, with the same words.
7. `factoryWorkerRoute` returns nil for a route that names an agent, and says so in its comment:
   its result is Marshal's own model selection. This is what keeps a restored worker's
   `session/load` free of an agent route.
8. `factoryRouteLabel` answers the agent's label. `factoryRouteInheritingModel` returns an agent route unchanged.
   `factoryEffectModel` (`factory_signals.go`) answers the label for an implementer on an agent, so
   repeated failures are counted against it by name.
9. `factoryEffectiveRoute` answers `Agent` and `Options` for an agent route. Update its comment,
   which says an entry without a model is not a route. Regenerate the Dart contract with
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
10. `factorySynthRequest` (D8): when the implementer route names an agent, set `req.Routing` to
    `factoryWorkerRoute(approval.Config.ReviewerRouting, "reviewer")`. Correct its comment, which
    says routing is always the implementer's. `factoryReviewerSynthesisRoute` needs no change: with no
    implementer model it already answers that there is no second route.
11. In `mcp_factory_tools.go`, give `implementerRouting` in the draft configuration a schema of its
    own with `model`, `thinking`, `agent` and `options` (an object of strings), described as: a model
    and its effort, or an external agent from the user's settings and its first options, never both.
    Say the same in the `set_route` action's `implementerRouting` description. Leave the reviewer
    routes and `set_routes` as they are.

**Tests** (in `factory_agent_route_test.go`; the control agent is a fake answering
`config/external_agents` through `externalAgentsAnswer`).

- `TestAgentRouteLabel`: no options, model only, model and effort, and an unknown option after them.
- `TestAgentRouteMayNotAlsoNameAModel`
- `TestAnImplementerRouteMayNameAnAgent`: valid without any provider configured for the implementer.
- `TestAReviewerRouteMayNotNameAnAgent`: both reviewer routes.
- `TestAnAgentRouteIsRefusedWithTheStartsWords`: not configured, not allowed, and in a workspace.
- `TestANativeItemMayUseAnAgentInAProjectWithAWorkspaceDefault`: the project's settings name a
  workspace, the item is native, and the route is accepted.
- `TestAnOptionTheAgentDoesNotOfferIsRefused`, and `TestAnAgentThatListedNoOptionsAcceptsThem`.
- `TestProjectDefaultsRefuseAnAgentRoute`, `TestAnEscalationFallbackRefusesAnAgentRoute`,
  `TestTheBulkRouteChangeRefusesAnAgent`.
- `TestAnAgentRouteSendsNoModelRouting`: `factoryWorkerRoute` answers nil.
- `TestReportsAreStructuredOnTheReviewersRoute`: an implementer turn and a reviewer turn.
- `TestEffectiveRouteNamesTheAgent`
- `TestSetRouteFromAModelToAnAgentAppendsAnApproval`: the event names both routes.

**Verify.** `go test ./web/bridge/ -run 'Agent|Route|Routing|Default|Synth|Signal'` and
`go test ./web/bridge/contract/...`

**Commit.** `External agent implementer: Task 2 — a route can name an external agent`

## Task 3 — The worker runs on it

**Goal.** An approved item with an agent route starts, continues, parks and recovers its implementer on
that agent.

**Files.** `web/bridge/fleet.go`, `web/bridge/factory_workers.go`, `web/bridge/factory_ownership.go`,
`web/bridge/factory_prompts.go`, `web/bridge/factory_agent_route.go`,
`web/bridge/factory_agent_worker_test.go` (new).

**Steps.**

1. Add `SpawnOptions.AgentProject`. In `spawn`, send `params["externalAgentProject"]` beside
   `externalAgent` when it is set. Correct the comment on `SpawnOptions.Agent`: a factory implementer
   whose approved route names an agent sets it too, and no project default ever does.
2. In `spawnFactoryWorkerFrom`, when the role is implementer and `conf.ImplementerRouting` names an
   agent, before the subagent snapshot is bound:
   - call `checkExternalAgent(ctx, conf.ProjectRoot, agent, conf.Workspace)`. On `ErrSpawnAgent`, answer
     `fmt.Errorf("%w: %s", ErrFactoryUnsupported, message)`; return any other error as it is;
   - bind no snapshot and skip the `factorySubagentSettingsSupported` check (D7);
   - set `opts.Agent`, `opts.AgentTitle` from the entry's title, `opts.AgentOptions`, and
     `opts.AgentProject = conf.ProjectRoot`.
   Mode, Auto, branch, checkout and slot are unchanged.
3. In `ResumeFactoryWorkerFresh`, for the same case: run the same check before a slot is taken, bind no
   snapshot, and send `externalAgent`, `externalAgentOptions` (when there are any) and
   `externalAgentProject` in `session/new`. For any implementer, set `a.ExternalAgent` and
   `a.ExternalAgentTitle` before the record is written: the agent's, or both "" for a model route.
   Before the request, refuse a runtime that does not advertise `rt.caps["externalAgents"]` with
   `ErrFactoryUnsupported`, as `spawn` does in its own words.
   Put the check and the choice of values in one helper in `factory_agent_route.go` that both
   callers use.
4. In `factory_prompts.go`, write `factoryImplementerDelegationSection` only when the approval's
   implementer route names no agent.

**Tests** (use the fakes in `externalagents_test.go` and `factory_workers_test.go`).

- `TestAFactoryImplementerStartsOnItsAgent`: `session/new` carries the agent, its options and the
  project's root, and carries no `routing` and no `subagentSettings`; the agent record names the
  agent and its title.
- `TestAFactoryImplementerOnAModelIsUnchanged`: none of the three new keys is sent.
- `TestAFactoryReviewerOfAnAgentsWorkRunsOnItsModel`: the same item's reviewer sends its routing and no
  agent.
- `TestAnAgentWithdrawnBeforeTheStartIsRefused`: `ErrFactoryUnsupported` with the agent's words, and
  no checkout, session or slot is left behind.
- `TestARestoredAgentWorkerSendsNoRouting`: `session/load` carries no routing.
- `TestAFreshlyResumedAgentWorkerKeepsItsAgent`: the new `session/new` carries all three keys.
- `TestAnAgentsPromptHasNoDelegationSection`, with a model route's prompt still having it.
- `TestChangingAnAgentsOptionsStartsANewWorker`: a `set_route` from `haiku` to `sonnet` on a parked
  implementer leads to a spawn and not to another turn in the old session.

**Verify.** `go test ./web/bridge/ -run 'Factory.*(Agent|Worker|Implementer)|AgentWorker|AgentsPrompt|AgentsOptions|WithdrawnBefore'`

**Commit.** `External agent implementer: Task 3 — the worker runs on it`

## Task 4 — The Studio names the agent

**Goal.** The Studio shows which agent builds an item and never loses an agent route it read.

**Files.** `app/lib/src/model/model_choices.dart`, `app/lib/src/model/work_item_model.dart`,
`app/test/model/model_choices_test.dart`, `app/test/model/work_item_model_test.dart`,
`app/test/ui/factory/route_change_sheet_test.dart`.

**Steps.**

1. `RouteSpec` gains `final String agent` (default `''`) and `final Map<String, String> options`
   (default `const {}`). `of` reads both, ignoring option values that are not strings. `toJson` writes
   them when they are not empty. `isEmpty`, `==` (with `mapEquals`) and `hashCode` include them.
2. `label` answers `claude (haiku, low)` for an agent: the same order as the daemon's label.
3. `copyWith` with a model or a thinking level answers a spec with no agent: choosing a model
   replaces the agent.
4. `workerModelOf` answers the implementer route's `label` when it names an agent, and otherwise what
   it answers today.

**Tests.**

- `RouteSpec keeps an external agent and its options`: `of` then `toJson` gives back the same map.
- `RouteSpec names an external agent`: each label form.
- `choosing a model replaces the agent`
- `an implementer on an agent is named by it` (`workerModelOf`).
- `the sheet shows an implementer's agent as its route now` (route change sheet).

**Verify.** `cd app && flutter analyze` and the app's tests for `test/model` and `test/ui/factory`.

**Commit.** `External agent implementer: Task 4 — the Studio names the agent`

## Task 5 — The documents

**Goal.** A person can find out how to run the implementer on an external agent, and the design says
what was built.

**Files.** `docs/external-agents/README.md`, `docs/external-agents/design.md`,
`docs/external-agent-implementer/feature-spec.md` and this plan (commit both).

**Steps.**

1. In the README, add a section "Building with one in the factory" after "Allowing a project". Give the
   route's shape, where it is set (a draft's `config.implementerRouting`, a retry, `set_route`), who
   may use it (a project that is trusted or allowed), what does not change (the reviewer and the
   report run on Marshal models), what does not apply (Marshal's subagent settings), and that an
   agent that asks before commands waits for a person unless the item has Auto on.
2. In the design's "Plan 4 — Factory workers", replace the first and third points with what the spec
   decides (D1, D7), and say the implementer is built and the reviewer is not.

**Verify.** `git diff --check`

**Commit.** `External agent implementer: Task 5 — the documents`

## Final verification

Independent, so they can run at the same time:

- `go vet ./...` and `gofmt -l .` (prints nothing)
- `scripts/test.sh`
- `go test ./web/...`
- `cd app && flutter analyze`, then the app's whole test suite

A real turn on Claude Code needs a signed-in person and is not part of this plan. Leave it for a
person: approve a small item whose implementer route is
`{"agent": "claude", "options": {"model": "haiku"}}` and see it reach a pull request.

**Integration note.** The Overview item also edits `factory_prompts.go`, `factory_synthesize.go`,
`factory_workers.go` and `contract/factory.go`. Neither needs the other. After a merge of the two,
regenerate `contract.g.dart` rather than merging it by hand.
