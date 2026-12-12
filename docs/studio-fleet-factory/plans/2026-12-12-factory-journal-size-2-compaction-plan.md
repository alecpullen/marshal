# Factory journal size 2: compaction

Factory: `key: factory-journal-size-2`, `needs: [factory-journal-size-1]`, `notAlongside: []`.

When the factory journal has grown well past its live records, the store
rewrites it when it opens: a base record, a snapshot of each item, an index of
every request ID, then ordinary records as before. The previous journal is
kept once.

- **Design:** [factory-journal-size-design.md](../factory-journal-size-design.md), J2.
- **Authored against:** `main` at `f26ea6d2c`, plus journal size plan 1.
- **Executed as:** one commit per task, `factory-journal-size-2: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move.

## Findings

1. **Opening.** `OpenFactoryStore` (`web/bridge/factory_store.go:270`) takes
   `owner.lock`, opens `journal.jsonl` (line 294) and replays it. The lock
   means no other process has the file open while this runs.
2. **Replay rules.** `replayRecord` (line 421) requires, for every record:
   - format 1;
   - a sequence one above the last;
   - a payload that re-encodes to the same bytes;
   - a request ID not seen before;
   - an item version one above the item's last;
   - an item that `validateFactoryItem` accepts.
3. **Recovery.** `recover` (line 345) repairs a torn tail by comparing the
   file with the store's last good size. It refuses a replaced file
   (`os.SameFile`).
4. **Request results.** After plan 1, `replayRequest` and `ItemForRequest`
   read a request's record from its offset.
5. **Callers of request results.** Find every caller of `replayRequest` and
   `ItemForRequest` (the create, update, replace and discard paths, and the
   durable intents that reconcile by request ID). Each must be read to see
   what it does with the returned item.
6. **On strix.** 2.9 GB journal; latest record per item 12.8 MB for 77 items.

## Decisions

1. **When.**
   - At open, after replay and before the store serves, compact when the
     file is over 64 MiB and over four times the bytes of the latest record
     per item.
   - An environment variable, `MARSHAL_FACTORY_COMPACT=never|always`, lets an
     operator or a test turn compaction off or force it.
2. **Format 2 records.**
   - `base`: the sequence the compacted journal continues from, when it was
     written, and the previous file's size and record count.
   - `snapshot`: one item at its current version.
   - `index`: a list of `{requestId, itemId, commandHash, version}` for every
     request the store has seen. It may be split across several records so
     none nears the record limit.

   Each is checksummed like a format 1 record.
3. **Replay.**
   - A format 2 journal starts with one `base`, then `snapshot`s in any item
     order, then `index` records, then format 1 records.
   - A snapshot sets the item and its version. An index entry is a request
     whose record no longer exists: its offset is unset.
   - Format 1 records then follow the existing rules.
   - Anything out of that order is corruption.
4. **The swap.**
   1. Write `journal.compact.tmp`, sync it, and replay it in memory to check
      it gives the same items and request IDs as the store holds.
   2. Rename `journal.jsonl` to `journal.<UTC timestamp>.jsonl`.
   3. Rename the temporary file to `journal.jsonl`.
   4. Sync the directory, then open the new file for appending.
   5. Remove any older kept journal.

   A crash before step 3 leaves the old journal in place. A temporary file
   is removed at the next open.
5. **Retries after compaction.** A request whose entry has no offset returns
   the item's current version.
   - Check every caller from Finding 5. Where a caller would misread a later
     version as its own result, change it to compare versions.
   - Record what each caller does in the commit message.
6. **Logging.** One line at open reports:
   - the sizes before and after;
   - the record counts;
   - how long compaction took.

## Non-goals

- Compacting while the store is serving.
- Delta records.

## Contracts

- `web/bridge`: format 2 payload kinds `base`, `snapshot`, `index`;
  `factoryCompactNeeded(size, live int64) bool`;
  `FactoryStore.compact() error`.
- Environment: `MARSHAL_FACTORY_COMPACT`.

## Tasks

1. **Format 2 records and their replay.** Implement Decisions 2 and 3.
   - Tests: `TestCompactedJournalReplaysToTheSameItems`,
     `TestSnapshotAfterAnOrdinaryRecordIsCorrupt`,
     `TestOrdinaryRecordAfterASnapshotMustBeTheNextVersion`,
     `TestIndexedRequestIDCannotBeReused`,
     `TestFormat2RecordWithABadChecksumIsCorrupt`.
2. **Compaction and the swap.** Implement Decisions 1, 4 and 6.
   - Tests: `TestJournalOverTheThresholdIsCompactedAtOpen`,
     `TestSmallJournalIsNotCompacted`, `TestCompactNeverAndAlways`,
     `TestCrashBeforeTheRenameKeepsTheOldJournal` (fail the second rename),
     `TestLeftoverTemporaryFileIsRemoved`,
     `TestOnlyOnePreviousJournalIsKept`,
     `TestAppendsAfterCompactionReplay`.
3. **Retries after compaction.** Implement Decision 5.
   - Tests: `TestRetryOfACompactedRequestReturnsTheCurrentItem`, and one test
     per caller changed.
4. **A large journal.** A test that generates a journal shaped like strix's:
   one item with 2,000 records whose history grows, and 50 small items.
   - Check that compaction leaves only live records and that reopening
     replays the compacted file only.
   - Test: `TestLoopShapedJournalCompactsToItsLiveSize`.
5. **Documentation.** Describe the format, the swap and the kept journal in
   the store's package comment and `docs/DEPLOYMENT.md`'s state section (how
   to roll back across format 2 using the kept journal). Mark J2 done in
   `factory-journal-size-design.md`.

## Verification

`CGO_ENABLED=1 go test ./web/bridge/...`, `go vet ./web/...`, `gofmt -l web`,
and `TestWebIsStdlibOnly`.

Before deploying to strix, copy its journal and open the copy with
`MARSHAL_FACTORY_COMPACT=always` in a scratch state directory, to confirm the
items and request IDs match.
