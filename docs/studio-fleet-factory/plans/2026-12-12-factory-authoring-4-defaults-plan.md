# Factory authoring 4: `factory_defaults` and `effectiveRouting`

Factory: `key: factory-authoring-4`, `needs: [factory-authoring-3]`, `notAlongside: []`.

Serve what a draft inherits — each field's effective value and source, the
fields a draft must state, the repositories and models it may name, and the
settings version — as the MCP tool `factory_defaults` and
`GET /api/factory/defaults`. Add `effectiveRouting` to the item views, so an
older item's routes come back in the current shape.

- **Spec:** [factory-authoring-3-defaults-spec.md](../factory-authoring-3-defaults-spec.md).
- **Authored against:** `main` at `64aeb565`, with plan 3 merged (it adds
  `factoryResolveDefaultsWithSources`).
- **Executed as:** one commit per task, `factory-authoring-4: task N — <title>`.

## Findings

1. **The project's defaults.**
   - `FactoryDefaults` is at `web/bridge/contract/projectsettings.go:26`.
   - `ProjectSettings.Workspace` and `ProjectSettings.Routing` (line 43) are
     the agent defaults.
   - The bridge reads them with `a.fleet.ws.ProjectSettingsFor(root)` (used in
     `factory_http.go`, `factoryFreezeSubagents`).
2. **The models a route may name.** `factoryValidateRoutes`
   (`factory_routing.go:226`) reads `config/get` through
   `a.fleet.controlCall`, decoding `factoryModelConfig` (line 182):
   - providers with `hasKey`;
   - `models.default`;
   - `discovered[provider]`, a list of ids with thinking levels.

   `factoryDiscoveredThinkingLevels` (line 203) is the lookup.
3. **The settings version.** `GET /api/factory/settings-version`
   (`factory_http.go:731`) answers `concrete.factorySettingsVersion(ctx, root)`.
4. **The preset-era route.**
   - `factoryRouteRead` (`factory_routing.go:38`) reads `model`, `thinking`
     and `profile`, and ignores `overrides`.
   - On strix the older items store `{"profile": "single", "overrides":
     {"implementer": "<provider>/<model>"}}`, keyed by role, or a bare
     `{"profile": "single"}`.
   - `factoryValidateRoutes` validates a profile route against
     `models.default` (lines 249–257).
5. **The project's repositories.**
   - `factory_projects` (`factoryToolProjects`, `mcp_factory_tools.go:220`)
     answers project ids and capabilities.
   - `factoryToolRoot` (line 1807) maps a project id to its root for a client.
   - The grant's repositories are in `mcp_factory_auth.go`.
6. **The item views.**
   - MCP: `factoryToolDetail` (`mcp_factory_tools.go:2161`).
   - HTTP: the item JSON through `factoryAPI.Get` (`factory_http.go:86`).

## Decisions

1. **One function builds the view.** `factoryAPI.Defaults(ctx, root, grant)`
   returns `FactoryDefaultsView`.
   - `fields` comes from running `factoryResolveDefaultsWithSources` on an
     empty request for the project: a `FactoryCreate` with only `RepoID` set
     to the project's intake repository. Each field's value and source are
     read from the result.
   - The subagent overrides are reported as stored, since resolving them needs
     a session (`factoryFreezeSubagents`).
2. **`required`.** A field is required when its source is `unset` and
   preflight would refuse without it:
   - both routes;
   - the target branch, when the repository has no default branch;
   - `native` or `workspace`, when neither is set.

   Each comes with the reason plan 2 gives for that refusal, with "; name one
   in config.<field>" appended.
3. **A default that fails validation.** When the resolver refuses because of a
   stored default, the field's entry carries `problem`, which is the plan 2
   refusal's reason. Its value is left empty, and the view is still answered.
4. **`models`.** For each provider with `hasKey`, list
   `"<provider>/<id>"` for each discovered model, with its thinking levels.
   - A provider with a key and no discovered models is listed with an empty
     list and the note "no models discovered".
   - The default model is marked.
   - `config/get` failing answers the view without `models`, plus
     `modelsUnavailable: "model configuration unavailable"`. It is not a
     refusal.
5. **`repositories`.**
   - MCP: the repositories the client's grant allows on this project, each
     with the forge and the default branch from `a.fleet.ws.Repo`.
   - HTTP: every repository the project's intake names, because the Studio has
     no grant.
   - Both mark the intake repository.
6. **`effectiveRouting`.** `factoryEffectiveRoute(route, role, modelConfig)`
   answers `{model, thinking, resolvedFrom}`:
   - a route with a model is returned as it is;
   - a preset-era route uses `overrides[role]` when present, else
     `models.default`;
   - either preset-era case sets `resolvedFrom: "profile"`;
   - an empty route answers nothing.

   It is computed for the draft's configuration and, when the item is
   approved, for the latest approval's. It is added on read in
   `factoryToolDetail` and on the HTTP item answer, and never stored.
   `factoryRouteRead` gains `Overrides map[string]string` so that it can be
   read.
   - **`factoryValidateRoutes` is not changed.** Validating `overrides` the
     same way would change which old items pass a routes-only retry. That is
     out of scope, and the plan notes it in its final commit message as a
     follow-up.
