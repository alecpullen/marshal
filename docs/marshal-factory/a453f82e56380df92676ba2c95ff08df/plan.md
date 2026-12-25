# Limits on accounts and providers: implementation plan

**Goal.** Three limits a person can turn on: only an account's owner sends messages on it, a provider takes only some people's
approved work, and a project's Claude work uses the approver's account.

**Spec.** `docs/team-accounts/feature-spec.md` (T7 to T10).

**Base commit.** `c43e0f7d7` on `main`.

**Non-goals.** Screens: they come later and use the routes this adds. A session started in a terminal: the daemon knows only its
agent's title, so the owner limit does not cover it. Changing what an approved item already froze. Approving, stopping,
answering a question and reading, which stay open to everyone.

**Assumptions.**

- With all three off, which is the default, every request, record and stored byte is as it is now.
- `requestActor(ctx)` in `web/bridge/webidentity.go` answers who a request came from. A person's `Name` is their login. The
  daemon's own socket is `ActorOwner`, the person at the machine, whom no limit stops.
- `f.ws.Agent(id).ExternalAgent` names a fleet agent's account, such as `claude@sam`, and `threadRecord.Runner` a thread's.
  `(*Fleet).agentIDOf` turns a session id into its agent's id.
- `(*factoryAPI).Command` in `web/bridge/factory_http.go` prepares a Studio approval, and a thread's card goes through it with the
  person's context. `CommandAuthorized` beside it prepares an MCP client's.
- `CommandAuthorized` never calls `factoryFreezeProviderPools`, so an approval through it that selects a pool freezes no routes.
  Task 3 fixes this, because the provider limit is applied there.
- `factoryApprovalHashFor` does not cover the configuration, so changing a route's account leaves `PlanHash` alone.

## Contracts

```go
// internal/app/config/types.go — ExternalAgentAccount and ExternalAgentConfig each gain:

	// OwnerOnly lets only Person send messages on this sign-in. The daemon
	// enforces it for the Studio and its MCP clients. It is not a lock.
	OwnerOnly bool `toml:"owner_only,omitempty" json:"ownerOnly,omitempty"`

// web/bridge/contract/externalagents.go — ExternalAgent gains:

	// OwnerOnly says only Person may send messages on this sign-in.
	OwnerOnly bool `json:"ownerOnly,omitempty"`

// ExternalAgentAccountUpdate gains:

	OwnerOnly *bool `json:"ownerOnly,omitempty"`

// ExternalAgentOwnerUpdate is PUT /api/external-agents/{name}/owner's body: whose
// the agent's own sign-in is. An omitted field is left as it was.
type ExternalAgentOwnerUpdate struct {
	Person    *string `json:"person,omitempty"`
	OwnerOnly *bool   `json:"ownerOnly,omitempty"`
}

// web/bridge/contract/factory.go — FactoryProviderBudget gains:

	// People are the logins whose approved work this provider takes. Empty is
	// everyone's.
	People []string `json:"people,omitempty"`

// FactoryCommand gains, beside ReviewerPoolFreeze:

	// ConfigFreeze is the configuration an approval stores when the project uses
	// the approver's account, and nil when the draft's stands. It is server-owned
	// and never read from a request.
	ConfigFreeze *FactoryConfig `json:"-"`

// web/bridge/contract/projectsettings.go — ProjectSettings gains:

	// AgentAccount is whose external agent account approved work uses: "" is the
	// one the work item names, and AgentAccountApprover the approver's own.
	AgentAccount string `json:"agentAccount,omitempty"`

// AgentAccountApprover makes a work item run on its approver's account.
const AgentAccountApprover = "approver"

// web/bridge/account_owner.go (new)

// ErrAccountOwner is a message refused because only its account's owner may send
// one there.
type ErrAccountOwner struct{ Title, Person string }

// Error is "Only <person> can send messages on <title>."
func (e ErrAccountOwner) Error() string

// samePerson reports whether by is the person whose login is login, without case.
// It is false for an empty login and for any caller that is not a person.
func samePerson(by *Actor, login string) bool

// checkAccountOwner refuses a message from by on the external agent called name.
// It answers nil for Marshal's own agent, for an account with no limit and for
// ActorOwner, and reads nothing for the first and last. A list it cannot read is
// that error.
func (f *Fleet) checkAccountOwner(ctx context.Context, name string, by *Actor) error

// checkSessionOwner is checkAccountOwner for the agent behind a session or agent
// id: the fleet agent's record, else the thread that holds the session. An id
// with neither answers nil.
func (s *Server) checkSessionOwner(ctx context.Context, id string, by *Actor) error

// web/bridge/factory_people.go (new)

// factoryProviderOpenTo reports whether a provider with budget takes work by
// approved: it names nobody, by is ActorOwner, or by is a person it names.
func factoryProviderOpenTo(budget FactoryProviderBudget, by *Actor) bool

// factoryCheckRoutePeople refuses a configuration whose pinned model routes name a
// provider that does not take by's work. A route that names an agent, or a pool,
// is not its concern.
func (a *factoryAPI) factoryCheckRoutePeople(c FactoryConfig, by *Actor) error

// factoryApproverConfig answers c with each external agent route moved to the
// approver's account of that agent, and whether anything moved. It answers c
// itself when the project does not ask for it or by is ActorOwner.
func (a *factoryAPI) factoryApproverConfig(ctx context.Context, c FactoryConfig, by *Actor) (FactoryConfig, bool, error)

// web/bridge/factory_routing.go — changed: routes by may not use are left out.
func (a *factoryAPI) factoryFreezeProviderPools(ctx context.Context, c FactoryConfig, by *Actor) (implementer, reviewer []FactoryProviderPoolRoute, err error)
```

