# First run: from an empty daemon to a first agent

A plan to take a person with a daemon and nothing else (no provider, no model,
no project) to a running first agent, from the Studio alone. The **Findings**
section is the spec.

- **Authored against**: `main` at `b7b238db`.
- **Needs**: the settings-saves plan, whose preset writes this plan's `Use this
  model` reuses.
- **Executed as**: one commit per task, `first-run: task N — <title>`.
- **Verification runs on Linux.** The last check needs a person with a local
  model server.

## How the findings were gathered

On 2026-12-03, by reading `main`. A throwaway daemon was not started: on this
machine the scratch directory's path is too long for a unix socket. The first
step of the final verification confirms findings 1 and 2 on one.

## Findings

**Nothing says what is missing**

1. **An agent started with no model starts, and then never runs.** *(read)*
   `spawnAgent` answers 201 and sends the first prompt on a goroutine
   (`web/bridge/http.go`, `spawnAgent`). The session has no runner, so the
   prompt is put back in its queue and refused with `no_runner`
   (`internal/acp/service/turns.go`, `requeue`). The bridge only logs `first
   prompt failed`. The Studio opens a thread that stays idle and says nothing.
2. **The Studio never checks whether a host can run an agent.** *(read)*
   `models()` returns providers, presets, profiles, the default profile and the
   active preset. Nothing reads them to decide whether a start can succeed. The
   composer's Start is enabled on a host with no provider.
3. **The empty states point one way each.** *(read)* With no project, the
   conversation entry offers `Add a project`. Models and routing says `No
   provider is configured yet.` Neither says the other is needed too, or in
   what order.

**A model cannot be set up from the Studio**

4. **Adding a provider is a blank form.** *(read)* Connections' provider form
   asks for a type, a base URL and a key variable. The agent has a catalog of
   providers, local servers included (LM Studio on `localhost:1234`, Ollama on
   `localhost:11434`), with each one's type, URL, key hint and models
   (`config/provider_templates`, `acpwire.ProviderTemplate`). The TUI's
   connect flow uses it. The bridge does not relay it.
5. **A provider is not enough.** *(read)* A runner needs a model: an active
   preset, or a profile whose implementer has one. Connections can probe a
   provider for its models, but no preset can be made (settings-saves finding
   4), and no screen sets the active preset. A probed model list has no
   action.

## Decisions

1. **The Studio decides readiness per host, from what it already reads.** A
   host is ready to start an agent when it answers, has a provider, and has a
   runnable model, meaning that the default profile resolves to a preset by the
   rule factory-ready decision 3 states. A project is the last step, because a
   project is chosen per start.
2. **The Overview shows `Getting set up` until a host is ready and has a
   project.** It is a list of steps, each saying what is missing and opening
   the place that fixes it. The list leaves once everything is done, and does
   not come back for a host that was ready before.
3. **Start is blocked, not hopeful.** On a host that is not ready, the
   composer's Start is disabled with a tooltip naming the missing step, and a
   `Set up a model` link beside it. The bridge's own spawn is unchanged: the
   TUI and the factory have their own checks.
4. **A provider is added from the catalog.** `Add a provider` lists the
   agent's templates, local ones first under `On this machine`. Choosing one
   fills the form, which can still be edited. A local template is probed as
   soon as it is chosen. If nothing answers, the form says so and names the
   address.
5. **A probed model can be used in one step.** `Use this model` creates the
   preset `<provider>/<model>` (or reuses one with that provider and model) and
   makes it the active preset. With no stored default profile, that is what the
   implicit default runs.
6. **The first agent is an ordinary start.** The last step opens the composer
   on the project, with no prompt suggested. A first prompt is the person's.

## Non-goals

- Installing the daemon, which the native app's tray does and a browser cannot
  reach without one.
- Signing in to a provider by OAuth from the Studio. A template whose `auth` is
  `oauth` says `Sign in from the terminal: marshal`, as the TUI's flow is the
  only one built.
- Adding hosts, which Settings › Hosts already does.
- Changing what the bridge does with a prompt it cannot run.

## Contracts

```go
// web/bridge/contract/models.go

// ProviderTemplate is one entry of the agent's provider catalog
// (config/provider_templates), as acpwire.ProviderTemplate states it.
type ProviderTemplate struct { /* the twelve fields of acpwire.ProviderTemplate, same JSON */ }

// ProviderTemplates is GET /api/models/templates' answer.
type ProviderTemplates struct {
	Templates []ProviderTemplate `json:"templates"`
}
```

```dart
// app/lib/src/client/bridge_client.dart
//   Future<ProviderTemplates> providerTemplates();

