# External agents plan 3: install from the ACP registry — implementation plan

Date: 2026-12-01. Status: approved 2026-12-01.

Base: `main` at `58ca1a9a`, with [plan 1](2026-12-01-ea-1-engine-plan.md) and
[plan 2](2026-12-01-ea-2-studio-plan.md) applied first.

Design: [design.md](../design.md), D1, D2, D7 and D8. Planning settled these, and
design.md records them:

- **Marshal installs only what it can check.** An entry is installable when it has a
  `binary` for this machine with a `sha256`, and is not ruled out below. Everything
  else is listed with what to run by hand. An `npx` or `uvx` entry resolves code
  each time it starts, so Marshal neither runs nor installs one.
- **What a checksum proves.** It comes from the same file as the address, so it
  catches a download that is not the one the registry named: a changed release, a
  broken transfer, a compromised download host. It does not catch a compromised
  registry. The confirmation names the publisher and the address for that reason,
  and the words do not say "verified".
- **Claude is never installed** (D8), and neither is an archive that carries a
  program some agent signs in with by itself. The second rule is checked on the
  unpacked files, not on the entry's name.
- **Nothing is fetched until a person asks.** No background refresh, no update
  check at startup, no request when Settings is opened. Browsing fetches, and says
  from where.
- **A person confirms one exact thing.** The install request carries the version,
  the address and the checksum that were shown. If the registry has changed since,
  it is refused and shown again.
- **Updates are offered and never applied by themselves.** The previous version is
  kept, and one press goes back to it. Several agents update themselves; Marshal
  cannot stop that, and says when an installed file is no longer the one it put
  there.
- **An installed agent is an ordinary entry.** Nothing in the config marks it. Its
  directory holds the record of what was installed.

**How this plan is written.** As plans 1 and 2: prose steps, pinned names, Contracts
hold declarations only, and "as `X` does" means `X` is the model to copy.

## Goal

- From Settings › Agents, a person browses the ACP registry on a host, reads what an
  agent is and who publishes it, and installs it there with one confirmation.
- It becomes a configured agent, ready to test, and to update, roll back or remove.
- A download that is not what was confirmed leaves nothing behind.

## Non-goals

- Running `npx`, `uvx`, `npm`, `pip` or any package manager.
- Windows. The daemon does not run there.
- Verifying a publisher's code signature, or scanning a program.
- Any registry but ACP's, and any URL a person types.
- Installing from the TUI or the command line.
- Automatic updates.

## Evidence

Read on 2026-12-01 from
`https://cdn.agentclientprotocol.com/registry/v1/latest/registry.json`, version
1.0.0, 75 KB, answered with an `ETag` and `Cache-Control: max-age=300`.

- 46 agents. 24 have a `binary`; 143 targets in all, 106 with a `sha256` (all 64
  hex digits) and 37 without. On `darwin-aarch64`, 17 of 24 have one.
- A target is `archive`, `cmd`, and optionally `args`, `env` and `sha256`. Platforms
  are `darwin-aarch64`, `darwin-x86_64`, `linux-aarch64`, `linux-x86_64`, each Linux
  one sometimes with `-musl`, and Windows.
- Archives are `tar.gz` (84), `zip` (43), `tar.bz2` (6), and 10 that are the program
  itself. `cmd` may name a file several directories down, inside a macOS `.app`, or
  hold a `+` or spaces. One address is a query string with no file name, so a
  format is read from the bytes and not from the name.
- Sizes on `darwin-aarch64` run from 10 MB to 456 MB. Every address is HTTPS. Most
  redirect once or twice, from `github.com` to
  `release-assets.githubusercontent.com`.
- Two archives were downloaded and hashed (goose, tar.bz2, 49 MB; sigit, tar.gz,
  36 MB). Both matched, and neither was run.
- `env` can set a variable the agent needs (`MUSE_EXPERIMENTAL_ACP`,
  `AUGMENT_DISABLE_AUTO_UPDATE`). It is the registry's text, so it is limited as
  plan 2 limits a secret's name.
- Licenses include proprietary ones, each with a `license_url`.

## Assumptions

- **Plan 2's seams.** `ConfigManager`'s external-agent methods, `Catalog`, `Probe`,
  `AgentsModel`, the Agents section, and the rule that a viewer connection is
  refused every one of them.
