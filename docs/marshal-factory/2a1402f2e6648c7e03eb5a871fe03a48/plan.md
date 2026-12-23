# Agent options 1: the daemon reads, applies and reports them

**Goal.** A session on an external agent carries a chosen model and effort, and Marshal
reports the model the agent really answers on.

**Spec.** `docs/external-agent-options/feature-spec.md`, decisions O1 to O8 and O10.

**Base.** `main` at `9dd1052d0`.

**Non-goals.** No Studio change beyond the regenerated contract module (part 2), no TUI
control, no change to how the permission mode is chosen.

## Contracts

`web/bridge/contract/externalagents.go`. The agent side declares its own copies with the
same JSON names in `internal/acpwire`, as it does for the other shapes:

```go
// AgentOption is one choice an external agent offers for a session: its model,
// or its effort. The names and descriptions are the agent's own words.
type AgentOption struct {
	ID string `json:"id"`
	// Category is "model" or "thought_level"; no other category is reported.
	Category string             `json:"category"`
	Name     string             `json:"name"`
	// Current is the value in use, or the person's choice when it has not been
	// applied yet; "" when neither is known.
	Current string              `json:"current,omitempty"`
	Values  []AgentOptionValue  `json:"values"`
}

// AgentOptionValue is one value of an option.
type AgentOptionValue struct {
	Value       string `json:"value"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// AgentOptions is GET /api/sessions/{id}/agent-options' answer. Options is
// never null; it is empty when the session's agent has not said what it offers.
type AgentOptions struct {
	Options []AgentOption `json:"options"`
}

// AgentOptionRequest is POST /api/sessions/{id}/agent-options' body. It answers
// AgentOptions, with the choice made.
type AgentOptionRequest struct {
	ID    string `json:"id"`
	Value string `json:"value"`
}
```

Added fields:

- `contract.ExternalAgent.Options []AgentOption` (`options,omitempty`): what the entry
  last offered (O6).
- `contract.SpawnRequest.AgentOptions map[string]string` (`agentOptions,omitempty`):
  option id to value, read only when the start runs on an external agent.
- `contract.AgentStatus.Effort string` (`effort,omitempty`): the effort an external
  agent answers with, by its name; empty for Marshal's own.

New ACP methods: `session/agent_options` with `{sessionId}`, and
`session/set_agent_option` with `{sessionId, id, value}`. Both answer `{options: [...]}`.
`session/new` takes `externalAgentOptions`, a map, beside `externalAgent`.

`internal/extagent`:

```go
// Options is what the agent offers now, each with the person's choice as its
// current value when there is one. It is safe to call while a turn runs.
func (e *Engine) Options() []acpwire.AgentOption

// SetOption records a choice, which the next prompt applies. It refuses an
// option or a value the agent does not offer, and never waits for a turn.
func (e *Engine) SetOption(id, value string) ([]acpwire.AgentOption, error)
```

`internal/app/session`:

```go
// SetExternalRoute marks the session as one an external agent answers, with the
// model and effort it answers on, by the agent's names. Both may be empty.
func (s *State) SetExternalRoute(model, effort string)

