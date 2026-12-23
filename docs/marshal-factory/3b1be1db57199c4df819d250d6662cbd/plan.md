# Factory skill 3: marshal mcp setup — implementation plan

**Goal:** `marshal mcp setup claude-code` and `marshal mcp setup antigravity` connect an agent and install the skill.
**Spec:** [feature-spec.md](../feature-spec.md) (D8-D10, D12), included as the submission's spec.
**Factory key:** `factory-skill-setup`
**Needs:** `factory-skill-content`, for `agentskill.Files`.
**Authored against:** `main` at `6ba82eeaa`, with the names `factory-skill-content` creates.

## Non-goals

- Connecting to a daemon on another machine, and removing a client.
- Changing a grant that exists, or an MCP entry that a person wrote differently.

## Assumptions (verified at the base)

- `cmd/marshal/main.go` dispatches `mcp` to `runMCP(ctx, args[1:], stdin, stdout, stderr)`; `cmd/marshal/mcp.go`
  parses its flags and uses `readCredentialFile`, `mcpClientFor(path)` and `config.DaemonSocketPath(home)`.
- The daemon's socket serves the owner's routes without a credential: `GET /api/projects` (entries with `id` and
  `root`), `POST /api/clients` (`contract.CreateClientRequest` to `contract.CreateClientResult`),
  `DELETE /api/clients/{id}`, and `GET` and `PUT /api/clients/{clientId}/factory-grants/{projectId}`
  (`contract.FactoryGrantState`, `contract.PutGrantRequest`). A `PUT` that names an old version answers 409.
- `internal/daemon/client.go`: `Client` has `http` and `host`, and `PostMCP(ctx, credential, body)`.
  `cmd/marshal` already imports `web/bridge/contract`.
- `config.UserDir(home)` is the config directory.
- Claude Code registers a server with `claude mcp add --scope user <name> -- <command> [args]`, and
  `claude mcp get <name>` exits non-zero when there is none. Its user skills are in `~/.claude/skills/<name>/`, or
  under `$CLAUDE_CONFIG_DIR`.
- Antigravity reads servers from `~/.gemini/config/mcp_config.json`, under `mcpServers`, and user skills from
  `~/.gemini/config/skills/<name>/`.

## Contracts

```go
// internal/daemon/owner.go

// OwnerJSON issues one of the daemon owner's requests and decodes a 2xx answer
// into out, which may be nil. Any other status is an *OwnerError.
func (c *Client) OwnerJSON(ctx context.Context, method, path string, in, out any) error

// OwnerError is a refusal: its status and the daemon's own words.
type OwnerError struct {
	Status int
	Detail string
}

func (e *OwnerError) Error() string

// internal/agentsetup/agentsetup.go

// Agent is one agent this package can connect.
type Agent string

const (
	ClaudeCode  Agent = "claude-code"
	Antigravity Agent = "antigravity"
)

// ParseAgent answers the agent a name means, or an error that lists them.
func ParseAgent(name string) (Agent, error)

// Daemon is what setup asks of the daemon; *daemon.Client satisfies it.
type Daemon interface {
	OwnerJSON(ctx context.Context, method, path string, in, out any) error
	PostMCP(ctx context.Context, credential string, body []byte) (int, []byte, error)
}

// Options are one run's inputs. Every path is absolute.
type Options struct {
	Agent       Agent
	Home        string
	ConfigDir   string // config.UserDir(home)
	ClaudeDir   string // $CLAUDE_CONFIG_DIR, or ~/.claude
	ProjectRoot string // the checkout's git root
	Marshal     string // the command an agent runs
	Force       bool   // replace a skill that was edited by hand
	// Run runs a program without a shell and answers its combined output.
	Run func(ctx context.Context, name string, args ...string) (string, error)
}

// Step is one change setup will make, in words, and the function that makes it.
type Step struct {
	Words string
	Apply func(ctx context.Context) error
}

// Plan reads the present state and answers the changes still needed, in order.
// It changes nothing. No steps means that everything is in place. Notes are
// things the person must know or do that setup does not do for them.
func Plan(ctx context.Context, d Daemon, o Options) (steps []Step, notes []string, err error)

// clientRecord is saved beside the credential, so a later run knows which
// client it belongs to. It holds no secret.
type clientRecord struct {
	ClientID string `json:"clientId"`
	Name     string `json:"name"`
}

// cmd/marshal/mcp_setup.go

// runMCPSetup implements `marshal mcp setup AGENT [--print] [--yes] [--force]`.
func runMCPSetup(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error
```