- **The control child does the work.** It runs on the daemon's machine and holds the
  user's config. A bridge's forward carries the same calls to another host, so an
  agent is installed on the host whose Settings are open.
- **`os.Root`** (Go 1.24; this module is 1.26) opens, creates and links inside one
  directory and refuses a path or a link that leaves it.
- **File locks.** `internal/worktree/targetlock*.go` is the model for a lock held by
  one process on one machine, failing closed where there is none.
- **A child may be restarted** at an idle moment (`web/bridge/selfrestart.go`), which
  ends an install in flight. Staged files are outside the installed tree, so a lost
  install loses only its download.
- **Plan 1's engine** restarts an agent's process at the next turn when its command
  changes, so an update reaches a session without touching it.
- The data directory is `config.DataDir(home)`.

## Contracts

```go
// internal/agentregistry/registry.go (new package)

const URL = "https://cdn.agentclientprotocol.com/registry/v1/latest/registry.json"

type Registry struct {
	Version   string
	FetchedAt time.Time
	Agents    []Entry // by name, case folded
}

type Entry struct {
	ID, Name, Version, Description string
	Repository, Website            string
	Authors                        []string
	License, LicenseURL            string
	Binary                         map[string]Target // by platform
	Npx, Uvx                       *Package
}

type Target struct {
	Archive string
	Cmd     string
	Args    []string
	Env     map[string]string
	SHA256  string
}

type Package struct {
	Name string
	Args []string
	Env  map[string]string
}

// Parse reads a registry. An entry it cannot read is left out and counted; a
// registry of another major version is an error.
func Parse(data []byte) (r Registry, skipped int, err error)

// Client fetches and caches the registry.
type Client struct{ /* unexported */ }

func NewClient(dir string, httpClient *http.Client, now func() time.Time) *Client

// Cached is the last registry fetched; ok is false when there is none.
func (c *Client) Cached() (r Registry, ok bool, err error)

// Fetch asks for a newer one and answers it, or the cached one unchanged.
func (c *Client) Fetch(ctx context.Context) (Registry, error)
```

```go
// internal/agentregistry/platform.go (new)

// Platforms is this machine's platform names, best first: on Linux the musl or the
// glibc name, and never both.
func Platforms() []string

// Availability is whether an entry can be installed here, and why not.
type Availability string

const (
	Installable    Availability = "installable"
	NoBuild        Availability = "no_build"        // none for this machine
	NoChecksum     Availability = "no_checksum"
	ByHand         Availability = "by_hand"         // npx or uvx only
	SignsInItself  Availability = "signs_in_itself" // D8
)

// Available answers the target to install, when there is one.
func Available(e Entry, platforms []string) (Target, Availability)
```

```go
// internal/agentregistry/install.go (new)

// Request is the one thing a person confirmed.
type Request struct {
	ID, Version, Archive, SHA256 string
}

// Record is marshal-install.json in an installed version's directory.
type Record struct {
	ID, Version, Archive, SHA256 string
	Cmd                          string // relative, slash-separated
	CmdSHA256                    string // the program as it was unpacked
	InstalledAt                  time.Time
}

type Progress struct {
	ID, Version string
	State       string // downloading, checking, unpacking, done, failed, cancelled
	Received    int64
	Total       int64 // 0 when the server did not say
	Error       string
}

type Installer struct{ /* unexported */ }

// Limits bound a download and what it unpacks to.
type Limits struct {
	Archive, Unpacked, FreeAfter int64
	Files                        int
	Download                     time.Duration
}

func DefaultLimits() Limits // 1 GiB, 3 GiB, 1 GiB left free; 50 000; 30 minutes

// NewInstaller installs under dir. client dials no private address.
func NewInstaller(dir string, client *http.Client, limits Limits, now func() time.Time) *Installer

// Install runs one install to its end, reporting to progress. It answers the
// record, and the directory it is in.
func (i *Installer) Install(ctx context.Context, req Request, t Target, progress func(Progress)) (Record, string, error)

// Installed answers the record a command belongs to; ok is false for a command
// that is not under dir.
func (i *Installer) Installed(command string) (rec Record, root string, ok bool)

// Versions are the installed versions of id, newest install first.
func (i *Installer) Versions(id string) ([]Record, error)

// Changed reports whether an installed program is no longer what was unpacked.
func (i *Installer) Changed(rec Record) (bool, error)

// Remove deletes one installed version. Prune keeps keep and the newest other.
func (i *Installer) Remove(id, version string) error
func (i *Installer) Prune(id, keep string) error

var (
	ErrBusy     = errors.New("agent registry: another install is running")
	ErrChanged  = errors.New("agent registry: the registry changed since it was shown")
	ErrChecksum = errors.New("agent registry: the download is not the one that was confirmed")
	ErrUnsafe   = errors.New("agent registry: the archive is not safe to unpack")
	ErrNoSpace  = errors.New("agent registry: not enough free space")
	ErrProgram  = errors.New("agent registry: the archive carries a program this machine's user installs")
)
```