// DisplayRoute is the route a person is told the session answers on: the
// external agent's when there is one, else the running turn's, else the active
// one. ok is false when no model is known. Marshal's own calls use ActiveRoute.
func (s *State) DisplayRoute() (RouteInfo, bool)
```

The external route's `RouteInfo` has only `Model` and `Thinking` set.

## Task 1: Read what the agent offers

**Goal.** The engine knows an agent's options after `session/new` and `session/load`
(O1, O8).

**Files.** `internal/extagent/protocol.go`, `conn.go`, `engine.go`, `transcript.go`,
their tests, `internal/extagent/extagenttest/agent.go`, `internal/acpwire/`.

**Steps.**

1. `configOption` also reads each option's `name`, and each value's `description`, in
   grouped and flat selects.
2. Add `optionsOf(options []configOption) []acpwire.AgentOption` beside `modesOf`: the
   selects of category `model` or `thought_level`, in the agent's order. An option whose
   id is `mode`, and one with no values, is never among them.
3. `conn.loadSession` answers a `sessionResult` and an error, like `newSession`. In
   `ensure`, the answer after a load sets the modes and the options too. An agent whose
   answer has neither `modes` nor a mode option leaves the modes unknown, as today.
4. The transcript's `config_option_update` also passes the options on to the engine, so
   a change the agent makes itself is seen.
5. The test agent gains `Options`, a list of scripted options. It answers them from
   `session/new` and `session/load`, changes them on `session/set_config_option`, and can
   be told to answer a different effort list once a given model is set.
6. Tests: the captured Claude shape (model, effort, mode and agent options) yields
   exactly model and effort in that order; a grouped select is flattened with its
   descriptions; after a reconnect that loads the session, an Ask turn sets the ask mode.

**Verify.** `go test ./internal/extagent/... -count=1`

## Task 2: Choose, store and apply

**Goal.** A choice is stored with the session and applied before the next prompt
(O2 to O5).

**Files.** `internal/db/external_agent.go`, `internal/extagent/engine.go`,
`internal/app/external.go`, `internal/app/runtime.go`, their tests.

**Steps.**

1. Store the choices under a `session_state` key of their own, `external_agent_options`,
   as a JSON object of option id to value, with a save and a load beside the binding's.
   They are not part of `ExternalAgentSession`: the running turn writes the binding, and
   a choice made during a turn must not be lost to that write.
2. `extagent.Store` gains `LoadOptions() (map[string]string, error)` and
   `SaveOptions(map[string]string) error`. `externalStore` implements them.
3. The engine keeps the offered options and the choices under `mu`. `SetOption` checks
   the pair against what is offered (or, before the agent has run, against the remembered
   options of task 3), saves the choices, and then updates them in memory.
4. Add `applyOptions`, called in `turn` after `applyMode` succeeds. For each offered
   option in order whose choice differs from its current value, call
   `session/set_config_option` and replace the offered options with the answer. A choice
   that is no longer offered is dropped and saved, with the notice "<title> does not
   offer <value> any more, so this turn runs on <current name>." A failed call other
   than a sign-in leaves the turn running, with the notice "<title> could not change its
   <option name>: <error>." and keeps the choice.
5. A sign-in error is treated as `applyMode` treats it.
6. `app.WithExternalAgentOptions(map[string]string)` stores the first choices with a new
   session's binding. `session/new` passes `externalAgentOptions` to it, and refuses the
   field when `externalAgent` is empty.
7. Tests: the model is set before the first prompt, in that order on the wire; an
   unchanged value sends nothing; a choice during a turn is sent before the next prompt
   and not in the running one; a new engine over the same store applies the choice after
   a load; a model whose effort list lacks the chosen effort drops the effort with the
   notice; the permission mode is never sent by `applyOptions`.

**Verify.** `go test -race ./internal/extagent/... ./internal/db -run 'Option|External' -count=1`
and `go test ./internal/app -run External -count=1`

## Task 3: Remember what an agent offers

**Goal.** A choice can be offered before the agent has run (O6).

**Files.** `internal/extagent/seen_options.go` and its test, `internal/extagent/probe.go`,
`internal/app/external.go`, `internal/acp/external_agents.go` and its test.

**Steps.**

1. Add `SeenOptions`, a small store over `<data dir>/agent-options.json`: for each entry
   name, its command and args, and the options without their `current` values. A record
   whose command or args differ from the entry's now is not returned. Writes replace the
   file atomically with mode 0600, and are serialised within the process. A file that
   cannot be read or parsed is an empty store, logged at debug level.
2. The engine writes it after `session/new` and `session/load` answer with options, and
   `config/probe_external_agent` after a test of a named entry. `ProbeResult` gains
   `Options` for that.
3. `config/external_agents` answers each entry's `options` from it.
   `config/set_external_agents` removes the record of an entry it removes, and `options`
   joins `externalAgentWriteKeys`, the keys a write refuses.
4. Tests: a probe fills an entry's options; a changed command hides them; removing the
   entry removes them; a damaged file answers none and is replaced by the next write.

**Verify.** `go test ./internal/extagent/... ./internal/acp -run 'Options|ExternalAgent|Probe' -count=1`

## Task 4: Name the model it really answers on

**Goal.** No status, band or fleet row names Marshal's route for an external agent's
session (O7).

**Files.** `internal/app/session/session.go`, `internal/extagent/engine.go`,
`internal/acp/todos_update.go`, `internal/acp/turn.go`, `internal/acp/service/band.go`,
`internal/acp/service/service.go`, their tests.

**Steps.**

1. Add `SetExternalRoute` and `DisplayRoute` from the contracts.
2. `extagent.New` calls `SetExternalRoute("", "")`, so a session is never shown on
   Marshal's route, and the engine calls it again whenever the offered values or the
   choices change: the current model's name, and the effort's.
3. `routeOf` in `todos_update.go` and `Band` in `band.go` read `DisplayRoute`. The route
   summary gains `effort`, sent as `effort` when it is not empty, and set only for an
   external route.
4. In `service.go`, `SessionStatus.ActiveRoute` and `TurnRoute` are built from
   `DisplayRoute` when the session has an external agent, and as today otherwise.
5. Do not change the callers of `ActiveRoute` that choose a model for Marshal's own
   calls (titles, `learn.go`, `reflect.go`).
6. Check the place in `turn.go` that sends a route only when a model is known: a session
   whose external model is unknown sends nothing, and one that becomes known is sent.
7. Tests: with an active route of `p/deepseek` and an external engine, the band, the
   telemetry section and the status name no model before the agent runs, and `Opus` with
   `High` after; a Marshal session's are unchanged.

**Verify.** `go test ./internal/app/session ./internal/acp/... -run 'Route|Band|Status|External' -count=1`

## Task 5: The methods and the routes

**Goal.** The bridge offers the options of a session and takes a choice (O10).

**Files.** `internal/acp/` (the two handlers, beside the session controls),
`internal/acp/session.go`, `internal/app/external.go`, `web/bridge/registry.go`,
`web/bridge/http.go`, `web/bridge/fleet.go`, `web/bridge/fleetevents.go`,
`web/bridge/audit_fragments.go`, `web/bridge/contract/`, `web/bridge/testdata/`,
`app/lib/src/client/contract.g.dart` (generated), `docs/external-agents/README.md`.

**Steps.**

1. Register `session/agent_options` and `session/set_agent_option`. A session on
   Marshal's own agent answers an empty list to the first and an invalid-params error to
   the second: "This session does not run on an external agent." An option or value that
   is not offered is an invalid-params error that names it. A change is followed by the
   route update of task 4, so rows change without a read.
2. Add `GET` and `POST /api/sessions/{id}/agent-options`, resolving the session as
   `/api/sessions/{id}/mode` does. A child that does not know the method answers the
   bridge's unsupported error. Give the POST its audit fragment, "changed an agent option
   of a session".
3. `SpawnRequest.AgentOptions` goes through `SpawnOptions` to `session/new`'s
   `externalAgentOptions` when the resolved agent is an external one, is refused with 400
   when it is Marshal's own, and is part of the request's fingerprint, so a replay with
   another choice is a different request.
4. `AgentStatus.Effort` is filled from the route update's `effort`, and is cleared, with
   the provider and the preset, when an update does not carry it.
5. Do not add the methods to `ContainerViewerMethods`: an external agent does not run in
   a container.
6. Regenerate the Dart contract with
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`, and the
   contract fixtures the way their test says.
7. Document the options in the README: what is offered, where a choice is kept, and what
   happens to one the agent stops offering.
8. Tests: both routes over a scripted child, the refusals, the spawn with options and its
   replay, and the effort cleared by an update without it.

**Verify.** `go test ./web/bridge/... -run 'AgentOption|Spawn|Contract|Audit|FleetEvents' -count=1`
and `go test ./internal/acp -run 'AgentOption' -count=1`

## Final verification

- `gofmt -l internal web cmd` prints nothing, and `go vet ./...` is clean.
- `CGO_ENABLED=1 go build ./cmd/marshal && go build ./cmd/webbridge`
- `scripts/test.sh`

**Integration.** Part 2 uses the two routes, `ExternalAgent.options`,
`SpawnRequest.agentOptions` and `AgentStatus.effort`. The Studio ignores them until then,
and an older Studio keeps working.
