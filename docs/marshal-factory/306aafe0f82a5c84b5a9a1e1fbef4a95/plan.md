# Antigravity 1: the agent, held to Marshal's rules

**Goal:** a person adds Antigravity, signs in once, and runs conversations on it, with Marshal deciding every tool it uses.
**Spec:** `docs/antigravity/feature-spec.md` (G1, G2, G7), whose trial section is the evidence for every wire shape here.
**Factory key:** `antigravity-1`
**Needs:** none
**Base commit:** `2d04e33421684b8edfade051af81250da264e698`
**Non-goals:** the factory's routes and usage (plan 2); threads (plan 3); Gemini CLI; installing `agy`.

**Assumptions, verified at the base:**

- `Catalog()` (`internal/extagent/catalog.go`) is the list of known agents. `CatalogFor(command)` finds one by its command.
- `rawInputCommand` (`internal/extagent/transcript.go`) reads only `command`. A call with no command becomes `unseenCall` (`permit.go`), which a person is asked about.
- `toolName(kind, meta)` (`limits.go`) names a tool for the `claude` kind only. `marshalPermission` (`engine.go`) answers a request for one of Marshal's own tools by that name.
- `Server.serverParams` (`server.go`) names Marshal's server `ThreadServer`, which is `marshal`.
- `keyOf` (`engine.go`) keys a process by its command, arguments and environment, and `spec` builds what is started.
- `ExternalAgentAccountDir` and `resolveExternalAgentAccount` (`internal/app/config/types.go`) move a sign-in by a variable, for `claude` only. `runAgentsLogin` and `runAgentsAccount` (`cmd/marshal/agents.go`) and `SetExternalAgentAccount` (`internal/acp/external_agents.go`) use them.
- `applyOptions` sends choices in the order the agent lists its options, and Antigravity lists `model` before `thought_level`.

No test here starts a real `agy` or needs an account. Commit each task with the subject `antigravity-1: task N — <title>` and the trailer `Plan-step: N`.

## Contracts

```go
// internal/app/config/types.go

// ExternalAgentConfig gains:
//   // Dir is the absolute folder that holds the agent's own sign-in, for an
//   // agent Marshal runs from a folder of its own. Empty for any other.
//   Dir string `toml:"dir,omitempty" json:"-"`

// ExternalAgentOwnFolder says the agent runs from a folder of Marshal's, given
// as an argument: true for agy.
func ExternalAgentOwnFolder(a ExternalAgentConfig) bool

// ExternalAgentMainAccount is the folder name of such an agent's own sign-in,
// so no added account may take it.
const ExternalAgentMainAccount = "main"
```

```go
// internal/extagent/folder.go (new)

// folderArgs are the arguments that make the agent use cfg.Dir, nil for an
// agent with no folder of its own: "--gemini-dir", <dir>/.gemini.
func folderArgs(cfg config.ExternalAgentConfig) []string

// PrepareFolder makes cfg.Dir ready for a start: it exists, only the user can
// open it, and its settings are Marshal's. It does nothing for an agent with
// no folder of its own.
func PrepareFolder(cfg config.ExternalAgentConfig) error

// ErrFolder refuses a start whose folder could not be made ready.
var ErrFolder = errors.New("external agent: its folder is not ready")

// SignInCommand is the program and arguments that sign the agent in.
func SignInCommand(known Known, cfg config.ExternalAgentConfig) (program string, args []string)
```

The settings `PrepareFolder` keeps in `<dir>/.gemini/antigravity-cli/settings.json`:

```json
{"toolPermission": "strict", "allowNonWorkspaceAccess": false, "permissions": {}}
```

The catalog entry, after Claude's:

```go
{
	ID:        "antigravity",
	Title:     "Antigravity",
	Command:   "agy",
	Args:      []string{"acp"},
	AskMode:   "default",
	ActMode:   "default",
	OwnSignIn: true,
	SignIn:    "agy acp --login",
	Docs:      "https://antigravity.google/docs/cli",
},
```

## Task 1: Read its commands

**Goal:** Marshal's rules judge an Antigravity command as they judge any other.
**Files:** `internal/extagent/transcript.go`, `internal/extagent/transcript_test.go`, `internal/extagent/permit_test.go`

**Steps:**

1. `rawInputCommand` answers `command`, and when that is absent, `CommandLine`. A value that is not a string counts as absent. When both are present and differ, answer nothing, so a person is asked.

**Tests:**

- `TestRawInputCommandReadsCommandLine`, with the exact `rawInput` in the spec, and the case of two that differ.
- `TestADeniedCommandLineIsRefused`: a configured deny of `touch b.txt` refuses the request without asking.
- `TestACallWithNoCommandStillAsks`.

**Verify:** `go test ./internal/extagent -run 'Command|Permi'`

## Task 2: A folder of its own

**Goal:** it starts only from Marshal's folder, with strict settings.
**Files:** `internal/app/config/types.go`, `internal/app/config/external_agents_test.go`, `internal/extagent/catalog.go`, `internal/extagent/folder.go`, `internal/extagent/engine.go`, `internal/extagent/probe.go`, new `internal/extagent/folder_test.go`, `internal/extagent/engine_test.go`

**Steps:**

