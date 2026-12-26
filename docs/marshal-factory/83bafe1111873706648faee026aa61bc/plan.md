# A subscription sign-in is kept on a machine with no desktop — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Factory key** `sign-in-storage`
**Base commit:** `main` at `10d1a2fdeb564c2a17bbeea8e324c9e1bcc86c07`. Every anchor was checked there.
**Skill:** `marshal-writing-plans`

## Goal

An `openai_codex` sign-in can be stored, read and renewed on a Linux machine with no usable keyring, by many processes at
once (K1–K7).

## Non-goals

Any sign-in flow or Studio change, MCP servers' tokens, external agents' keys (`agent_keys` keeps its meaning), and
Codex's own files.

## Assumptions (verified at the base)

- Only `CodexOAuthEngine` and `NewCodexOAuthEngine` (`internal/llm/provider/codex_oauth.go`) open the store for a
  subscription in production, through the `codexCredentialsNew` seam. `AuthResolver.OpenStore` serves MCP and external
  agents, and is not changed.
- `storedSubscriptionToken` (`cmd/marshal/daemon_checks.go`) builds a scoped resolver over `OpenStore("marshal")`, so it
  would look only in the keyring.
- `extagent.FileStore` (`internal/extagent/secrets.go`) is a private-file store with the permission checks K1 needs.
  `extagent` imports `provider`, so `provider` cannot import it.
- The keyring library's `Set` on Linux creates a collection when there is none, which can wait on a desktop prompt. Its
  calls take no context.
- `Engine.refreshLocked` (`internal/oauth/oauth.go`) is the one place a token is renewed. `e.mu` covers one process.
- `oauthworker.TryLease` is held for the life of the process that renews ahead of time, so a renewal cannot wait on it.
- `LoadLayers` already drops a project file's whole `[credentials]` table, with a diagnostic.

## Contracts

`internal/credentials/keyfile/keyfile.go` (new package; `internal/credentials` keeps its promise never to write
plaintext):

```go
// Package keyfile is a credentials.Store in one private file, for a machine
// whose user has no keyring Marshal can use.
package keyfile

// New returns a store in the file at path: 0600, in a directory that is 0700.
// Nothing is created until the first Set. A file or directory other users can
// read is refused, not repaired.
func New(path string) credentials.Store
```

`internal/credentials/signins/signins.go` (new package):

```go
// Package signins decides where a subscription's sign-in is kept: the OS
// keyring, or a private file on a machine where the keyring cannot keep it.
package signins

// Place is where a sign-in is kept.
type Place string

const (
	Nowhere  Place = ""         // nothing is stored under the key
	Keychain Place = "keychain" // the OS keyring
	File     Place = "file"     // a private file in the data directory
)

// Options configures a Store.
type Options struct {
	// Mode is config.SignInsAuto, SignInsKeychain or SignInsFile. "" is auto.
	Mode string
	// Dir holds the files: <data dir>/sign-ins. One file for each key, so two
	// sign-ins never rewrite each other's.
	Dir string
	// Keyring opens the OS keyring. It is called again after a failure.
	Keyring func() (credentials.Store, error)
	// Wait bounds one keyring call; zero is five seconds.
	Wait time.Duration
	// FileFallback says whether auto may use the file: true on Linux only.
	FileFallback bool
}

// Store is a credentials.Store over both places. It is safe for concurrent use.
type Store struct{ /* unexported */ }

// Open returns the store. It touches neither place.
func Open(o Options) *Store

// Get returns the file's value when there is one, else the keyring's. With
// neither it is credentials.ErrNotFound. A keyring that cannot be opened also
// counts as not found where the file is allowed, and is
// credentials.ErrKeyringUnavailable where it is not.
func (s *Store) Get(key string) ([]byte, error)

// Set keeps value where the key already is in the file; else in the keyring
// when that saves it and reads it back; else in the file, where allowed.
func (s *Store) Set(key string, value []byte) error

// Delete removes the key from both places. It is idempotent.
func (s *Store) Delete(key string) error

// Where says which place answers for key now. An unreadable place is an error.
func (s *Store) Where(key string) (Place, error)

// Takes says where a new sign-in would go, without saving one: File when the
// file is chosen, Keychain when only the keyring is allowed and it opens, and
// Nowhere, with why, when nothing would take it. In auto it is File when the
// keyring does not open, and otherwise Keychain, which Set still has to prove.
func (s *Store) Takes() (Place, error)
```

