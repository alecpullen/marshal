# A project chooses its models

A plan to let a project say which model its agents run on, with an override for
the factory's implementer and reviewer, instead of making the person build a
routing profile for every combination. A work item can override either role's
model, and says which models it ran on. The **Findings** section is the spec.
The rules it changes are in
`docs/studio-fleet-factory/project-factory-defaults-spec.md` (§4.4 and the
resolution addendum) and `docs/studio-fleet-factory/factory-recovery-routing-spec.md`.

- **Authored against**: `main` at `47c62b8a` (PR 226).
- **Runs after**: plan 22 (working drafts), which rewrites the same review
  fields, and plan 24 (settings saves), which makes presets editable.
- **Executed as**: one commit per task, `project-models: task N — <title>`.
- **Verification runs on Linux.**

## Words

- A **model** is a preset from the host's Settings › Models: a name for a
  provider and a model on it, such as `claude-opus` for `anthropic` /
  `claude-opus-5-5`. The Studio shows it as the model and the provider, and
  never asks for a raw provider and model.
- A **profile** maps roles to presets. It stays, as an advanced choice.
- A **route** is the routing object a factory role or a project stores:
  `profile` and `overrides`, where `overrides` maps a role to a preset.

## How the findings were gathered

On 2026-12-04, by reading `main`. Nothing was run. The question came from the
first factory run on alec-strix: plan 22's item runs both roles on
`{"profile": "single"}` because the project states nothing, and there was no
place to say "this project uses model X, and its reviewer uses model Y" short
of writing a new profile.

## Findings

**What a worker actually runs on**

1. **A session's own turns always run on its route's `implementer` binding.**
   *(read)* The runner is built from `resolver.Resolve("edit")`
   (`internal/app/app.go`, `buildAgentRunnerWithLock`), and `edit` maps to the
   implementer role (`internal/llm/routing/router.go`, `roleForTaskClass`). A
   role such as `reviewer` only matters to a session's subagents and its
   `/review` command, which pin a role only when the profile binds it
   explicitly (`ResolveRoleIfBound`).
2. **The factory's reviewer therefore runs on the implementer binding of its
   route.** *(read)* `SpawnFactoryWorker` spawns the reviewer with
   `conf.ReviewerRouting` unchanged (`web/bridge/factory_workers.go`). A
   profile that binds `implementer` to a large model and `reviewer` to a cheap
   one runs the factory's reviewer on the large one.
3. **The route rules check a different binding from the one that runs.**
   *(read)* `factoryValidateRoutes` checks the reviewer route's
   `overrides["reviewer"]`, else the profile's `reviewer` binding
   (`factoryRolePreset`), so the example above passes on the cheap model's
   provider and credential and then runs on the large one's
   (`web/bridge/factory_routing.go`).

**Per-role overrides exist, and nothing writes them**

4. **The agent honours a route's overrides end to end.** *(read)*
   `session/new` takes `routing: {profile, overrides}`
   (`internal/acp/session.go`, `RoutingParams`). The runtime checks every role
   and preset (`config.ValidateSessionRouting`) and binds each override in the
   session's profile (`RoutingConfig`, `WithRoleOverride`). An empty `profile`
   with overrides is accepted and means the host's default profile.
5. **A project's routing already reaches its interactive agents whole.**
   *(read)* The spawn route takes `ProjectSettings.Routing` verbatim when the
   request states none (`web/bridge/http.go`, the spawn handler), and
   `session/new` receives it as written.