```go
// web/bridge/contract/agentregistry.go (new)

type RegistryState string // Availability's values, plus "installed" and "update"

type RegistryAgent struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Version     string        `json:"version"`
	Description string        `json:"description,omitempty"`
	Authors     []string      `json:"authors,omitempty"`
	Repository  string        `json:"repository,omitempty"`
	License     string        `json:"license,omitempty"`
	LicenseURL  string        `json:"licenseUrl,omitempty"`
	State       RegistryState `json:"state"`
	Archive     string        `json:"archive,omitempty"`
	SHA256      string        `json:"sha256,omitempty"`
	Command     string        `json:"command,omitempty"`   // by_hand: what to run
	Installed   string        `json:"installed,omitempty"` // the version in use
	Previous    string        `json:"previous,omitempty"`  // the one to go back to
	Agent       string        `json:"agent,omitempty"`     // the configured entry's name
}

// AgentRegistry is GET /api/external-agents/registry's answer. Agents is empty
// and FetchedAt zero until a person has fetched it.
type AgentRegistry struct {
	Source    string          `json:"source"`
	FetchedAt int64           `json:"fetchedAt,omitempty"` // Unix milliseconds
	Platform  string          `json:"platform"`
	Agents    []RegistryAgent `json:"agents"`
	Skipped   int             `json:"skipped,omitempty"`
	Install   *AgentInstall   `json:"install,omitempty"` // the running one, or the last
}

// AgentInstallRequest is POST /api/external-agents/registry/install's body.
type AgentInstallRequest struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	Archive string `json:"archive"`
	SHA256  string `json:"sha256"`
}

type AgentInstall struct {
	ID       string `json:"id"`
	Version  string `json:"version"`
	State    string `json:"state"`
	Received int64  `json:"received"`
	Total    int64  `json:"total,omitempty"`
	Agent    string `json:"agent,omitempty"` // the entry it made or changed
	Error    string `json:"error,omitempty"`
}

// AgentRollback is POST /api/external-agents/registry/rollback's body.
type AgentRollback struct {
	Agent string `json:"agent"`
}

// New ExternalAgent fields: an installed agent's version, and whether its program
// is no longer what was installed.
//   Version string `json:"version,omitempty"`
//   Changed bool   `json:"changed,omitempty"`
```

```
config/agent_registry            {fetch?: bool}         -> AgentRegistry's JSON
config/install_external_agent    AgentInstallRequest    -> AgentInstall's JSON, at once
config/agent_install             {}                     -> AgentInstall's JSON, or null
config/cancel_agent_install      {}                     -> {}
config/rollback_external_agent   {agent}                -> {}
```

## Task 1: The registry

**Goal:** the registry is read, bounded, and cached.

**Files:** `internal/agentregistry/registry.go`, `registry_test.go`, `main_test.go`,
`testdata/registry.json` (all new).

**Steps:**

1. `testdata/registry.json` is a hand-written registry of eight entries that covers
   the Evidence: an installable one, one with no checksum, one with no build for
   this machine, `npx` only, `uvx` only, `claude-acp`, one with `env`, and one that
   is malformed.
2. `Parse` requires version `1.` something. It drops an entry and counts it when: its
   `id` is not `^[a-z0-9][a-z0-9-]{0,63}$`; its `version` is not
   `^[0-9A-Za-z][0-9A-Za-z.+_-]{0,63}$`; it repeats an id; or it has no name. It
   drops a **target** when its archive is not an `https` URL with a host and no user
   information, or its `cmd` is empty, absolute, holds a backslash or a NUL, or
   leaves its directory once cleaned. A `sha256` that is not 64 hex digits is no
   checksum. Names and descriptions are cut at 80 and 400 runes and lose control and
   bidirectional-formatting characters. A URL shown to a person is kept only when it
   is `https`.