New routes and methods:

- `PUT /api/external-agents/{name}/owner`, over `config/set_external_agent_account` with an empty `account`.
- `config/set_external_agent_account` also takes `ownerOnly`, and an empty `account` for the agent's own sign-in.

## Task 1 — An account can be its owner's alone

**Goal.** The setting is stored and served, for an account and for the agent's own sign-in.

**Files.** `internal/app/config/types.go`, `internal/app/config/external_agent_accounts_test.go`,
`internal/acp/external_agents.go`, `internal/acp/external_agent_accounts_test.go`, `web/bridge/contract/externalagents.go`,
`web/bridge/externalagents.go`, `web/bridge/audit_fragments.go`, `web/bridge/external_agent_accounts_test.go`,
`cmd/marshal/agents.go`, `cmd/marshal/agents_test.go`, `app/lib/src/client/contract.g.dart` (generated).

**Steps.**

1. Add `OwnerOnly` to both config types. It loads and saves as `Person` does.
2. `SetExternalAgentAccount` takes `ownerOnly *bool`. With an empty `account` it changes `Person` and `OwnerOnly` of the entry
   itself, and refuses `label` and `remove` with `the agent's own sign-in has no label and cannot be removed`. Skip the check of
   the account's name, the folder and the `@` resolution in that case.
3. A write that would leave `OwnerOnly` on with no `Person` is refused: `say whose account this is before limiting it to them`.
4. `ExternalAgents` reports `ownerOnly` beside `person` for both kinds of entry.
5. Add the contract fields and body. `setExternalAgentAccount` forwards `ownerOnly` only when sent. Serve
   `PUT /api/external-agents/{name}/owner` beside the account routes, with the audit event `AuditExternalAgentAccountSet`, the
   agent's name as its detail, and an audit fragment "changed whose sign-in an external agent uses".
6. Either route refuses `ownerOnly: true` with 409 when `s.webIdentity.Trusted()` is false:
   `Marshal cannot tell who is asking here, so nobody could send messages: <reason>`.
7. `marshal agents account add` takes `--owner-only` and `--owner-only=false`. Add it to `agentsUsage`.
8. Regenerate the Dart contract: `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.

**Tests.** `TestOwnerOnlySurvivesASave`; `TestOwnerOnlyNeedsAPerson` (an account and the own sign-in, and removing the person while
it is on); `TestOwnSignInTakesAnOwner`; `TestOwnSignInRefusesALabel`; `TestOwnerRouteForwardsOnlyTheFieldsSent`;
`TestOwnerOnlyNeedsATrustedIdentity`; `TestAccountAddOwnerOnly`.

**Verify.** `go test ./internal/app/config ./internal/acp ./web/bridge ./web/bridge/contract/... ./cmd/marshal -run 'Owner|Account|Contract|Audit' -count=1`

**Commit.** `external agents: an account can be its owner's alone`, ending with the line `Plan-step: 1`.

