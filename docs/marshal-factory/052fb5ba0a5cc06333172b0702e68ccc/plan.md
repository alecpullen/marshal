# A conversation keeps its Ask or Act setting

**Goal.** A conversation opens again in the mode it was last set to, and a restart never
widens what its agent may do.

**Spec.** `docs/conversation-keeps-mode/feature-spec.md`.

**Base.** `main` at `a56a8061b`.

**Non-goals.** No bridge, contract, Studio or TUI change. No migration: the value is a new
key in the existing `session_state` table.

**Assumptions.** Every path that sets a mode ends in `(*State).ApplyInteraction`
(`internal/app/session/interaction.go`): `Runtime.SetInteraction`, the ACP policy of
`session/new`, and `internal/commands/commands.go`. Every path that opens a stored session
builds its state with `session.New` and a `Persistence` that names the session.

## Contracts

`internal/db/session_interaction.go` (new):

```go
// SessionInteraction is the mode a conversation was last set to.
type SessionInteraction struct {
	Mode string `json:"mode"`
	Auto bool   `json:"auto,omitempty"`
	// Verify is Ask's leave to run build and test commands.
	Verify bool `json:"verify,omitempty"`
}

// SaveSessionInteraction writes the session's mode under the session_state key
// "session_interaction", replacing the one before it.
func (db *DB) SaveSessionInteraction(sessionID string, i SessionInteraction) error

// LoadSessionInteraction reads it; ok is false when the session has none. A
// value that cannot be read back is an error rather than an absence.
func (db *DB) LoadSessionInteraction(sessionID string) (i SessionInteraction, ok bool, err error)

// DeleteSessionInteraction forgets it. Forgetting one that is not there is not
// an error.
func (db *DB) DeleteSessionInteraction(sessionID string) error
```

`internal/app/session/interaction.go`:

```go
// saveInteractionLocked stores the mode the conversation is set to. It does
// nothing without persistence or without an override, and logs a failure.
// Callers hold accessMu.
func (s *State) saveInteractionLocked()

// forgetInteractionLocked drops the stored mode. It does nothing without
// persistence, and logs a failure. Callers hold accessMu.
func (s *State) forgetInteractionLocked()

// restoreInteraction puts back the stored mode over the configured tuple New
// installed. No stored mode leaves the tuple as it is; one that cannot be read
// or is not a mode leaves Ask.
func (s *State) restoreInteraction()
```

## Task 1: Store a session's mode

**Goal.** The database can save, read and forget a session's mode.

**Files.** `internal/db/session_interaction.go` (new),
`internal/db/session_interaction_test.go` (new).

**Steps.**
1. Write the type and the three methods after the pattern of
   `internal/db/session_routing.go`, with the same upsert, `sql.ErrNoRows` handling and
   error wrapping.
2. Tests, with the fixture `session_routing_test.go` uses:
   - `TestSessionInteractionRoundTrip`: a saved Ask with Verify reads back equal, and a
     second save replaces it.
   - `TestSessionInteractionAbsent`: a session with none answers `ok` false and no error.
   - `TestSessionInteractionDelete`: after a delete it is absent, and a second delete is no
     error.
   - `TestSessionInteractionDamaged`: a row whose value is not JSON answers an error.

**Verify.** `CGO_ENABLED=1 go test ./internal/db -run TestSessionInteraction -count=1`
passes.

## Task 2: Save and restore it with the session

**Goal.** `session.New` opens a stored session in its own mode, and every setting of the
mode is stored.

**Files.** `internal/app/session/interaction.go`, `internal/app/session/session.go`,
`internal/app/session/interaction_test.go`.

**Steps.**
1. In `ApplyInteraction`, call `s.saveInteractionLocked()` just before the final
   `return next, nil`, when `p.Mode`, `p.Auto` or `p.Verify` is set. The early return for
   `next == s.access` stays, with one addition: when `p.Mode` or `p.Auto` is set there,
   record the override and save it too. Choosing Act while the default is already Act is
   a setting, and must survive a later change of the default. A no-op still does not
   increment the revision.
2. `saveInteractionLocked` writes `s.access`'s Mode and Auto, and its Verify only when the
   mode is Ask. It returns at once when `s.accessOverride` is nil, so a verify-only patch
   on a session with no chosen mode stores nothing.
3. In `RebaseInteractionConfig`, where a changed configured pair sets `accessOverride` to
   nil, call `s.forgetInteractionLocked()` when it was not nil before.
4. Do not call either from the approval path in `session.go` (the block that sets
   `s.access.Mode = interaction.ModeAct` under `needed.MissingEditing`) or from
   `BeginExitAnalysisAccess`. Add one comment line at the approval block saying that a
   grant is not stored (spec K6).
