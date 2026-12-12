# First run: from an empty daemon to a first agent

A plan to take a person from a daemon and nothing else (no provider, no model,
no project) to a running first agent, using the Studio alone. The
**Findings** section is the spec.

- **Authored against:** `main` at `b7b238db`. Rewritten on 13 December 2026
  against `main` at `144ce73e5`, after Direct models 5 and 6 (#288, #292)
  replaced presets, profiles and role bindings with four flat model slots.
- **Needs:** nothing. The earlier version needed the settings-saves plan for
  preset writes, which no longer exist.
- **Executed as:** one commit per task, `first-run: task N — <title>`.
- **Verification runs on Linux.** The last check needs a person with a local
  model server.

Re-read every anchor below on `main` before starting: line numbers move.

## How the findings were gathered

- **Findings 1, 3 and 4:** read on `main` on 3 December.
- **Finding 2 and 5:** rewritten on 13 December against Direct models' slots.
- **A throwaway daemon has not been run.** The final verification's first
  step confirms findings 1 and 2 on one.

## Findings

**Nothing says what is missing**

1. **An agent started with no model starts, and then never runs.**
   - `spawnAgent` answers 201 and sends the first prompt on a goroutine
     (`web/bridge/http.go`; the warning "first prompt failed" around line
     1168).
   - With no runnable model, the agent side refuses the prompt (a
     `CodeNoRunner` error; find where `internal/acp/service` refuses a prompt
     without a runner, and confirm it).
   - The bridge only logs it. The Studio opens a thread that stays idle and
     says nothing.
2. **The Studio never checks whether a host can run an agent.**
   - `models()` answers a `ModelsConfig`: the providers, the four slots
     (`models.default_`, `fast`, `reviewer`, `embedding`, each a
     `<provider>/<model>` reference or empty), overrides, the discovery cache
     per provider, custom agents and budgets.
   - What runs when nothing says otherwise is the default slot, as
     `HandoffChoices.of` (`app/lib/src/model/handoff_choices.dart`) already
     reads it.
   - Nothing reads it to decide whether a start can succeed. The composer's
     Start is enabled on a host with no provider and no default.
3. **The empty states each point one way.**
   - With no project, the conversation entry offers "Add a project".
   - Models and routing says "No provider is configured yet."
   - Neither says the other is needed too, or in what order.

**Setting up a model takes two places and a blank form**

4. **Adding a provider is a blank form.**
   - Connections' provider form (`app/lib/src/ui/settings/connection_forms.dart`)
     asks for a type, a base URL and a key variable.
   - The agent has a catalog of providers, local servers included (LM Studio
     on `localhost:1234`, Ollama on `localhost:11434`), with each one's type,
     URL, key hint and models (`config/provider_templates`, served by
     `SettingsManager.ProviderTemplates` in `internal/acp/settings.go`).
   - The TUI's connect flow uses it. The bridge does not relay it.
5. **A probed model has no action where it is probed.**
   - Connections can probe a provider (`POST /api/models/probe`), and
     `_ProbeAnswer` lists the models it found.
   - Choosing the default model is done elsewhere: Models and routing's slot
     picker (`app/lib/src/ui/settings/models_section.dart`, `_ModelPicker`).
   - A person who has just connected a provider and seen its models still
     has to find another section to make one of them run.

## Decisions

1. **The Studio decides readiness per host, from what it already reads.** A
   host is ready to start an agent when:
   - it answers;
   - it has at least one provider;
   - its default slot names a `<provider>/<model>` whose provider is
     configured.

   A project is the last step, because a project is chosen per start. If
   external agents are configured on the host (Settings › Agents), read how a
   person's own start chooses one. If a start can run on one, a host whose
   start runs on an external agent counts as ready by that rule instead.
2. **The Overview shows "Getting set up" until a host is ready and has a
   project.**
   - It is a list of steps, each saying what is missing and opening the
     place that fixes it.
   - The list goes away once everything is done, and does not come back for
     a host that was ready before.
3. **Start is blocked, not hopeful.**
   - On a host that is not ready, the composer's Start is disabled, with a
     tooltip naming the missing step and a "Set up a model" link beside it.
   - The bridge's own spawn is unchanged: the TUI and the factory have their
     own checks.
4. **A provider is added from the catalog.**
   - "Add a provider" lists the agent's templates, local ones first under
     "On this machine". Choosing one fills the form, which can still be
     edited.
   - A local template is probed as soon as it is chosen. If nothing answers,
     the form says so and names the address.
5. **A probed model can be made the default in one step.**
   - Each model in a probe's answer offers "Use as default", which sets the
     default slot to `<provider>/<model>` through the existing routing
     update, and leaves the other slots alone.
   - When the default slot already names another model, the action says
     which one it replaces, and asks before replacing it.
   - The model the default slot names says "Default".
6. **The first agent is an ordinary start.** The last step opens the composer
   on the project, with no prompt suggested. The first prompt is the
   person's.

## Non-goals

- Installing the daemon. The native app's tray does that, and a browser
  cannot reach a daemon that isn't there.
- Signing in to a provider by OAuth from the Studio. A template whose `auth`
  is `oauth` says "Sign in from the terminal: run marshal, then /connect",
  because the TUI's flow is the only one built.
- Adding hosts, which Settings › Hosts already does.
- Changing what the bridge does with a prompt it cannot run.
- The fast, reviewer and embedding slots. They fall back to the default, so
  they are not needed for a first agent.

## Contracts

- **`contract.ProviderTemplate`**, with the same fields and JSON as the
  agent's provider template, and **`contract.ProviderTemplates`** (a list).
  `GET /api/models/templates` answers the latter. Regenerate the Dart
  contract.
- **`BridgeClient.providerTemplates()`.**
- **`HostSetup`**, in a new `app/lib/src/model/setup_model.dart`:
  - the host;
  - the ordered missing steps (reachable, provider, model, project);
  - whether a start can run (the first three done);
  - the words for each step.
- **`ConnectionsModel.useAsDefault(provider, model)`.**

## Task 1: The bridge relays the provider catalog

1. Add the two contract types, with JSON identical to the agent's, and a
   fixture entry both languages round-trip.
2. `GET /api/models/templates` calls `config/provider_templates` on the
   control agent and answers the list. An agent without the method answers
   an empty list, not an error.
3. Regenerate the Dart contract, and add `providerTemplates` to the client.
4. Tests: `TestModelsTemplatesRelaysTheCatalog`,
   `TestModelsTemplatesWithoutTheMethodIsEmpty`, and the client's path test.

**Verify.** `go test ./web/bridge/... -run 'TestModels|TestContract|TestDartContract' -count=1`
and `cd app && flutter test test/client`.

## Task 2: A host says what it still needs

1. Write `HostSetup`. "Model" is done when the default slot names a
   reference whose provider is configured, plus the external-agent case in
   Decision 1 if it applies.
2. `FleetStore` reads `models()` beside its snapshot, once per host refresh,
   and exposes the setup per host. A failed read leaves "reachable" missing
   for that host.
3. The words:
   - reachable: "<host> did not answer."
   - provider: "Connect a model provider."
   - model: "Choose the model agents run."
   - project: "Add a project to work in."
4. Tests:
   - one per missing step;
   - "a default whose provider is gone is not ready";
   - "an unreachable host is only unreachable".

**Verify.** `cd app && flutter analyze && flutter test test/model/setup_model_test.dart test/model/fleet_store_test.dart`.

## Task 3: The Overview shows what is left

1. The Overview model lists the hosts in scope whose setup is not complete,
   with their missing steps.
2. A "Getting set up" card heads the Overview while any are listed, with a
   section per host when there are several. Each step is a row with its
   words and an action:
   - "Open Connections";
   - "Open Models and routing", on the default slot;
   - "Add a project", which opens the existing Add a project sheet.
3. A host that was once complete is remembered (a `setup.done.<host>`
   preference). A later missing step is shown where it occurs, not by this
   card.
4. Register screen cases: a new host, a host with a provider and no default,
   and two hosts in different states.
5. Tests:
   - "a new daemon shows every step";
   - "each step opens its place";
   - "the card leaves when the host is ready";
   - "a host that was ready does not bring it back".

**Verify.** `cd app && flutter analyze && flutter test test/ui/overview_test.dart test/ui/overview_setup_test.dart test/states_test.dart test/tooltips_test.dart test/overflow_test.dart test/design_rules_test.dart`.

## Task 4: A provider is added from the catalog

1. The connections model reads `providerTemplates()` with its first load. A
   read that fails leaves the blank form, as now.
2. The provider form opens on a template list: "On this machine" (the local
   templates), then "Hosted", then "Something else", which is today's blank
   form.
   - Choosing one fills type, base URL, key variable, tool calling and the
     name (the template's id), and keeps them editable.
   - A key field shows the template's key hint.
3. A local template is saved and probed at once. When the probe fails, the
   form says "Nothing answered at <base URL>. Start the server, then probe
   again." and keeps the provider.
4. An `oauth` template is listed but disabled, with the tooltip "Sign in from
   the terminal: run marshal, then /connect".
5. Tests:
   - "local templates come first";
   - "a template fills the form";
   - "a local provider is probed when added";
   - "a failed probe names the address";
   - "an OAuth template points to the terminal".

**Verify.** `cd app && flutter analyze && flutter test test/ui/settings_connections_test.dart test/tooltips_test.dart test/states_test.dart`.

## Task 5: A probed model can be made the default

1. `useAsDefault` sends a routing update that sets only the default slot to
   `<provider>/<model>`, then re-reads the models.
2. Each model in the probe's answer is a row with "Use as default". When the
   default slot names another model, the action asks first, naming the one
   it replaces. The model in the default slot says "Default".
3. Tests:
   - "using a model sets only the default slot";
   - "replacing a default asks and names it";
   - "the default model says Default".

**Verify.** `cd app && flutter analyze && flutter test test/model/connections_model_test.dart test/ui/settings_connections_test.dart`.

## Task 6: Start says what it is waiting for

1. `NewWorkModel` takes the host's `HostSetup`. While a start cannot run,
   Start is disabled, with the first missing step's words as its tooltip.
2. Beside it, "Set up a model" opens Connections on that host.
3. A plan or a work item is not blocked: the factory and the planner check
   their own routes.
4. Tests:
   - "start is blocked with no provider";
   - "the tooltip names the step";
   - "a ready host starts as before".

**Verify.** `cd app && flutter analyze && flutter test test/ui/new_work test/tooltips_test.dart`.

## Final verification

1. `go vet ./... && CGO_ENABLED=1 go build ./...`
2. `scripts/test.sh` from the repository root.
3. `cd app && flutter analyze && flutter test`
4. Revert each of these alone and watch a named test fail:
   - task 2's readiness rule;
   - task 3's once-ready preference;
   - task 5's slot-only update;
   - task 6's blocked Start.
5. On a throwaway daemon, with an empty home, config and state, and a socket
   path short enough for the platform:
   - confirm findings 1 and 2 on the code before this plan: a spawn with no
     provider answers 201, and the thread never runs;
   - then confirm the Overview lists all four steps with this plan.

   Record both in the PR.

## Needs a person

The whole path, on a machine with a local model server running (for example
LM Studio with a model loaded):
1. Start a daemon with an empty config.
2. Open the Studio, and follow "Getting set up" without leaving it.
3. Choose the local template, use a model as the default, add a project, and
   send a first prompt.
4. Record each step, what it took, and anything that needed the terminal, in
   `docs/studio-flutter/findings/` as `<date>-first-run.md`.

## Integration notes

- **Direct models (#288, #292)** own the slots and their picker. This plan
  only adds a second way to set the default slot, from where a provider is
  probed, through the same routing update.
- **External agents (`docs/external-agents/`)** add a second way to run work.
  Decision 1 counts a host whose start runs on an external agent as ready, if
  that path exists on `main` when this runs.