// app/lib/src/model/setup_model.dart (new)

/// One step a host needs before an agent can run on it.
enum SetupStep { reachable, provider, model, project }

/// What a host still needs, read from what the Studio already holds.
@immutable
class HostSetup {
  const HostSetup({required this.host, required this.missing});

  /// Reads one host: [models] null when the host did not answer.
  factory HostSetup.of(String host, {ModelsConfig? models, required int projects});

  final String host;

  /// The steps not done, in order. Empty means ready.
  final List<SetupStep> missing;

  bool get canStart;   // reachable, provider and model done
  String words(SetupStep step);   // what is missing, in the Overview's words
}

// app/lib/src/model/connections_model.dart gains
//   Future<void> useModel(String provider, String model);
```

## Task 1: The bridge relays the provider catalog

**Goal.** The Studio can read the agent's provider templates.

**Files.** `web/bridge/contract/models.go`, `web/bridge/models.go`,
`web/bridge/models_test.go`, `test/contract/models.json`,
`app/lib/src/client/contract.g.dart` (regenerated), `app/lib/src/client/bridge_client.dart`,
`app/test/client/contract_fixture_test.dart`, `app/test/client/bridge_client_test.dart`

**Steps.**
1. Add the two types (Contracts), with JSON identical to `acpwire`'s, and a
   fixture entry both languages round-trip.
2. `GET /api/models/templates` calls `config/provider_templates` on the control
   agent and answers `{templates}`. An agent without the method answers an
   empty list, not an error.
3. Regenerate, and add `providerTemplates` to the client.
4. Tests: `TestModelsTemplatesRelaysTheCatalog`,
   `TestModelsTemplatesWithoutTheMethodIsEmpty`, and the client's path test.

**Verify.** `go test ./web/bridge/... -run 'TestModels|TestContract|TestDartContract' -count=1 && cd app && flutter test test/client`

## Task 2: A host says what it still needs

**Goal.** `HostSetup` reads a host's readiness from its models and projects.

**Files.** `app/lib/src/model/setup_model.dart` (new), `app/lib/src/model/fleet_store.dart`,
`app/test/model/setup_model_test.dart` (new)

**Steps.**
1. Write `HostSetup` (Contracts). `model` is done when the default profile is
   stored and binds an implementer preset that exists, or when it is not stored
   and `activePreset` names a preset, or there is exactly one preset. That is
   the rule `HandoffChoices` uses for the implicit default.
2. `FleetStore` reads `models()` beside its snapshot, once per host refresh,
   and exposes `setup(host)`. A failed read leaves `reachable` missing for that
   host.
3. `words`: `reachable` → `<host> did not answer.`; `provider` → `Connect a
   model provider.`; `model` → `Choose the model agents run.`; `project` → `Add
   a project to work in.`
4. Tests: one per step missing; `'a stored default with no implementer is not
   ready'`; `'a sole preset is ready'`; and `'an unreachable host is only
   unreachable'`.

**Verify.** `cd app && flutter analyze && flutter test test/model/setup_model_test.dart test/model/fleet_store_test.dart`

## Task 3: The Overview shows what is left

**Goal.** A host that is not ready shows `Getting set up` on the Overview, and
each step opens the place that fixes it.

**Files.** `app/lib/src/model/overview_model.dart`, `app/lib/src/ui/overview/overview.dart`, `app/lib/src/ui/shell/shell.dart`,
`app/lib/src/model/selection.dart`, `app/test/ui/overview_setup_test.dart` (new),
`app/test/support/screens.dart`

**Steps.**
1. The Overview model lists the hosts in scope whose setup is not complete,
   with their missing steps.
2. A `Getting set up` card heads the Overview while any are listed. Each host
   gets its own section when there are several. Each step is a row with its
   words and an action: `Open Connections`, `Open Models and routing`, and
   `Add a project`, which opens the existing Add a project sheet.
3. A host that was once complete is remembered (a `setup.done.<host>`
   preference), and a later missing step is shown where it occurs, not by
   this card.
4. Register screen cases: a new host, a host with a provider and no model, and
   two hosts in different states.
5. Tests: `'a new daemon shows every step'`, `'each step opens its place'`,
   `'the card leaves when the host is ready'`, and `'a host that was ready does
   not bring it back'`.

**Verify.** `cd app && flutter analyze && flutter test test/ui/overview_test.dart test/ui/overview_setup_test.dart test/states_test.dart test/tooltips_test.dart test/overflow_test.dart test/design_rules_test.dart`

## Task 4: A provider is added from the catalog

**Goal.** `Add a provider` offers the agent's templates, local ones first, and a
local one is probed at once.