5. In `New`, call `s.restoreInteraction()` first inside `if s.persistenceEnabled()`,
   before `s.loadFromDB()`.
6. `restoreInteraction` takes `accessMu`, returns when nothing is stored, and otherwise
   builds the tuple exactly so:

   ```go
   // On a read error or a ParseMode error: log it, and use Ask with Auto and
   // Verify off.
   next := interaction.State{Mode: mode, Revision: s.access.Revision}
   if mode == interaction.ModeAct {
   	next.Auto = stored.Auto && s.configuredAccess.Auto
   	next.System = next.Auto // Full Auto includes system access, as in New.
   } else {
   	next.Verify = stored.Verify
   }
   ```

   It then sets `s.access` and records the pair as `accessOverride`. `configuredAccess`
   stays as `New` set it, so a later reload compares against the configuration. The
   revision is not incremented: nothing has read the tuple yet.
7. Tests in `interaction_test.go`. Add a helper that opens a temporary database with one
   session row, as the package's other persistence tests do, and calls `New` twice on it.
   - `TestInteractionRestoresAsk`: default Act, set Ask, reopen: Ask.
   - `TestInteractionRestoresAct`: default Ask, set Act, reopen: Act with Auto and System
     off.
   - `TestInteractionRestoreKeepsAChosenDefault`: default Act, set Act, reopen with a
     default of Ask: Act.
   - `TestInteractionRestoreNeverAddsAuto`: default Act, set Auto, reopen: Act, Auto off,
     System off. With the default Auto on, set Act with Auto off, reopen: Auto stays off.
     With the default Auto on and Auto set, reopen: Auto on.
   - `TestInteractionRestoreDropsSystem`: set Ask and System, reopen: System off.
   - `TestInteractionRestoresVerifyWithAsk`: set Ask with Verify, reopen: Verify on. Then
     set Act, reopen: Verify off.
   - `TestInteractionRestoreUnset`: nothing set, reopen with another default: that default.
   - `TestInteractionConfigChangeForgetsTheStoredMode`: set Ask, rebase onto a changed
     configured pair, reopen: the configured pair.
   - `TestInteractionDamagedStoredModeOpensInAsk`: a stored value that is not JSON, and one
     whose mode is `banana`, each open in Ask.

**Verify.** `CGO_ENABLED=1 go test -race ./internal/app/session -run TestInteraction -count=1`
passes, `TestInteractionNewAndResumeResetGrants` included and unchanged.

## Task 3: Prove it through the runtime and ACP

**Goal.** A session loaded by a new process has its mode before its first turn.

**Files.** `internal/app/runtime_test.go`,
`internal/acp/routing_worker_cases_test.go`,
`docs/interaction-modes/feature-spec.md`, `docs/interaction-modes/permission-behavior.md`.

**Steps.**
1. `TestRuntimeResumeKeepsTheChosenMode` in `runtime_test.go`, beside
   `TestRuntimeNewAndResumedSessionResetAccess` and with its fixture: configured Act,
   `SetInteraction` to Ask, close, then start a runtime on the same session the way that
   test resumes: Ask. A `NewSession` on that runtime opens in Act.
   `TestRuntimeNewAndResumedSessionResetAccess` stays unchanged and passes: its Act comes
   from an approval.
2. `TestSessionLoadKeepsAskAndVerify` in `internal/acp/routing_worker_cases_test.go`, with
   the real-runtime fixture of the tests there that start with a policy and call `m.Load`:
   start with `{"mode":"ask","verify":true}`, close, load. The loaded session's
   interaction state is Ask with Verify on.
3. In `docs/interaction-modes/feature-spec.md`, under *Starting defaults and lifetime*,
   replace the bullet "A new or resumed conversation uses configured mode/Auto defaults"
   and the closing paragraph about needing no database change with the rules K1 to K6, and
   link this feature's spec. Change acceptance item 14 ("New/resumed conversations follow
   configured defaults…") to match K1. System's rule stays. In `permission-behavior.md`,
   beside "never restored from history", add that the Ask or Act setting is kept.

**Verify.** `CGO_ENABLED=1 go test ./internal/app ./internal/acp -run 'Mode|Access|Interaction|SessionLoad|Worker' -count=1`
passes.

## Final verification

```bash
gofmt -l internal
CGO_ENABLED=1 go vet ./...
scripts/test.sh
CGO_ENABLED=1 go test -race ./internal/app/session ./internal/acp/... -count=1
```

`gofmt -l` prints nothing and every command passes.

**Integration note.** The factory's reviewers start with a policy of Ask and Verify
(`web/bridge/factory_workers.go`) and are restored with `session/load`, so they now come
back as they were started. Its implementers start in Act and are unaffected. Sessions
stored before this change have no value and open as they do today.