`internal/app/config/types.go`: `SignInsAuto = "auto"`, `SignInsKeychain = "keychain"`, `SignInsFile = "file"`, and on
`CredentialsConfig`:

```go
	// SignIns is where a subscription's sign-in is kept: SignInsAuto (the
	// default), SignInsKeychain or SignInsFile.
	SignIns string `toml:"sign_ins" json:"sign_ins,omitempty"`
```

`internal/llm/provider/codex_oauth.go`:

```go
// OpenSignIns is this machine's store for subscription sign-ins, as the user's
// config chooses it. The choice is read at each call; an unreadable config is
// an error, never a silent choice of the file.
func OpenSignIns() (*signins.Store, error)
```

`internal/oauth/oauth.go`, on `Engine`:

```go
	// Renewing, when set, is held across one renewal so that no other process
	// renews the same tokens. It blocks until it has the lock or ctx ends. An
	// error is logged, and the renewal goes ahead as it does without a lock.
	Renewing func(ctx context.Context) (release func(), err error)
```

`internal/llm/provider/oauthworker/lease.go`:

```go
// HoldRenewal waits for the lock on one sign-in's renewal, a file in dir named
// for key, and returns its release. It is not the refresh lease: that one is
// held for a process's whole life. On a platform with no lock binding it is an
// error at once.
func HoldRenewal(ctx context.Context, dir, key string) (release func(), err error)
```

## Task 1: The private file store has its own package

**Goal:** anything may keep a secret in a private file without importing the external agents.

**Files:** `internal/credentials/keyfile/keyfile.go` and `keyfile_test.go` (new), `internal/extagent/secrets.go`, its
tests.

**Steps**
1. Move `fileStore` and its methods to `keyfile` unchanged, and make `extagent.FileStore` return `keyfile.New(path)`. Its
   doc comment stays true; the rationale moves with the code.
2. In `save`, `Sync` the temporary file before closing it, and the directory after the rename: a renewal token that is
   replaced on the server must survive a power cut here. A failed directory sync is ignored.
3. The temporary file's prefix becomes `.key-`.

**Tests**
- `TestKeyfileRoundTrip`, `TestKeyfileIsPrivate` (0600 in 0700), `TestKeyfileRefusesAFileOthersCanRead`,
  `TestKeyfileRefusesADirectoryOthersCanRead`, `TestKeyfileMissingKeyIsNotFound`, `TestKeyfileDeleteCreatesNothing`.
- The existing `extagent` tests of `FileStore` pass unchanged.

**Verify:** `go test ./internal/credentials/... ./internal/extagent/...`

**Commit:** `Sign-in storage 1: the private file store has its own package` · `Plan-step: 1`

## Task 2: The setting

**Goal:** `[credentials] sign_ins` is read, checked and saved (K5).

**Files:** `internal/app/config/types.go`, `defaults.go`, `file_types.go`, `merge.go`, `save.go`, `layers.go`, tests
beside `external_agents_test.go`'s for `agent_keys`.

**Steps**
1. Add the field everywhere `AgentKeys` is. `Default()` sets `SignInsAuto`.
2. `normalizeCredentials` reads `""` as auto and refuses anything else with
   `[credentials] sign_ins = %q: use "auto", "keychain" or "file"`.
3. In `save.go`, when the section is written, each of the two keys is written only when it differs from its default.

**Tests**
- `TestSignInsDefaultsToAuto`, `TestSignInsRefusesAnUnknownPlace`, `TestAProjectCannotChooseSignIns`,
  `TestSignInsSurvivesASave`, `TestSavingAgentKeysDoesNotWriteSignIns`.

