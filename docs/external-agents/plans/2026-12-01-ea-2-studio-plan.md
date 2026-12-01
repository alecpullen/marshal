# External agents plan 2: agents in Studio — implementation plan

Date: 2026-12-01. Status: approved 2026-12-01. Amended the same day, **awaiting
review**, with ways out of repeated keychain prompts (task 2 and task 14).

Base: `main` at `58ca1a9a`, with [plan 1](2026-12-01-ea-1-engine-plan.md) applied
first, **and its live check run**. Steps name plan 1's code by the functions its
Contracts declare.

Design: [design.md](../design.md), D2, D4, D5, D7 and D8. Planning settled these,
and design.md records them:

- **An agent that needs a key gets one from the keychain.** Gemini CLI opens a
  session only with a key in its environment or a sign-in of its own (run on
  2026-12-01), and other agents are the same. `env_pass` is not enough: an
  installed daemon has a short environment (`daemonEnv`, `cmd/marshal/daemon.go:698`),
  and only a project's child resolves the user's shell (`projectenv.go`), so a key
  the user exports reaches some agents and not others. The user asked, on
  2026-12-01, for this to be built now rather than with the next agent.
- **Repeated keychain prompts have three ways out.** Measured on 2026-12-01 with
  this repository's keyring library, a throwaway keychain, prompts disabled, and two
  builds of one program:

  | How the item is stored | The build that wrote it reads it | Another build reads it |
  |---|---|---|
  | as `credentials.New` does now | no: it would prompt | no: it would prompt |
  | trusting the program that wrote it | yes | no: it would prompt |
  | the same, both builds signed with one self-signed identity | yes | yes |

  So the store trusts the program that wrote an item (which is what *Always Allow*
  does); a development build can be signed with a local identity, once set up; and
  a user who wants no keychain at all can keep keys in a file only they can read.
  Marshal never falls back to the file by itself.
- **A refused read looks like a missing item.** With prompts disabled, the library
  answered not found rather than an error, so no message may claim a key was never
  set.
- **Claude takes no key from Marshal.** It signs in with the user's own `claude`
  (D8), and Marshal offers it no place to put a secret. `env_pass` still works for
  a user who sets a variable themselves.
- **`authenticate` is not called.** Gemini needs none once its key is set, and the
  method can open a browser on the host, which would be Marshal starting a login.
- **Four agents are known: Claude, Codex, Gemini and OpenCode.** A known agent is
  a name, a command and where to find it. Modes are filled in for Claude (from its
  source) and for Gemini and OpenCode (from a session opened on each). Codex's were
  not seen, and come from a test. One is offered only when its column of the live
  check passes rows 3 and 5.
- **A test starts the agent for real**, in an empty temporary directory, without a
  prompt. It is what shows the version, the modes and whether the user is signed
  in.
- **The permission of D5 is asked where the work starts.** The composer asks the
  first time, and Settings lists what was allowed.
- **Only a person's own start uses an external agent.** Recipes, schedules,
  watches, issue intake, MCP, the CI fixer and the factory keep Marshal's agent,
  whatever the project's default is. Plan 4 is the factory's.