6. **The factory keeps only the project's profile.** *(read)*
   `factoryApplyProjectAgentDefaults` falls back to `{"profile": <project
   profile>}` and drops everything else, by design (the defaults spec's
   resolution addendum: "The project's other routing members are never used
   as a fallback"). A project's model override reaches its terminals and fleet
   agents but never its factory workers.
7. **A factory route must name a profile.** *(read)* `factoryValidateRoutes`
   refuses a route with no `profile` ("explicit implementer routing profile
   required"). A route that states only a model is refused, and resolution
   cannot fill the profile alone: a route is inherited whole or not at all
   (`factoryMergeDefaults`).
8. **Every Studio write is a bare profile.** *(read)* The Defaults tab writes
   `profile` into the stored route and keeps other members
   (`project_model.dart`, `_putProfile`). The review sheet sends the stored
   route or `{"profile": name}` (`handoff_model.dart`, `_routing`). A retry
   sends `{"profile": name}` (`factory_store.dart`, the retry command). A
   working draft stores a profile name and converts it to `{"profile": name}`
   (`working_draft_convert.go`, `workingDraftFactoryRequest`).

**What the Studio shows**

9. **The Defaults tab asks for profile names as free text.** *(read)* `Model
   profile`, `Implementer profile` and `Reviewer profile` open a text field
   with the hint "A profile from your model settings" (`defaults_tab.dart`).
   A typo saves, and is refused only when a work item is approved.
10. **The review sheet offers profiles, and never says what model they mean.**
    *(read)* `HandoffChoices` lists profile names (`handoff_choices.dart`). The
    fields are labelled `Implementer profile` and `Reviewer profile`
    (`handoff_model.dart`, `HandoffField`).
11. **A retry offers the implementer's profile only.** *(read)* `RecoveryChoice`
    carries one profile, for the implementer, by factory decision 7
    (`recovery_form.dart`).
12. **A work item never says which model it runs on.** *(read)*
    `work_item_screen.dart` shows no route. The only way to find out is to read
    the item's JSON and then the host's profiles.

## Decisions

1. **A project chooses a model, and the factory's two roles may override it.**
   The project's model is the preset its agents' own turns run on. The
   implementer and the reviewer each follow it unless the project names another
   preset for that role. A work item may override either role for itself.
2. **A route names a role's model in its own role's key.** The implementer
   route's model is `overrides.implementer`; the reviewer route's model is
   `overrides.reviewer`. The project's model is `ProjectSettings.Routing`'s
   `overrides.implementer`, because that is the binding interactive sessions
   run their turns on (finding 1).
3. **A worker runs on its role's model.** When the bridge spawns a factory
   worker whose route states its role's model, the session's routing binds
   `implementer` to that preset, beside the route's other overrides. The route
   rules check that same preset. The reviewer of a profile that binds the
   reviewer separately now runs on that binding, which is what the rules and the
   sheet already claimed. An item approved before this change, whose route
   states no model, is spawned exactly as before.
4. **Resolution fills the profile and the model separately.** Each factory
   route resolves:
   - its **profile** from the first level that states one: the handoff's route,
     the project's factory route for that role, the project's routing, and
     last the host's default profile;
   - its **model** from the first level that states one: the handoff's route,
     the project's factory route for that role, the project's model, and last
     the profile's binding for that role.

   The level that supplied the profile is carried whole, so a stored route's
   other overrides survive, and the model is then set in its role's key. The
   resolved route always names both, so an approval freezes exactly what will
   run. This replaces the addendum's "only the profile" rule.
5. **The host's default profile and the bindings are read once, at
   resolution.** Resolution reads the host's model configuration the same way
   the route rules do. A host that cannot answer refuses the create as the
   preflight does today, rather than freezing a guess.
6. **Profiles move under Advanced.** The Defaults tab leads with `Model`,
   `Implementer model` and `Reviewer model`, each a menu of the host's presets.
   The three profile rows move to an `Advanced` group and become menus of the
   host's profiles. Neither tab asks for a name as free text.
7. **The review sheet shows models, not profiles.** Its fields become
   `Implementer model` and `Reviewer model`, each showing the effective model
   and where it came from: the project, the project's role override or the
   host's profile. The sheet sends a route only for a role the person changed,
   as `{"overrides": {<role>: <preset>}}`, and the bridge resolves the rest.
   A per-item profile is not offered (non-goals).
8. **A retry changes the implementer's model.** It keeps factory decision 7's
   scope, the implementer alone. It sends the item's current implementer route
   with `overrides.implementer` replaced, because a retry route is taken as
   written and must name its profile.
9. **The item says what it runs on.** The work item screen names each role's
   model and provider, read from the approved routes and the host's presets: a
   route's model, else its profile's binding for that role.
10. **A model the host no longer has is shown, not dropped.** A stored preset
    name the host does not list is drawn as `<name> — not on this host` and
    blocks approval with that reason. Nothing rewrites it.
11. **Working drafts store models.** The content gains a model override per
    role. The profile fields stay readable so an older draft still converts,
    and the Studio stops writing them.

## Non-goals

- Overrides for roles other than the two factory roles, such as the planner,
  the tester or subtasks. A profile still says those.
- A per-item profile choice. The project's profile applies to every item.
- Typing a provider and model without a preset. Presets are made in Settings ›
  Models (plan 24).
- Defaults per repository rather than per project (the defaults spec's open
  question 3).
- The TUI's settings and the MCP tools' parameters. Both still take raw routes,
  and resolution applies to them unchanged.

## Contracts

```go
// web/bridge/contract/drafts.go — WorkingDraftContent gains

	// ImplementerModelOverride and ReviewerModelOverride name the preset a role
	// runs on for this item, or "" to follow the project. They replace
	// ImplementerOverride and ReviewerOverride, which name profiles and are
	// still read from an older draft.
	ImplementerModelOverride string `json:"implementerModelOverride,omitempty"`
	ReviewerModelOverride    string `json:"reviewerModelOverride,omitempty"`

// web/bridge/factory_routing.go

// factoryRoute is a route as resolution, the route rules and the worker spawn
// read it. Members other than these two are kept as written.
type factoryRoute struct {
	Profile   string            `json:"profile,omitempty"`
	Overrides map[string]string `json:"overrides,omitempty"`
}

// factoryModels is the host's model configuration, read once from config/get:
// what the route rules already decode, named so resolution can share it.
type factoryModels struct { /* providers, presets, profiles, defaultProfile, activePreset */ }

// factoryRoleModel is the preset role runs on under route: its own override,
// else the route's profile's binding for role.
func factoryRoleModel(route factoryRoute, role string, models factoryModels) string

// factoryWorkerRouting is the routing a worker's session/new carries: route
// unchanged when it names no model for role, else route with implementer
// bound to that model.
func factoryWorkerRouting(route json.RawMessage, role string) json.RawMessage

// web/bridge/factory_defaults.go — factoryResolveDefaults becomes
func (a *factoryAPI) factoryResolveDefaults(req FactoryCreate, models factoryModels) (FactoryCreate, error)
```

```dart
// app/lib/src/model/route_words.dart (new)

/// A preset the Studio can offer, in words.
@immutable
class ModelChoice {
  const ModelChoice({required this.preset, required this.model, required this.provider});
  final String preset;
  final String model;
  final String provider;
}

/// The host's presets as choices, sorted by model then provider.
List<ModelChoice> modelChoices(ModelsConfig models);

/// The preset [role] runs on under [route], or '' when [models] cannot say:
/// the route's override for [role], else its profile's binding for [role],
/// else the profile's implementer binding.
String routeModel(Object? route, String role, ModelsConfig models);

/// [route] with [role]'s model set to [preset], every other member kept.
Map<String, dynamic> withRouteModel(Object? route, String role, String preset);

// app/lib/src/model/project_model.dart — ProjectDraft gains
//   final String model;             // ProjectSettings.routing.overrides.implementer
//   final String implementerModel;  // factoryDefaults.implementerRouting.overrides.implementer
//   final String reviewerModel;     // factoryDefaults.reviewerRouting.overrides.reviewer
// each '' while inherited, with setters and resets beside the profile ones.

// app/lib/src/model/handoff_choices.dart — HandoffChoices gains
//   final List<ModelChoice> models;

// app/lib/src/ui/factory/recovery_form.dart — RecoveryChoice.profile becomes
//   final String model;   // '' keeps the current model
```

## Task 1: A worker runs on its role's model

**Goal.** A route that names a role's model runs that role's worker on it, and
the route rules check the same preset.

**Files.** `web/bridge/factory_routing.go`, `web/bridge/factory_workers.go`,
`web/bridge/factory_routing_test.go`, `web/bridge/factory_workers_test.go`

**Steps.**
1. Write the failing test first: `TestFactoryReviewerRunsOnItsModel`. Spawn a
   reviewer worker whose route is `{"profile": "p", "overrides": {"reviewer":
   "cheap"}}` on the test fleet, and read the `session/new` parameters the fake
   agent receives. Expect `routing.overrides.implementer` to be `cheap`. Watch it
   fail, because the route goes through unchanged.
2. Add `factoryRoute` and `factoryWorkerRouting` (Contracts). The worker spawn
   passes `factoryWorkerRouting(route, role)` instead of the route. For the
   implementer the result equals the route.
3. Add `factoryModels`, decoded where `factoryValidateRoutes` decodes the
   configuration today, and `factoryRoleModel`. The route rules use
   `factoryRoleModel` for each role. Its fallback is `factoryRolePreset`'s, so a
   route with no override is checked as it is now.
4. Tests: `TestFactoryWorkerRoutingKeepsALegacyRoute` (a route without a model
   reaches `session/new` byte for byte);
   `TestFactoryWorkerRoutingKeepsOtherOverrides` (a route's `subtask` override
   survives beside the bound implementer); `TestFactoryRouteRulesCheckTheModelThatRuns` (a reviewer route
   whose model's provider has no credential is refused naming the reviewer,
   while the profile's own reviewer binding is fine).

**Verify.** `go test ./web/bridge -run 'TestFactory(Reviewer|WorkerRouting|RouteRules)' -count=1`

## Task 2: Resolution fills the profile and the model separately

**Goal.** A create or a conversion with a route that states only a model, or
nothing, freezes a route naming both, following decision 4.

**Files.** `web/bridge/factory_defaults.go`, `web/bridge/factory_http.go`,
`web/bridge/working_draft_convert.go`, `web/bridge/contract/drafts.go`,
`web/bridge/contract/factory_tags_test.go`, `app/lib/src/client/contract.g.dart`
(regenerated), `web/bridge/factory_defaults_test.go`,
`web/bridge/working_draft_convert_test.go`,
`docs/studio-fleet-factory/project-factory-defaults-spec.md`

**Steps.**
1. Write the table test first: `TestFactoryResolvesProfileAndModelSeparately`.
   One row per level for each of the profile and the model, plus: a handoff that
   names only a model takes the project's profile; a project model with a
   factory reviewer override runs the implementer on the project's model and the
   reviewer on its own; a stored factory route's other overrides survive; no
   level stating a profile names the host's default. Watch the model rows fail.
2. `factoryResolveDefaults` takes the models (Contracts). Its two callers in
   `factory_http.go` read them with the same `config/get` the preflight uses,
   before resolving. A failed read refuses the create as unavailable.
3. Replace the whole-route inheritance for the two routes with decision 4's
   rule. The other inheritable fields keep `factoryMergeDefaults` as is.
4. Add the two model fields to `WorkingDraftContent` and the tag test, and
   regenerate the Dart module:
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
   The converter sends `{"overrides": {<role>: <preset>}}` for a model override,
   and still sends `{"profile": name}` for an older draft's profile override.
5. Rewrite the spec's resolution addendum to decision 4, saying what it
   replaces and that approved items are unaffected.

**Verify.** `go test ./web/bridge/... -run 'TestFactory|TestWorkingDraft|TestDartContract' -count=1`

## Task 3: The Studio reads and writes models

**Goal.** The Studio can say which model a route runs a role on, and the project
draft edits the three models without touching anything else in a route.

**Files.** `app/lib/src/model/route_words.dart` (new),
`app/lib/src/model/project_model.dart`, `app/lib/src/model/handoff_choices.dart`,
`app/test/model/route_words_test.dart` (new),
`app/test/model/project_model_test.dart`, `app/test/model/handoff_choices_test.dart`

**Steps.**
1. Add `route_words.dart` (Contracts). `routeModel` follows the profile
   fallback the agent uses: the role's binding, else the implementer's. A
   profile the host does not store but implies (its default, under an active
   preset) binds every role to that preset, as `HandoffChoices.of` already
   reasons.
2. `ProjectDraft` gains the three models (Contracts). Writing one sets or
   removes that key in its route's `overrides`, keeps every other member, and
   removes `overrides` when it is left empty. A route left with no member is
   removed, as `_putProfile` does.
3. `HandoffChoices.of` fills `models` from `modelChoices`.
4. Tests: `'a route names its own model'`, `'a route without a model reads its
   profile’s binding'`, `'an unbound role reads the implementer’s binding'`,
   `'the implied default profile reads the active preset'`, `'setting the
   project’s model keeps the route’s profile'`, `'clearing a model removes only
   its key'`, `'a reviewer model is stored under reviewer'`.

**Verify.** `cd app && flutter analyze && flutter test test/model`

## Task 4: The Defaults tab chooses models

**Goal.** A project's model and its two role overrides are chosen from menus of
the host's models, and profiles are an advanced choice.

**Files.** `app/lib/src/ui/project/defaults_tab.dart`,
`app/lib/src/ui/project/project_page.dart`, `app/test/ui/project/project_page_test.dart`,
`app/test/support/screens.dart`

**Steps.**
1. `Agent defaults` leads with `Model`: description `What this project's agents
   run on`, value the model and provider, or `The host's default (<model>)`
   while inherited. It opens a menu of `modelChoices` with `The host's default`
   first.
2. `Factory defaults` leads with `Implementer model` and `Reviewer model`. Each
   reads `Same as the project (<model>)` while inherited, and its menu has that
   entry first.
3. An `Advanced` group holds `Routing profile`, `Implementer profile` and
   `Reviewer profile`, each a menu of the host's profiles with `Follow the
   default` first. The text fields go.
4. A stored model or profile the host does not list is drawn as `<name> — not on
   this host`, in the error tint, and its menu still offers it first so nothing
   is rewritten by opening it.
5. The tab reads the host's models when it loads. While they load, the rows show
   the stored names; if they fail, the rows say `Models could not be read` and
   the menus are disabled with that tooltip.
6. Register screen cases: inherited everywhere, a project model with a reviewer
   override, a missing preset, and models unavailable.
7. Tests: `'choosing a model saves it as the project’s'`, `'the reviewer
   follows the project until overridden'`, `'a missing model is shown, not
   dropped'`, `'profiles are chosen from a menu'`.

**Verify.** `cd app && flutter analyze && flutter test test/ui/project test/states_test.dart test/tooltips_test.dart test/overflow_test.dart test/design_rules_test.dart`

## Task 5: The review sheet shows models

**Goal.** The sheet shows and overrides each role's model, saves that choice in a
working draft, and posts only what the person changed.

**Files.** `app/lib/src/model/handoff_model.dart`,
`app/lib/src/ui/factory/handoff_sheet.dart`, `app/test/model/handoff_model_test.dart`,
`app/test/ui/factory/handoff_sheet_test.dart`, `app/test/model/handoff_wire_test.dart`,
`web/bridge/testdata/studio_factory_create.json`,
`web/bridge/testdata/studio_working_draft.json`,
`web/bridge/studio_factory_create_test.go`

**Steps.**
1. `HandoffField.implementer` and `reviewer` read `Implementer model` and
   `Reviewer model`. Their values are presets. The default is decision 4's
   model, computed in the Studio from the project's settings and the host's
   models, and the field's source line names where it came from.
2. The draft's routes are `null` for a role left alone, and
   `{"overrides": {<role>: <preset>}}` for one the person changed.
   `_defaultProfile` and the profile branch of `_routing` go.
3. `draftContent` writes the two model overrides, and `restoring` reads them.
   An older draft's profile override is shown as that profile's model for the
   role, and is written back as a model when the person changes it.
4. A model the host does not list blocks approval with `<name> is not on this
   host. Choose another model.`
5. The two fixtures change to the new routes. The Go test that converts and
   creates them expects each item's frozen routes to name the project's profile
   and the chosen models.
6. Tests: `'a role left alone posts no route'`, `'a changed model posts only
   that role’s model'`, `'the reviewer shows the project’s override'`, `'an
   older draft’s profile reads as its model'`, `'a missing model blocks
   approval'`.

**Verify.** `go test ./web/bridge -run 'TestStudioFactoryCreate|TestStudioWorkingDraft' -count=1 && cd app && flutter analyze && flutter test test/model/handoff_model_test.dart test/model/handoff_wire_test.dart test/ui/factory`

## Task 6: A retry chooses a model, and an item says what it runs on

**Goal.** A retry offers the implementer's model, and the work item names both
roles' models.

**Files.** `app/lib/src/ui/factory/recovery_form.dart`,
`app/lib/src/model/factory_store.dart`, `app/lib/src/model/work_item_model.dart`,
`app/lib/src/ui/factory/work_item_screen.dart`, `app/lib/main.dart`,
`app/test/ui/factory/item_asks_test.dart`, `app/test/model/factory_store_test.dart`,
`app/test/ui/factory/work_item_test.dart`, `app/test/support/screens.dart`

**Steps.**
1. `RecoveryChoice.profile` becomes `model` (Contracts). The form offers `Keep
   the current model (<model>)` and the host's models.
2. The retry command sends `withRouteModel(<the item's implementer route>,
   'implementer', model)` when a model is chosen, and no route otherwise.
3. `WorkItemModel` gains each role's model and provider, from `routeModel` over
   the item's approved routes and the host's models, which `main.dart` passes as
   it passes the profiles today.
4. The work item screen shows `Implementer` and `Reviewer` with the model and
   provider beside the item's other facts. A route whose model cannot be read
   says `Unknown model`, with the route's profile in its tooltip.
5. Register screen cases for an item on two models and one whose model is
   unknown.
6. Tests: `'a retry with a model keeps the route’s profile'`, `'a retry without
   one sends no route'`, `'the item names both models'`, `'an unreadable route
   says so'`.

**Verify.** `cd app && flutter analyze && flutter test test/ui/factory test/model/factory_store_test.dart test/states_test.dart test/tooltips_test.dart test/overflow_test.dart`

## Final verification

1. `go vet ./... && CGO_ENABLED=1 go build ./...`
2. `scripts/test.sh` from the repository root.
3. `cd app && flutter analyze && flutter test`
4. `cd app && flutter build web --base-href / --no-web-resources-cdn --output ../share/marshal/studio`
5. Revert each of these alone and watch a named test fail: task 1's worker
   routing; task 2's separate model resolution; task 3's key-preserving write;
   task 5's "no route when left alone".
6. On a throwaway daemon with its own home and state, built from this tree, with
   two presets on providers pointed at a closed loopback port: set the project's
   model to the first and the reviewer's to the second in the Defaults tab.
   Create a work item from the composer and confirm the sheet shows both. Then
   create it, and read its draft from `GET /api/factory/items/{id}`: the routes
   name the host's default profile, `overrides.implementer` the first preset and
   `overrides.reviewer` the second. Record the requests in the PR description.

## Integration notes

- Plan 22 rewrites `draftContent` and `restoring` with profile fields. Task 5
  changes the same code to models and must follow it.
- Plan 24's `presetUsers` lists what names a preset inside the host's routing.
  A project's override is in the bridge's project settings, which the agent
  cannot see, so a preset a project names can still be deleted. Decision 10
  covers what the project then shows.
- An item approved before task 1 has routes with no model. It is spawned and
  retried as before, and the item screen reads its model from the profile.
- Terminals started outside the daemon do not read project settings, so the
  project's model reaches the agents the daemon starts: fleet agents, Studio
  threads and factory workers.