**Verify:** `go test ./internal/app/config/...`

**Commit:** `Sign-in storage 2: [credentials] sign_ins` · `Plan-step: 2`

## Task 3: One store over the keyring and the file

**Goal:** `signins.Store` behaves as its contract says (K1–K4).

**Files:** `internal/credentials/signins/signins.go`, `signins_test.go` (new).

**Steps**
1. A key's file is `<Dir>/<first 32 hex digits of sha256(key)>.json`, through `keyfile.New`.
2. Every keyring call, opening included, runs in a goroutine and is given up after `Wait` as
   `credentials.ErrKeyringUnavailable`. After a timeout, that `Store` does not call the keyring for a minute, so a stuck
   prompt costs one wait and not one for each read.
3. `Set` in the keyring is followed by `Get` and a byte comparison. A difference or an error is a failure.
4. When `Set` falls back to the file, the file is written first and then the keyring's copy is removed, ignoring failure:
   the file already wins every read. The order matters, since the other one can lose both.
5. In `keychain` mode the file is neither read nor written. In `file` mode the keyring is not opened.
6. No error text holds a value. The wrapped errors name the key and the place.

**Tests** (over `credentials.NewMemStore`, a store whose calls block, and one that forgets what it saves)
- `TestAWorkingKeyringKeepsTheSignIn`
- `TestAKeyringThatDoesNotOpenUsesTheFile`
- `TestAKeyringThatForgetsUsesTheFile`
- `TestAKeyringThatHangsUsesTheFileWithinTheWait`
- `TestAHungKeyringIsNotAskedAgainAtOnce`
- `TestARenewalStaysInTheFile`: the key is in the file and the keyring has started to work.
- `TestTheFileWinsOverAnOlderKeyringCopy`
- `TestNoFallbackWithoutFileFallback`: `ErrKeyringUnavailable`, and nothing on disk.
- `TestKeychainModeNeverTouchesTheFile`, `TestFileModeNeverOpensTheKeyring`
- `TestDeleteClearsBoth`, `TestWhereNamesThePlace`, `TestTakesSaysWhereANewOneGoes`
- `TestAnUnreadableFileIsAnErrorNotMissing`: a file others can read must not look like "not signed in".

**Verify:** `go test -race ./internal/credentials/...`

**Commit:** `Sign-in storage 3: one store over the keyring and the file` · `Plan-step: 3`

## Task 4: One renewal at a time

**Goal:** two processes never spend the same renewal token (K6).

**Files:** `internal/oauth/oauth.go`, `oauth_test.go`, `internal/llm/provider/oauthworker/lease.go`, `lease_test.go`.

**Steps**
1. `HoldRenewal` opens `oauth-renew-<first 16 hex digits of sha256(key)>.lock` in `dir`, made as `TryLease` makes its
   file, and tries `tryFlock` every 50 ms until it holds or ctx ends. Its release may be called more than once.
2. `refreshLocked` calls `Renewing` first, with a context limited to 45 seconds, which is longer than one token request.
   Then it reads the store again. This order is the point of the task:

```go
	release := e.holdRenewal(ctx) // never nil; logs why when it could not wait
	defer release()
	// Another process may have renewed while this one waited. Its token is
	// the current one, and spending ours now would revoke it.
	if current, err := e.loadLocked(); err == nil && current != nil &&
		current.AccessToken != stored.AccessToken && !current.IsExpired() {
		registerSecretsWithRedact(current.AccessToken, current.RefreshToken)
		return current.AccessToken, nil
	}
```

   When the token read again differs but has expired, renew with that one instead of `stored`.
3. A nil `Renewing` changes nothing, so MCP's engines behave as before.
4. The recovery already there for a refused token stays: it covers a process on an older build.

**Tests**
- `TestTwoEnginesRenewOnce`: two engines share one store and one lock file, and a test server refuses a token used twice.
  Both get a valid token, from one request.
