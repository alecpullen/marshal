# Factory CI log blobs — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md)
**Factory key** `factory-ci-log-blobs`
**Needs** None. **Not alongside** `factory-store-hot-set`, because both edit
`factory_store.go`'s `append`, replay and list paths.
**Authored against** `main` at `65b115caf`. Re-find the anchors on your base.
**Skill:** `marshal-writing-plans`

## Goal

CI log tails leave the item: the item keeps a 4 KB excerpt and a content hash.
The full log lives in a blob file that prompts read on dispatch.

## Non-goals

Other large fields, and HTTP blob serving (spec Non-goals).

## Assumptions

- `contract.FactoryCheck` (`web/bridge/contract/factory.go`) has
  `LogTail string json:"logTail"`.
- `checkLogLimit = 256 << 10` (`forge.go`), and `tailString(s, n)` (`forge.go`)
  cuts on a UTF-8 boundary.
- `factoryBoundCheckLogs(&i)` (`factory_store.go`) runs at the start of
  `FactoryStore.append(request, hash string, i FactoryItem)`, which stores
  `s.items[i.ID] = factoryCopy(i)`.
- Item validation refuses `len(c.LogTail) > checkLogLimit`; search
  `check log exceeds limit`.
- Replay stores items at `s.items[p.ItemID] = p.Item`, in `replayOrdinary` and
  in `replayCompacted`.
- `FactoryStore.compact()` writes a format 2 journal, and
  `removeOlderJournals` cleans up after it.
- The prompt is built by
  `buildFactoryPrompt(item, effect, unintegrated, builtOn, resumedFromYield, describeDiff)`
  (`factory_prompts.go`), called from:
  - `factory_workers.go`, on the worker dispatch path;
  - the two wrappers in `factory_prompts.go` that pass `nil` or `children`.
- The PR body pastes `check.LogTail` in `factory_prbody.go`, in the failing
  checks loop.

## Contracts

```go
// contract.FactoryCheck — appended after LogTail-adjacent fields, omitempty:
// LogRef names the blob holding the check's full log tail when LogTail is
// only its last factoryLogExcerpt bytes: "sha256:<hex>". Empty when LogTail
// is the whole tail.
LogRef string `json:"logRef,omitempty"`

// web/bridge/factory_blobs.go (new)
const factoryLogExcerpt = 4 << 10
const factoryBlobGCMinAge = time.Hour
type factoryBlobs struct{ dir string }
func (b factoryBlobs) put(text string) (ref string, err error)  // sha256, temp+rename, skip if present
func (b factoryBlobs) get(ref string) (string, bool)
func (b factoryBlobs) gc(referenced map[string]bool, now time.Time) (removed int, err error)

// web/bridge/factory_store.go
func (s *FactoryStore) externalizeLogs(i *FactoryItem)          // caller holds mu
func (s *FactoryStore) CheckLog(c FactoryCheck) string
func (s *FactoryStore) HydrateCheckLogs(i FactoryItem) FactoryItem // newest round only; i is the caller's copy
```

## Task 1: blob storage

**Goal:** a small, tested content-addressed blob store.

**Files:**
- `web/bridge/factory_blobs.go` (new)
- `web/bridge/factory_blobs_test.go` (new)

**Steps:**
1. `put`:
   - compute `h := sha256.Sum256([]byte(text))`;
   - the path is `dir/<hex>.log`; if the file exists, return the ref;
   - otherwise `MkdirAll(dir, 0o700)`, write to `dir/.tmp-<hex>-<rand>` with
     mode 0600, sync it, then rename it into place;
   - return `"sha256:" + hex`.
2. `get`: parse the ref, read the file, and return `(text, true)`. A bad ref, a
   missing file, or contents whose hash doesn't match the ref return
   `("", false)`.
3. `gc`: for each `*.log` whose name is not in `referenced` and whose mtime is
   older than `factoryBlobGCMinAge`, remove it. Leave `.tmp-*` files older than
   an hour removed too.

**Tests:**
- `TestBlobPutGetRoundTrip`;
- `TestBlobPutIdempotent`;
- `TestBlobGetRejectsCorrupt`;
- `TestBlobGCKeepsReferencedAndYoung`.

**Verify:** `go test ./web/bridge -run 'Blob' -count=1` passes.

## Task 2: externalize in the store

