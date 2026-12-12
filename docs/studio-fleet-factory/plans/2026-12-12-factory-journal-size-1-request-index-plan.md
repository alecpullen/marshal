# Factory journal size 1: a small request index

Factory: `key: factory-journal-size-1`, `needs: []`, `notAlongside: []`.

The factory store keeps one small entry per request in memory instead of a
full copy of the item the request produced. A retried request reads its
record back from the journal.

- **Design:** [factory-journal-size-design.md](../factory-journal-size-design.md), J1.
- **Authored against:** `main` at `f26ea6d2c`.
- **Executed as:** one commit per task, `factory-journal-size-1: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move.

## Findings

1. **The map.** `FactoryStore.requests` is a `map[string]factoryPayload`
   (`web/bridge/factory_store.go:57`). A `factoryPayload` (line 38) holds the
   whole `FactoryItem`.
2. **Who fills it.** `replayRecord` (line 421) adds every replayed record's
   payload (line 439). `append` (line 1334) adds a copy of every new one
   (line 1363).
3. **Who reads it.**
   - `replayRequest` (line 1029) refuses a request ID reused for a different
     command, and otherwise returns a copy of the item the request produced.
   - `ItemForRequest` (line 1042) returns the same item.
   - Replay refuses a duplicate request ID as corruption (line 431).
4. **The file.** `replay` (line 385) reads the journal in order and knows each
   record's offset. `append` knows the store's size before it writes, which
   is the new record's offset. The file is opened read-write (line 294).
5. **On strix.** 7,656 records, 2.9 GB, and 5.4 GB of daemon memory.

## Decisions

1. **The entry.** A request's entry holds:
   - the item ID;
   - the command hash;
   - the version it produced;
   - the record's offset and length in the journal.
2. **Reading a result.** `replayRequest` and `ItemForRequest` read the record
   at the entry's offset with a positioned read, check its checksum, decode
   it, and return its item.
   - A read or checksum failure is the store's corruption error, as a bad
     record at open is.
   - These calls stay under the store's lock, as today.
3. **Conflicts and duplicates** are decided from the entry alone, with no
   read: same ID, different item or hash.
4. **Nothing on disk changes.** The journal format and its replay rules stay
   as they are.

## Non-goals

- Compaction, which is plan 2.

## Contracts

- `web/bridge`: type `factoryRequestEntry {ItemID, CommandHash string;
  Version uint64; Offset, Length int64}`; `FactoryStore.requests` becomes a
  map to it; method `FactoryStore.readRecordAt(offset, length)`.

## Tasks

1. **The entry and the index.** Implement Decisions 1, 3 and 4 in replay and
   append.
   - Tests: `TestRequestIndexHoldsNoItemCopies` (the entry type has no item
     field), `TestReusedRequestIDForAnotherCommandIsRefused`,
     `TestDuplicateRequestInTheJournalIsStillCorrupt`.
2. **Reading a result.** Implement Decision 2.
   - Tests: `TestRetriedRequestReturnsTheItemItProduced` (after later
     updates, a retry returns the older version), the same after a close and
     reopen, `TestItemForRequestReadsItsRecord`,
     `TestCorruptRecordAtAnIndexedOffsetIsReported`.
3. **Memory.** A test that measures it: replay a generated journal of 2,000
   records for one item whose history grows with each record. Assert the
   heap after replay is within a small multiple of the live items, not of the
   journal.
   - Test: `TestReplayMemoryTracksLiveItemsNotTheJournal`.
4. **Documentation.** Note the index in the store's package comment and mark
   J1 done in `factory-journal-size-design.md`.

## Verification

`CGO_ENABLED=1 go test ./web/bridge/...`, `go vet ./web/...`, `gofmt -l web`,
and `TestWebIsStdlibOnly`.
