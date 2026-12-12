# A factory journal that stays the size of the factory

Draft design, 12 December 2026.

## Order

| Plan | Milestone | Needs |
| --- | --- | --- |
| [1. A small request index](plans/2026-12-12-factory-journal-size-1-request-index-plan.md) | The store keeps one small entry per request in memory, not a full copy of the item. | — |
| [2. Compaction](plans/2026-12-12-factory-journal-size-2-compaction-plan.md) | The journal is rewritten to its live records when it has grown well past them. | 1 |
| [3. A failure that repeats stops for a person](plans/2026-12-12-factory-journal-size-3-repeated-failure-plan.md) | A step that fails the same way three times in a row raises a decision instead of being sent again. | — |

## What strix showed

On 12 December, strix's factory journal (`state/factory/v1/journal.jsonl`) was
2.9 GB: 7,656 records for 77 items.

- **One loop made most of it.** Legibility 4 (`aa563967…`) has 2,293 records
  totalling 1.78 GB. Between 10:36 and 12:02 UTC on 11 December, a rebase
  that git could not apply was sent again on almost every scheduler pass: 707
  times. Commit `f363ebd75` fixed that path the same day. Nothing stops a
  different step from looping the same way.
- **Every record is the whole item.** `FactoryStore.append`
  (`web/bridge/factory_store.go:1334`) writes the full item, with every step
  and history event so far. An item's records grow with each step: legibility
  4's last was 1.3 MB. Nothing ever removes a record. Keeping only each item's
  latest record would leave **12.8 MB**.
- **Memory holds every record.** The store keeps each request's full payload
  in `requests` (`factory_store.go:57`, filled at lines 439 and 1363) so a
  retried request returns what it produced. With 7,656 full item copies, the
  daemon's resident memory was 5.4 GB.
- **Start-up reads it all.** `replay` (line 385) reads, checks and decodes
  every record, and `replayRecord` (line 421) re-encodes each one to compare
  it. The daemon took about two minutes from activation to serving. The
  replay is likely most of that; it has not been measured on its own.
- **A long item would freeze.** `append` refuses a record over 16 MiB
  (`factoryRecordLimit`, line 27). At about 1.7 KB per step, a loop like
  legibility 4's would reach that in under a day. The item could then never be
  updated again.

## Decisions

### J1. A small request index

The request map keeps, per request ID:
- the item ID;
- the command hash;
- the version the request produced;
- the byte offset and length of its record in the journal.

A retried request reads its one record back from disk and returns the item it
holds, as today. Retries are rare, and the record is checksummed.

### J2. Compaction

When the journal is more than four times the size of its live records, and
over 64 MiB, the store rewrites it when it opens, before it serves anything.

- **The new journal** starts with one base record, then one snapshot record
  per item holding its current state, then one index record listing every
  request ID the store has seen, each with its item, hash and version. After
  that, ordinary records continue.
- **Replay** accepts base, snapshot and index records only at the start, in
  that order. An item's first ordinary record after its snapshot must be its
  next version, as now.
- **The swap** writes the new file beside the old one and syncs it. It then
  renames the old file to `journal.<timestamp>.jsonl`, renames the new file
  into place, and syncs the directory. A crash at any point leaves one
  complete journal under the name the store opens.
- **One previous journal is kept**, for an operator to inspect. An older one
  is removed at the next compaction.
- **Retries after compaction.** A retry of a request whose record was
  compacted away returns the item at its current version, marked as a later
  version. Every caller of `replayRequest` and `ItemForRequest` is checked to
  accept that.
- **Format.** The new records use format 2. A store that predates them
  refuses the file as corrupt, as it would refuse any unknown format, so a
  rollback across this change needs the kept previous journal.

**Done** in `web/bridge/factory_store.go`: `factoryPayload` carries format 2's
`kind`, `base` and `index` fields; `replayCompacted` enforces the order;
`compact` writes, verifies and swaps the journal; `itemForEntry` answers a
compacted request from the live item. `MARSHAL_FACTORY_COMPACT` and the
`journal.<timestamp>.jsonl` kept file are documented in `docs/DEPLOYMENT.md`.

The plan names the design as `docs/marshal-factory/factory-journal-size-design.md`,
which is not in this repository: this file is the repository's copy of it, so J2
is marked done here.

### J3. A failure that repeats stops for a person

When the factory is about to send an item a step of the same kind as its
last three completed steps, and all three failed with the same error, it
raises a `repeated_failure` decision instead.

- **Same error** means the same text once commit IDs and numbers are masked.
- **The decision** names the step, the error and the count.
- **Retry** sends the step again. **Stop** stops the item.
- This catches any path that retries without asking, as the rebase loop did.
  It changes nothing on a path that already raises a decision.

## Non-goals

- **Delta records.** Writing only what changed would shrink every write, but
  it is a larger change to the format and to replay. Compaction bounds the
  file; deltas can come later.
- **The backlog journal** (`web/bridge/backlog_store.go`). It has its own
  file and its own growth, and is not measured here.

## What it gives strix

- The journal drops from 2.9 GB to about 13 MB at the first open after
  plan 2.
- Memory for requests drops from about 5 GB to a few megabytes after plan 1.
- Start-up no longer reads 2.9 GB.
- The next loop stops after three records, not seven hundred.