3. `env` keeps only names plan 2's `Config.ExternalAgent` would accept as a secret.
   A target that loses one is dropped: it would not start as its publisher meant.
4. `Fetch` is a GET with `User-Agent: marshal`, no cookies and no other header but
   `If-None-Match`, bounded at 30 seconds and 4 MiB. It follows no redirect. A 200 is
   parsed, then written with its `ETag` to `registry.json` in `dir`, 0600, through a
   temporary file and a rename. A 304 touches `FetchedAt`. Anything else is an error
   and leaves the cache.
5. `Cached` never uses the network.
6. Tests: one for each drop in steps 2 and 3, named for it, and
   `TestAnotherMajorVersionIsRefused`, `TestFetchSendsNothingPersonal` (the headers,
   exactly), `TestFetchFollowsNoRedirect`, `TestFetchIsBounded`,
   `TestAnUnchangedRegistryKeepsTheCache`, `TestAFailedFetchKeepsTheCache`,
   `TestCachedUsesNoNetwork`, `TestTheCacheIsPrivate`.

**Verify:** `TMPDIR=/private/tmp go test ./internal/agentregistry -count=1` passes.

## Task 2: What can be installed here

**Goal:** one function says whether an entry is installable, and why not.

**Files:** `internal/agentregistry/platform.go`, `platform_test.go` (new).

**Steps:**

1. `Platforms` maps `runtime.GOOS` and `GOARCH`. On Linux it is the musl name alone
   when `/lib/ld-musl-<arch>.so.1` exists and no `/lib*/ld-linux-*.so.*` does, else
   the glibc name alone. The file checks are injected.
2. `Available`, in order: `SignsInItself` when the id is `claude-acp`, or a target's
   `cmd` has the base name of an `OwnSignIn` catalog entry's command or program;
   `Installable` for the first platform with a target and a checksum; `NoChecksum`
   for a target without one; `ByHand` when there is an `npx` or a `uvx`; `NoBuild`.
3. The command to run by hand is `npm install -g <package>` or
   `uv tool install <package>`, given as text. It is never run.
   A package name that is not a plain one (`^[@A-Za-z0-9._/=:+-]+$`) gives no command.
4. Tests: `TestEachAvailability` (one row for each), `TestClaudeIsNeverInstallable`,
   `TestARenamedClaudeEntryIsNotInstallable`, `TestMuslIsNotOfferedOnGlibc`,
   `TestAPackageNameCannotCarryACommand`.

**Verify:** as task 1.

## Task 3: Downloading

**Goal:** the bytes that were confirmed are in a file, or nothing is.

**Files:** `internal/agentregistry/download.go`, `download_test.go`, `install.go`,
`lock.go`, `lock_unix.go`, `lock_other.go` (all new).

**Steps:**

1. One install runs at a time on a machine: an exclusive lock on `install.lock` in
   `dir`, as `targetlock*.go` takes one. A held lock is `ErrBusy`, at once.
2. Holding it, delete everything in `dir/.staging`, then make a fresh directory
   there, 0700.
3. The transport refuses a connection to any address that is loopback, private,
   link-local, multicast or unspecified, **checked on the address it dials** after
   resolution, not on the name. It honours the machine's proxy settings, and with a
   proxy checks the target's name by resolving it first. Tests inject an allowed
   address.
4. Redirects: at most five, each to `https` with no user information. No header is
   carried across hosts.
5. A response that is not 200 fails with its status. A `Content-Length` over
   `Limits.Archive` fails before any byte, and so does too little room: the free
   space must hold the archive, three times it unpacked, and `FreeAfter`. With no
   length the same is checked every 16 MiB. `ErrNoSpace` says how much is needed and
   how much there is.
6. The body is written to the staging directory and hashed as it is written, bounded
   by `Limits.Archive` and `Limits.Download`. A wrong hash is `ErrChecksum`: the file
   is deleted, and the message names neither hash as right. Progress is reported at
   most four times a second.
7. The end of ctx ends the download, deletes the staging directory and reports
   `cancelled`.
