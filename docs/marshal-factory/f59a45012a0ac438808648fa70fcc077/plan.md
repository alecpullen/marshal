# Issue drafts 1: who builds and who reviews a draft

**Goal:** a person can change who builds and who reviews a draft without touching its plan, and the item's overview says who they are and whether they can run.
**Spec:** `docs/issue-drafts/feature-spec.md`, I4
**Factory key:** `issue-drafts-1`
**Needs:** none
**Base commit:** `fb6393d34cb5ba4cf309c25847880353f8170122`
**Non-goals:** any screen (row 2 of the spec's order); a thread's plans card (row 3); changing an approved item, which `set_route` already does; a new setting.

**Assumptions, verified at the base:**

- `factorySetRouteRefusal` (`web/bridge/factory_routing.go`) refuses a draft: "edit the draft's routes instead". Only the MCP tool `factory_update_draft` edits one, by replacing all of it.
- An approval reads `item.Draft.Config` as it stands (`factoryAPI.Command`, `cmd.Kind == "approve"`). Defaults are filled when a draft is made, not when it is approved, so a field cleared on a draft stays cleared.
- `factoryValidateRoutes` refuses an implementer pool beside an implementer route, and a reviewer pool beside an external agent. With a reviewer pool, `ReviewerRouting` is still needed: the reviewer's session starts on it.
- `factoryMergeDefaults` fills the reviewer pool only when the request states no reviewer route and no follow-up route.
- `(*FactoryStore).update` refuses a stale `expectedVersion`, and `Command` answers a repeated `requestId` before it reads anything.
- `factoryThreadCommandAdmits` refuses a thread every command it does not list, so a new kind needs no line there.
- `set_review` (`web/bridge/factory_review_choice.go`) is the pattern for a command only a person may send.

Commit each task with the subject `issue-drafts-1: task N — <title>` and the trailer `Plan-step: N`.

## Contracts

```go
// web/bridge/contract/factory_crew.go (new)

// FactoryCrewPick is who one role of a draft is given to. Exactly one of its
// fields is set.
type FactoryCrewPick struct {
	// Default gives the role back to the project's own defaults.
	Default bool `json:"default,omitempty"`
	// Pool names a host provider pool.
	Pool string `json:"pool,omitempty"`
	// Route is a model route or an external agent's route.
	Route json.RawMessage `json:"route,omitempty"`
}

// FactoryCrewCommand is the payload of a person's `set_crew` command. A role
// left nil stays as it is. Naming a reviewer without a follow-up reviewer gives
// them every review.
type FactoryCrewCommand struct {
	Implementer      *FactoryCrewPick `json:"implementer,omitempty"`
	Reviewer         *FactoryCrewPick `json:"reviewer,omitempty"`
	FollowUpReviewer *FactoryCrewPick `json:"followUpReviewer,omitempty"`
}

// FactoryCrewChoice records which roles of a draft a person chose, so a later
// rewrite of the draft keeps them.
type FactoryCrewChoice struct {
	Implementer bool      `json:"implementer,omitempty"`
	Reviewer    bool      `json:"reviewer,omitempty"`
	By          *Actor    `json:"by,omitempty"`
	At          time.Time `json:"at"`
}

// web/bridge/contract/factory.go

// FactoryItem gains, as its last field:
	// CrewChoice is which roles of the draft a person chose. (FactoryItem)
	CrewChoice *FactoryCrewChoice `json:"crewChoice,omitempty"`

// FactoryCommand gains:
	// Crew is the structured payload of the `set_crew` command: who builds and
	// who reviews a draft. Every other kind leaves it nil.
	Crew *FactoryCrewCommand `json:"crew,omitempty"`
	// CrewFreeze is the configuration a set_crew resolved outside the journal's
	// lock. It is server-owned and never read from a request.
	CrewFreeze *FactoryConfig `json:"-"`

// web/bridge/contract/factory_overview.go

// The kinds of FactoryOverviewRole.Kind.
const (
	FactoryOverviewRolePool  = "pool"
	FactoryOverviewRoleModel = "model"
	FactoryOverviewRoleAgent = "agent"
	FactoryOverviewRoleNone  = "none"
)

// FactoryItemOverview gains, as its last field:
	// Crew is who builds and who reviews. It is absent once the item is over.
	Crew *FactoryOverviewCrew `json:"crew,omitempty"`

// FactoryOverviewCrew is who builds and who reviews an item.
type FactoryOverviewCrew struct {
	Implementer FactoryOverviewRole `json:"implementer"`
	Reviewer    FactoryOverviewRole `json:"reviewer"`
	// FollowUpReviewer is absent when the reviewer does every review.
	FollowUpReviewer *FactoryOverviewRole `json:"followUpReviewer,omitempty"`
	// CanChange is true while the item is a draft. It has no omitempty, so
	// false reaches the Studio instead of being read as absent.
	CanChange bool `json:"canChange"`
	// Problem is why the crew cannot run as it is set, in one sentence, and
	// ProblemField the configuration field at fault. Only a draft has them.
	Problem      string `json:"problem,omitempty"`
	ProblemField string `json:"problemField,omitempty"`
}

// FactoryOverviewRole is who one role is given to.
type FactoryOverviewRole struct {
	// Kind is pool, model, agent or none.
	Kind string `json:"kind"`
	// Name is the pool's name, the model's "<provider>/<model>" or the agent's.
	Name string `json:"name,omitempty"`
	// Thinking is a model's effort, or empty for its own default.
	Thinking string `json:"thinking,omitempty"`
	// Options are an agent's own options, by option id.
	Options map[string]string `json:"options,omitempty"`
	// Routes are a pool's models in their order. Empty when the pool is gone.
	Routes []string `json:"routes,omitempty"`
	// ProjectDefault says the project's defaults would choose the same.
	ProjectDefault bool `json:"projectDefault,omitempty"`
	// ChosenByPerson says a person chose it for this draft.
	ChosenByPerson bool `json:"chosenByPerson,omitempty"`
}

// web/bridge/factory_crew.go (new)

// factoryCrewValid refuses a crew command that names no role, or a pick that
// does not set exactly one of its fields.
func factoryCrewValid(c *FactoryCrewCommand) error

// factoryCrewCopy answers to with the crew fields of the roles asked for taken
// from from: the implementer's pool and route, and the reviewer's pool, route
// and follow-up route. It changes nothing else.
func factoryCrewCopy(to, from FactoryConfig, implementer, reviewer bool) FactoryConfig

// factoryCrewApply answers conf with the picks applied. defaults is what the
// project would choose, from factoryCrewDefaults.
func factoryCrewApply(conf, defaults FactoryConfig, c FactoryCrewCommand) FactoryConfig

// factoryCrewDefaults answers the crew fields the project's defaults give a
// draft of this repository and project that names nobody.
func (a *factoryAPI) factoryCrewDefaults(repoID, root string) (FactoryConfig, error)

// factoryResolveCrew answers the configuration a set_crew leaves the draft with,
// checked by the rules an approval applies to its routes. It refuses an item
// that is not a draft before it reads any model configuration.
func (a *factoryAPI) factoryResolveCrew(ctx context.Context, item FactoryItem, c *FactoryCrewCommand, by *Actor) (*FactoryConfig, error)

// factoryApplySetCrew writes a person's choice onto a draft.
func factoryApplySetCrew(i *FactoryItem, c FactoryCommand, p *factoryPrincipal, now time.Time) error

// factoryCrewLabel names one role's choice for the journal: "the pool <name>",
// or factoryRouteLabel's words for a route.
func factoryCrewLabel(pool string, route json.RawMessage) string

// factoryOverviewCrew builds the overview's Crew part from the configuration in
// force. defaults is nil when the project's defaults could not be read, which
// leaves ProjectDefault false. pools are the host's.
func factoryOverviewCrew(item FactoryItem, conf FactoryConfig, defaults *FactoryConfig, pools []FactoryProviderPool) *contract.FactoryOverviewCrew
```

`FactoryCrewPick`, `FactoryCrewCommand` and `FactoryCrewChoice` get aliases in `web/bridge/factory_types.go`, beside `FactoryReviewCommand`.

## Task 1: The contract

**Goal:** the wire types exist and the app's module knows them.
**Files:** `web/bridge/contract/factory_crew.go`, `web/bridge/contract/factory.go`, `web/bridge/contract/factory_overview.go`, `web/bridge/contract/factory_tags_test.go`, `web/bridge/factory_types.go`, `app/lib/src/client/contract.g.dart`, `app/lib/src/model/item_overview_store.dart`.

**Steps:**

1. Add the types and fields from Contracts.
2. In `factoryJSONTags`, add an entry for each new field of `FactoryItem` and `FactoryCommand` (`CrewFreeze` is `-`), and one for each of the three new crew types.
3. In the comment above the item summary's type in `factory.go`, which lists what a summary leaves out, add that `CrewChoice` is left out: only the item's page reads it.
4. Add the three aliases.
5. Regenerate the Dart module: `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
6. In `item_overview_store.dart`, add `FactoryOverviewCrew` and `FactoryOverviewRole` to the exported names. No other app file changes.

**Tests:** `TestFactoryContractJSONTagsArePinned` and `TestDartContractIsCurrent` pass.

**Verify:** `go test ./web/bridge/contract/... && cd app && flutter analyze`

## Task 2: The `set_crew` command

**Goal:** a person changes a draft's crew, and only a person.
**Files:** `web/bridge/factory_crew.go`, `web/bridge/factory_crew_test.go`, `web/bridge/factory_http.go`, `web/bridge/factory_controller.go`, `web/bridge/factory_surfaces.go`, `web/bridge/audit_fragments.go`.

**Steps:**

1. `factoryCrewApply` follows these rules, in this order:
   - Implementer. A pool sets `ImplementerPool` and clears `ImplementerRouting`. A route does the opposite. Default takes both from `defaults`.
   - Reviewer pool. It sets `ReviewerPool` and clears `FollowUpReviewerRouting`. `ReviewerRouting` stays when it names a model. When it is empty or names an external agent (`factoryAgentRouteOf`), it becomes `defaults.ReviewerRouting`, or, when that also names an agent, stays empty for validation to refuse.
   - Reviewer route. It sets `ReviewerRouting` and clears `ReviewerPool` and `FollowUpReviewerRouting`.
   - Reviewer default. It takes the pool, the route and the follow-up route from `defaults`.
   - Follow-up reviewer, applied after the reviewer. A route sets `FollowUpReviewerRouting`. Default clears it, so the reviewer does every review.
2. `factoryCrewValid` also refuses a follow-up reviewer that names a pool, with `factoryInputRefusal("crew.followUpReviewer", "a provider list reviews every round; choose it as the reviewer")`. It passes a pick's route through `factoryUnsetRoute` first, so JSON `null` counts as not set.
3. `factoryCrewDefaults` calls `factoryResolveDefaults` with a `FactoryCreate` whose configuration states only `RepoID` and `ProjectRoot`, and answers its configuration. Stating nothing else keeps a native draft from meeting a default workspace, which that function refuses.
4. `factoryResolveCrew` checks the state, then `factoryCrewValid`, then reads the defaults only when a pick needs them (a Default, or a reviewer pool). It applies the picks to a `factoryCloneConfig` of the draft's configuration, then runs `factoryValidateRoutes` and `factoryCheckRoutePeople(ctx, candidate, by)`. Its refusal for another state is `fmt.Errorf("%w: the item is %s, and only a draft's crew is set this way; change its route instead", ErrFactoryConflict, i.State)`.
5. In `factoryAPI.Command`, beside the `cmd.Kind == "set_route"` block, resolve a `set_crew` with `requestActor(ctx)` and set `cmd.CrewFreeze`. It belongs after the `priorRequest` return, so a repeated request never resolves again.
6. `factoryApplySetCrew` refuses, in this order: a principal for which `authorized()` is true ("only a person may choose who builds and reviews a draft"), a state other than `draft`, and a nil `Crew` or `CrewFreeze`. All three are `ErrFactoryConflict`. It then copies the named roles from `CrewFreeze` with `factoryCrewCopy`; a follow-up pick counts as the reviewer role. When nothing differs it returns nil and writes nothing.
7. It sets `CrewChoice` for the roles named: true for a pool or a route, false when the role was given back to the default. Roles not named keep their value. When both are false, `CrewChoice` becomes nil.
8. It adds one `crew_changed` history entry through `p.event`, such as `builder the pool by-priority -> claude (haiku); reviewer unchanged`. Name the follow-up reviewer only when it changed.
9. In `factoryApplyCommandFrom`, add the case `"set_crew"` beside `"set_review"`.
10. In `factory_surfaces.go`, add `"set_crew"` as `StudioOnly`: "who builds and reviews a draft is the person's choice; an agent proposes one in the draft it writes". In `audit_fragments.go`, add `"set_crew": "changed who works on"`.

**Tests**, in `factory_crew_test.go`. Use `newFactoryDefaultsFixture` and `agentPoolFixture` for those that resolve, and `factoryApplyCommandFrom` for those that only apply.

- `TestCrewPoolAndRouteReplaceEachOther`: a pool clears the builder's route, and a route clears the pool.
- `TestCrewReviewerTakesEveryReview`: a reviewer route clears the pool and the follow-up route; naming a follow-up reviewer in the same command keeps it.
- `TestCrewReviewerPoolReplacesAnAgent`: moving from an agent to a pool leaves a model route from the project's defaults, and validates.
- `TestCrewDefaultGivesTheRoleBack`: a draft with its own builder takes the project's pool, and its reviewer does not move.
- `TestCrewRefusesAPickThatNamesTwo`, with a table: no role, an empty pick, a pool beside a route, a follow-up pool.
- `TestCrewRefusesAnAgentsPrincipal`: an MCP client and a thread are refused.
- `TestCrewRefusesAnItemThatStarted`: a queued item is refused and unchanged.
- `TestCrewLeavesThePlanAlone`: the plan, the specification, the edges, the priority and every other configuration field are the same afterwards.
- `TestCrewRepeatedRequestChangesNothing`: the same `requestId` answers the same version, also after the project's defaults changed.
- `TestCrewRefusesAModelTheHostDoesNotServe`: the refusal names `config.reviewerRouting`, and the draft is unchanged.

**Verify:** `go test ./web/bridge/ -run 'TestCrew|TestEveryCommandKindHas|TestFactorySetRoute|TestSetReview'`

## Task 3: A rewrite keeps the person's choice

**Goal:** an agent that replaces a draft does not undo the crew a person chose.
**Files:** `web/bridge/factory_store.go`, `web/bridge/factory_crew_test.go`.

**Steps:**

1. In the mutation that ends with the `draft replaced` event, the line `i.Draft.Config = draft.Config` becomes a `factoryCrewCopy` from the old draft's configuration for the roles `i.CrewChoice` marks. Read the old configuration before that line. With no `CrewChoice` the line does what it did.
2. Change nothing in `RefreshDraftSources`, which does not write the configuration.

**Tests**, using the store's own replace method as the existing `draft replaced` tests do:

- `TestCrewSurvivesARewrite`: a person chose the reviewer. A replacement that names another reviewer and another builder changes the builder only.
- `TestCrewRewriteWithoutAChoice`: a replacement changes both, as today.

**Verify:** `go test ./web/bridge/ -run 'TestCrew|Replace|UpdateDraft'`

## Task 4: The overview says who works on it

**Goal:** `GET /api/factory/items/{id}/overview` carries `crew`.
**Files:** `web/bridge/factory_crew.go`, `web/bridge/factory_overview.go`, `web/bridge/factory_crew_test.go`.

**Steps:**

1. `factoryOverviewCrew` answers nil for the states `closed`, `merged` and `discarded`. For each role, a pool wins over a route, as it does when a turn starts. A route is an agent (`factoryAgentRouteOf`) or a model (`factoryRouteRead`: its model and thinking). A route that names neither is `none`. A pool's `Routes` are its models from `factoryPoolByName`.
2. The follow-up reviewer is present only when its route is set, no reviewer pool is, and it differs from the reviewer's route.
3. `ProjectDefault` compares the role's pool and route with `defaults`. Compare routes after decoding, so key order does not matter. For the reviewer, the follow-up route has to match too.
4. `CanChange` is true for `draft` alone.
5. Leave `factoryOverview`'s signature as it is. In `factoryItemOverviewRoute`, for a `*factoryAPI`, set `Crew` on its answer before writing it. Take the configuration from `factoryItemPlan(item)`, the defaults from `factoryCrewDefaults` (an error gives nil) and the pools from `store.HostSettings()` (an error gives none).
6. For a draft, run `factoryValidateRoutes` on the configuration with a 3 second timeout. When it answers a refusal (`factoryRefusalOf`), its `Reason` and `Field` become `Problem` and `ProblemField`. Any other error, a timeout included, leaves both empty: a model list that cannot be read is not a fault of the draft. Never run it for another state.

**Tests:**

- `TestOverviewCrewNamesEachKind`: a pool with its models in order, a model with its effort, an agent with its options, and none.
- `TestOverviewCrewMarksTheProjectsOwn`: a draft that inherited says so, and one a person changed says `chosenByPerson` instead.
- `TestOverviewCrewFollowUpOnlyWhenItDiffers`.
- `TestOverviewCrewSaysWhatCannotRun`: a draft whose pool no longer exists carries the reason and `config.implementerPool`.
- `TestOverviewCrewUnreadableModelsIsNoProblem`: a failed model configuration read leaves `problem` empty, and the route answers 200.
- `TestOverviewCrewAfterApproval`: a running item has a crew with `canChange` false, and makes no model configuration read.

**Verify:** `go test ./web/bridge/ -run 'TestOverview|TestCrew'`

## Final verification

```bash
gofmt -l web/bridge
go vet ./...
go test ./web/...
cd app && flutter analyze
```

**Integration note:** nothing on a screen changes yet. An item stored before this has no `crewChoice` and reads back byte for byte. The review page sends `{"kind": "set_crew", "crew": {…}}` with the item's version and reads `crew` from the overview.
