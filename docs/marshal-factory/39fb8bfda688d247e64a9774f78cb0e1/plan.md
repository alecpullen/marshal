# Recall one hit per submitted turn after in-turn rollover

**Goal** — Show the original user turn once after repeated in-turn compaction and keep generated continuation material out of Recall.
**Spec** — [Marshal Learning acceptance fixes, R1](../feature-spec.md#r1-recall-duplicates-a-user-message-during-repeated-compaction), which restores ML-05's existing one-hit requirement.
**Factory key** — `ml-recall-compaction-duplicates`
**Needs** — None
**Authored against** — `main` at `6ba82eeaa`

## Non-goals

- Other history consumers, archive retention, rollout policy, the rollover budget, and the general live/archive ranking and pairing algorithm.
- Rewriting stored text or changing the ACP or Studio contracts.

## Assumptions verified at the base

- `Runner.RunTask` sets `Rollover.Cursor` at the new goal. `rolloverAndContinue` and `summarizeAndContinue` rebuild the wire around a copied goal, progress summary and instruction, and reset that cursor. `Controller.Archive` maps each wire message to a `db.ArchivedTurn`.
- `DB.ArchiveTurns` writes the rows and FTS entries together. `DB.RecallGenerationTurns` delegates to `TurnsForGeneration`, which resolves blobs. `RecallArchivedPhrase` limits FTS candidates before the session service reads generations.
- `recallArchivedTurns` and `Session.recallListing` already share `recallEligibleArchived`, and `RecallContext` and `RecallQuote` use `recallListing`. The service can change eligibility once without client changes.
- The acceptance database stored the original goal at sequence 0 in generation 0 and replayed it at sequence 2 in generations 1–3. Each copied goal was immediately followed by the summary and continuation message. The archive prefix consisted of two system rows in that run. The rebuild code also allows one user-role context-pack message immediately after the system prompt, followed by system skill messages.

## Contracts

Add the fields below to the existing declarations. The new flag defaults to false and describes compaction-generated rows only.

```go
// internal/db/generations.go, inside ArchivedTurn
CompactionScaffold bool

// internal/llm/schema/chat.go, inside ChatMessage
CompactionScaffold bool `json:"-"`
```

The storage column is `generation_turns.compaction_scaffold INTEGER NOT NULL DEFAULT 0`. `TurnsForGeneration` includes the flag but still returns all rows. In the Recall-only FTS query, marked rows do not count towards the candidate limit.

`recallEligibleArchived(sessionID string, genSeq int, turns []db.ArchivedTurn) []acpwire.RecallTurn` retains its existing signature and uses the new flag plus the legacy recognition described in Task 3.

## Task 1: Persist the flag and exclude marked FTS candidates

**Goal** — Archive writes and generation reads preserve the flag for inline and blob-backed content. Older databases migrate with their existing rows intact.

**Files** — `internal/db/migrations.go`, `internal/db/db.go`, `internal/db/generations.go`, `internal/db/recall.go`, `internal/db/recall_test.go`.

**Steps**

1. In `migrations.go`, find the `CREATE TABLE IF NOT EXISTS generation_turns` block. Replace its last column declaration with these two declarations.

   ```sql
       created_at TEXT NOT NULL,
       compaction_scaffold INTEGER NOT NULL DEFAULT 0
   ```

   In `db.go`, add the following entry to `migrationColumns` next to the other backward-compatible column additions.

   ```go
   {"generation_turns", "compaction_scaffold", "INTEGER NOT NULL DEFAULT 0"},
   ```

2. Add `CompactionScaffold bool` to `ArchivedTurn`. In `ArchiveTurns`, append `compaction_scaffold` to the INSERT columns, a matching placeholder to the values and `t.CompactionScaffold` to the arguments. Keep the same transaction, content and FTS insert. In `TurnsForGeneration`, append the column to the SELECT and add a matching bool to `rawTurn`, the scan and the returned `ArchivedTurn`. Keep inline and blob resolution on the common path.
3. In `RecallArchivedPhrase`, add `AND t.compaction_scaffold = 0` immediately after `AND s.project_id = ?`. Leave other archive queries alone.
4. Add `TestRecallArchiveCompactionScaffold` alongside `TestRecallArchivedPhraseLiteral`. Seed a generation with marked and unmarked user rows sharing one phrase. Use a small blob threshold and include one marked inline row and one marked blob-backed row. Assert `TurnsForGeneration` returns all the rows with their original content and flags. Call `RecallArchivedPhrase` with a limit of 1 and place the unmarked match after both marked matches. Assert the unmarked match still fills the available slot.
5. Add `TestRecallArchiveMigratesWithoutScaffold`. Use `newTestDB`, `seedSession` and `BeginGeneration`. Drop just `compaction_scaffold` with `ALTER TABLE generation_turns DROP COLUMN compaction_scaffold`, then insert a row with the old column list through `database.sqlDB`. Run `database.Migrate()` twice. Read with `TurnsForGeneration` and assert the old row still has its role, body and sequence and its flag is false.

**Verify**

```sh
gofmt -w internal/db/db.go internal/db/generations.go internal/db/migrations.go internal/db/recall.go internal/db/recall_test.go
scripts/test.sh quick ./internal/db -count=1 -run 'TestRecall|TestGenerationLifecycle|TestMigrate'
```

The targeted database tests pass. Commit as `ml-recall-compaction-duplicates: task 1 — persist compaction flags`.

## Task 2: Mark synthetic messages in the two compaction paths

**Goal** — Rebuilding the prompt marks the three generated messages in the archive while the original user goal and later actual output retain their eligibility.

**Files** — `internal/llm/schema/chat.go`, `internal/rollover/controller.go`, `internal/rollover/controller_test.go`, `internal/agent/handoff.go`, `internal/agent/rollover.go`, `internal/agent/rollover_test.go`.

**Steps**

1. Add the JSON-excluded field from Contracts to `schema.ChatMessage`, with a comment that it only controls Recall eligibility for archived compaction messages. Add this field initializer to the `db.ArchivedTurn` literal in `Controller.Archive`.

   ```go
   CompactionScaffold: msg.CompactionScaffold,
   ```

2. In the three-message `fresh = append(fresh, ...)` at the end of each of `rolloverAndContinue` and `summarizeAndContinue`, add `CompactionScaffold: true` to each of the existing `schema.ChatMessage` literals. The copied goal, summary and instruction receive exactly the same metadata. Keep the existing roles, bodies, marker placement, cursor reset and provider calls. The initial goal built by `Runner.RunTask` uses the default false value.
3. Extend `TestController_Archive_MapsMessagesToTurns` with an additional marked message after the two existing messages. Assert the first two rows are unmarked and the new row has its exact content, sequence and flag.
4. Add `TestRolloverAndContinueMarksArchivedScaffold` in `internal/agent/rollover_test.go`. Use `newRecordingRolloverStore`, `newRecordingController` and the runner setup used by `TestRolloverAndContinueResetsArchiveCursor`. Pass a real user goal into `rolloverAndContinue`, call the same entry point again with the rebuilt wire, append one ordinary assistant answer, then flush. Inspect the recording store by generation. Assert one unmarked original goal, a marked three-row block in each of the two rebuilt generations and an unmarked later assistant row. Assert the two copied goals still carry the same provider-facing content and user role.
5. Extend `TestSummarizeAndContinueResetsArchiveCursor` to retain its returned wire and assert the last three messages are marked in user–assistant–user order, retaining the existing cursor assertion.

**Verify**

```sh
gofmt -w internal/llm/schema/chat.go internal/rollover/controller.go internal/rollover/controller_test.go internal/agent/handoff.go internal/agent/rollover.go internal/agent/rollover_test.go
scripts/test.sh quick ./internal/rollover ./internal/agent -count=1 -run 'TestController_Archive|TestRollover|TestSummarizeAndContinue|TestPromptPrefixStableAcrossSteps'
```

The targeted controller and runner tests pass, including the prefix and cursor checks. Commit as `ml-recall-compaction-duplicates: task 2 — mark rebuilt prompt messages`.

## Task 3: Apply the same eligibility in search, inspection and quoting

**Goal** — A current or legacy replay block no longer contributes search hits or inspectable rows. Its original real goal and subsequent real response remain eligible.

**Files** — `internal/acp/service/recall.go`, `internal/acp/service/recall_test.go`.

**Steps**

1. Add `func legacyCompactionBlockStart(genSeq int, turns []db.ArchivedTurn) int` next to `recallEligibleArchived`. Return the **slice index** of the copied goal, or `-1`. Check only generations with `genSeq > 0`. Walk over the leading system rows, allowing an optional user-role row at sequence 1 and slice index 1 only when row 0 is system and row 1 starts with `Project context pack:`. Allow leading system skill rows after the pack. At the first other row, require three consecutive archive sequence numbers and this exact shape:

   | Role | Content requirement |
   | --- | --- |
   | user | Nonblank goal |
   | assistant | Starts with `Progress summary (earlier transcript was compacted to fit the context budget):\n\n` and has a nonblank body following the prefix |
   | user | Exactly one of the two historical continuation bodies below |

   Historical continuation bodies, expressed as Go string literals:

   ```go
   "Continue the task from that summary. Do not repeat work the summary marks as completed."
   "Continue the task from that summary. Do not repeat work the summary marks as completed. The summary is lossy: if you need a specific detail from earlier — an exact command, a file path, a decision and its reasoning — call transcript_read with a \"query\" to search the archived transcript rather than guessing or redoing the work."
   ```

   Require all three rows to be unmarked before treating them as legacy. Keep these legacy literals in the service compatibility check so future wording changes in the producer do not change how old rows are read. A later occurrence of the same text in the generation is ordinary history.
2. In `recallEligibleArchived`, get the legacy block index once before the existing segment loop. Skip marked rows and the three indices of a recognised legacy block **before** handling a user separator or adding an assistant candidate. Keep the existing flush and final-answer selection for other rows. An actual answer following the block can be emitted even if the next actual user message has not arrived. Preserve `TurnSeq` in every resulting reference. Leave `RecallContext` and `RecallQuote` routed through `recallListing`; the shared eligibility filter makes a synthetic reference unavailable in both.
3. Add `TestRecallOneOriginalAcrossCompactionGenerations` using `recallSession` and `recallArchive`. Seed one live user goal and its original archive at generation 0. Write the same goal twice more via two continuation blocks in generations 1 and 2. Table-drive both marked and unmarked variants, including both historical instruction forms and a blob-backed summary. Add a real answer with a unique phrase after the last block. Assert search returns exactly one goal with generation 0's reference, inspection of that reference resolves the original and quoting appends it to an existing draft. Assert the final answer is searchable and its context contains none of the three synthetic rows. Explicit refs to the copied goal, summary and continuation fail with `recall.ErrSourceUnavailable` from inspection and quote. Search for unique phrases from the summary and continuation also yields zero hits.
4. Add `TestRecallPreservesIndependentlyRepeatedGoals`. Archive an original and a separately submitted goal with identical text and timestamp in the same session. Put the second goal after a complete legacy block and before its own real assistant answer. Assert search returns the two distinct original references and excludes the replay. Add a fixture for a later generation with a near-match legacy trio where the continuation body differs, and assert its genuine user goal remains searchable.

**Verify**

```sh
gofmt -w internal/acp/service/recall.go internal/acp/service/recall_test.go
scripts/test.sh quick ./internal/acp/... ./internal/recall ./internal/db -count=1 -run 'Recall|TestGenerationLifecycle'
```

Before applying the eligibility change, the unmarked variant of the new service test reproduces the duplicate. With the change, all targeted tests pass. Commit as `ml-recall-compaction-duplicates: task 3 — filter compaction rows from recall`.

## Final verification

```sh
git diff --check
CGO_ENABLED=1 go build ./cmd/marshal
go vet ./...
scripts/test.sh full
```

Confirm the touched Go files are formatted and that the full checks pass. The Factory acceptance evidence should name the reproduced legacy hits and the two real repeated turns that remain. Review the provider prefix checks and the archive round-trip evidence because this change crosses the producer, SQLite and the ACP service. It has no dependency on the preference test plan.