8. Tests, over `httptest` TLS servers: `TestADownloadIsHashed`,
   `TestAWrongChecksumLeavesNothing`, `TestATruncatedDownloadFails`,
   `TestAPrivateAddressIsNotDialed` (by address, and by a name that resolves to one,
   and by a redirect to one), `TestARedirectToHTTPIsRefused`,
   `TestRedirectsAreBounded`, `TestALargeLengthIsRefusedEarly`,
   `TestALyingLengthIsStillBounded`, `TestNoSpaceIsRefusedEarly`,
   `TestCancellingLeavesNothing`, `TestTwoInstallsDoNotRun`,
   `TestAnAbandonedStageIsCleared`.

**Verify:** `TMPDIR=/private/tmp go test ./internal/agentregistry -count=1 -race`
passes.

## Task 4: Unpacking

**Goal:** an archive becomes a directory that holds what it says and nothing else.

**Files:** `internal/agentregistry/unpack.go`, `unpack_test.go`, `install.go`.

**Steps:**

1. The format is read from the bytes: gzip and bzip2 hold a tar, zip is zip, and a
   Mach-O or ELF file is the program itself, named for `cmd`'s base name. Anything
   else is `ErrUnsafe: not an archive Marshal can read`. Only the standard library
   is used.
2. Everything is written through one `os.Root` on the staging directory's `tree`.
   An entry is refused as `ErrUnsafe`, naming it, when it: is absolute; leaves the
   root once cleaned; holds a NUL or a backslash; is a device, a socket or a FIFO; is
   a hard link; is a symbolic link whose target is absolute or leaves the root from
   where the link is; repeats a path that is not a directory, compared with case
   folded; or is under a path that is a link.
   Links are made after every file, so none can be written through.
3. Modes: directories 0755; a file 0755 when any execute bit was set, else 0644.
   Set-user, set-group and sticky bits, owners, times and extended attributes are
   not kept.
4. `Limits.Files` and `Limits.Unpacked` count what is written, not what a header
   claims.
5. Afterwards: `cmd` must be a regular file inside the tree, reached through no link
   that leaves it. It gets the owner's execute bit, and its hash is `CmdSHA256`.
   A file anywhere in the tree whose base name is the program of an `OwnSignIn`
   catalog entry (`claude`) fails with `ErrProgram`: `This release carries its own
   copy of claude. Install it yourself, and Marshal will run the claude you have.`
6. Write `marshal-install.json`, then rename `tree` to
   `<dir>/<id>/<version>`. An existing directory of that version whose record has
   the same checksum is the answer, and nothing is replaced; one with another is
   renamed into staging first and deleted after.
7. Tests, with archives built in memory: one for each refusal of step 2 in tar and in
   zip, `TestALinkInsideTheTreeIsKept` (a macOS `.app` needs them),
   `TestAFileIsNotWrittenThroughALink`, `TestModesAreReduced`,
   `TestABombIsBounded`, `TestTooManyFilesAreRefused`, `TestARawProgram`,
   `TestTheCommandMustExist`, `TestAReleaseWithClaudeInItIsRefused`,
   `TestAnInstallIsAllOrNothing` (a failure at each of steps 2, 5 and 6 leaves no
   version directory), `TestInstallingTheSameAgainChangesNothing`.

**Verify:** as task 3.

## Task 5: Versions

**Goal:** an installed version is found, checked, rolled back to and removed.

**Files:** `internal/agentregistry/versions.go`, `versions_test.go` (new).

**Steps:**

1. `Installed` takes an absolute command, and answers the record of the directory
   `<dir>/<id>/<version>` it is in, when that directory has one whose `Cmd` names
   this file. Paths are compared cleaned, with `dir` resolved through its links.
2. `Changed` hashes the program and compares. A missing one is changed. It is called
   by a test of the agent and by the list, and the list's answer is kept by size and
   modification time so it hashes once.
3. `Remove` deletes one version through `os.Root`, refusing an id or a version that
   does not match task 1's patterns. `Prune` removes all but `keep` and the newest
   other.
4. Tests: `TestInstalledFindsItsRecord`, `TestACommandOutsideIsNotInstalled`,
   `TestAChangedProgramIsReported`, `TestAnUnchangedProgramIsHashedOnce`,
   `TestPruneKeepsTwo`, `TestRemoveStaysInside`.

**Verify:** as task 3.

## Task 6: The methods

**Goal:** a client browses, installs, follows, cancels, updates and rolls back.