## Task 1: the owner's requests

**Goal:** the daemon client can issue the client and grant requests.

**Files:** `internal/daemon/owner.go` (new), `internal/daemon/owner_test.go` (new).

**Steps:** write `OwnerJSON` after `marshalAccessDo`'s pattern: no credential, the answer limited to 1 MiB, and the
error text from an `{"error": …}` body when there is one, otherwise the status text.

**Tests:** `TestOwnerJSONDecodes`, `TestOwnerJSONRefusalCarriesTheDaemonsWords`, `TestOwnerJSONNoContent`.

**Verify:** `go test ./internal/daemon -run OwnerJSON -count=1` passes.

## Task 2: the credential and the grant

**Goal:** `Plan` answers the steps that give this project a working client.

**Files:** `internal/agentsetup/agentsetup.go`, `internal/agentsetup/client.go` (new),
`internal/agentsetup/client_test.go` (new).

**Steps:**

1. Find the project whose `root` equals `ProjectRoot` in `GET /api/projects`. When there is none, return an error that
   says to open the project in Marshal once and run the command again.
2. The credential is `<ConfigDir>/mcp/<agent>.credential` and the record `<ConfigDir>/mcp/<agent>.client.json`.
3. **No credential file:** one step. The order matters, because the token is answered once:
   create the `mcp` folder with mode 0700; create the client, named after the agent and the host name; write the
   credential to a temporary file made with mode 0600, and rename it into place; write the record. When the
   credential cannot be saved, delete the client that was made, and return the error. Never print the token.
4. **Then the grant,** when a record exists or will exist: read the grant state. If the project has none of the
   capabilities, add a step that puts `Read`, `CreateDraft` and `EditDraft`, with `ApprovalAuthority` `none`, at the
   version read. If it has any capability, leave it as it is; when it lacks one of the three, add a note that says so.
   A 409 is read again once.
5. **A credential with no record** was made by hand. Call `factory_projects` with it over `PostMCP`, sending
   `initialize` first. If the project is listed, there is no step. If not, add a note: give this client the project
   in the Studio under Settings, Access. Never replace the credential.

**Tests:** against an `httptest` daemon:

- `TestFirstRunCreatesClientAndGrant`: the files have modes 0600 and 0600, the grant has exactly three
  capabilities, and no step's words contain the token.
- `TestSecondRunHasNoSteps`.
- `TestSecondProjectAddsOnlyAGrant`.
- `TestExistingGrantIsNotChanged`: a wider grant and a narrower one are both left, and the narrower one has a note.
- `TestHandMadeCredentialIsKept`.
- `TestFailedSaveDeletesTheClient`.

**Verify:** `go test ./internal/agentsetup -count=1` passes.

## Task 3: the agent's server entry and the skill

**Goal:** `Plan` also registers the server and installs the skill.

**Files:** `internal/agentsetup/register.go` (new), `internal/agentsetup/skill.go` (new),
`internal/agentsetup/register_test.go` (new), `internal/agentsetup/skill_test.go` (new).

**Steps:**

1. **Claude Code:** when `claude mcp get marshal` fails, add a step that runs `claude mcp add --scope user marshal --
   <Marshal> mcp --credential-file <credential>`. When it succeeds and its output does not name the credential file,
   leave it and add a note. When `claude` is not found, add a note with the command to run.
