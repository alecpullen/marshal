# Factory journal patches — spec

## Context

Every factory journal record (`factoryPayload`, format 1, in
`web/bridge/factory_store.go`) carries a full copy of the item it changes. On
2026-12-21:
- records averaged 202 KB;
- the journal grew 527 MB in 9 hours (2,240 records);
- the compacted journal before it was 461 MB.

Most of a record repeats bytes the journal already holds:
- one new history event re-sends the whole item;
- one new effect re-sends every earlier effect, round and approval.

Writing, fsyncing and later replaying all of that is wasted I/O. It also makes
compaction slow and memory-hungry.

`factory-ci-log-blobs` and `factory-store-hot-set` shrink items, by about a
third. They don't change the fact that every record re-sends the whole item.

## Design

- **D1 — a patch record.** Format 3 adds `factoryPatchPayload` with:
  `format` (3), `sequence`, `requestId`, `itemId`, `commandHash`, `version`
  (the item's new version) and `patch`, a JSON value.
  - Format 1 and 2 records are unchanged and still replay.
  - `replayRecord` decodes only `format` first, then dispatches.
- **D2 — the patch language.** It is RFC 7386 JSON merge patch for objects,
  extended for arrays, because RFC 7386 replaces arrays whole, and the bytes
  are in `effects`, `rounds` and `history`:
  - an object patch merges per key; `null` deletes the key;
  - when the old array is a strict prefix of the new one:
    `{"$append": [new elements…]}`;
  - same length with some elements changed:
    `{"$set": {"<index>": <patch of that element>}}`;
  - any other array change replaces the whole array;
  - a key whose new value is JSON `null`, where it held a value before, is
    written `{"$null": true}`, because a bare `null` means delete. Items have
    non-omitempty pointer fields such as `decision`;
  - an object key that begins with `$` is escaped, by doubling the `$`, so the
    operators can't collide with data. No factory field starts with `$`; the
    escape keeps that from mattering.
- **D3 — when to write a patch.** `append` diffs the stored item's JSON against
  the new item's JSON. It writes a patch record when the encoded patch is
  smaller than half of the encoded item, and the item has had fewer than
  `factoryPatchChain` (50) patch records since its last full record.
  Otherwise it writes a format 1 record. This bounds the replay work per item,
  and a record that changes most of an item stays whole.
- **D4 — replay.** A patch record is applied to the item's current JSON. The
  result is decoded into `FactoryItem` and goes through the same checks as a
  format 1 record:
  - `version == old+1`, `itemId` matches, `validateFactoryItem` passes;
  - `factoryBoundCheckLogs` and `factoryNormalizeForgeIDs` run;
  - the canonical re-encode check applies to the patch payload itself.

  A patch on an item that doesn't exist yet is corruption.
- **D5 — request replay.** A request whose record is a patch is indexed with
  `Length: 0`, which already means "answer the item at its current version". A
  compaction gives a removed record the same answer.
- **D6 — compaction is unchanged.** It writes format 2 snapshots of whole
  items. `live` accounting (`s.live`) counts an item's bytes since its last
  full record, so the compaction trigger still compares like with like.
- **D7 — the off switch.** `MARSHAL_FACTORY_PATCH=never` writes only format 1
  records, for rollback. The default is on. A build without this change can't
  read a journal that holds format 3 records. The release note says so, and
  compaction rewrites a journal to formats 1–2 only, so after a compaction an
  older build can read it.

## Decisions and trade-offs

- An extended merge patch instead of RFC 6902 JSON Patch: it is smaller for
  this data, and there's no path-index bookkeeping.
- Diffing JSON, not Go structs: one generic function, and it matches the record
  bytes exactly.
- Rolling back past a format 3 journal needs either a compaction first
  (`MARSHAL_FACTORY_COMPACT=always`), or the off switch on the newer build
  before downgrading. This is documented in the spec and in
  `docs/daemon/` next to the drain docs.

## Assumptions

- A typical record (a history event, an effect status change) patches to under
  10 KB, so a 20–50× cut in written bytes is expected.
- Replay cost rises by one JSON apply per patch record. That is bounded by D3's
  chain limit, and is small next to decoding 200 KB items.

## Non-goals

- Changing what an item holds.
- Compressing records.
- Changing format 2.

## Acceptance

- A property test passes over a recorded journal fixture: for every pair of
  consecutive versions of an item, `apply(diff(a, b), a) == b`, compared as
  canonical JSON.
- A journal mixing format 1, 2 and 3 records replays to the same items as one
  written with patches off.
- In a scripted run of 1,000 appends that mimic history and effect growth, the
  journal is at least 10× smaller with patches on.
