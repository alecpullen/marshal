# Persist turn checkpoints before an answer exists

Key: storage
Needs: none

**Goal:** Store durable, revision-checked turn records without writing draft assistant messages. Base main 7deb48668b4c18d0255c7199e4d7c23ce2f33b33, spec snapshot 59eee7ddc. [Spec](../feature-spec.md) §§2, 6, 8, 9. No engine, session or agent changes. Recovery owns encoding and transitions.

## Assumptions

`internal/db/migrations.go` appends ordered transactional migrations. `internal/db/migration_toolaudit.go` ties tool rows to a persisted message. A proposed answer has no such row. Use the session and originating user message, never a positional turn index, as the retention boundary.

## Contracts

New `internal/db/hook_turn.go`:

```go
// HookTurn holds versioned JSON; Recovery is private, nil after acceptance.
type HookTurn struct { SessionID, TurnID string; UserMessageID, Revision int64; Public, Recovery json.RawMessage }
// ErrHookRevision indicates stale state, including competing initial writes.
var ErrHookRevision = errors.New("stale hook turn revision")
// migrateHookTurns installs the table and lookup index or aborts migration.
func migrateHookTurns(tx execer) error
// SaveHookTurn compares Revision (0 creates), returning the committed revision or error.
func (db *DB) SaveHookTurn(t HookTurn) (int64, error)
// HookTurn returns the scoped checkpoint or sql.ErrNoRows.
func (db *DB) HookTurn(sessionID, turnID string) (HookTurn, error)
// HookHistory returns ordered public records only or a read error.
func (db *DB) HookHistory(sessionID string) ([]HookTurn, error)
```

## Task 1: Add isolated versioned storage

**Goal:** New and upgraded databases retain checkpoints only as long as the owning history.

**Files:** `internal/db/migrations.go`, new `internal/db/hook_turn.go`, new `internal/db/hook_turn_test.go`, `internal/db/migrations_test.go` for version expectations.

**Steps:** Append after migrateProjectSuggestions without renumbering older migrations. Create hook_turns with primary key (session_id, turn_id), nonempty stable IDs, positive revision, user_message_id and public JSON required, recovery JSON nullable. Reference agent_sessions(id) and messages(id) with cascade on deletion; index session_id,user_message_id. Keep existing audit rows unchanged. Verify parent message ownership on insert and keep the binding immutable. Use existing isolated DB fixtures.

**Tests:** Add `TestHookTurnMigration` for empty, upgraded and twice-migrated stores with an existing audit row; `TestHookTurnRetention` removes a parent and a session separately, preserving a second session.

**Verify:** `go test -count=1 ./internal/db -run 'TestHookTurn(Migration|Retention)|TestMigrate'` passes.

## Task 2: Guard retries and private state

**Goal:** Reject stale writes and keep drafts out of activity queries.

**Files:** `internal/db/hook_turn.go`, `internal/db/hook_turn_test.go`.

**Steps:** Validate JSON and IDs before the write. Insert only on revision zero, otherwise update where session, turn, parent and revision match and increment atomically. Map conflict or missing expected row to ErrHookRevision; propagate I/O errors. Read private state only by explicit session and turn. Select public columns only for history, order by user message then turn ID. Never log bodies. Clear private payload on terminal update.

**Tests:** Add `TestHookTurnCAS` racing two writes from one revision (one succeeds), checking stale creation and foreign message rejection. Add `TestHookHistoryPrivacy` for reopen, identical turn IDs in separate sessions, missing row, bad JSON and a draft sentinel absent from history and cleared on acceptance.

**Verify:** `go test -race -count=1 ./internal/db -run 'TestHook(Turn|History)'` passes.

## Final verification

Commit each green task. Run `gofmt -l internal/db`, `go vet ./internal/db`, `go test -count=1 ./internal/db` and `CGO_ENABLED=1 go build ./cmd/marshal`; expect clean formatting and success. No public wire fields here. Release runs the full suite.
