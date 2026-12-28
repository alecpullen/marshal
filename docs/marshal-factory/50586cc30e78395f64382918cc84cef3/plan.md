# Model groups 1: name a model once, and let items follow the default

**Goal:** a person changes the model of every item that follows the default in one place, and Marshal lists the likely matches when they set up a group.
**Spec:** `docs/model-groups/feature-spec.md`, G1 to G10
**Factory key:** `model-groups-1`
**Needs:** nothing
**Base commit:** `76ac7bcc77de23d7c7f83c79cc591f427d44a67b`
**Non-goals:** any screen; sharing work between the providers of a group (`model-groups-2`); threads and conversations; quick decisions, picture looks, backlog checks and the automated review; turning existing pools into groups without a person.

**Assumptions, verified at the base:**

- Pools already do most of this. An approval freezes a pool's routes (`factoryFreezeProviderPools`, `web/bridge/factory_routing.go`), and every turn chooses among the frozen ones. All readers of a pool read `FactoryProviderPool.Routes`.
- `putHostSettings` (`web/bridge/factory_store.go`) replaces the host's settings and returns what they were before. `Fleet.putProjectSettings` and `putProjectSettingsIfMatch` (`web/bridge/projects.go`) do so for a project.
- `factoryAppendRouteApproval` appends a route-only approval and records `route_changed`. It keeps the plan, the reviews and the checks. `factoryRouteChangeFor` (`web/bridge/factory_routes.go`) shows the refusals such a change needs.
- `factoryMergeDefaults` fills an item's builder and reviewer from the project's defaults and keeps no trace of having done so. `factoryCrewApply` copies the defaults when a person picks *default*.
- No tool an agent can call writes the host's or a project's settings.
- OpenCode Go's model list has `name` ("DeepSeek V4.1 Flash 1214") and `canonical_id` ("deepseek/deepseek-v4.1-flash-1214") beside `id`. `OpenAICompatible.Models` drops both. Most providers send neither.
- The model cache (`internal/llm/provider/modelcache`) stores `schema.ModelInfo` as it is, so new fields need no migration.

Commit each task with the subject `model-groups-1: task N — <title>` and the trailer `Plan-step: N`.

## Contracts