## Task 2 — Only the owner sends

**Goal.** T8.

**Files.** `web/bridge/account_owner.go` (new), `web/bridge/account_owner_test.go` (new), `web/bridge/http.go`,
`web/bridge/threads.go`, `web/bridge/mcptools.go`.

**Steps.**

1. Add the functions from Contracts. `checkAccountOwner` reads the list through `config/external_agents`, as
   `checkExternalAgent` does. An entry that is gone has no limit: starting it is refused elsewhere.
2. `writeErr` in `http.go` and `writeThreadError` in `threads.go` answer `ErrAccountOwner` with 403, its sentence as `error` and
   `account_owner` as `code`.
3. Call `checkSessionOwner(r.Context(), r.PathValue("id"), requestActor(r.Context()))` in `prompt`, `steer`, `steerSubagent`,
   `sessionCommandRun` and `addReviewComment`, before anything is stored, admitted or sent. In `prompt` it goes before the request
   is looked up by its `requestId`, so a refused message leaves no receipt.
4. `threadMessage` calls `checkAccountOwner` with the record's `Runner` after the closed check and before `PutPending`.
5. `mcpSend` checks after it has found the runtime, as `Actor{Kind: ActorClient, Name: c.ID}`, and answers the refusal as an
   `rpcInvalidParams` error.
6. Leave alone what Marshal sends itself: the factory's own turns, a thread's delivery of a stored message, and recipes.

**Tests.** `TestOnlyTheOwnerPromptsTheirAccount` (owner 200, another person 403 with the sentence, `ActorOwner` 200, unidentified
403); `TestOwnerIsMatchedWithoutCase`; `TestEverySendRouteAsksTheOwner` (a table over the six HTTP routes);
`TestRefusedThreadMessageIsNotStored`; `TestRefusedPromptLeavesNoReceipt`; `TestStopAndAnswersStayOpen`;
`TestMCPSendAsksTheOwner`; `TestMarshalsOwnAgentReadsNoAccounts` (no `config/external_agents` call);
`TestFactoryTurnsIgnoreTheOwnerLimit`.

**Verify.** `go test ./web/bridge -run 'Owner|SendRoute|RefusedThread|RefusedPrompt|StayOpen' -count=1`

**Commit.** `external agents: only an account's owner sends on it, when asked`, ending with the line `Plan-step: 2`.

## Task 3 — A provider for some people

**Goal.** T9.

**Files.** `web/bridge/contract/factory.go`, `web/bridge/contract/factory_tags_test.go`, `web/bridge/factory_people.go` (new),
`web/bridge/factory_people_test.go` (new), `web/bridge/factory_provider_pools.go`, `web/bridge/factory_routing.go`,
`web/bridge/factory_http.go`, `web/bridge/factory_routes.go`, `web/bridge/factory_provider_pool_test.go`,
`app/lib/src/client/contract.g.dart` (generated).

**Steps.**

1. Add `People`, its row in `factory_tags_test.go`, and regenerate the Dart contract.
2. `factoryValidateProviderBudgets` refuses a blank login, one with surrounding whitespace, and one listed twice without case.
3. `factoryFreezeProviderPools` leaves out each route whose provider is not open to `by`. When that empties a pool, it refuses:
   `config.implementerPool` or `config.reviewerPool`, `every provider in "<pool>" is for other people`.
4. `factoryCheckRoutePeople` refuses with the route's own field and `<provider> is for other people`.
5. In `Command`, pass `requestActor(ctx)` to both `factoryFreezeProviderPools` calls, and call `factoryCheckRoutePeople` for an
   approval, a replacement, a route-only retry and `set_route`, each after its route rules. For the last two, check only the
   routes the command names. `factory_routes.go` does the same for the bulk change after `factoryValidateRouteSelection`.
6. In `CommandAuthorized`, inside the block that freezes the profile, freeze the pools and check the routes the same way with
   `p.journalledActor()`. An approval or replacement through it now stores its pool's routes.
7. Update the two direct calls in `factory_provider_pool_test.go` with a nil actor.