- `TestARenewalThatWaitedUsesTheNewToken`
- `TestARenewalGoesAheadWhenTheLockFails`
- `TestHoldRenewalWaitsForTheHolder`, `TestHoldRenewalEndsWithItsContext`, `TestHoldRenewalIsPerSignIn`

**Verify:** `go test -race ./internal/oauth/... ./internal/llm/provider/oauthworker/...`

**Commit:** `Sign-in storage 4: one renewal at a time` · `Plan-step: 4`

## Task 5: Subscriptions use it, and the check says where

**Goal:** the provider, the renewal worker and `marshal daemon check` agree on one place (K1, K7).

**Files:** `internal/llm/provider/codex_oauth.go`, its tests, `internal/llm/provider/auth.go`,
`internal/acp/service/logins.go`, `cmd/marshal/daemon_checks.go`, their tests, `docs/oauth-providers.md`,
`docs/DEPLOYMENT.md`, `docs/ARCHITECTURE.md`, `AGENTS.md`.

**Steps**
1. `OpenSignIns` finds the home directory, reads the user's config layer alone, and opens `signins.Open` with
   `config.DataDir(home)/sign-ins`, `credentials.New("marshal")` as the keyring, and `FileFallback` from
   `runtime.GOOS == "linux"`. It is behind the package's test seam, which replaces `codexCredentialsNew`.
2. `NewCodexOAuthEngine` uses it, and sets `Renewing` to `oauthworker.HoldRenewal` with the data directory and the
   engine's storage key. If `oauthworker` importing `oauth` makes a cycle here, `HoldRenewal` and the lock binding move to
   a package both can import; nothing else changes.
3. `NewCodexOAuthEngine` fails only when nothing would take a sign-in (`Takes`), so `PrepareProviderLogin` still refuses
   before a browser opens, with `keyring_unavailable`.
4. `NewCodexOAuthEngineWithStore` and `NewAuthResolver` are unchanged: a test that brings a store keeps it, and no test
   reaches a real keyring or the real data directory.
5. `storedSubscriptionToken` asks the default resolver's `CodexOAuthEngine` in production, keeping `daemonCheckAuth` as its
   seam. The check's line for a subscription gains where it is kept: "signed in, kept in a private file" or "signed in,
   kept in the keyring". `keyringReason` is used only where no place would take a sign-in, and then ends: "Set sign_ins =
   \"file\" under [credentials] to keep it in a private file."
6. Documentation: the keyring paragraphs of `docs/oauth-providers.md` and `docs/DEPLOYMENT.md` ("A Codex subscription, and
   the keyring") say what K1–K5 do, and that the file is not encrypted. Add the two packages to the maps in `AGENTS.md` and
   `docs/ARCHITECTURE.md`.

**Tests**
- `TestCodexEngineKeepsItsSignInWithoutAKeyring`
- `TestCodexEngineRefusesWhereOnlyTheKeychainIsAllowed`
- `TestAnUnreadableConfigDoesNotChooseTheFile`
- `TestDaemonCheckNamesWhereASignInIsKept`, `TestDaemonCheckNamesTheSettingWhenNothingTakesIt`
- `leak_audit_test.go` gains the file store: neither token is in a log, an export or an error.

**Verify:** `go vet ./... && go test ./internal/llm/provider/... ./internal/acp/... ./internal/app/... ./cmd/marshal/...`

**Commit:** `Sign-in storage 5: a subscription's sign-in is kept without a desktop` · `Plan-step: 5`

## Final verification

```bash
gofmt -l . && go vet ./... && scripts/test.sh
CGO_ENABLED=1 go build ./cmd/marshal
```

No test may read or write the machine's own keyring, config or data directory. Run the new packages once with
`DBUS_SESSION_BUS_ADDRESS` unset and once with it set, and expect the same results.

## Integration note

An existing sign-in in a keyring keeps working and stays there. A process on an older build does not see a sign-in kept in
the file, so restart the daemon and its projects together, as a deploy does. The next plan adds signing in with a code in
the Studio and the terminal. It uses `Store.Takes` and `Store.Where` to say where the sign-in is kept.
