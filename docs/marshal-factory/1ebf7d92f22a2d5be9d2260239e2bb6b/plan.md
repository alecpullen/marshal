# Model and effort for a Marshal conversation

**Goal.** A person chooses the model and effort of one conversation on Marshal's own
agent, when starting it and while in it.

**Spec.** `docs/session-model-choice/feature-spec.md`.

**Base.** `main` at `9dd1052d0`, with both parts of `docs/external-agent-options/` merged.
Their `AgentOption` types, routes and Studio menus are used here and not made again.

**Non-goals.** No TUI change, no new route, no config write.

## Contracts

`internal/app/runtime.go`:

```go
// SessionOptions is the model and effort this session can run on, as an
// external agent reports its own: one "model" option, and one "effort" option
// when the current model has an effort control.
func (rt *Runtime) SessionOptions() []acpwire.AgentOption

// SetSessionOption chooses the session's model or effort. The choice is
// stored with the session and applies to its own turns only. It refuses a
// model or an effort SessionOptions does not offer.
func (rt *Runtime) SetSessionOption(id, value string) ([]acpwire.AgentOption, error)
```

`internal/app/session`:

```go
// RouteChoice is the model a person chose for this session, a canonical
// "<provider>/<model>", and the effort to go with it. The zero value is no
// choice. A turn's own TurnRouteOverride comes before it.
type RouteChoice struct{ Model, Thinking string }

func (s *State) RouteChoice() RouteChoice
func (s *State) SetRouteChoice(c RouteChoice)
```

Option ids are `model` and `effort`. A model's value is its canonical reference, its name
is the model's id, and its description is the provider's name. The effort's value `""`,
named "Default", clears the choice.

## Task 1: A session's own model

**Goal.** The next turn runs on the chosen model, and still does after a restart
(M2 to M6).

**Files.** `internal/app/session/route_choice.go`, `internal/agent/route.go`,
`internal/app/runtime.go`, `internal/app/app.go`, their tests.

**Steps.**

1. Add `RouteChoice` to the state, guarded by its mutex.
2. `resolveTurnRoute` uses, in this order, the `TurnRouteOverride`, then the
   `RouteChoice` through the same `ResolveTurnModel` call, then the session's route as
   today. A choice cannot change a running turn, whose route is already resolved.
3. `SessionOptions` builds the model list from the runtime's config and the model cache
   that `provider.ThinkingOptionsFor` reads, as M2 says, sorted by reference. It opens no
   network connection. The current value is the choice, or else the active route's model.
4. `SetSessionOption("model", v)` validates as `SetSessionTurnRoute` does, applies M5,
   saves the session's stored routing with its role kept, and then sets the choice. When
   no turn runs it also updates the active route, so that status and lists change at
   once. A failed save changes nothing.
5. `SetSessionOption("effort", v)` calls `SetSessionEffort`, so a running turn behaves as
   it does today, and stores the level with the session's routing.
6. On restore, the stored routing already becomes `cfg.SessionRouting`. Leave that path
   as it is. In `reloadAgentRuntime`, the active route written at the end uses the choice
   when there is one, so an unrelated settings change does not show the default again.
7. Tests: a choice between turns and one during a turn; the turn override wins; an effort
   kept and one dropped on a model change; a restarted runtime runs on the choice; a
   reload keeps it; a forbidden remote provider is not listed and is refused; a second
   session of the same project is unaffected; a chosen model with a smaller context
   window uses that window for its next turn.

**Verify.** `go test ./internal/app/session ./internal/agent -run 'Route|Effort' -count=1`
and `go test ./internal/app -run 'SessionOption|Routing|Reload' -count=1`

## Task 2: The same two methods

**Goal.** The routes answer for Marshal's own sessions (M1, M7).

**Files.** `internal/acp/` (the two agent-option handlers), `web/bridge/http.go`,
`web/bridge/registry.go`, `web/bridge/fleet.go`, their tests,
`docs/external-agents/README.md`.

**Steps.**

1. `session/agent_options` and `session/set_agent_option` go to `SessionOptions` and
   `SetSessionOption` for a session with no external engine. Remove the refusal part 1
   put there, and its test.
2. A model change sends the route update that part 1 sends for an external one, so the
   fleet row and every open screen follow.
3. The bridge refuses the POST for a factory item's session with 409 and "This session
   belongs to a work item, which decides its model." Its GET answers an empty list.
4. Tests: both methods for a Marshal session; the refusal and the empty list for a
   factory session; the fleet row after a change.

**Verify.** `go test ./internal/acp ./web/bridge/... -run 'AgentOption|FleetEvents' -count=1`

## Task 3: The Studio's menus

**Goal.** The menus appear for Marshal's own conversations (M4, M8).

**Files.** `app/lib/src/ui/places/thread_place.dart`,
`app/lib/src/model/agent_options_model.dart`, `app/lib/src/model/new_work_model.dart`,
`app/lib/src/ui/new_work/project_composer.dart`, `app/test/support/screens.dart`, their
tests.

**Steps.**

1. The place builds the `AgentOptionsModel` for every conversation, not only one on an
   external agent. With no options, as for a factory session or an older daemon, the
   model stays the label it is today.
2. The tooltips for Marshal's own are "The model of this conversation" and "The effort
   of this conversation". A long model list scrolls within the menu, and its second line
   is the provider.
3. In the start composer, with Marshal's own agent chosen, *Model* opens
   `modelChoicesOf` the host's models with "The project default" first, and *Effort*
   follows with `thinkingLevelsFor` that model. The host's models are read when the
   composer loads; a failed read leaves today's fixed chip.
4. Start sends the choice as the spawn request's existing `routing`,
   `{"model": …, "thinking": …}`, leaving out what was not chosen, and nothing at all
   when neither was. An effort chosen without a model sends `thinking` alone. The choice
   is part of the request's identity, as part 2 made the external one.
5. Changing the host or the agent drops the choice. A model that lacks the chosen effort
   returns the effort to its default.
6. Tests: the menus for a Marshal thread and the label for a factory one; what a start
   sends for none, model, effort and both; a change of host; a failed read.

**Verify.** `cd app && flutter test test/model test/ui/new_work test/ui/thread test/overflow_test.dart test/states_test.dart`

## Final verification

- `gofmt -l internal web cmd` prints nothing, and `go vet ./...` is clean.
- `scripts/test.sh`
- `cd app && dart format --set-exit-if-changed lib test && flutter analyze && flutter test`
- Render the thread and the start composer at 1440 and 390 with a list of 30 models, and
  look at them.

**Integration.** Merge after both parts of external agent options. A conversation nobody
changes runs exactly as before.
