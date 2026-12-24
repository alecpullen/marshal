# An account for each person: implementation plan

**Goal.** An external agent can have several accounts, each chosen like an agent of its own.

**Spec.** `docs/team-accounts/feature-spec.md` (T1 to T7).

**Base commit.** `fbfffeae4` on `main`, with "External agents: a used-up account pauses the work" and "Claude's plan usage in the
Studio" merged.

**Non-goals.** Settings screens for accounts, the limits T8 to T10, accounts for agents other than Claude, more than one forge
sign-in, moving a conversation between accounts.

**Assumptions.**

- An account is named `<agent>@<account>`, such as `claude@sam`, wherever an agent is named now. No configured agent's name can
  hold an `@` (`externalAgentName` in `internal/app/config/types.go`). So routes, spawns, stored bindings, labels and pauses
  carry an account with no new field.
- `(Config).ExternalAgent(name)` in the same file is how the engine, the runtime and the list resolve a name.
- `(*ConfigManager).ExternalAgents` in `internal/acp/external_agents.go` answers the list every picker is built from, and
  `checkExternalAgent` in `web/bridge/externalagents.go` looks a name up in it.
- `claude` and its ACP adapter keep their sign-in, settings and conversations in `CLAUDE_CONFIG_DIR`. Checked with adapter
  0.119.2 and Claude Code 2.1.357: an empty folder there is not signed in.
- `GET /api/identity` answers `contract.CallerIdentity`, with who is asking.
- `SetExternalAgents` applies the browser's fields to the stored entry with `applyTo`, so a field it does not send is kept.
- `cmd/marshal/agents.go` holds `marshal agents`.

## Contracts

```go
// internal/app/config/types.go

// ExternalAgentAccount is one [external_agents.<name>.accounts.<account>]
// table: another sign-in for the same agent.
type ExternalAgentAccount struct {
	// Label is the name shown beside the agent's; the account's own when empty.
	Label string `toml:"label,omitempty" json:"label,omitempty"`
	// Person is the login of the person it belongs to, as the identity header
	// names them. It is a suggestion and never access control.
	Person string `toml:"person,omitempty" json:"person,omitempty"`
	// Dir is the absolute folder that holds this account's sign-in.
	Dir string `toml:"dir" json:"dir"`
}

// ExternalAgentConfig gains:

	// Person is whose sign-in the agent's own is, as in an account.
	Person string `toml:"person,omitempty" json:"person,omitempty"`
	// Accounts are its other sign-ins, by name.
	Accounts map[string]ExternalAgentAccount `toml:"accounts,omitempty" json:"accounts,omitempty"`

// ExternalAgentAccountDir is the variable that moves the sign-in of the program
// an agent runs, or "" when Marshal knows none: CLAUDE_CONFIG_DIR for claude.
func ExternalAgentAccountDir(a ExternalAgentConfig) string

// SplitExternalAgent splits "claude@sam" into "claude" and "sam". An agent's own
// sign-in has no account.
func SplitExternalAgent(name string) (agent, account string)

// web/bridge/contract/externalagents.go — ExternalAgent gains:

	// AccountOf is the agent this entry is another account of. Such an entry is
	// listed as "<agent>@<account>" and is not edited as an agent.
	AccountOf string `json:"accountOf,omitempty"`
	// Person is the login of the person whose sign-in it is, when known.
	Person string `json:"person,omitempty"`

// ExternalAgentAccountUpdate is PUT
// /api/external-agents/{name}/accounts/{account}'s body.
type ExternalAgentAccountUpdate struct {
	Label  string `json:"label,omitempty"`
	Person string `json:"person,omitempty"`
}

// internal/acp/external_agents.go — a new method beside the others:
// config/set_external_agent_account {name, account, label, person, remove}
```

## Task 1 — An account resolves like an agent

**Goal.** T1 and T5.

**Files.** `internal/app/config/types.go`, `internal/app/config/file_types.go`, `internal/app/config/save.go`,
`internal/app/config/external_agent_accounts_test.go` (new), `internal/extagent/seen_options.go`,
`internal/extagent/seen_options_test.go`, `internal/extagent/engine_test.go`.

**Steps.**

1. Add the config types. They load, merge and save with the agent, and are user-global like the rest of the table. An account's
   name follows `externalAgentName`. `Dir` must be absolute.
2. `ExternalAgent("claude@sam")` resolves `claude` with every check it has now. It answers a copy with a fresh `Env` map in
   which the account variable is the account's folder, and with the title `Claude Agent (Sam)`. An unknown account is
   `external agent "claude" has no account "sam"`. An agent with no account variable refuses accounts.
3. An entry with an account variable in its own `Env` or `EnvPass` keeps it for its own sign-in only.
4. An account with no remembered options is answered the agent's own.
5. The binding already stores the name it was created with. Removing an account leaves its conversations readable, and their
   next turn is refused with step 2's sentence.

**Tests.** `TestAccountResolvesWithItsOwnFolder`, `TestAccountDoesNotChangeTheAgentsEnvironment`,
`TestAccountTitleNamesIt`, `TestUnknownAccountIsRefused`, `TestAccountsSurviveASave`,
`TestAProjectFileCannotAddAnAccount`, `TestAccountTakesTheAgentsOptionsAtFirst`, and in the engine
`TestEngineRunsAnAccountWithItsFolder`.

**Verify.** `go test ./internal/app/config ./internal/extagent -run 'Account|External|Seen' -count=1`

**Commit.** `external agents: more than one account`, ending with the line `Plan-step: 1`.

## Task 2 — Add one, and sign in

**Goal.** T1 and T2.