**Files:** `internal/acp/agent_registry.go`, `agent_registry_test.go` (new),
`internal/acp/external_agents.go`, `host.go`.

**Steps:**

1. `ConfigManager` gains the client, the installer and the platforms, injectable as
   its others are. `dir` is `<data dir>/agents`.
2. `config/agent_registry` answers the cached registry, and fetches only with
   `fetch: true`. A failed fetch is an error, and the cache stays. Each agent's state
   is `Available`'s, then `installed` when a configured entry's command is an
   installed version of it at the registry's version, or `update` when at another.
   `previous` is the newest other version that is still there.
   The running install, or the last one this process ran, is in `install`.
3. `config/install_external_agent`:
   1. It finds the entry in the **cached** registry and checks that its version, its
      archive and its checksum are the request's, and that it is `Installable`.
      Otherwise `ErrChanged`.
   2. It starts the install on a context of the process's own and answers its first
      progress. `ErrBusy` when one is running here or elsewhere.
   3. When it is done, the config is written:
      - **a new agent**: an entry named as plan 2 names a custom one, with the
        registry's name as its label, the absolute command, `args`, and `env`. Its
        modes are the catalog's when a catalog entry has the registry id in
        `RegistryIDs` (a new `Known` field: `opencode` for OpenCode, `gemini` for
        Gemini CLI, `codex-acp` for Codex). Otherwise it has none, and plan 1's Ask
        refuses until the user tests it and chooses.
      - **an update**: only the command, `args` and the names this version's `env`
        sets are changed on the entry. A label, modes, secrets and other variables
        the user set are kept. Then `Prune`.
   4. A failed config write removes a version that was new, and reports the failure.
   A child that ends loses the install: the next `config/agent_registry` shows none,
   and the next install clears the stage.
4. `config/rollback_external_agent` points the entry at `previous`, verifying first
   that its program is unchanged. One that changed is refused: `The previous version
   has been changed since it was installed.` Nothing is pruned, so the newer one is
   then the previous.
5. `config/set_external_agents`, removing an entry: its installed versions are deleted
   after the save, unless another entry's command is in one of them. A running
   process keeps its open files.
6. `config/external_agents` fills `Version` and `Changed`, and `config/probe…`
   reports a changed program as the first line of what it found: `This program has
   changed since Marshal installed it.` It is still run: an agent may update itself.
7. All five are refused on a viewer connection and are in no container's list, as
   plan 2's are.
8. Tests: `TestBrowsingDoesNotFetch`, `TestAFetchIsAsked`,
   `TestInstallMakesAnEntry`, `TestInstallNeedsWhatWasShown` (a changed version, a
   changed address, and a changed checksum), `TestInstallRefusesClaude`,
   `TestAnUpdateKeepsWhatTheUserSet`, `TestAnUpdateKeepsThePrevious`,
   `TestAFailedConfigWriteRemovesTheInstall`, `TestRollback`,
   `TestRollbackToAChangedProgramIsRefused`, `TestRemovingDeletesTheInstall`,
   `TestRemovingKeepsASharedInstall`, `TestAnInstalledAgentWithNoModesNeedsOne`,
   `TestAViewerCannotInstall`, `TestNoRegistryMethodIsAContainers`,
   `TestRegistryEnvCannotReplaceThePath`.

**Verify:** `TMPDIR=/private/tmp go test ./internal/acp ./internal/extagent/...
-count=1` passes, apart from `TestStackRoundTripBudget`.

## Task 7: The contract, the routes and the client

**Goal:** a browser reaches task 6.

**Files:** `web/bridge/contract/agentregistry.go` (new), `externalagents.go`,
`web/bridge/externalagents.go`, `externalagents_test.go`, `audit.go`,
`app/lib/src/client/contract.g.dart` (generated), `bridge_client.dart` and its test,
`docs/studio-flutter/route-parity.md`.

**Steps:**

1. Declare the contract, and regenerate.
2. Routes, each passing its body and answer through:
   `GET /api/external-agents/registry`, `POST …/registry/fetch` (90 seconds; the one
   that fetches, so the web guard already covers it),
   `POST …/registry/install`, `GET …/registry/install`, `DELETE …/registry/install`
   (cancel), `POST …/registry/rollback`. `ErrChanged` and `ErrBusy` are 409 with the
   codes `registry_changed` and `install_running`; the bridge reads them from the
   method's coded error and does not parse prose.
