# Factory journal patches — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md)
**Factory key** `factory-journal-patches`
**Needs** `factory-store-hot-set`, `factory-ci-log-blobs`: all three edit
`factory_store.go`'s append and replay, so this lands on top of them.
**Not alongside** None.
**Authored against** `main` at `65b115caf`. Re-find the anchors on your base,
after the two needs merge.
**Skill:** `marshal-writing-plans`

## Goal

Journal records carry a patch from the item's previous version instead of a
full copy. Replay and request answers stay correct, and older formats still
replay.

## Non-goals

Item contents, compression, and format 2 changes.

## Assumptions

- In `web/bridge/factory_store.go`:
  - `factoryPayload{Format, Sequence, RequestID, ItemID, CommandHash, Item, Kind, Base, Index}`;
  - the formats are `factoryFormatOrdinary = 1` and
    `factoryFormatCompacted = 2`;
  - `factoryRecord{Payload json.RawMessage, Checksum string}`, and
    `factoryEncodeRecord(p)` encodes a record.
- `replayRecord(line, offset, length)` unmarshals the record and checks
  `factoryDigest(r.Payload) == r.Checksum`. It unmarshals `p`, checks that
  `json.Marshal(p)` equals `r.Payload` exactly, then switches on `p.Format` to
  `replayOrdinary` or `replayCompacted`.
- `replayOrdinary` checks the sequence, request and version and calls
  `validateFactoryItem`. It stores the item, then the request entry
  `factoryRequestEntry{ItemID, CommandHash, Version, Offset, Length}`, and
  updates `s.seq`, `s.itemSeq`, `s.lastAt`, `s.records` and
  `s.live[p.ItemID] = length`.
- `itemForEntry(entry)` answers the current item when `entry.Length == 0`.
  Otherwise it reads the record at the offset.
- `append(request, hash, i)` builds a format 1 payload, writes it, syncs it,
  then updates the same fields.
- `compactAllowed` reads `MARSHAL_FACTORY_COMPACT`, so follow that pattern for
  the env switch.

## Contracts

```go
// web/bridge/factory_patch.go (new)
const factoryFormatPatch = 3
const factoryPatchChain = 50

type factoryPatchPayload struct {
	Format      uint64          `json:"format"`
	Sequence    uint64          `json:"sequence"`
	RequestID   string          `json:"requestId"`
	ItemID      string          `json:"itemId"`
	CommandHash string          `json:"commandHash"`
	Version     uint64          `json:"version"`
	Patch       json.RawMessage `json:"patch"`
}

// factoryJSONDiff returns a patch that turns a into b, both JSON documents.
func factoryJSONDiff(a, b []byte) (json.RawMessage, error)
// factoryJSONApply applies patch to a.
func factoryJSONApply(a []byte, patch json.RawMessage) ([]byte, error)

// FactoryStore gains:
//   patchChain map[string]int   // patch records since the item's last full record
//   itemJSON   map[string][]byte // the stored item's canonical JSON, kept with s.items
```

## Task 1: the patch language

**Goal:** diff and apply are pure, round-trip exactly, and are fuzzed.

**Files:**
- `web/bridge/factory_patch.go` (new)
- `web/bridge/factory_patch_test.go` (new)

**Steps:**
1. Decode both documents with `json.Decoder.UseNumber()` into `any`.
2. `diff(a, b any) (patch any, same bool)`:
   - **Both objects:** for each key in `b` that differs from `a`, recurse; for
     each key in `a` missing from `b`, emit `null`. A key that starts with `$`
     is escaped by prefixing another `$`.
   - **Both arrays:**
     - when `len(b) > len(a)` and `a` deep-equals `b[:len(a)]`, emit
       `{"$append": b[len(a):]}`;
     - when the lengths are equal, emit `{"$set": {idx: diff(a[i], b[i])}}`
       for the changed indexes;
     - otherwise emit `b`.
   - **Otherwise:** emit `b` when it differs.
   - The top level is always an object, an item.
3. A value that is itself `null` in `b`, where `a` had the key, can't be told
   apart from a deletion. Handle it with
   `{"$null": true}`: apply sets the key to JSON null. The item has
   non-omitempty pointer fields such as `decision`, so this matters.
4. `apply(a, patch)` mirrors `diff`, unescaping `$$` keys. A malformed
   operator returns an error.
5. Encode the result with `json.Marshal`; Go sorts map keys, so the output is
   deterministic. The diff's output must re-apply to exactly
   `json.Marshal(FactoryItem)` of `b` after both pass through a
   `FactoryItem` decode/encode round trip. Test it that way.

**Tests:**
- `TestJSONDiffApplyRoundTrip`: a table with object add, change and delete,
  null versus absent, array append, element set, array replace, nested arrays,
  and `$`-prefixed keys.