**Files.** `internal/acp/external_agents.go`, `internal/acp/external_agent_accounts_test.go` (new), `cmd/marshal/agents.go`,
`cmd/marshal/agents_test.go`, `docs/external-agents/README.md`.

**Steps.**

1. `config/set_external_agent_account` adds or changes an account, or removes one with `remove`. A new one's folder is
   `<data dir>/agent-accounts/<agent>/<account>`, made with mode 0700. Removing one keeps the folder and answers its path,
   because it holds a person's sign-in and conversations. It is refused on a viewer connection, as the other five are.
2. `ExternalAgents` lists each account after its agent, as `<agent>@<account>`, with `accountOf` and `person`. Its problem, modes,
   options and whether it can plan come from the resolved entry. An agent's own entry also carries its `person`.
3. `SetExternalAgents` leaves out an entry whose name holds an `@`: an older Studio sends back all it was given.
4. The terminal gains:
   - `marshal agents account add claude sam [--label Sam] [--person LOGIN]`
   - `marshal agents account remove claude sam`
   - `marshal agents login claude [sam]`, which runs the agent's own program in this terminal with the account's folder and
     answers its exit code. It passes no arguments.
   `marshal agents` lists each account under its agent.
5. Describe adding an account in the README in at most 15 lines.

**Tests.** `TestAccountAddMakesAPrivateFolder`, `TestAccountRemoveKeepsTheFolder`, `TestAccountsAreListedAfterTheirAgent`,
`TestSettingAgentsKeepsTheirAccounts`, `TestSettingAgentsIgnoresAccountEntries`, `TestAgentsLoginRunsInTheAccountsFolder` with a
fake program.

**Verify.** `go test ./internal/acp ./cmd/marshal -run 'Account|Agents|External' -count=1`

**Commit.** `external agents: add an account and sign in to it`, ending with the line `Plan-step: 2`.

## Task 3 — The daemon carries it

**Goal.** T3, T4 and T6.

**Files.** `web/bridge/contract/externalagents.go`, `web/bridge/contract/factory_tags_test.go` if it pins these types,
`web/bridge/externalagents.go`, `web/bridge/audit_fragments.go`, `web/bridge/external_agent_accounts_test.go` (new),
`internal/acp/service/agent_usage.go`, `app/lib/src/client/contract.g.dart` (generated).

**Steps.**

1. Add the contract fields and the body, and regenerate the Dart contract with
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
2. Serve `PUT` and `DELETE /api/external-agents/{name}/accounts/{account}` over the new method, with their audit fragments
   `changed an external agent's account` and `removed an external agent's account`.
3. Go through every use of an agent's name in `web/bridge`: spawns, threads, the implementer and reviewer routes, recovery, the
   handoff and the project's default agent. `claude@sam` must pass as a name. Fix a place that checks the shape, and leave the
   rest alone.
4. A pause names `agent:claude@sam`, or `agent:claude@sam/opus` for one model. It does not hold work on `agent:claude`. An
   account and its agent never share a pause.
5. `agentUsages.read` asks for each account too, as `agent:claude@sam`.

**Tests.** `TestAccountRoutesReachTheAgent`, `TestFactoryItemRunsOnItsAccount`, `TestThreadStartsOnAnAccount`,
`TestRecoveryKeepsTheAccount`, `TestAnAccountsLimitPausesOnlyIt`, `TestUsageIsReadForEachAccount`.

**Verify.** `go test ./web/bridge/... ./internal/acp/service -run 'Account|Agent|Usage|Limit' -count=1`

**Commit.** `bridge: work and conversations on a chosen account`, ending with the line `Plan-step: 3`.

## Task 4 — Yours is suggested

**Goal.** T3 and T4 in the Studio, with the controls it has.

**Files.** `app/lib/src/model/agent_accounts.dart` (new), `app/test/model/agent_accounts_test.dart` (new),
`app/lib/src/model/talk_start_model.dart`, `app/lib/src/model/project_model.dart`, `app/lib/src/model/fleet_store.dart`,
`app/lib/src/model/agents_model.dart`, `app/lib/src/model/provider_words.dart`, and their tests.

**Steps.**

1. Write one function, `preferredAccount(agents, agent, person)`: the entry of that agent whose `person` equals the login,
   without case, and otherwise the agent's own. Its result is a name such as `claude@sam`.
2. Where a picker starts on an agent that the person has not chosen here before, start on the preferred account. A choice they
   made is kept. Read who they are from the identity the client already loads for the Access section, and load it once for the
   app. With no name, start as today.
3. The work item form uses it only when it fills in an agent itself, never over a route the draft holds.
4. The pickers list accounts because the answer does. Check that each is a row of its own with its title.
5. `agents_model.dart`, which edits the agents, leaves out entries with `accountOf`.
6. `providerDisplayName('agent:claude@sam')` is `Claude agent (sam)`.

**Tests.** `the account that belongs to you is preferred`, `without a name the agent's own is used`,
`a choice made before is kept`, `the agents settings do not edit an account`, `a draft's own account is not replaced`,
`an account's usage is named`.

**Verify.** The app's `test/model` folder and `test/boundary_test.dart`.

**Commit.** `studio: your own account is suggested`, ending with the line `Plan-step: 4`.

## Final verification

```bash
gofmt -l internal web cmd
go vet ./internal/... ./web/... ./cmd/...
go test ./internal/app/config ./internal/extagent/... ./internal/acp/... ./cmd/marshal ./web/... -count=1
cd app && dart format --output=none --set-exit-if-changed lib test && flutter analyze
```

Then the app's whole test suite. No test may start the real `claude` or read the user's own folders.

**Integration note.** With no accounts configured nothing changes. The limits a person can turn on come in a later plan and read
`person`.