**Tests.** `TestAnApprovalSkipsAProviderForOthers`; `TestItsOwnPeopleKeepTheProvider`; `TestTheOwnerSocketKeepsEveryProvider`;
`TestAPoolForOthersOnlyIsRefused`; `TestAPinnedRouteForOthersIsRefused` (approve, `set_route` and the bulk change);
`TestARouteChangeChecksOnlyWhatItNames`; `TestNoPeopleMeansEveryone` (the approval's stored bytes are unchanged);
`TestPeopleAreValidated`; `TestAnMCPApprovalFreezesItsPools`; `TestALaterLimitLeavesApprovedWorkAlone`.

**Verify.** `go test ./web/bridge ./web/bridge/contract/... -run 'Provider|People|Pool|Route|Contract|Tags' -count=1`

**Commit.** `factory: a provider can take only some people's work`, ending with the line `Plan-step: 3`.

## Task 4 — The approver's account

**Goal.** T10.

**Files.** `web/bridge/contract/projectsettings.go`, `web/bridge/contract/factory.go`,
`web/bridge/contract/factory_tags_test.go`, `web/bridge/projects.go`, `web/bridge/factory_people.go`,
`web/bridge/factory_people_test.go`, `web/bridge/factory_http.go`, `web/bridge/factory_controller.go`,
`docs/external-agents/README.md`, `app/lib/src/client/contract.g.dart` (generated).

**Steps.**

1. Add the setting, its constant and `ConfigFreeze` with its `"-"` row in `factory_tags_test.go`, and regenerate the Dart
   contract. `validateProjectSettings` refuses any value but `""` and `approver`: `agentAccount must be approver or empty`.
2. `factoryApproverConfig` works on a copy from `factoryCloneConfig`, over `ImplementerRouting`, `ReviewerRouting` and
   `FollowUpReviewerRouting`. For each that names an agent, take the part before `@`, and choose by this order:
   1. the account the route names, when it belongs to `by`;
   2. the agent's own sign-in, when it belongs to `by`;
   3. the first account of that agent, by name, that belongs to `by`.
   Only the route's `agent` changes; its `options` and any other field stay.
3. When none belongs to `by`, refuse with that route's field:
   `this project uses the approver's own <title>, and <login> has none here`. When `by` is not a person, refuse with
   `this project uses the approver's own <title>, and Marshal cannot tell who is approving`.
4. In `Command`, an approval calls it before `preflight`. Everything after uses the answer in place of `item.Draft.Config`, so an
   account that is signed out or not allowed is refused now. Set `cmd.ConfigFreeze` when something moved. A replacement does the
   same through `cmd.Replacement.Config`. `CommandAuthorized` does both with `p.journalledActor()`.
5. In the `approve` case of the controller, the approval's `Config` is a clone of `c.ConfigFreeze` when it is set, and the event's
   message is then `draft approved and queued, on the approver's own account`. The draft is not changed.
6. `set_route` and a route-only retry keep the account they name: the person chose it by hand.
7. Describe the three limits in the README's "Accounts" section, in at most 25 lines. Say that they keep
   people apart in normal use and are not a lock.

**Tests.** `TestApprovedWorkUsesTheApproversAccount` (all three routes, options kept); `TestTheApproversNamedAccountIsKept`;
`TestAnApproverWithNoAccountIsRefused`; `TestAnUnknownApproverIsRefused`; `TestTheApproversSignedOutAccountIsRefused`;
`TestTheOwnerSocketKeepsTheNamedAccount`; `TestAModelRouteIsNotMoved`; `TestTheDraftKeepsItsAccount`;
`TestAHandChosenRouteKeepsItsAccount`; `TestAgentAccountIsValidated`; `TestWithoutTheSettingNothingMoves`.

**Verify.** `go test ./web/bridge ./web/bridge/contract/... -run 'Approver|Account|ProjectSettings|Contract|Tags' -count=1`

**Commit.** `factory: a project can use the approver's account`, ending with the line `Plan-step: 4`.

## Final verification

```bash
gofmt -l cmd internal web
CGO_ENABLED=1 go vet ./...
CGO_ENABLED=1 go test ./cmd/... ./internal/acp/... ./internal/app/config/... ./web/... -count=1
cd app && dart analyze
```

`gofmt` prints nothing and the rest pass.

**Integration note.** Everything is off until someone turns it on, and no stored record changes until then. The new wire fields
are optional, so an older Studio keeps working. One that saves project settings sends the document it read back, so
`agentAccount` survives only with a Studio built from this contract; the two ship together. The settings screens follow in a
separate change.