- `TestJSONDiffItemsFixture`: for consecutive versions of each item in a test
  journal fixture (`web/bridge/testdata`; build one by running a scripted
  sequence of store updates if none exists), check that `apply(diff)` equals
  the next version.
- `FuzzJSONDiffApply`: seeded with the fixture; the round trip must hold.

**Verify:** `go test ./web/bridge -run 'JSONDiff' -count=1` passes, and
`go test ./web/bridge -fuzz FuzzJSONDiffApply -fuzztime 60s` runs clean.

## Task 2: write and replay patch records

**Goal:** `append` writes patches when they help, and replay applies them under
the same checks.

**Files:**
- `web/bridge/factory_store.go`
- `web/bridge/factory_patch.go`
- `web/bridge/factory_patch_store_test.go` (new)

**Steps:**
1. Keep `itemJSON[id]`, the canonical JSON of the stored item, everywhere
   `s.items[id]` is set: replay (ordinary, compacted and patch) and `append`.
   This avoids re-marshalling the old item on every append.
2. In `append`, after `factoryBoundCheckLogs`, `factoryNormalizeForgeIDs` and
   log externalization (if `factory-ci-log-blobs` is on your base):
   - `newJSON := json.Marshal(i)`;
   - if `MARSHAL_FACTORY_PATCH` isn't `never`, an old JSON exists,
     `s.patchChain[i.ID] < factoryPatchChain`, and
     `patch := factoryJSONDiff(old, newJSON)` encodes to under
     `len(newJSON)/2`, write a `factoryPatchPayload` record. Use
     `factoryEncodeRecord`'s checksum scheme, generalised to take any payload
     value; keep the old signature as a wrapper. Then increment
     `patchChain[i.ID]` and index the request with `Length: 0`;
   - otherwise write format 1 as today, and reset `patchChain[i.ID] = 0`.
3. Replay dispatch: in `replayRecord`, unmarshal
   `struct{ Format uint64 json:"format" }` first. For format 3, unmarshal
   `factoryPatchPayload`, run the canonical re-encode check on it, and call
   `replayPatch(p, offset, length)`. Otherwise keep the existing path.
4. `replayPatch`:
   - the sequence must be `s.seq+1`, the request new, and the item must exist;
   - `newJSON := factoryJSONApply(s.itemJSON[id], p.Patch)`, then decode it into
     `FactoryItem` and apply `factoryBoundCheckLogs` and
     `factoryNormalizeForgeIDs`;
   - `item.Version` must equal `p.Version`, which must equal `old.Version+1`,
     `item.ID` must equal `p.ItemID`, and `validateFactoryItem` must pass;
     otherwise return `ErrFactoryCorrupt`;
   - store the item and its JSON; index the request with `Length: 0`;
   - update `seq`, `itemSeq`, `lastAt` and `records`, and add to `s.live[id]`
     rather than replacing it, per spec D6;
   - increment `patchChain[id]`.
5. A format 3 record inside a compacted preamble is corruption, as a format 1
   record is today: it ends the preamble.

**Tests:**
- `TestAppendWritesPatchForSmallChange`: one history event gives a format 3
  record under 10 KB.
- `TestAppendWritesFullAfterChainLimit`.
- `TestAppendWritesFullForLargeChange`.
- `TestReplayMixedFormats`: build a journal with appends under
  `never/default/never`, plus a compaction. Reopening it gives items equal,
  in canonical JSON, to a journal written with patches off.
- `TestPatchRequestReplayAnswersCurrent`: a repeated request whose record was a
  patch returns the item at its current version.
- `TestCorruptPatchRefused`: a patch that sets the version wrong, or targets a
  missing item, makes replay fail with `ErrFactoryCorrupt`.
- `TestJournalShrinks`: 1,000 scripted appends on 10 items, adding history and
  effects; the file is at least 10× smaller than with `never`.

**Verify:** `go test ./web/bridge -run 'AppendWrites|ReplayMixed|PatchRequestReplay|CorruptPatch|JournalShrinks' -count=1`
passes, and so do the existing store tests:
`go test ./web/bridge -run 'FactoryStore|Compact|Replay' -count=1`.

## Task 3: operator notes

**Goal:** the rollback path is written down.

**Files:**
- `docs/daemon/` (the drain and restart docs; add a section, or a short
  `factory-journal.md` linked from there)

**Steps:** document `MARSHAL_FACTORY_PATCH=never`, and that a downgrade past
this change needs either a compaction
(`MARSHAL_FACTORY_COMPACT=always` for one start) or the switch set first.

**Verify:** the doc builds, which is Markdown only, and the links resolve.

## Final verification

```bash
gofmt -l web/ | (! grep .)
go vet ./web/...
go test ./web/bridge/... -count=1
```