```go
// internal/llm/schema/model.go

// ModelInfo gains:
	// Name is what the provider calls the model for a reader, "" when it says
	// nothing beside the ID.
	Name string
	// Build is the provider's own name for the exact release the ID serves now,
	// "deepseek/deepseek-v4.1-flash-1214". "" when it does not say.
	Build string

// web/bridge/contract/models.go

// DiscoveredModel gains, and discoveredModelWire in internal/acp/config.go with it:
	Name  string `json:"name,omitempty"`
	Build string `json:"build,omitempty"`

// How a ModelMatch resembles the model it was asked for, best first.
const (
	ModelMatchBuild   = "build"   // the same release, by the provider's own word
	ModelMatchName    = "name"    // the same name, and no release to compare
	ModelMatchOther   = "other"   // the same model in another release
	ModelMatchVariant = "variant" // a fast, free or changed version of it
	ModelMatchNear    = "near"    // a similar name
)

// ModelMatch is one model of another provider that may be the same.
type ModelMatch struct {
	Model string `json:"model"` // "<provider>/<model>"
	Name  string `json:"name,omitempty"`
	Build string `json:"build,omitempty"`
	Match string `json:"match"`
	// Differs are the parts of the name the two do not share: "fast", "1017".
	Differs []string `json:"differs,omitempty"`
}

// ModelMatches is GET /api/models/similar?model=<provider>/<model>.
type ModelMatches struct {
	Model   string       `json:"model"`
	Matches []ModelMatch `json:"matches"`
}

// web/bridge/contract/factory.go

// FactoryModelGroup is one model at several providers (model groups G1).
type FactoryModelGroup struct {
	Name   string              `json:"name"`
	Models []FactoryGroupModel `json:"models"`
}

// FactoryGroupModel is one provider's model in a group. Build is what the
// provider named when a person added it (G3), "" when it named nothing.
type FactoryGroupModel struct {
	Model string `json:"model"`
	Build string `json:"build,omitempty"`
}

// FactoryPoolGroup is a group a pool draws its routes from, with the effort its
// models run at. "" is each model's own default.
type FactoryPoolGroup struct {
	Name     string `json:"name"`
	Thinking string `json:"thinking,omitempty"`
}

// FactoryProviderPool gains:
	// Groups are the model groups this pool draws from, first to last. When it
	// has any, Routes is written by the daemon and holds their models.
	Groups []FactoryPoolGroup `json:"groups,omitempty"`

// FactoryHostSettings gains:
	ModelGroups []FactoryModelGroup `json:"modelGroups,omitempty"`
	// DefaultImplementerPool and DefaultReviewerPool are who builds and who
	// reviews in a project whose own defaults do not say (G5).
	DefaultImplementerPool string `json:"defaultImplementerPool,omitempty"`
	DefaultReviewerPool    string `json:"defaultReviewerPool,omitempty"`

// FactoryConfig gains:
	// ImplementerFollows and ReviewerFollows say the role follows the default,
	// so a new default reaches it (G6). The daemon writes them.
	ImplementerFollows bool `json:"implementerFollows,omitempty"`
	ReviewerFollows    bool `json:"reviewerFollows,omitempty"`

// web/bridge/contract/factory_routes.go

// FactoryRouteSet gains:
	// ImplementerDefault and ReviewerDefault give the role back to the default.
	// One of them beside a route for the same role is refused.
	ImplementerDefault bool `json:"implementerDefault,omitempty"`
	ReviewerDefault    bool `json:"reviewerDefault,omitempty"`

// web/bridge/model_match.go (new)

// modelNameParts is a model's name taken apart: "deepseek/DeepSeek-V4.1-Flash:1214"
// is the base "deepseek v4.1 flash" and the build "1214".
type modelNameParts struct {
	Base    []string
	Build   string   // a release written as four or six to eight digits
	Variant []string // fast, free, abliterated and the like, in the name's order
}

func readModelName(id string) modelNameParts

// similarModels are the models of the other providers that may be model, best
// first, then by reference. At most two for each provider.
func similarModels(model string, discovered map[string][]contract.DiscoveredModel) []contract.ModelMatch

// web/bridge/factory_model_groups.go (new)

// factoryApplyModelGroups writes the routes of each pool that names groups, and
// puts the models a group gained since prev into the pool's orders.
func factoryApplyModelGroups(next, prev FactoryHostSettings) FactoryHostSettings

func factoryValidateModelGroups(s FactoryHostSettings) error

// web/bridge/factory_follow.go (new)

// followDefaults brings the items that follow a default, and those on a pool
// whose routes changed, up to the settings in force (G7). waiting is how many
// could not change now and are tried again.
func (a *factoryAPI) followDefaults(ctx context.Context) (changed, waiting int, err error)
```

Client method: `BridgeClient.similarModels(String model)`.

## Task 1: What a provider says about a model

**Goal:** a model's name and release reach the bridge.
**Files:** `internal/llm/schema/model.go`, `internal/llm/provider/openai_compatible_wire.go`, `internal/llm/provider/openai_compatible.go`, `internal/llm/provider/openai_compatible_test.go`, `internal/acp/config.go`, `internal/acp/config_test.go`, `web/bridge/contract/models.go`.

**Steps:**

1. Read `name` and `canonical_id` from a `/models` answer. A `name` equal to the ID is left out. A value that is not a string is ignored, and the list is still read.
2. Pass both through `discoveredModels`.

**Tests:** `TestOpenAICompatibleModelsNameTheirBuild`, `TestOpenAICompatibleModelsWithoutABuild`, `TestConfigGetServesAModelsBuild`.

**Verify:** `go test ./internal/llm/... ./internal/acp/ -run 'Models|ConfigGet'`

## Task 2: Likely matches

**Goal:** the bridge lists the models of other providers that may be the one asked for.
**Files:** `web/bridge/model_match.go`, `web/bridge/model_match_test.go`, `web/bridge/models.go`, `web/bridge/audit_fragments.go` if its test asks for the route.

**Steps:**