3. Audit: `external_agent_installed` with `<id> <version> <first 12 of the checksum>`,
   `external_agent_rolled_back`, and `external_agents_changed` when one is removed.
4. Six client methods, and six parity rows.
5. Tests: `TestRegistryRoutesPassThrough`, `TestRegistryRefusalsAre409`,
   `TestACrossSiteFetchIsRefused`, `TestAnInstallIsAudited`; and the client's, as
   plan 2's.

**Verify:** `TMPDIR=/private/tmp go test ./web/bridge/contract/... -count=1`,
`go test ./web/bridge -run 'ExternalAgent|Registry|WebGuard|WebIsStdlibOnly'
-count=1`, and `cd app && flutter test test/client test/route_parity_test.dart`
pass.

## Task 8: The registry's model

**Goal:** the Studio's state for browsing and installing, with no widget.

**Files:** `app/lib/src/model/agent_registry_model.dart`,
`app/test/model/agent_registry_model_test.dart` (new), `agents_model.dart`.

**Steps:**

1. The model reads the cached registry when it opens, and fetches when a person asks,
   or when there is none and they press `Show the registry`. It never fetches by
   itself.
2. Rows are filtered by words in the name, the id and the description, and by two
   choices: `All` and `Can be installed here`. Installed and updatable ones are first,
   then installable, then the rest, each by name.
3. `install(row)` sends exactly the row's id, version, archive and checksum. It then
   reads the progress each second until it ends, stops while the sheet is closed, and
   picks up a running one when it opens.
4. A 409 `registry_changed` fetches, keeps the sheet on the same agent and says `The
   registry changed while you were reading. Look again before installing.` Nothing is
   sent again by itself.
5. A lost answer to an install is followed by reading the progress, never by sending
   again.
6. After `done`, the Agents section reloads and opens the new agent's row, where Test
   is. A failure keeps the sheet open with the bridge's words.
7. Tests: one for each rule, among them `opening the sheet sends no fetch`,
   `an install sends what was shown`, `a changed registry is shown again and not
   sent`, `a lost answer is read and not sent again`, `a running install is picked
   up`, `a closed sheet stops reading`, `installable agents come before the rest`.

**Verify:** `cd app && flutter test test/model/agent_registry_model_test.dart`
passes.

## Task 9: Browsing and installing in Settings

**Goal:** a person finds an agent, reads what it is, and installs it.

**Files:** `app/lib/src/ui/settings/agent_registry_sheet.dart` (new),
`agents_section.dart`, `app/lib/main.dart`, `app/test/support/screens.dart`,
`app/test/ui/settings_agent_registry_test.dart` (new).

Read `docs/studio-flutter/design-system.md` first. This task adds no kit component.

**Steps:**

1. The Agents section's action `Browse agents` opens a `Sheet`. Before a first fetch
   it holds one line, `The ACP registry lists agents that speak the protocol Marshal
   uses. It is run by the protocol's maintainers, not by Marshal.`, the address, and
   `Show the registry`.
2. Then: a search `Field`, the two choices, `Fetched <age> ago` with `Refresh`, and
   `Rows`. Each row is the name, the description, and a value: `Installed 1.2.0`,
   `Update to 1.3.0`, `Install`, `Run by hand`, `No checksum`,
   `Not for this machine`, or `Signs in itself`.
3. A row opens its detail, with the publisher, the version, the license with its
   address as text to copy, the repository, where the download is from (the archive's
   host and the whole address), its size when the last response gave one, and the
   checksum in `mono`.
   - **installable**: the words `Marshal checks that the download is the one the
     registry lists. It does not check what the program does. It will run on <host>
     as you.`, and `Install <name> <version>`. That press is the confirmation.
   - **update**: the same, with `Update to <version>` and `Your settings for it are
     kept. Version <installed> stays, to go back to.`
   - **run by hand**: the command, to copy, and `Then add it with Custom agent.`
   - **no checksum**: `The registry gives no checksum for this machine's download, so
     Marshal cannot tell that it got the right file.` and the repository.
   - **signs in itself**: `Claude Code is yours to install and sign in to. Marshal
     runs the copy you have.` and plan 2's instructions.
   - **not for this machine**: the platforms it has.