- **Mid-turn steering moves to a plan of its own** (plan 7 in the design's table),
  since what it should do depends on the live check.

**How this plan is written.** As plan 1: prose steps, pinned names, Contracts hold
declarations only, and "as `X` does" means `X` is the model to copy.

## Goal

- A user opens Settings › Agents, sees which agents are installed on the host,
  adds one with a press or by typing a command, tests it, and removes it.
- They start work on it from the composer's Options, or make it a project's
  default.
- The first start in a project asks for D5's permission, and Settings takes it
  back.
- Every list and header that names a thread names its agent.
- A daemon or an agent too old for this says so, and offers nothing it cannot do.

## Non-goals

- Installing an agent (plan 3), factory workers (plan 4), Plan first (plan 5),
  containers (plan 6), steering (plan 7).
- Signing in from the Studio. The Studio names the program and where to run it, or
  the variable a key goes in.
- Choosing an agent's model or effort.
- Starting a session on an external agent from the TUI. The TUI shows one.

## Before starting: the live check's results

`docs/external-agents/live-check.md` must hold results, not `not run`. Each row
below changes this plan. **If a row in the middle column is what happened, make
the right column's change to the plan first and have it reviewed.**

| Row | If it found | Then |
|---|---|---|
| 1 | a user's installed `claude` is refused as too old | Task 3 reports the two versions, and its message is what Settings shows |
| 1 | `session/new` succeeds when signed out | Task 3 cannot tell that a user is signed out; Settings says `Sign-in is checked when the agent first runs` |
| 3–5 | an agent acted without asking | D4 does not hold for it: take it out of the catalog. If it is Claude, stop |
| 6 | no question arrived | Task 10's text drops the sentence about questions |
| 7 | the agent took over 10 seconds to cancel | Plan 1's bound changes first |
| 8 | the loaded session did not know | Task 10 says that a restart starts a new conversation |

## Assumptions

- **Config methods.** `ConfigManager` (`internal/acp/config.go:28`) serves
  `config/*` from the user's config under its own lock, with `load` and `probe`
  injectable. `mergeEntries` is a null-deletes patch over named entries.
  `SetProviders` is the model for a section's save. `host.go:713` builds it with
  no injection and registers its methods. Every connection gets them, the control
  child's included.
- **Who may call them.** `contract.ContainerViewerMethods` (`viewers.go:50`) lists
  no `config/` method, so a container cannot. A `--viewers` viewer is a person's
  own TUI. Marshal's Studio tools and MCP's tools are fixed lists that name their
  methods.
- **The bridge passes config through.** `modelsMutation`
  (`web/bridge/models.go:31`) sends a body to one `config/set_*` method under
  `routingMu` and audits the section's name only. A method the child lacks is
  `ErrUnsupported`, which `writeErr` answers with 501.
- **Capabilities.** `checkAgentVersion` (`fleet.go:1126`) records every key of
  `agentCapabilities`. `rt.hasCap` (`watches.go:335`) reads a runtime's, and a
  project child keeps its own (`projectchild.go:404`). Plan 1 advertises
  `externalAgents`.
- **Spawning.** `spawnAgent` (`http.go:740`) fills absent fields from
  `ProjectSettingsFor`, then calls `SpawnClaimed`, whose digest
  (`fleet.go:1397`) is what makes a retry the same request. `spawn` builds
  `session/new`'s params (`fleet.go:1819` onward) and records the agent. Six
  other places build `SpawnOptions` (`spawnFromRequest`, `intake.go:101`,
  `reciperun.go:126`, `runs.go:218`, `http.go:1065` and `factory_workers.go:99`);
  none goes through `spawnAgent`. `Workspace.SpawnClaim` (`workspace.go:1751`)
  reads a claim without making one.
- **A workspace is the only container trigger**, resolved at `fleet.go:1576` from
  the option or the project's default.
- **Reporting.** `Snapshot` (`fleet.go:2353`) builds `AgentStatus` from the stored
  agent. `session/list` items carry `_meta` (`session.go:767`), which
  `normaliseListing` (`sessions.go:315`) reads.
- **Contract.** Types in `web/bridge/contract` generate
  `app/lib/src/client/contract.g.dart`, and a new client call needs a row in
  `docs/studio-flutter/route-parity.md`, which `route_parity_test.dart` checks.
- **Settings.** `SettingsSectionKind` and `settingsSections` (`place.dart:223`)
  are the same list in the same order, joined by index. `SectionModel` and
  `SectionPage` hold the list, the edit, the save and the states. `main.dart:682`
  builds the sections and `_Settings` (`:791`) their models, per host. The sheets
  in `connection_forms.dart` are the model for an add form, and `ConfirmAction`
  (`automations/confirm_action.dart`) for a destructive one.
- **The composer.** `NewWorkModel` holds chips by name in `_choices`, with
  `_options`, `_loaded` and `_notes` for their menus, and `NewWorkRoutes` is one
  host's routes. `_requestIdFor` mints one request id per content.
- **Test baseline** on 2026-12-01: `flutter test` passes (4444, 5 skipped);
  `go test ./web/...` passes; plan 1's baseline for the rest. Gallery goldens are
  pinned to Linux and skip elsewhere. This plan adds no kit component, so none
  change.

## Contracts

```go
// internal/extagent/catalog.go (new)

// Known is an agent Marshal knows how to find.
type Known struct {
	ID         string   // the entry's name when it is added
	Title      string
	Command    string
	Args       []string
	Program    string // the user's own program it runs, when it runs one
	ProgramEnv string
	AskMode    string
	ActMode    string
	Keys       []string // the variables a key may go in
	OwnSignIn  bool     // signs in with the user's own program only: no secrets
	SignIn     string   // the program a user runs to sign in
	Docs       string // where it is installed from
}

// Catalog is every known agent, in the order it is offered.
func Catalog() []Known

// Detected is a known agent as this machine has it.
type Detected struct {
	Known
	CommandPath string // "" when it is not installed
	ProgramPath string // "" when it needs none, or it is not installed
}

// Detect looks every known agent up with look (exec.LookPath).
func Detect(look func(string) (string, error)) []Detected
```

```go
// internal/app/config/types.go — new ExternalAgentConfig field: the variables whose
// values are in the keychain. Names only.
Secrets []string `toml:"secrets,omitempty" json:"secrets,omitempty"`

// internal/extagent/secrets.go (new)

// Secrets keeps agents' variables in the OS keychain.
type Secrets struct{ /* unexported */ }

// open is the keychain's, or the file's when the user chose it.
func NewSecrets(open func() (credentials.Store, error)) *Secrets

// FileStore is a credentials.Store in one file: 0600, in a directory that is 0700.
// It lives here, not in internal/credentials, whose promise is never to write
// plaintext.
func FileStore(path string) credentials.Store

// Values are NAME=value for each of names. A missing one is an error naming it.
func (s *Secrets) Values(agent string, names []string) ([]string, error)
func (s *Secrets) Set(agent, name, value string) error
func (s *Secrets) Delete(agent, name string) error

// TakesSecrets reports whether Marshal may hold a secret for cfg: never for an
// agent that signs in with the user's own program.
func TakesSecrets(cfg config.ExternalAgentConfig) bool

// config: [credentials] agent_keys = "keychain" (the default) or "file".
// User-global only, as [budgets] is.
//   type CredentialsConfig struct { AgentKeys string `toml:"agent_keys"` }
//   Config.Credentials CredentialsConfig

// New engine Deps field: Secrets.Values, bound to the agent. nil has none.
//   Secrets func(names []string) ([]string, error)
// ErrSecret = errors.New("external agent: a secret is missing")
```

```go
// internal/extagent/probe.go (new)

// ProbeResult is what a test of an agent found. Error is the agent's own
// failure, in its words; a probe that could not be made returns a Go error.
type ProbeResult struct {
	Name        string
	Version     string
	ProgramPath string
	LoadSession bool
	Modes       []Mode
	NeedsSignIn bool
	// MissingEnv are the env_pass names not set where the test ran.
	MissingEnv []string
	Error      string
}

type Mode struct{ ID, Name string }

// Probe starts cfg's agent in a temporary directory, opens a session, and
// throws it away. It sends no prompt.
func Probe(ctx context.Context, name string, cfg config.ExternalAgentConfig, secrets []string, dial Dial) (ProbeResult, error)
```

```go
// internal/acp/external_agents.go (new) — the JSON of five methods

// config/external_agents: {root?} -> externalAgentsResult
type externalAgentsResult struct {
	Agents   map[string]externalAgentView `json:"agents"`
	Detected []detectedAgentView          `json:"detected"`
	Projects []string                     `json:"projects"`          // D5's permissions
	Allowed  bool                         `json:"allowed,omitempty"` // root's, when it was given
	KeyStore string                       `json:"keyStore"`          // keychain, or file
}

type externalAgentView struct {
	Label      string   `json:"label,omitempty"`
	Command    string   `json:"command"`
	Args       []string `json:"args,omitempty"`
	EnvPass    []string `json:"envPass,omitempty"`
	EnvNames   []string `json:"envNames,omitempty"` // names only, sorted
	Secrets    []string `json:"secrets,omitempty"`  // names only, sorted
	Keys       []string `json:"keys,omitempty"`     // the catalog's, for this command
	OwnSignIn  bool     `json:"ownSignIn,omitempty"`
	Program    string   `json:"program,omitempty"`
	ProgramEnv string   `json:"programEnv,omitempty"`
	AskMode    string   `json:"askMode,omitempty"`
	ActMode    string   `json:"actMode,omitempty"`
	Title      string   `json:"title"`
	SignIn     string   `json:"signIn,omitempty"`
	Problem    string   `json:"problem,omitempty"` // why a turn would be refused now
}

type detectedAgentView struct {
	ID         string   `json:"id"`
	Title      string   `json:"title"`
	Command    string   `json:"command"`
	Args       []string `json:"args,omitempty"`
	Program    string   `json:"program,omitempty"`
	ProgramEnv string   `json:"programEnv,omitempty"`
	AskMode    string   `json:"askMode,omitempty"`
	ActMode    string   `json:"actMode,omitempty"`
	SignIn     string   `json:"signIn,omitempty"`
	Keys       []string `json:"keys,omitempty"`
	OwnSignIn  bool     `json:"ownSignIn,omitempty"`
	Docs       string   `json:"docs,omitempty"`
	Installed  bool     `json:"installed"`
	Missing    []string `json:"missing,omitempty"` // the programs that are not
}

// config/set_external_agents: {agents: {name: entry|null}} -> {}
// config/probe_external_agent: {name} or {config} -> contract.AgentProbe's JSON
// config/allow_external_agents: {root, allowed} -> {}
// config/set_external_agent_secret: {name, variable, value} -> {} ("" deletes)
```

```go
// web/bridge/contract/externalagents.go (new)

type ExternalAgent struct { /* externalAgentView's fields, same JSON names */ }
type DetectedAgent struct { /* detectedAgentView's fields, same JSON names */ }

// ExternalAgents is GET /api/external-agents' answer.
type ExternalAgents struct {
	Agents   map[string]ExternalAgent `json:"agents"`
	Detected []DetectedAgent          `json:"detected"`
	Projects []string                 `json:"projects"`
	KeyStore string                   `json:"keyStore"`
	Allowed  bool                     `json:"allowed,omitempty"`
}

// ExternalAgentWrite is one agent as PUT takes it.
type ExternalAgentWrite struct {
	Label      string   `json:"label"`
	Command    string   `json:"command"`
	Args       []string `json:"args"`
	EnvPass    []string `json:"envPass"`
	Program    string   `json:"program"`
	ProgramEnv string   `json:"programEnv"`
	AskMode    string   `json:"askMode"`
	ActMode    string   `json:"actMode"`
}

// ExternalAgentsUpdate is PUT /api/external-agents' body. A null is removed.
type ExternalAgentsUpdate struct {
	Agents map[string]*ExternalAgentWrite `json:"agents"`
}

// AgentProbeRequest is POST /api/external-agents/probe's body: one of the two.
type AgentProbeRequest struct {
	Name   string              `json:"name,omitempty"`
	Config *ExternalAgentWrite `json:"config,omitempty"`
}

type AgentMode struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

// AgentProbe is its answer. A failed test is an answer with Error set.
type AgentProbe struct {
	Name        string      `json:"name,omitempty"`
	Version     string      `json:"version,omitempty"`
	ProgramPath string      `json:"programPath,omitempty"`
	LoadSession bool        `json:"loadSession"`
	Modes       []AgentMode `json:"modes"`
	NeedsSignIn bool        `json:"needsSignIn"`
	MissingEnv  []string    `json:"missingEnv,omitempty"`
	Error       string      `json:"error,omitempty"`
}

// ExternalAgentSecret is PUT /api/external-agents/{name}/secrets/{variable}'s
// body. It goes one way: no route answers a value back.
type ExternalAgentSecret struct {
	Value string `json:"value"`
}

// ExternalAgentsAllow is PUT /api/external-agents/projects' body.
type ExternalAgentsAllow struct {
	Root    string `json:"root"`
	Allowed bool   `json:"allowed"`
}
```

```go
// Other contract fields

// SpawnRequest: the external agent to run; "" takes the project's default, and
// MarshalAgent is Marshal's own whatever the default is.
Agent string `json:"agent,omitempty"`

// ProjectSettings: the agent a person's own start uses; "" is Marshal's.
Agent string `json:"agent,omitempty"`

// AgentStatus, SessionSummary and SessionRow: the external agent's title; "" is
// Marshal's own.
ExternalAgent string `json:"externalAgent,omitempty"`

// contract/spawn.go
const MarshalAgent = "marshal"

// The codes a refused spawn carries beside its error (contract/spawn.go).
const (
	SpawnAgentUnsupported = "agent_unsupported" // the daemon's marshal is too old
	SpawnAgentUnknown     = "agent_unknown"     // not configured, or unusable
	SpawnAgentNotAllowed  = "agent_not_allowed" // D5's permission is missing
	SpawnAgentWorkspace   = "agent_workspace"   // it would run in a container
)
```

```go
// web/bridge/externalagents.go (new)

// ErrSpawnAgent is a spawn refused for its agent, before any side effect.
type ErrSpawnAgent struct{ Code, Message string }

// spawnAgentChoice resolves a person's choice: the request's, else the
// project's, with MarshalAgent and "" both Marshal's own.
func spawnAgentChoice(requested, projectDefault string) string

// checkSpawnAgent answers the agent's title, or an ErrSpawnAgent.
func (f *Fleet) checkSpawnAgent(ctx context.Context, root, agent, workspace string) (title string, err error)

// New SpawnOptions fields: the agent's name and the title it had.
//   Agent, AgentTitle string
// New stored Agent fields (workspace.go):
//   ExternalAgent      string `json:"externalAgent,omitempty"`
//   ExternalAgentTitle string `json:"externalAgentTitle,omitempty"`
```

```dart
// app/lib/src/model/agents_model.dart (new)

enum AgentRowKind { configured, detected, project }

/// One row of Settings › Agents, immutable.
class AgentRow {
  final AgentRowKind kind;
  final String id; // the entry's name, the known agent's id, or the root
  final String title;
  final String description;
  final String? value;
  // What a save stores, in the model's own terms: ui/ never imports client/.
  final String commandLine;
  final String envPass; // names separated by spaces
  final String program;
  final String programEnv;
  final String askMode;
  final String actMode;
  final String? signIn;
  final String? docs;
  final String? problem;
  final List<String> envNames;
  final List<String> secrets; // names
  final List<String> keys;
  final bool ownSignIn;
  final bool installed;

  AgentRow copyWith({String? title, String? commandLine, String? envPass,
      String? askMode, String? actMode});
}

/// What a test of an agent found, as a screen reads it.
class AgentTest {
  final String name;
  final String version;
  final String programPath;
  final List<(String id, String name)> modes;
  final bool needsSignIn;
  final List<String> missingEnv;
  final String? error;
}

class AgentsModel extends SectionModel<AgentRow> {
  AgentsModel(BridgeClient client);

  /// The last test of the open row, or null. Cleared when the row changes.
  AgentTest? get result;
  bool get testing;

  Future<void> test();
  Future<void> remove(AgentRow row);
  Future<void> revoke(AgentRow project);
  Future<void> setSecret(AgentRow row, String variable, String value);
  Future<void> removeSecret(AgentRow row, String variable);

  /// Opens a new custom agent, or a detected one ready to save.
  static AgentRow blank();
  AgentRow adding(AgentRow detected);
}

// app/lib/src/model/new_work_model.dart — NewWorkRoutes gains
final Future<ExternalAgents> Function(String project)? agents;
final Future<void> Function(String project)? allowAgents;

// NewWorkModel gains
static const marshalAgent = 'Marshal';

/// The project a refused start needs D5's permission for, with the agent's
/// title, or null.
({String project, String agent})? get needsPermission;
Future<void> allowAndStart();
void declinePermission();

// app/lib/src/model/thread_ref.dart — ThreadRef gains
final String? agent; // the external agent's title; null is Marshal's own
```

## Task 1: The catalog

**Goal:** the agent side knows four agents and which of them this machine has.

**Files:** `internal/extagent/catalog.go`, `catalog_test.go` (new);
`internal/app/config/external_agents_test.go` and the file that holds
`Config.ExternalAgent`.

**Steps:**

1. `Catalog`, in this order. Nothing else is filled in.

   | ID | Title | Command | Args | Program | ProgramEnv | Ask | Act | Keys | OwnSignIn | SignIn |
   |---|---|---|---|---|---|---|---|---|---|---|
   | `claude` | Claude Agent | `claude-agent-acp` | | `claude` | `CLAUDE_CODE_EXECUTABLE` | `default` | `default` | | yes | `claude` |
   | `codex` | Codex | `codex-acp` | | | | | | | | `codex` |
   | `gemini` | Gemini CLI | `gemini` | `--acp` | | | `plan` | `default` | `GEMINI_API_KEY` | | `gemini` |
   | `opencode` | OpenCode | `opencode` | `acp` | | | `plan` | `build` | | | `opencode auth login` |

   A row whose column of `live-check.md` fails row 3 or 5 is left out.
   `Docs` are the agents' repository pages as the ACP registry gives them, and
   `https://github.com/google-gemini/gemini-cli` for Gemini.
2. `Detect` fills the paths. An agent is installed when its command was found, and
   its program too when it needs one.
3. `Config.ExternalAgent` refuses the name `marshal`: `external agent name
   "marshal" is Marshal's own`.
4. Tests: `TestTheCatalogNamesAreValid` (each passes `Config.ExternalAgent`),
   `TestClaudeRunsTheUsersOwnProgram` (its `Program` and `ProgramEnv`, by value),
   `TestClaudeTakesNoKey`, `TestDetectReportsAMissingProgram`, `TestDetectFindsACommand`,
   `TestTheNameMarshalIsRefused`.

**Verify:** `TMPDIR=/private/tmp go test ./internal/extagent
./internal/app/config -count=1` passes.

## Task 2: Secrets

**Goal:** an agent's key is kept in the keychain and reaches its process, and
nothing else.

**Files:** `internal/extagent/secrets.go`, `secrets_test.go` (new),
`internal/extagent/engine.go`, `engine_test.go`, `internal/app/external.go`,
`external_test.go`, `internal/app/config/types.go`, `file_types.go`, `merge.go`,
`layers.go`, `save.go`, `copy.go`, `external_agents_test.go`,
`internal/credentials/credentials.go`, `credentials_test.go`.

**Steps:**

1. `Config.ExternalAgent` refuses a secret that is not a variable's name
   (`^[A-Za-z_][A-Za-z0-9_]*$`), one that `env`, `env_pass` or `program_env` also
   names (`external agent "x" sets <NAME> twice`), and a name that would change how
   a program is loaded or where Marshal is: `PATH`, `HOME`, anything beginning
   `LD_`, `DYLD_` or `MARSHAL_` (`external agent "x" may not keep <NAME> as a
   secret`). `copy.go` clones the list.
2. `Secrets` opens the `marshal` service and keeps each value under
   `marshal:agent:<agent>:<NAME>`. `Values` registers each with
   `redact.RegisterSecret` before it returns. A store that cannot be opened is
   `This machine has no keychain Marshal can use. Set <NAME> in your environment and
   pass it, or keep agents' keys in a file: agent_keys = "file" under
   [credentials].` A value that is not found is `<NAME> could not be read: it is not
   set, or the keychain refused. Set it again in Settings › Agents.` Both wrap
   `ErrSecret`.
   `credentials.New` sets `KeychainTrustApplication`, so an item written from now on
   is read without a prompt by the program that wrote it. It is the one change to
   that package, and it covers provider and MCP sign-ins too. An item written before
   keeps its own rule until it is written again.
   With `agent_keys = "file"` the store is `FileStore` at
   `<data dir>/agent-keys.json`, written to a temporary file and renamed. A file or
   directory others can read is refused, not repaired: `<path> can be read by other
   users.` Any other value of `agent_keys` fails the config, and a project file's is
   ignored and reported, as `[budgets]` is. Changing it moves nothing: a key is set
   again, because reading the old ones is what prompts.
3. `TakesSecrets` is false when the command's base name is the command of a catalog
   entry with `OwnSignIn`, or when `ProgramEnv` is one's. A custom entry that runs
   the same adapter is therefore the same agent.
4. The engine reads the values each time it starts a process, after
   `ResolveProgram`, and adds them to the environment before `program_env`. They
   are in no argument, no log and no error. An entry that has secrets and may not
   is `ErrSecret`: `<title> signs in with its own program, and takes no secret from
   Marshal.` Comparing a running process's environment leaves them out, so a turn
   does not open the keychain when nothing starts.
5. `ErrSignIn` closes the connection, so a corrected key or a new sign-in is used
   by the next turn.
6. `rt.External`'s `Secrets` comes from `rt.AuthResolver.OpenStore`, never from
   `credentials.New`, so a test that injects a resolver cannot reach a real
   keychain.
7. Tests, with `credentials.NewMemStore`: `TestASecretReachesTheProcess`,
   `TestASecretIsNotInTheArguments`, `TestASecretIsRedacted`,
   `TestAMissingSecretIsRefusedBeforeDial`, `TestNoKeychainNamesTheWayOut`,
   `TestClaudeTakesNoSecret`, `TestACustomEntryForClaudeTakesNoSecret`,
   `TestASecretMayNotReplaceThePath`, `TestASecretSetTwiceIsRefused`,
   `TestTheKeychainTrustsTheProgramThatWrote` (the config `credentials.New` opens
   with, by its injected opener), `TestAKeyFileIsPrivate`,
   `TestAKeyFileOthersCanReadIsRefused`, `TestNothingFallsBackToTheFile`,
   `TestAProjectCannotChooseTheKeyStore`, `TestAnUnreadableKeyIsNotCalledUnset`,
   `TestSignInRestartsTheProcess`, `TestAQuietTurnDoesNotOpenTheKeychain`, and in
   `app`: `TestExternalSecretsUseTheInjectedResolver`.

**Verify:** `TMPDIR=/private/tmp go test ./internal/extagent/... ./internal/app
./internal/app/config -count=1` passes.

## Task 3: The test of an agent

**Goal:** one call starts an agent, reports what it is, and leaves nothing behind.

**Files:** `internal/extagent/probe.go`, `probe_test.go`, `conn.go`;
`extagenttest/agent.go`.

**Steps:**

1. `Probe` resolves the program (a missing one is a result with `Error` set),
   makes a temporary directory, dials, and runs `initialize` and `session/new`
   there. It fills the result from both.
2. Sign-in required is `NeedsSignIn` with `Error` the agent's own words. Any other
   failure is `Error`, with the last stderr line when the process ended.
3. `MissingEnv` are the `env_pass` names not set in this process. The test runs in
   the daemon's control agent, whose environment is not a project's.
4. Afterwards, always, on a context of its own with 5 seconds: `session/delete`
   when `sessionCapabilities.delete` is advertised, else `session/close` when that
   is; then the connection closes and the directory is removed. A failure to
   clean up is logged, never returned. Add `delete` to `initializeResult`.
5. The whole call is bounded at 45 seconds. Running out is
   `Error: "<title> did not answer within 45 seconds"`.
6. `extagenttest` records `session/delete` and `session/close`, and gains
   `Capabilities map[string]bool` for which it advertises.
7. Tests: `TestAProbeReportsModesAndVersion`, `TestAProbePassesSecrets`,
   `TestAProbeNamesMissingVariables`, `TestAProbeReportsModesFromAConfigOption`, `TestAProbeSendsNoPrompt`,
   `TestAProbeDeletesItsSession`, `TestAProbeClosesWhenItCannotDelete`,
   `TestAProbeReportsSignIn`, `TestAProbeReportsAMissingProgram`,
   `TestAProbeThatHangsIsBounded` (a short bound injected),
   `TestAProbeLeavesNoDirectory`, `TestAProbeRunsInAnEmptyDirectory`.

**Verify:** `TMPDIR=/private/tmp go test ./internal/extagent/... -count=1 -race`
passes.

## Task 4: The config methods

**Goal:** a client lists, writes, tests and allows external agents.

**Files:** `internal/acp/external_agents.go`, `external_agents_test.go` (new),
`internal/acp/config.go`, `host.go`, `internal/app/config/save.go`.

**Steps:**

1. `config.SaveUserConfigExternalAgents(path, agents)` writes the section as
   `SaveUserConfigProviders` does without a baseline. An entry already on disk
   keeps its `Env` when the one given has none.
2. `ConfigManager` gains the five methods, with `secrets`, `detect`, `probeAgent` and
   `projects` (`*trust.AgentProjects` over `config.DataDir(home)`) injectable as
   `load` is.
3. `config/external_agents`:
   - `envNames` are the names in `Env` and never a value. `secrets` are the config's
     names. The keychain is not opened to list, so a list never asks the user for
     their password.
   - `title` is `ExternalAgentConfig.Title`; `signIn` is the catalog's for a
     config whose `Command` is a catalog command, else the command itself.
   - `problem` is the first of: `Config.ExternalAgent`'s refusal, a command not
     found, a program not found. Nothing is started to find it.
   - `detected` leaves out a known agent whose command a configured entry uses.
   - `allowed` is given for an absolute `root`: D5's rule, which is a permission
     or a trusted project config. A relative root is invalid params.
4. `config/set_external_agents` merges with `mergeEntries`, rejecting the keys
   `env`, `secrets`, `title`, `envNames`, `keys`, `ownSignIn`, `signIn` and
   `problem`, checks each entry with
   `Config.ExternalAgent`, saves and reports the write. One bad entry saves none.
   An entry that is removed has its secrets deleted after the save; one that cannot
   be deleted is logged by name.
5. `config/probe_external_agent` takes a configured name or a whole config, never
   both, and answers a `ProbeResult` as `contract.AgentProbe`'s JSON. One test
   runs at a time; a second answers `Error: "another test is running"`. A config
   given whole has the `Env` of the entry of that name, when there is one, so a
   test of an edit is a test of what would run.
6. `config/allow_external_agents` takes an absolute `root` that is a directory and
   calls `Allow` or `Revoke`. It resolves nothing: the caller gives the project's
   root.
7. `config/set_external_agent_secret` requires a configured agent that
   `TakesSecrets`, and a name step 1 of task 2 accepts. With a value it stores the
   value first and then adds the name to the config, so a listed name always has
   one. With none it removes the name first. It answers nothing. The config write is
   reported as the other saves' are.
8. Register all five in `host.go` beside `config/set_budgets`, **except** on a
   viewer connection, where they answer the lifecycle refusal. A terminal uses
   `marshal agents`.
9. Tests: `TestExternalAgentsListsNamesNotValues`,
   `TestListingDoesNotOpenTheKeychain`, `TestASecretIsStoredBeforeItIsNamed`,
   `TestRemovingAnAgentDeletesItsSecrets`, `TestClaudesSecretIsRefused`,
   `TestAViewerCannotSetASecret`,
   `TestExternalAgentsReportsAProblem`, `TestDetectedLeavesOutWhatIsConfigured`,
   `TestSetExternalAgentsMergesAndDeletes`,
   `TestSetExternalAgentsRefusesEnv`, `TestSetExternalAgentsKeepsEnvOnDisk`,
   `TestOneBadEntrySavesNone`, `TestProbeUsesTheStoredEnv`,
   `TestASecondProbeIsRefused`, `TestAllowAndRevokeAProject`,
   `TestAViewerCannotAllow`, and `TestNoExternalAgentMethodIsAContainers` (none of
   the five is in `ContainerViewerMethods`).

**Verify:** `TMPDIR=/private/tmp go test ./internal/acp ./internal/app/config
-count=1` passes, apart from `TestStackRoundTripBudget`.

## Task 5: Sessions and the TUI name the agent

**Goal:** a session list says which sessions run on an external agent, and the
TUI's status line names it.

**Files:** `internal/db/sessions.go`, `sessions_test.go`,
`internal/acp/session.go`, `session_test.go`, `internal/app/tui/status.go`,
`status_test.go`.

**Steps:**

1. `SessionEntry` gains `ExternalAgent string`: the binding's `Title`, else its
   `Agent`. `listSessionsSQL` left-joins `session_state` on the key
   `external_agent`. A value that does not decode leaves it empty: a list must
   not fail on one row.
2. `SessionManager.List` puts it in the item's `_meta.externalAgent` when it is
   set.
3. `statusLeftSegments`: when `st.ExternalAgent` is set, its text is the route
   segment, at priority 1, and the model, `local`, next-turn and thinking segments
   are not drawn. They describe a model this session does not use.
4. Tests: `TestListSessionsNamesTheExternalAgent`,
   `TestListSessionsToleratesAnUnreadableBinding`,
   `TestSessionListCarriesTheExternalAgent`,
   `TestTheStatusLineNamesTheExternalAgent`,
   `TestTheStatusLineHidesTheRouteOfAnExternalSession`.

**Verify:** `TMPDIR=/private/tmp go test ./internal/db ./internal/acp
./internal/app/tui -count=1` passes, apart from `TestStackRoundTripBudget`.

Parallel-safe with: Task 3.

## Task 6: The contract and the routes

**Goal:** a browser reaches Task 4's methods through the bridge.

**Files:** `web/bridge/contract/externalagents.go` (new), `spawn.go`,
`projectsettings.go`, `agents.go`, `session.go`;
`web/bridge/externalagents.go`, `externalagents_test.go` (new), `http.go`,
`audit.go`; `app/lib/src/client/contract.g.dart` (generated).

**Steps:**

1. Declare the contract as Contracts says, and regenerate the Dart module with
   the command in `AGENTS.md`.
2. Routes, registered by `externalAgentRoutes`:
   - `GET /api/external-agents[?root=]` → `config/external_agents`.
   - `PUT /api/external-agents` → `config/set_external_agents`, under `routingMu`.
   - `POST /api/external-agents/probe` → `config/probe_external_agent`, outside
     `routingMu`, on a context of 60 seconds.
   - `PUT /api/external-agents/projects` → `config/allow_external_agents`. The
     root must be a registered project (`registeredProject`), so the Studio
     cannot allow a directory nobody added.
   - `PUT /api/external-agents/{name}/secrets/{variable}` and the same `DELETE` →
     `config/set_external_agent_secret`.
   Bodies and answers pass through as `modelsMutation` passes them.
3. Audit events `external_agents_changed` (no detail: a command line can hold
   anything) `external_agents_allowed` / `external_agents_revoked` with the
   root, and `external_agent_secret_set` / `_deleted` with `<agent>:<NAME>`. A value
   reaches no audit, log or error.
4. Tests, with a fake child: `TestExternalAgentsPassThrough`,
   `TestAnOlderChildAnswers501`, `TestAllowingAnUnknownProjectIsRefused`,
   `TestTheAuditHoldsNoCommand`, `TestASecretIsNeverAnsweredOrAudited`, `TestAProbeDoesNotHoldTheRoutingLock`,
   `TestTheWebGuardCoversExternalAgents` (a cross-site `PUT` is refused, as the
   guard's own tests do).

**Verify:** `TMPDIR=/private/tmp go test ./web/bridge/contract/... -count=1` and
`go test ./web/bridge -run 'ExternalAgent|WebIsStdlibOnly|WebGuard' -count=1`
pass.

## Task 7: Spawning on an agent

**Goal:** a person's start runs on the agent they chose, or is refused before
anything is created.

**Files:** `web/bridge/fleet.go`, `http.go`, `workspace.go`, `sessions.go`,
`projects.go`, `externalagents.go`, and their tests.

**Steps:**

1. `checkSpawnAgent`, for a name that is not Marshal's own, refuses in this order:
   1. `agent_workspace`, when `workspace` or the project's default workspace is
      set: `<title> runs on this machine only. This project's agents run in a
      workspace.`
   2. `agent_unsupported`, when `config/external_agents` is unsupported:
      `This daemon's marshal cannot run external agents yet.`
   3. `agent_unknown`, when the answer has no such entry, or it has a `problem`.
      The message is the problem, or `<name> is not configured.`
   4. `agent_not_allowed`, when the answer is not `allowed` for this root:
      `<title> may not run in <project> yet.`
   Any other failure of the call is returned as it is.
2. `spawnAgent`: after the defaults are filled in, `body.Agent` becomes
   `spawnAgentChoice(body.Agent, defaults.Agent)`, and `checkSpawnAgent` runs
   **before** `SpawnClaimed`, so a refusal claims nothing and the same request id
   starts the agent after the permission is given. A replay of a claimed request
   still resolves: when `Workspace.SpawnClaim` finds one for this scope and id, the
   check is skipped.
   `writeErr` answers an `ErrSpawnAgent` 409 with `error` and `code`.
3. `spawnRequestDigest` gains `Agent` with `omitempty`, so a request that names
   none keeps the digest it has today.
4. `spawn`: with `opts.Agent` set, refuse when the runtime lacks `externalAgents`
   (stop the agent and release, as the other failures here do), then send
   `params["externalAgent"]`. Record both fields on the stored agent.
   `opts.Routing` is not sent for an external agent.
5. `Snapshot` reports `ExternalAgent` from the stored title. `normaliseListing`
   reads `_meta.externalAgent`, and every `SessionRow` built from a summary
   carries it.
6. `validateProjectSettings`: `Agent` is `""`, or `marshal` (stored as `""`), or a
   name of plan 1's shape. It does not have to be configured: a default can
   outlive an entry, and the composer says so.
7. The six other places that build `SpawnOptions` are unchanged. A comment on
   `SpawnOptions.Agent` says who may set it and why.
8. Tests: `TestASpawnNamesItsAgent`, `TestASpawnTakesTheProjectsAgent`,
   `TestMarshalOverridesTheProjectsAgent`, one test for each refusal
   (`TestASpawnIsRefusedFor…` Workspace, AnOldChild, AnUnknownAgent,
   AMissingProgram, AMissingPermission), `TestARefusedSpawnClaimsNothing`,
   `TestARetryAfterAllowingStarts`, `TestAReplayIsNotRefused`,
   `TestASpawnWithNoAgentKeepsItsDigest` (against a literal digest),
   `TestAutomationsIgnoreTheProjectsAgent` (a recipe, an intake submission and an
   MCP submission, with a project default set),
   `TestTheFleetNamesTheAgent`, `TestTheSessionIndexNamesTheAgent`.

**Verify:** `TMPDIR=/private/tmp go test ./web/bridge -count=1` passes.

## Task 8: The app's client

**Goal:** the client calls the routes, and every route has its parity row.

**Files:** `app/lib/src/client/bridge_client.dart`,
`app/test/client/` (its bridge client test), `docs/studio-flutter/route-parity.md`.

**Steps:**

1. Add `externalAgents({String? root})`, `setExternalAgents(update)`,
   `probeExternalAgent(request)`, `setExternalAgentSecret`,
   `deleteExternalAgentSecret` and `allowExternalAgents(allow)` beside the
   models routes, as those are written.
2. Add six rows to the parity table.
3. Tests: each method sends its path, method and body, and decodes its answer.

**Verify:** `cd app && flutter test test/client test/route_parity_test.dart`
passes.

## Task 9: The Agents model

**Goal:** Settings' Agents section has its state and rules, with no widget.

**Files:** `app/lib/src/model/agents_model.dart`,
`app/test/model/agents_model_test.dart` (new).

**Steps:**

1. `fetch` answers three runs of rows, in this order: configured by title,
   detected by the order sent, allowed projects by path.
   - configured: the description is `problem` when there is one, else the command
     line; the value is `Ready` or `Needs attention`.
   - detected and installed: the value is `Found`; its description is the command's
     name. Not installed: the value is `Not installed`, and the description says
     which programs are missing.
   - project: the project's name and root, with the value `Allowed`.
   A 501 is the section's unavailable state, with
   `This daemon's marshal cannot run external agents yet.`
2. `persist` sends the one entry. A new custom agent's name is made from its label:
   lower-cased, other characters to dashes, trimmed, cut at 32, with `-2`, `-3`…
   when taken; `marshal` counts as taken. The answer is the row as the next
   `fetch` would give it.
3. A command is one field. It is split into a command and arguments on spaces, with
   double quotes keeping a space; an unclosed quote is refused: `Close the quote in
   the command.` Nothing else is shell syntax, and the note says so.
4. `test` sends the open edit whole, so an unsaved edit can be tested, and keeps
   the answer until the edit changes. A test that outlives the edit is dropped.
5. `remove` sends a null, and `revoke` a false permission. `setSecret` sends the
   value and forgets it: the model never holds one, and neither does the open edit.
   A secret is set on an agent that is saved; on one being added, its fields are
   offered after `Add`.
6. Tests: one for each rule above, named for it, among them
   `a daemon that cannot run external agents is unavailable`,
   `a saved agent keeps its place`, `two agents with one label get two names`,
   `a quoted argument keeps its space`, `an unclosed quote is refused`,
   `a test belongs to the edit it was made for`,
   `an unsaved edit can be tested`, `a secret is sent and not kept`,
   `an agent being added offers no secret yet`.

**Verify:** `cd app && flutter test test/model/agents_model_test.dart` passes.

## Task 10: Settings › Agents

**Goal:** the section draws Task 9's model, in every state.

**Files:** `app/lib/src/ui/settings/agents_section.dart` (new),
`settings_place.dart`, `placeholder.dart`, `app/lib/src/model/place.dart`,
`app/lib/main.dart`, `docs/studio-flutter/design-system.md`,
`docs/studio-flutter/f7-automations-library-settings.md`,
`app/test/support/screens.dart`, `app/test/ui/settings_agents_test.dart` (new).

Read `docs/studio-flutter/design-system.md` first. This task adds no kit
component.

**Steps:**

1. Add `agents` after `models` in `SettingsSectionKind` and, at the same index, in
   `settingsSections`. Its label is `Agents`. Comments that say "ten sections" say
   "eleven", and F7's list gains it with a pointer to this plan. An address names
   its section, so old links are unaffected.
2. Add a test that holds the two lists together:
   `the section names and kinds are one list`, comparing each kind's `name` with
   the name at its index. Nothing does today.
3. The section is a `SectionPage<AgentRow>`, with groups `Configured`,
   `On this machine` and `Allowed projects`, the subtitle
   `Other coding agents Marshal can run`, and the create action `Custom agent`.
4. A header box says, in this order and these words:
   - `Each agent signs in with its own program.`
   - `Marshal never sees your login. Sign in by running the agent's own command on
     this machine, then come back and test it.`
   - `Marshal answers an agent's permission requests with your rules. It is not a
     sandbox: an agent acts without asking wherever its own settings allow it.`
   And, when the host is not this machine, the host's name in place of
   `this machine`.
5. A **configured** row's detail:
   - `Field`s for Label and Command, with the note `A program and its arguments. It
     is not run by a shell.`
   - two menus, `While asking first` and `While acting`, listing the last test's
     modes. Before a test they are a pill with the stored mode, or `The agent's
     own`, and the tooltip `Test the agent to see its modes`. A mode the test did
     not list is shown with `not offered by this version`.
   - a `Field` for variables to pass, by name, separated by spaces, with the note
     `Only a short list of ordinary variables is passed otherwise. Values are set
     in your config file, and the Studio cannot read them.` and, when there are
     `envNames`, the names set there.
   - **Keys**, for an agent that takes them: a row for each of the catalog's `keys`
     and each stored name, `Set` or `Not set`, opening a write-only field as a
     provider's key does, with `Remove` once set. `Another variable` names one. The
     note: `Kept in this machine's keychain, given only to this agent, and never
     shown again.`, or `Kept in a file only you can read, …` when `keyStore` is
     `file`.
     For one that signs in by itself there is no field, and the words `Claude Agent
     signs in with claude itself. Marshal keeps nothing for it.`
   - `Test`: while it runs, `Testing`. Its answer says the name and version, the
     program it runs, and `Signed in` or, when it needs signing in, the agent's
     words and `Run <signIn> in a terminal on <host>, then test again.` A failure
     is its words. Each name in `missingEnv` is `<NAME> is not set for the daemon. A
     project's own shell may set it; a key kept here always reaches the agent.`
   - `Remove`, through `ConfirmAction`: `Sessions on it can still be read. They
     cannot run another turn.`
6. A **detected** row that is installed opens the same detail, filled from the
   catalog and unsaved, with `Add`. One that is not opens what is missing and where
   to install it from, as text to copy. For Claude it also says `Claude Code is
   yours: Marshal runs the copy you installed, and never changes it.`
7. A **project** row's detail says what the permission does, in D5's words, and has
   `Stop allowing`, through `ConfirmAction`.
8. Build it in `main.dart` beside the others, with its model in `_Settings`, per
   host. Register it in `screens.dart` with a fixture for each state: rows of all
   three kinds, loading, empty, stale, error, unavailable.
9. `empty` is `No agent was found on this machine. Add one by its command.`
10. Tests (`settings_agents_test.dart`): a found agent is added in two presses; a
    custom agent is added; a problem is shown on its row; a test's modes fill the
    menus; sign-in names the program and the host; no field shows a variable's
    value; a key is set, and the field is empty afterwards; Claude offers no key; removing asks first; a project's permission is taken back; an old daemon
    is unavailable; the header names another host.

**Verify:** `cd app && flutter test test/ui/settings_agents_test.dart
test/ui/settings_test.dart test/design_rules_test.dart test/tooltips_test.dart
test/states_test.dart test/overflow_test.dart test/contrast_test.dart
test/boundary_test.dart` passes.

## Task 11: The composer

**Goal:** a person starts work on an agent, and is asked the first time.

**Files:** `app/lib/src/model/new_work_model.dart`,
`app/lib/src/ui/new_work/project_composer.dart`, `new_work_dialog.dart`, and
their tests.

**Steps:**

1. `NewWorkRoutes.forProject` sets `agents` and `allowAgents` from the client.
   A route set with no `agents` shows no Agent chip.
2. The chips gain `Agent`, first. Its value is `Marshal`, or the project's default
   when the project's settings name one. Its menu is `Marshal` and every configured
   agent without a problem, by title. It is read in `load` and on a host or
   project change, beside the other lists; a failed read leaves `Marshal` alone
   with the note `This host's agents could not be read`, and is not a failure of
   the composer.
   Two entries with one title are told apart by their names in brackets.
3. A default that is missing or has a problem is the chip's value with
   ` (unavailable)` after it. Start is refused with `<name> is not available on
   <host>. Choose another agent.`
4. With an agent other than Marshal:
   - the Model chip's pill reads `The agent's own`;
   - a project that runs in a workspace refuses in the chip's note, before Start:
     `Runs on this machine only; this project's agents run in a workspace`;
   - Plan first is refused with `Plan first runs on its own agent. Choose Marshal
     here.` until plan 5.
5. The request carries `agent`: the entry's name, or `marshal` when Marshal was
   chosen over a default. It is absent when the chip still holds the default, so
   the bridge resolves it. `_requestIdFor`'s content includes it.
6. A refusal with the code `agent_not_allowed` sets `needsPermission` and is not a
   failure. The composer draws, in place, a `Box` holding the words and two
   `Btn`s, `Allow and start` as the primary:
   `Allow external agents in <project>?` /
   `<agent> reads this project's own agent settings and hooks, and runs on this
   machine as you. Allow it only in a project you trust.` The other is `Not now`. `allowAndStart` sends the permission and then the same request,
   with the same request id. A failed permission is its words, and starts nothing.
7. The other codes are failures, with the bridge's words. A code this build does
   not know is an ordinary failure.
8. Tests, model: the chip offers Marshal and what is configured; an entry with a
   problem is not offered; a project's default is selected; choosing Marshal over
   a default is sent; the default itself is not; a changed agent mints a new
   request id; a refused permission asks and is not a failure; allowing starts with
   the same request id; a failed permission starts nothing; a host change reads the
   new host's agents, and a slower earlier read is dropped; an unavailable default
   refuses; a workspace project refuses; Plan first refuses.
   Tests, widget: the question names the project and the agent; `Not now` keeps
   the draft; the chip is absent on a host with no route.

**Verify:** `cd app && flutter test test/model/new_work_model_test.dart
test/ui/new_work test/design_rules_test.dart test/tooltips_test.dart
test/overflow_test.dart` passes.

## Task 12: Threads and project defaults

**Goal:** a thread says which agent it runs on, and a project has a default.

**Files:** `app/lib/src/model/thread_ref.dart`, `project_model.dart`,
`app/lib/src/ui/thread/thread_header.dart`, `app/lib/src/ui/project/defaults_tab.dart`,
`docs/studio-flutter/design-system.md`, and their tests.

**Steps:**

1. `ThreadRef.agent` comes from `AgentStatus.externalAgent` and
   `SessionRow.externalAgent`, and is part of `==`, `hashCode` and nothing else.
2. `ThreadHeader`'s identity line has it after the kind word:
   `marshal  ›  Agent  ·  Claude Agent  ·  feat/x  ·  local`. Null adds nothing.
   The design system's line about the thread header says so. `ThreadRow` is
   unchanged: a row has no room for it, and its tooltip is the title.
3. `ProjectDraft` gains `agent`, read from and written to the settings as `mode`
   is, with `ProjectField.agent`. The Defaults tab's Agent defaults gain a row
   `Agent`, `The agent a new conversation starts on`, with Marshal and the host's
   configured agents, and the note `Recipes, schedules, watches, intake and the
   factory always use Marshal's own.` A stored name that is not configured is shown
   as it is, and kept by an unrelated save.
4. Tests: `an external agent is named in the header`, `Marshal's own adds nothing`,
   `a session row names its agent`, `a project's agent is saved`,
   `an unrelated save keeps an agent this host does not have`,
   `clearing the agent removes it`.

**Verify:** `cd app && flutter test test/model/thread_ref_test.dart
test/model/project_model_test.dart test/ui/thread/thread_header_test.dart
test/ui/project test/design_rules_test.dart test/overflow_test.dart` passes.

## Task 13: Documentation and the hands-on run

**Goal:** the documents are current, and a person has a list to check in a real
Studio.

**Files:** `docs/external-agents/README.md`, `docs/external-agents/design.md`,
`docs/external-agents/hands-on.md` (new), `AGENTS.md`, `docs/ARCHITECTURE.md`.

**Steps:**

1. `README.md`: adding an agent from the Studio, above plan 1's file example; what
   each refusal means; where permissions are kept.
2. `AGENTS.md`: in the web control plane's paragraph on projects, one sentence:
   Settings › Agents configures external agents on the host, and a person's own
   start may use one. `docs/ARCHITECTURE.md`: the routes.
3. `hands-on.md`: a table the user fills in, every result `not run`, with a Claude
   install that was made as `live-check.md` says:
   1. Settings › Agents finds Claude, and adds it in two presses.
   2. Signed out of `claude`, Test says so, names `claude` and the host. Signed in,
      it says so.
   3. With `claude` renamed away, the row needs attention, a turn is refused, and
      **no other copy runs**: `ps` shows no `claude` process.
   4. The first start in a project asks. `Not now` keeps the draft. `Allow and
      start` starts one agent, not two.
   5. The thread's header names Claude Agent. An edit shows a diff; a command shows
      its output; an ask is answered in the thread and in Needs you.
   6. Ask mode refuses a write. A denied command is refused in Act.
   7. Stop stops it. Restarting the daemon resumes it.
   8. The TUI, opened on it from the fleet, names it.
   9. A recipe in a project whose default is Claude runs on Marshal's own.
   10. The same from a browser on another machine, through the proxy, with the
       header naming the host.
   11. Gemini with a key set in Settings runs from an **installed** daemon, with
       nothing exported, and the keychain does not ask. Rebuild unsigned and
       restart: it asks, once. Set up `scripts/dev-sign.sh` and rebuild twice: it
       does not ask the second time. With `agent_keys = "file"` it never asks. The key is in no log, no config file and no `ps`.
   12. At 390 pixels, Settings › Agents and the question fit.
   13. Removing the agent: its thread still reads, and a new turn is refused by
       name.

**Verify:** every path the documents name exists, and `git diff --check` is clean.

## Task 14: Signing a development build

**Goal:** on a Mac, rebuilding does not make the keychain ask again.

**Files:** `scripts/dev-sign.sh` (new), `scripts/dev-daemon.sh`, `docs/dev-loop.md`.

**Steps:**

1. `scripts/dev-sign.sh setup` (macOS only; elsewhere it says so and exits 0) makes
   a keychain of its own, `~/Library/Keychains/marshal-dev.keychain-db`, with a
   random password kept in `<data dir>/dev-sign/password`, 0600 in a 0700 directory.
   It creates a self-signed code-signing certificate for ten years, named
   `Marshal development`, imports it for `/usr/bin/codesign`, and sets the key's
   partition list, all in that keychain. It does not add the keychain to the search
   list and does not change the login keychain. Run again, it changes nothing.
2. `scripts/dev-sign.sh sign FILE ID` unlocks that keychain and runs `codesign -f
   -s <identity hash> --keychain <keychain> -i ID FILE`.
   `scripts/dev-sign.sh remove` deletes the keychain and the password.
3. `dev-daemon.sh`, after its build, signs `./marshal` as `dev.marshal.marshal` and
   `./webbridge` as `dev.marshal.webbridge` when setup was done. A failure to sign
   is a warning: the build is kept, and the keychain will ask.
4. `docs/dev-loop.md` explains it: what it makes, how to undo it, that the identity
   is this machine's alone and says nothing about who built a program, that setup
   is never run by itself, and the file as the other way out.

**Verify:** `bash -n scripts/dev-sign.sh scripts/dev-daemon.sh`, and `shellcheck` on
both where it is installed. On Linux, `scripts/dev-sign.sh setup` exits 0 and makes
nothing. The macOS run is `hands-on.md`'s row 11.

Parallel-safe with: every task but 2.

## Final verification

From the repository root, with `CGO_ENABLED=1` and `TMPDIR=/private/tmp`:

1. `gofmt -l .` and `dart format --set-exit-if-changed app/lib app/test` print
   nothing this branch changed. The generated module is formatted as its test
   expects.
2. `go vet ./...`
3. `scripts/test.sh`
4. `cd app && flutter analyze && flutter test`
5. `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -count=1`
6. `go test ./web/bridge -run TestWebIsStdlibOnly -count=1` and
   `go test ./internal/app/tui -run TestTUIStaysOnTheClientSeam -count=1`
7. `cd app && flutter build web --base-href / --no-web-resources-cdn --output
   ../share/marshal/studio`, in a checkout that can take the output.

**Mutation checks.** For each, make the change, see the named test fail, and put
it back:

| Change | Test |
|---|---|
| the keychain stops trusting the writer | `TestTheKeychainTrustsTheProgramThatWrote` |
| a failed keychain opens the file | `TestNothingFallsBackToTheFile` |
| `Values` does not register a secret | `TestASecretIsRedacted` |
| `TakesSecrets` checks the entry's name only | `TestACustomEntryForClaudeTakesNoSecret` |
| the secret's name is saved before its value | `TestASecretIsStoredBeforeItIsNamed` |
| `config/external_agents` encodes `Env` | `TestExternalAgentsListsNamesNotValues` |
| the allow method is registered on a viewer | `TestAViewerCannotAllow` |
| `checkSpawnAgent` runs after `SpawnClaimed` | `TestARefusedSpawnClaimsNothing` |
| `checkSpawnAgent` skips the permission | `TestASpawnIsRefusedForAMissingPermission` |
| `Submit` sets `Agent` from the project | `TestAutomationsIgnoreTheProjectsAgent` |
| the digest's `Agent` drops `omitempty` | `TestASpawnWithNoAgentKeepsItsDigest` |
| Claude's catalog entry has no `Program` | `TestClaudeRunsTheUsersOwnProgram` |
| the probe sends a prompt | `TestAProbeSendsNoPrompt` |
| `allowAndStart` mints a request id | `allowing starts with the same request id` |

**Reviewer's notes.** Task 7 decides what a person's press runs, and Task 4 is the
only place a client can write a command, give a permission or set a secret. Task 2
is the only place one is read. Task 10's words about
sign-in and about what is not a sandbox are part of the feature.