1. `readModelName` drops everything up to the last `/`, puts the rest in lower case and splits it at `-`, `_`, `:` and spaces. `v4p1` and `v4.1` are the same part. The words that name a variant are a small table: `fast`, `free`, `turbo`, `abliterated`, `uncensored`, `preview`, `thinking`, and `fp8`, `fp16`, `q4`, `q8` for the ways a model is packed.
2. `similarModels` compares each other model with the one asked for, and gives it the first that holds:
   1. `build`: both name a build, and the builds agree. A build in the provider's own word is read with `readModelName` too, so "deepseek/deepseek-v4.1-flash-1214" agrees with "deepseek-v4.1-flash:1214".
   2. `variant`: the same base with another set of variant words.
   3. `other`: the same base with builds that differ.
   4. `name`: the same base.
   5. `near`: at least two thirds of all parts of both bases are shared, and the first part is.
3. A model with the same build but other variant words is a `variant`. `Differs` lists the variant words and builds that only one of them has.
4. `GET /api/models/similar` reads the providers' lists as `modelsGet` does. A reference that is not `<provider>/<model>` answers 400. A provider with no list answers no matches.

**Tests:** `TestReadModelName` and `TestSimilarModels`, with tables that hold these real names: `deepseek-v4.1-flash:1214`, `deepseek-v4.1-flash:1017`, `deepseek-v4.1-flash` with and without a build, `deepseek-v4.1-flash-fast`, `deepseek/deepseek-v4.1-flash-0910:fast`, `deepseek-v4-pro`, `glm-5.3-flash`. `TestSimilarModelsRoute` for the answers of step 4.

**Verify:** `go test ./web/bridge/ -run 'TestReadModelName|TestSimilarModels'`

## Task 3: Groups fill the pools

**Goal:** a pool that names groups always holds their models.
**Files:** `web/bridge/contract/factory.go`, `web/bridge/contract/factory_tags_test.go`, `web/bridge/factory_model_groups.go`, `web/bridge/factory_model_groups_test.go`, `web/bridge/factory_store.go`, `web/bridge/factory_provider_pools.go`, `web/bridge/audit_changes.go`.

**Steps:**

1. `factoryValidateModelGroups` refuses, each with a sentence that names the group: no name, a name twice, no model, two models of one provider, a reference that is not canonical, a pool that names an unknown group or one twice, two groups of one pool that share a provider, and a default pool that does not exist. A model may name an outside agent, as a pool's route may.
2. `putHostSettings` calls `factoryApplyModelGroups` with the settings it replaces, under its lock and before it validates. For each pool with groups:
   - `Routes` are the groups' models with the group's effort. Those that were routes before keep their order. New ones go after the last route of their group, or at the end.
   - A model that left the group leaves the orders. An order that becomes empty is removed.
   - A model the group gained goes into each order after the last model of its group that has the same `Kind`, or at the end when there is none. An order the same save changed to leave that model out is taken as written: insert only a model that no order in the new settings names and that was not in the group before.
3. A pool without groups is stored as it was sent.
4. Copy the new lists in `factoryCloneHostSettings` and `factoryClonePools`.

**Tests:** `TestGroupFillsItsPools`, `TestGroupGainsAModelInEveryOrder` (an unlimited model between two metered ones stays where it is), `TestGroupLosesAModel`, `TestModelGroupsAreChecked` with a table of step 1, `TestAPoolWithoutGroupsKeepsItsBytes`.

**Verify:** `go test ./web/bridge/contract/ ./web/bridge/ -run 'TestGroup|TestModelGroups|TestAPool|HostSettings|FactoryTags'`

## Task 4: Items that follow

**Goal:** an item knows that it follows the default, and can go back to it.
**Files:** `web/bridge/factory_defaults.go`, `web/bridge/factory_crew.go`, `web/bridge/factory_routing.go`, `web/bridge/factory_routes.go`, `web/bridge/contract/factory_routes.go`, `web/bridge/mcp_factory_tools.go`, and their tests.

**Steps:**

1. `factoryMergeDefaults` sets `ImplementerFollows` or `ReviewerFollows` for a role that the handoff left open. After the project's defaults, the host's default pools fill a role that is still open, and set the same field.
2. Drop both fields from what a handoff or a draft edit sends. They are true only when the daemon filled the role.
3. `factoryCrewApply` sets the field for the pick *default* and clears it for any other. `factoryRouteApplied` clears it for each role it names.
4. `ProjectDefault` of the overview's roles is that field. For an item from before it, keep today's comparison.
5. A bulk change with `ImplementerDefault` or `ReviewerDefault` sets the field on every item in its scope and leaves the routes to Task 5, which runs before the request answers. Its result lists each item, as a change of route does. The bulk tool for agents does not gain these fields.