1. Add the catalog entry, `Dir` and `ExternalAgentOwnFolder`. An entry whose agent needs a folder and has no absolute `Dir` is refused by `Config.ExternalAgent` with a sentence that names `marshal agents login`.
2. For an account of such an agent, `resolveExternalAgentAccount` sets `Dir` to the account's folder and no variable. The checks that an agent can have accounts accept either form.
3. `PrepareFolder` creates the folders with mode 0700. It reads the settings and rewrites them when any of the three keys differs, keeping the others, through a temporary file and a rename. A file that is not a JSON object is replaced. A symbolic link anywhere from `Dir` down to the settings is refused.
4. `spec` calls `PrepareFolder` just before a process is started, and adds `folderArgs` after the entry's arguments. A failure refuses the turn. `keyOf` includes the folder, so a changed one starts a new process. `Probe` does both too.
5. An entry of this kind whose arguments hold `--dangerously-skip-permissions`, `--gemini-dir`, `--gemini_dir`, `--app-data-dir` or `--app_data_dir`, also written with `=`, is refused by `Config.ExternalAgent`. So is `auto` for either mode.

**Tests:**

- `TestAntigravityStartsFromItsFolder`: the exact arguments of the process started.
- `TestPrepareFolderWritesStrictSettings`, and that a saved `permissions.allow` is removed and an unknown key kept.
- `TestPrepareFolderRefusesALink`.
- `TestAFolderThatIsNotReadyRefusesTheTurn`: nothing is started.
- `TestAntigravityWithoutAFolderIsRefused`, `TestAntigravityRefusesItsUnsafeArguments`.
- `TestAnAccountOfAntigravityUsesItsOwnFolder`.

**Verify:** `go test ./internal/extagent ./internal/app/config`

## Task 3: Marshal's own tools

**Goal:** a call of Marshal's tools is known for what it is, and no other server can pass for it.
**Files:** `internal/extagent/limits.go`, `internal/extagent/server.go`, `internal/extagent/transcript.go`, `internal/extagent/engine.go`, `internal/extagent/permit.go`, their tests

**Steps:**

1. For this agent, name Marshal's server `marshal-` and eight random hexadecimal digits, made for each engine and used for the session's whole life in that process. Claude's name does not change. A project can define a server called `marshal`, and Antigravity then renames the client's, so a fixed name proves nothing here.
2. Read the tool's name for this agent from the update itself: `name`, and for `call_mcp_tool` the `ServerName` and `ToolName` in `rawInput`. When the server is exactly this engine's, the name is `mcp__marshal__<tool>`, which the rest of the code already knows. Any other server's call stays an ordinary call that a person is asked about, titled with its server and tool.
3. In `permission`, allow a `read` whose one location is inside `<Dir>/.gemini/antigravity-cli/mcp/<this engine's server>/` and is not a link. It is how the agent reads the tool's description.
4. `update_steps` calls carry the agent's own list. Show them as the session's plan when they decode as `{"steps":[{"status","title"}]}`, with `done` read as completed.

**Tests:**

- `TestMarshalsToolIsKnownForAntigravity`, with the exact body in the spec.
- `TestAProjectServerCalledMarshalIsNotMarshals`: the person is asked.
- `TestReadingAToolsDescriptionIsAllowed`, and a path beside that folder is not.
- `TestAntigravityStepsAreThePlan`.

**Verify:** `go test ./internal/extagent`

## Task 4: Add it and sign in

**Goal:** the Studio's *Add* and one command are all a person needs.
**Files:** `internal/acp/external_agents.go`, `internal/acp/external_agents_test.go`, `cmd/marshal/agents.go`, `cmd/marshal/agents_test.go`

**Steps:**

1. `SetExternalAgents` sets `Dir` to `ExternalAgentAccountPath(home, <entry name>, "main")` for an entry that needs a folder and has none, and makes it with mode 0700. A `dir` sent by a client is ignored. Removing the entry leaves the folder, as removing an account does.
2. `marshal agents login antigravity [account]` prepares the folder and runs `SignInCommand`: `agy acp --login --gemini-dir <dir>/.gemini`. Its input and output stay the terminal's. An entry that is not added yet is refused with the way to add it.
3. An added account cannot be named `main` for an agent of this kind.
4. The test of an agent that needs its sign-in says `Sign in with: marshal agents login antigravity`. `agy` answers `session/new` with code -32000 and `Authentication required`.

**Tests:** `TestAddingAntigravityGivesItAFolder`, `TestAClientCannotChooseTheFolder`, `TestLoginRunsAntigravitysSignIn` with a stand-in program that records its arguments, `TestMainIsNotAnAccountName`, `TestProbeNamesTheSignInCommand`.

**Verify:** `go test ./internal/acp ./cmd/marshal -run 'Agent|Login'`

## Task 5: The opt-in check and the documents

**Files:** `internal/extagent/live_integration_test.go`, `docs/external-agents/live-check.md`, `docs/external-agents/README.md`, `docs/ARCHITECTURE.md` when it lists the agents

**Steps:**

1. Let `TestLiveAgent` take a folder from `MARSHAL_EXTAGENT_DIR` and a model and thinking level from two more variables. Its row 5 must read only the messages of its own turn: today it also passes on row 3's refusal.
2. In `live-check.md`, add the command for Antigravity and a column filled from the spec's trial, with the version. Leave a row `not run` where the trial did not cover it.
3. In `README.md`, describe G1, G2 and G7: its own folder and sign-in, strict settings, and that servers in a project's `.agents/mcp_config.json` start with it, so it should only be allowed in a project whose files are trusted.

**Verify:** `go vet -tags integration ./internal/extagent`

## Final verification

- `gofmt -l internal cmd` prints nothing; `go vet ./...` is clean.
- `go test ./internal/extagent/... ./internal/acp/... ./internal/app/... ./cmd/marshal/...`

## Integration note

A person runs the opt-in check on a signed-in machine before this is relied on. Workers must not run it, and must not start `agy`.