2. **Antigravity:** decode `mcp_config.json` into `map[string]json.RawMessage`, and its `mcpServers` the same way, so
   that nothing unknown is lost. When there is no `marshal` entry, add a step that writes one. Write to a temporary
   file in the same folder with the original's mode, and rename it. A missing file starts as an empty object. A file
   that does not decode is an error that names it, and is not changed. A `marshal` entry that names another
   credential is left, with a note.
3. **The skill:** compare `agentskill.Files()` with the installed folder. When they differ or it is missing, add a
   step that writes the files, and a `.marshal-skill` file with a SHA-256 of each. When an installed file matches
   neither the new text nor the recorded hash, a person edited it: without `Force`, change nothing in the folder and
   add a note that names the file and `--force`. Never remove a file this package did not write.

**Tests:**

- `TestAntigravityKeepsOtherServersAndFields`, `TestAntigravityBadJSONIsUntouched`,
  `TestAntigravityMissingFile`.
- `TestClaudeRegistersOnce`, `TestClaudeOtherEntryIsLeft`, `TestClaudeNotInstalledIsANote`, with a fake `Run`.
- `TestSkillInstallsAndUpdates`, `TestEditedSkillIsKept`, `TestForceReplacesEditedSkill`,
  `TestExtraFilesAreKept`.

**Verify:** `go test ./internal/agentsetup -count=1` passes.

## Task 4: the command

**Goal:** a person can run it.

**Files:** `cmd/marshal/mcp_setup.go` (new), `cmd/marshal/mcp_setup_test.go` (new), `cmd/marshal/mcp.go`.

**Steps:**

1. In `runMCP`, before the flags are parsed, send `setup` as the first argument to `runMCPSetup`. This comes first
   because the relay refuses any positional argument.
2. Find the git root of the working directory. Outside a repository, return an error that says to run it in the
   project.
3. For the command an agent runs, use the `marshal` on `PATH` when it is the same file as this program, and
   `os.Executable` otherwise. A package manager's versioned path would stop working after an update.
4. Print each step's words and each note. With no steps, print "Everything is already set up." and the notes. With
   `--print`, stop there. Otherwise ask `Make these changes? [y/N]`, and accept `y` or `yes`; `--yes` skips the
   question. When stdin ends without an answer, change nothing and say so.
5. Apply the steps in order and stop at the first error, saying which steps were done. At the end, say to restart the
   agent.

**Tests:** `TestSetupPrintChangesNothing`, `TestSetupAsksAndHonoursNo`, `TestSetupNoAnswerChangesNothing`,
`TestSetupOutsideARepository`, `TestSetupStopsAtTheFirstError`, `TestRelayStillRefusesArguments`.

**Verify:** `go test ./cmd/marshal -run 'Setup|MCP|Relay' -count=1` passes.

## Task 5: document it

**Goal:** the documentation leads with the command.

**Files:** `docs/dev-loop.md`, `docs/DEPLOYMENT.md`, `AGENTS.md`, `docs/ARCHITECTURE.md`.

**Steps:** in "Pointing an MCP client at the daemon" and in "MCP clients", put the command first and keep the manual
steps for other agents and other machines. In `AGENTS.md`, extend the `mcp` entry in the list of subcommands, and add
`internal/agentsetup/` to the map in both `AGENTS.md` and `docs/ARCHITECTURE.md`: "connects an outside agent to the
factory: its client, its server entry and the marshal-factory skill".

**Verify:** `git grep -n "mcp setup" AGENTS.md docs/dev-loop.md docs/DEPLOYMENT.md` answers all three files.

## Final verification

```bash
gofmt -l cmd internal | (! grep .)
go vet ./cmd/... ./internal/agentsetup/... ./internal/daemon/...
go test ./cmd/marshal ./internal/agentsetup/... ./internal/agentskill/... ./internal/daemon -count=1
```
