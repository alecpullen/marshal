# Antigravity 2: factory work, usage, and the Studio's words

**Goal:** Antigravity can build and review, its limits are shown and respected, and only its owner uses it.
**Spec:** `docs/antigravity/feature-spec.md` (G3, G4, G5, G7)
**Factory key:** `antigravity-2`
**Needs:** `antigravity-1`
**Base commit:** `2d04e33421684b8edfade051af81250da264e698`
**Non-goals:** threads (plan 3); a new usage screen; changing any project's or host's models.

**Assumptions, verified at the base:**

- `ReadUsage` (`internal/extagent/usage.go`) reads usage for `Known.Usage == "claude"`, and `startUsageProgram` and `endUsageProgram` run a program with a bound. Windows are named `5 hours` and `week`, and `week, Opus` for one kind of model.
- `limitOf` (`limit.go`) reads a used-up limit from Claude's own error codes, and answers a `LimitError` with an `acpwire.AgentLimit`.
- A pool route `agent:<name>/<model>` puts its thinking level in the option `effort` (`web/bridge/factory_pool_agent.go`). Antigravity's option is `thought_level`.
- `_agentModels` (`app/lib/src/model/order_model.dart`) reads the option with the id `effort`, and the pickers in `model_choices.dart` name `effort` too. `AgentOption.category` is `thought_level` for both agents.
- `checkAccountOwner` (`web/bridge/account_owner.go`) refuses a message on a sign-in limited to its owner. `refuseUntrustedOwner` (`externalagents.go`) refuses that limit where the daemon cannot tell who is asking.

No test starts a real `agy`. Commit each task with the subject `antigravity-2: task N — <title>` and the trailer `Plan-step: N`.

## Contracts

```go
// internal/extagent/catalog.go: Known gains
//   // Personal says the maker's terms forbid sharing one sign-in between
//   // people, so a new entry is limited to its owner.
//   Personal bool

// internal/extagent/usage_antigravity.go (new)

// antigravityUsage reads the answer of `agy usage --output-format json`.
func antigravityUsage(payload []byte, now time.Time) (*schema.UsageReading, error)
```

```go
// web/bridge/contract/externalagents.go: DetectedAgent and ExternalAgent gain
//   // Personal says only its owner should use it, by its maker's terms.
//   Personal bool `json:"personal,omitempty"`
```

The part of the usage answer that is read:

```json
{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[
 {"name":"Gemini Models","buckets":[
  {"id":"gemini-weekly","window":"weekly","remaining_fraction":0.977,"reset_time":"2027-01-04T22:08:43Z"},
  {"id":"gemini-5h","window":"5h","remaining_fraction":0.936,"reset_time":"2026-12-29T03:08:43Z"}]},
 {"name":"Claude and GPT models","buckets":[
  {"id":"3p-weekly","window":"weekly","remaining_fraction":1},
  {"id":"3p-5h","window":"5h","remaining_fraction":1}]}]}}}
```

## Task 1: Its usage

**Goal:** its limits are read for free, for its own sign-in.
**Files:** `internal/extagent/catalog.go`, `internal/extagent/usage.go`, `internal/extagent/usage_antigravity.go`, new `internal/extagent/usage_antigravity_test.go`

**Steps:**

1. Set `Usage: "antigravity"`. Run `agy usage --output-format json` with `HOME` set to the entry's `Dir`, after `PrepareFolder`, with the same bounds as Claude's.
2. The windows, in this order and with these labels: `5 hours` and `week` from ids starting `gemini-`, then `5 hours, Claude and GPT` and `week, Claude and GPT` from ids starting `3p-`. Used is one less the remaining fraction, held between 0 and 1. `Limited` is true at a remaining fraction of 0. A missing fraction leaves the window out. An unknown group or window is left out and logged.
3. No window at all is `ErrUsage`.

**Tests:** the body above; a used-up window; a missing fraction; an unknown group; a body that is not JSON; `HOME` and the arguments of the program started.

**Verify:** `go test ./internal/extagent -run Usage`

## Task 2: A limit that is used up

**Goal:** the item waits for the reset, and only the models that share the limit wait.
**Files:** `internal/extagent/engine.go`, `internal/extagent/limit.go`, `internal/extagent/limit_test.go`, `web/bridge/factory_provider_limits.go`, `web/bridge/factory_provider_usage.go`, their tests

**Steps:**

1. What a turn answers at the limit was not seen, so do not guess from its words. When a turn of this agent fails with a coded error that is not a sign-in, read its usage once, bounded to ten seconds. When a window of the model's own group is used up, the failure is a `LimitError`: `Exhausted`, the latest reset among those used-up windows, and `Model` set to the session's model. Otherwise the failure stays as it was.
2. A model whose id starts with `claude-` or `gpt-` belongs to the `Claude and GPT` group. Any other belongs to Gemini.
3. In the bridge, a `Claude and GPT` window counts only for those models, and the two plain windows only for the others, wherever a reading holds or orders work: the limit check, the daily share and the pool's order. Claude Agent's readings are judged as before.
4. A pause of one of its models pauses every model of the same group, and none of the other.