4. While one installs, its row and its detail show a `Meter` with how much has
   arrived, the state in words, and `Cancel`. The other rows cannot be installed, and
   their tooltip says why.
5. In the Agents section, an installed agent's row says its version, and its detail
   has `Go back to <version>` (through `ConfirmAction`) when there is one, and, when
   the program changed, `This program has changed since Marshal installed it. Some
   agents update themselves; reinstall it if you did not expect that.` Removing one
   says that its files are deleted.
6. Register the sheet with a fixture for loading, empty, stale, error and
   unavailable, and one for each row state and an install at each of its states.
   `empty` is `No agent matches.`
7. Tests: the sheet fetches only when asked; the confirmation names the host, the
   publisher and the checksum; an agent is installed and its row opens; progress is
   drawn and cancelled; each state's words; an update keeps and says so; going back
   asks first; a changed program is said; the checksum words never say `verified` or
   `safe`.

**Verify:** `cd app && flutter test test/ui/settings_agent_registry_test.dart
test/ui/settings_agents_test.dart test/design_rules_test.dart
test/tooltips_test.dart test/states_test.dart test/overflow_test.dart
test/boundary_test.dart` passes.

## Task 10: Documentation and the hands-on run

**Files:** `docs/external-agents/README.md`, `design.md`, `hands-on.md`, `AGENTS.md`,
`docs/ARCHITECTURE.md`.

**Steps:**

1. `README.md`: what is installed and what is not, what the checksum proves, where
   files are, how to remove them by hand, that nothing is fetched unasked, and the one
   request it makes and to whom.
2. `AGENTS.md`: `internal/agentregistry/` in the map, under *Runtime &
   orchestration*. `docs/ARCHITECTURE.md`: its row.
3. `hands-on.md` gains, each `not run`:
   1. Opening Settings › Agents and the sheet makes no request (watched with a proxy
      or `lsof`). `Show the registry` makes one.
   2. goose installs from the registry on macOS and on Linux, tests, and runs a turn
      in Act. `shasum -a 256` of a fresh download agrees with what was shown.
   3. OpenCode installs beside one already on `PATH`, and the two are told apart.
   4. Claude cannot be installed, and says why.
   5. Pulling the network during a download leaves nothing under
      `<data dir>/agents/<id>`.
   6. Quitting the daemon during a download, then installing again.
   7. A nearly full disk is refused before downloading.
   8. An update, a turn on it, going back, and a turn on that.
   9. Editing the installed program is noticed.
   10. From a browser, installing on another host puts it there and not here.
   11. A second press while one is installing.
   12. At 390 pixels the sheet and its confirmation fit.

**Verify:** every path the documents name exists, and `git diff --check` is clean.

## Final verification

From the repository root, with `CGO_ENABLED=1` and `TMPDIR=/private/tmp`:

1. `gofmt -l .` and `dart format --set-exit-if-changed app/lib app/test` print nothing
   this branch changed.
2. `go vet ./...`, and `GOOS=linux CGO_ENABLED=0 go vet ./internal/agentregistry`.
3. `scripts/test.sh`, and `go test ./internal/agentregistry -race -count=3`.
4. `cd app && flutter analyze && flutter test`
5. The dartgen currency test, `TestWebIsStdlibOnly` and
   `TestTUIStaysOnTheClientSeam`, as plan 2 runs them.

**Mutation checks.** For each, make the change, see the named test fail, and put it
back:

| Change | Test |
|---|---|
| the hash is compared after unpacking | `TestAWrongChecksumLeavesNothing` |
| addresses are checked by name only | `TestAPrivateAddressIsNotDialed` |
| links are made in archive order | `TestAFileIsNotWrittenThroughALink` |
| a header's size is trusted | `TestABombIsBounded` |
| the id alone rules Claude out | `TestAReleaseWithClaudeInItIsRefused` |
| install reads the registry afresh | `TestInstallNeedsWhatWasShown` |
| an update replaces the entry | `TestAnUpdateKeepsWhatTheUserSet` |
| the sheet fetches when opened | `opening the sheet sends no fetch` |
| a lost answer is sent again | `a lost answer is read and not sent again` |

**Reviewer's notes.** `download.go` and `unpack.go` handle bytes a stranger chose, and
deserve a reader who assumes the archive is hostile. The words in task 9 about what a
checksum proves are part of the feature.