**Goal:** stored items never hold a log tail longer than 4 KB. Older records
are externalized on replay.

**Files:**
- `web/bridge/contract/factory.go`
- `web/bridge/factory_store.go`
- `web/bridge/factory_blobs_test.go`
- `app/lib/src/client/contract.g.dart` (regenerated)

**Steps:**
1. Add `LogRef` to `FactoryCheck`, then regenerate Dart:
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
2. `FactoryStore` gets a `blobs factoryBlobs` field, set in `openFactoryStore`
   to `filepath.Join(filepath.Dir(dir), "blobs")`. `dir` is `…/factory/v1`, so
   blobs sit beside it.
3. `externalizeLogs(i)`: for every round and every check with
   `len(LogTail) > factoryLogExcerpt && LogRef == ""`:
   - call `ref, err := s.blobs.put(LogTail)`;
   - on success, set `LogRef = ref` and
     `LogTail = tailString(LogTail, factoryLogExcerpt)`;
   - on error, log once and leave the check unchanged, so the item stays valid
     because the old limit still applies.
4. In `append`, call `s.externalizeLogs(&i)` right after
   `factoryBoundCheckLogs(&i)` and before the record is marshalled. The
   journalled record then carries the small item.
5. In replay, after each `s.items[...] = p.Item`, externalize that stored item
   in place: take it out of the map, externalize it, put it back. This doesn't
   rewrite the journal; the next compaction writes the small items.
6. `CheckLog(c)`: if `c.LogRef != ""`, try `blobs.get`; on success return the
   text. Otherwise return `c.LogTail`.
7. `HydrateCheckLogs(i)`: for the last round only, replace each check's
   `LogTail` with `CheckLog(check)` and clear its `LogRef`. Don't take `s.mu`:
   blobs are immutable files.

**Tests:**
- `TestAppendExternalizesLongLogs`: a 100 KB log is journalled as 4 KB plus a
  ref, the blob holds 100 KB, and `CheckLog` returns it.
- `TestShortLogStaysInline`.
- `TestReplayExternalizesOldRecords`: a journal fixture record with an inline
  200 KB log replays to a small item plus a blob.
- `TestBlobWriteFailureKeepsInline`: with `blobs.dir` read-only, `append` still
  succeeds, and the log stays inline.

**Verify:** `go test ./web/bridge -run 'Externalize|ShortLogStaysInline|ReplayExternalizes|BlobWriteFailure' -count=1`
passes, and `go test ./web/bridge/contract/dartgen -count=1` passes.

## Task 3: readers and garbage collection

**Goal:** prompts see the full log, and unreferenced blobs are collected.

**Files:**
- `web/bridge/factory_workers.go`
- `web/bridge/factory_prompts.go`
- `web/bridge/factory_store.go`
- `web/bridge/factory_blobs_test.go`

**Steps:**
1. In `factory_workers.go`, right before
   `prompt, err := buildFactoryPrompt(item, effect, …)`, set
   `item = <the controller's store>.HydrateCheckLogs(item)`. Use the store
   handle that function already reaches; follow `c.store` through the fleet's
   factory if needed. The two wrapper callers in `factory_prompts.go` build
   prompts for the same dispatch path. Hydrate at their callers the same way,
   or inside the wrappers if they hold a controller.
2. The PR body is unchanged: it now pastes the 4 KB excerpt. Add a line after
   the fenced excerpt when `check.LogRef != ""`:
   `"(last 4 KB of the log; the full log is at the check's link)"`.
3. GC: at the end of a successful `compact()`, build
   `referenced` from every item's `LogRef`s, still under `mu`. Then call
   `s.blobs.gc(referenced, time.Now())` after releasing `mu`, and log the
   count removed.

**Tests:**
- `TestPromptAfterCIFailureHasFullLog`: build a prompt for a repair round
  whose stored check has a ref. The prompt contains text from the start of the
  original 100 KB log, which isn't in the excerpt.
- `TestPRBodyNotesExcerpt`.
- `TestCompactCollectsUnreferencedBlobs`.

**Verify:** `go test ./web/bridge -run 'PromptAfterCIFailureHasFullLog|PRBodyNotesExcerpt|CompactCollects' -count=1`
passes.

## Final verification

```bash
gofmt -l web/ | (! grep .)
go vet ./web/...
go test ./web/bridge/... -count=1
```