**Tests:** `TestAFailedTurnAtTheLimitIsALimit`, `TestAFailedTurnWithRoomLeftStaysAFailure`, `TestUsageThatCannotBeReadLeavesTheFailure`, `TestClaudeInsideAntigravityDoesNotHoldGemini`, and the opposite.

**Verify:** `go test ./internal/extagent -run Limit`, `go test ./web/bridge -run 'ProviderLimit|ProviderUsage|Pool|Share'`

## Task 3: One name for the thinking level

**Goal:** a route's thinking level reaches the agent, whatever its option is called.
**Files:** `internal/extagent/engine.go`, `internal/extagent/options_apply_test.go`, `app/lib/src/model/order_model.dart`, `app/lib/src/model/model_choices.dart`, `app/test/model/order_model_test.dart`, `app/test/model/model_choices_test.dart`

**Steps:**

1. In the engine, a choice for `effort` when the agent offers no such option goes to its one option whose category is `thought_level`. Do this where choices are loaded and in `SetOption`, before `dropUnoffered`. Choices stay stored under the agent's own id.
2. The app finds the levels by category, not by id, in both models. A stored route may use either id. Its label puts the model first and the level second for both.

**Tests:** `TestEffortReachesTheThinkingLevel`, that an agent with both an `effort` option and another keeps `effort`, and the two models with an agent whose option is `thought_level`.

**Verify:** `go test ./internal/extagent -run Option`, and the app's two model tests

## Task 4: Only its owner

**Goal:** G3, from the moment it is added.
**Files:** `internal/extagent/catalog.go`, `internal/acp/external_agents.go`, `web/bridge/contract/externalagents.go`, `web/bridge/externalagents.go`, `web/bridge/account_owner.go`, `web/bridge/factory_http.go`, their tests, and the generated `app/lib/src/client/contract.g.dart`

**Steps:**

1. Set `Personal` for Antigravity and pass it through both answers. Regenerate the Dart contract with `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
2. In `externalAgentsPut`, when the write adds an entry of such an agent and the daemon knows which person asked, save that person as its owner with the limit on, in the same call. Where it cannot tell who is asking, add it without the limit.
3. Its owner may turn the limit off, as for any agent.
4. Approving work whose implementer or reviewer names a limited sign-in is allowed only to its owner. Refuse it with `ErrAccountOwner`'s words and code, before anything is written. A pool leaves such a route out for work its owner did not approve. Approved work carries on if the limit is turned on later.

**Tests:** `TestAddingAPersonalAgentLimitsItToWhoAddedIt`, `TestAddingItWithNobodyKnownHasNoLimit`, `TestClaudeAgentIsStillOpen`, `TestOnlyTheOwnerApprovesWorkOnALimitedSignIn`, `TestAPoolSkipsASignInThatIsNotTheApprovers`.

**Verify:** `go test ./internal/acp ./web/bridge ./web/bridge/contract/... -run 'Agent|Owner|Approve|Pool|DartContract'`

## Task 5: The Studio's words

**Goal:** the agent's page says what a person needs to know, and suggestions leave its Claude models out.
**Files:** `app/lib/src/model/agents_model.dart`, `app/lib/src/ui/settings/agents_section.dart`, `app/lib/src/model/model_choices.dart`, `app/test/support/screens.dart`, `docs/external-agents/README.md`, and their tests

**Steps:**

1. In the agent's detail, for a personal agent: `Google's terms do not let people share one account, so only its owner can use it.` For Antigravity also: `It runs from a folder of its own, with none of your own Antigravity rules. Sign in once with: marshal agents login antigravity`, with the command in the mono role as the page draws `Installs from`.
2. When it is allowed in a project, the project's detail adds: `Antigravity also starts the servers this project lists in .agents/mcp_config.json.`
3. Its models that start with `claude-` are listed with the others in every picker. They are never in a suggestion, a recommendation or a default.
4. Register the agent's detail in its three states: signed in, not signed in, and owned by someone else.

**Tests:** each sentence; absent for Claude Agent; a Claude model of Antigravity in the picker and not in the suggestions.

**Verify:** the app's agents section, model choices, states, words and tooltips tests

## Final verification

- `gofmt -l internal web cmd` prints nothing; `go vet ./...` is clean.
- `go test ./internal/extagent/... ./internal/acp/... ./web/...`, and the app's whole suite.

## Integration note

Read `docs/studio-flutter/design-system.md` before changing anything under `app/lib/src/ui/`. Workers must not start `agy`.