**Files.** `app/lib/src/model/connections_model.dart`, `app/lib/src/ui/settings/connection_forms.dart`,
`app/lib/src/ui/settings/connections_section.dart`, `app/test/ui/settings_connections_test.dart`

**Steps.**
1. The model reads `providerTemplates()` with its first load. A read that fails
   leaves the blank form, as now.
2. The provider form opens on a template list: `On this machine` (the local
   templates), then `Hosted`, then `Something else`, which is today's blank
   form. Choosing one fills type, base URL, key variable, tool calling and the
   name (the template's id), and keeps them editable. A key field shows the
   template's `keyHint`.
3. A local template is saved and probed at once. When the probe fails, the
   form says `Nothing answered at <baseUrl>. Start the server, then probe
   again.` and keeps the provider.
4. An `oauth` template is listed but disabled, with the tooltip `Sign in from
   the terminal: run marshal, then /connect`.
5. Tests: `'local templates come first'`, `'a template fills the form'`, `'a
   local provider is probed when added'`, `'a failed probe names the
   address'`, and `'an OAuth template points to the terminal'`.

**Verify.** `cd app && flutter analyze && flutter test test/ui/settings_connections_test.dart test/tooltips_test.dart test/states_test.dart`

## Task 5: A probed model can be used

**Goal.** A probed model offers `Use this model`, which makes the host able to
run an agent.

**Files.** `app/lib/src/model/connections_model.dart`, `app/lib/src/ui/settings/connections_section.dart`,
`app/test/model/connections_model_test.dart` (new), `app/test/ui/settings_connections_test.dart`

**Steps.**
1. `useModel` reads `models()`. It finds a preset with that provider and model,
   or creates `<provider>/<model>` with `setPresets`, then sends
   `setRouting(activePreset: name)` and re-reads.
2. When a stored default profile exists, `useModel` does not change it. The row
   then says `The default profile <name> chooses its own models. Change them in
   Models and routing.` and links there.
3. Each probed model in the provider's detail is a row with `Use this model`.
   The one that is active says `In use`.
4. Tests: `'using a model creates its preset and makes it active'`, `'an
   existing preset is reused'`, `'a stored default is left alone and named'`,
   and `'the active model says in use'`.

**Verify.** `cd app && flutter analyze && flutter test test/model/connections_model_test.dart test/ui/settings_connections_test.dart`

## Task 6: Start says what it is waiting for

**Goal.** The composer does not start an agent on a host that cannot run one,
and says why.

**Files.** `app/lib/src/model/new_work_model.dart`, `app/lib/src/ui/new_work/project_composer.dart`,
`app/lib/src/ui/shell/shell.dart`, `app/test/ui/new_work/setup_blocks_start_test.dart` (new)

**Steps.**
1. `NewWorkModel` takes the host's `HostSetup`. While `canStart` is false, Start
   is disabled with the first missing step's words as its tooltip.
2. Beside it, `Set up a model` opens Connections on that host.
3. A plan or a work item is not blocked: the factory and the planner check
   their own routes.
4. Tests: `'start is blocked with no provider'`, `'the tooltip names the
   step'`, and `'a ready host starts as before'`.

**Verify.** `cd app && flutter analyze && flutter test test/ui/new_work test/tooltips_test.dart`

## Final verification

1. `go vet ./... && CGO_ENABLED=1 go build ./...`
2. `scripts/test.sh` from the repository root.
3. `cd app && flutter analyze && flutter test`
4. Revert each of these alone and watch a named test fail: task 2's implicit
   default rule; task 3's once-ready preference; task 5's reuse of an existing
   preset; task 6's blocked Start.
5. On a throwaway daemon with an empty home, config and state, and a socket
   path short enough for the platform: confirm findings 1 and 2 on the code
   before this plan (a spawn with no provider answers 201, and the thread never
   runs), then confirm the Overview lists all four steps with this plan.
   Record both in the PR.

## Needs a person

The whole path, on a machine with a local model server running (for example
LM Studio with a model loaded). Start a daemon with an empty config, open the
Studio, and follow `Getting set up` without leaving it. Choose the local
template, use the model, add a project, and send a first prompt. Record each
step, what it took, and anything that needed the terminal in
`docs/studio-flutter/findings/` as `<date>-first-run.md`.

## Integration notes

- The settings-saves plan adds preset writes to Models and routing. Task 5 sends
  the same `setPresets` shape, and only from Connections.
- `docs/external-agents/` plan 2 adds agents as a second way to run work. A host
  whose only agent is external is ready by its rule, not this one. Once that
  plan lands, `HostSetup.model` should also count a configured external agent.