**Tests:** `TestDefaultsMarkTheRolesTheyFill`, `TestHostDefaultFillsAProjectWithoutOne`, `TestAChosenModelDoesNotFollow`, `TestAHandoffCannotSayItFollows`, `TestBulkChangeGivesRolesBack`.

**Verify:** `go test ./web/bridge/ -run 'TestDefaults|TestHostDefault|TestAChosen|TestAHandoff|TestBulkChange|Crew|Routes'`

## Task 5: A new default reaches approved items

**Goal:** saving a group, a pool or a default changes the items that use it, once each, and survives a restart.
**Files:** `web/bridge/factory_follow.go`, `web/bridge/factory_follow_test.go`, `web/bridge/factory_http.go`, `web/bridge/projects.go`, `web/bridge/factory_provider_choice.go` (doc comments).

**Steps:**

1. For every item the factory owns, `followDefaults` works out the configuration it should have: the default for a role that follows, resolved for the item's project, and the item's own for the other. It then resolves the pools with `factoryFreezeProviderPools`, for the person who made the item's newest approval that is not route-only.
2. When the configuration or the resolved routes differ from the newest approval, append a route-only approval with `factoryAppendRouteApproval`, under `internalUpdate`. The routes are compared in order, with their effort. An item that already has them is not written.
3. A draft that follows has its configuration changed instead, without an approval. A draft or an item whose role is chosen, on a pool that did not change, is left alone.
4. Skip and count as `waiting`: an item with an uncertain effect, one that is stopping, one with an authorized plan change that waits, and one that changed meanwhile. An ended item is left alone. A paused one changes.
5. An item whose new default cannot be used, such as a provider that is not for its approver, keeps its routes. Record that once as an event with the refusal's words. Do not stop the other items.
6. Run it after a save of host or project settings that changed a group, a pool, a default or who a provider is for, and once when the factory starts. While `waiting` is not zero, run it again every 30 seconds. One run at a time; a save during a run starts another after it. The save answers without waiting for it.
7. Read each project's defaults and model configuration once for each run.
8. A turn that runs keeps its route. A builder on an outside agent keeps its seat, as `factorySeatRoutes` rules.
9. The event's message names what changed, in the form `factoryRouteChangeMessage` uses, and that the default changed.

**Tests:**

- `TestANewDefaultReachesApprovedItems`: a queued, a running and a ready item change at their next turn, and the plan hash, reviews and rounds stay.
- `TestAGroupsNewModelReachesApprovedItems`.
- `TestAChosenModelIsLeftAlone`.
- `TestFollowWritesEachItemOnce`: a second run writes nothing.
- `TestFollowWaitsForAnUncertainStep`.
- `TestFollowRunsAgainAfterARestart`: a default saved just before a stop is applied after the start.
- `TestADefaultClosedToTheApproverIsRecorded`.

**Verify:** `go test ./web/bridge/ -run 'TestANew|TestAGroups|TestAChosen|TestFollow|TestADefault|PoolFreeze'`

## Task 6: The client

**Goal:** the app's client has the new types and the new call.
**Files:** `app/lib/src/client/contract.g.dart`, `app/lib/src/client/bridge_client.dart`, `app/test/client/client_calls.dart`, `app/test/client/bridge_client_test.dart`, `app/test/client/requests_test.dart` if it lists calls, `web/bridge/testdata/studio_requests.json`, `docs/studio-flutter/route-parity.md`, `docs/priority-routing/feature-spec.md`.

**Steps:**

1. Regenerate the contract: `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
2. Add `similarModels`, its entry in `client_calls.dart`, a test of the request it sends, its line in the recorded requests, and its row in the route table.
3. Add one line under R12 and R18 of the priority routing spec: an item that follows a default, or whose pool changed, takes the new routes from its next turn (`docs/model-groups/feature-spec.md`, G7).

**Verify:** `go test ./web/bridge/contract/... ./web/bridge/ -run 'Dart|Studio|Requests' && cd app && flutter analyze && flutter test test/client`

## Final verification

```bash
gofmt -l internal web
go vet ./...
go test ./internal/llm/... ./internal/acp/... ./web/... ./cmd/webbridge/
```

**Integration note:** a host with no groups and no default pools behaves as before, except that an item on a pool now takes a change of that pool's routes. The new fields are left out when empty.