7. **Surfaces.**
   - MCP `factory_defaults` takes `projectId`, needs `read`, and is described
     as in spec 3 D4.
   - HTTP `GET /api/factory/defaults?projectRoot=` validates the root as the
     settings-version route does.
   - The create and submit tool descriptions gain the sentence in spec 3 D4.
8. **The Studio is not changed here.** Spec 3 D2 allows a sheet to move to
   the route; plan 7 does it, if a sheet needs it.

## Non-goals

- Writing defaults.
- Changing route validation.
- The Studio.

## Contracts

```go
// web/bridge/contract/factory.go
type FactoryDefaultField struct {
	Value   json.RawMessage `json:"value,omitempty"`
	Source  string          `json:"source"` // projectFactoryDefaults | projectAgentDefaults | unset
	Problem string          `json:"problem,omitempty"`
}
type FactoryRequiredField struct {
	Field  string `json:"field"`
	Reason string `json:"reason"`
}
type FactoryDefaultsRepo struct {
	RepoID        string `json:"repoId"`
	Forge         string `json:"forge"`
	DefaultBranch string `json:"defaultBranch,omitempty"`
	Intake        bool   `json:"intake,omitempty"`
}
type FactoryDefaultsModel struct {
	Ref            string   `json:"ref"` // "<provider>/<model>"
	ThinkingLevels []string `json:"thinkingLevels,omitempty"`
	Default        bool     `json:"default,omitempty"`
}
type FactoryDefaultsView struct {
	Fields            map[string]FactoryDefaultField `json:"fields"`
	Required          []FactoryRequiredField         `json:"required"`
	Repositories      []FactoryDefaultsRepo          `json:"repositories"`
	Models            []FactoryDefaultsModel         `json:"models,omitempty"`
	ModelsUnavailable string                         `json:"modelsUnavailable,omitempty"`
	SettingsVersion   string                         `json:"settingsVersion"`
}
type FactoryEffectiveRoute struct {
	Model        string `json:"model"`
	Thinking     string `json:"thinking,omitempty"`
	ResolvedFrom string `json:"resolvedFrom,omitempty"` // "profile" or empty
}
type FactoryEffectiveRouting struct {
	Implementer *FactoryEffectiveRoute `json:"implementer,omitempty"`
	Reviewer    *FactoryEffectiveRoute `json:"reviewer,omitempty"`
}

// web/bridge
const factoryToolDefaults = "factory_defaults"
func (a *factoryAPI) Defaults(ctx context.Context, root string, repos func(string) bool) (FactoryDefaultsView, error)
func factoryEffectiveRoute(route json.RawMessage, role string, m factoryModelConfig) *FactoryEffectiveRoute
```

## Task 1: The view

**Files:**
- a new `web/bridge/factory_defaults_view.go`
- `web/bridge/factory_routing.go` (`factoryRouteRead.Overrides`)
- tests

**Steps:** apply decisions 1–5 and write `factoryEffectiveRoute` (decision 6).

**Tests:**
- `TestDefaultsViewFieldsAndSources`: the three fixtures from plan 3 task 1.
- `TestDefaultsViewListsRequiredRoutes`: a project with no route defaults lists
  both routes, with the "name one" sentence.
- `TestDefaultsViewReportsABadDefault`.
- `TestDefaultsViewListsOnlyKeyedProviders`.
- `TestDefaultsViewWithoutModelConfig`.
- `TestEffectiveRouteFromOverrides`.
- `TestEffectiveRouteFromBareProfile`.
- `TestEffectiveRouteFromModel`.

The control session's `config/get` answer is a fake the test owns.

**Verify:** `go test ./web/bridge -run 'DefaultsView|EffectiveRoute'` passes.

## Task 2: The surfaces

**Files:**
- `web/bridge/mcp_factory_tools.go`
- `web/bridge/factory_http.go`
- tests

**Steps:** apply decision 7, and add `effectiveRouting` to the MCP detail and
the HTTP item answer (decision 6).

**Tests:**
- `TestFactoryDefaultsNeedsRead`.
- `TestFactoryDefaultsListsOnlyGrantedRepositories`.
- `TestDefaultsRouteAnswersTheView`.
- `TestEffectiveRoutingRoundTrips`: take a preset-era item's
  `effectiveRouting`, send it as a new create's routes, and the create passes
  preflight.
- `TestEffectiveRoutingIsNotStored`: the journal's bytes are unchanged after
  a get.
- `TestDryRunRefusesWhatDefaultsCallRequired`: the reason in `required`
  equals the dry run's refusal reason for the same omission.

**Verify:** `go test ./web/bridge -run 'FactoryDefaults|DefaultsRoute|EffectiveRouting|DryRun'`
passes.

## Final verification

- `gofmt -l web/` prints nothing.
- `go vet ./web/...` is clean.
- `go test ./web/...` passes.
- The Dart contract is regenerated, and its currency test passes.

**Needs a Mac:** nothing.
