# Factory store hot set and fast clone — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md)
**Factory key** `factory-store-hot-set`
**Needs** None. **Not alongside** None. `factory-pass-watchdog` wraps `tick`'s
steps, and this plan doesn't edit `tick`.
**Authored against** `main` at `65b115caf`. Re-find the anchors on your base.
**Skill:** `marshal-writing-plans`

## Goal

`List()` stops copying the whole journal through JSON. It copies only live
items, with a fast deep clone. Reads that need archived items get them by id,
or by asking for them explicitly.

## Non-goals

Item contents, journal format and list response shape (spec Non-goals).

## Assumptions

- `factoryCopy[T any](v T) T` is a one-line generic in `factory_store.go` that
  marshals `v` to JSON and unmarshals it into a fresh `T`. It's used by
  `List()`, `Get()`, `append`, which stores `s.items[i.ID] = factoryCopy(i)`,
  and many other callers.
- `FactoryStore` holds `items map[string]FactoryItem` under `mu`. Replay sets
  `s.items[p.ItemID] = p.Item` in `replayOrdinary` and `replayCompacted`.
  `append` writes one item.
- `factorySubmissionSizes(items)` (`factory_submission.go`) counts
  `item.Submission.ID` over items that aren't discarded. It's called with
  `a.store.List()` in `factory_http.go`: in the single-item read, and in
  `factoryList`.
- `factoryList(includeDiscarded bool)` backs `GET /api/factory/items`, where
  `?include=discarded` sets the flag, and the MCP `factory_list`
  (`IncludeDiscarded`, `mcp_factory_tools.go`).
- `factoryQueueContext.item(id)` (`factory_queue_context.go`) answers from
  `q.byID` only. `q.c` is the controller.
- `retireClosedCheckouts`, the loop in `factory_retire.go` that skips items
  whose state is neither `closed` nor `discarded`, sweeps closed items every
  pass.
- `Recover` (`factory_recovery.go`) visits every item at start-up.

## Contracts

```go
// web/bridge/factory_clone.go (new)
// factoryDeepCopy returns a deep copy of v that marshals to the same JSON as
// v's JSON round trip.
func factoryDeepCopy[T any](v T) T

// web/bridge/factory_store.go
const factoryArchiveAfter = 24 * time.Hour
func factoryArchived(i FactoryItem, now time.Time) bool  // closed|discarded and UpdatedAt older than factoryArchiveAfter
func (s *FactoryStore) List() []FactoryItem               // live items only, sorted by ID
func (s *FactoryStore) ListAll() []FactoryItem            // every item, sorted by ID (the old List)
func (s *FactoryStore) SubmissionSizes() map[string]int   // from an index, no item copied
// The store gains: now func() time.Time (default time.Now; a test sets it),
// submissionSizes map[string]int.

// MCP factory_list input gains:
IncludeClosed bool `json:"includeClosed"`
```

## Task 1: the fast clone

**Goal:** `factoryCopy` is a reflection deep copy that is JSON-equivalent and
at least 10× faster.

**Files:**
- `web/bridge/factory_clone.go` (new)
- `web/bridge/factory_clone_test.go` (new)
- `web/bridge/factory_store.go`

**Steps:**
1. Write `factoryDeepCopy` with `reflect`. Use a recursive
   `copyValue(dst, src reflect.Value)` with these cases:
   - **Ptr:** nil stays nil; otherwise `reflect.New(elem)`, then recurse.
   - **Interface:** nil stays nil; otherwise copy the concrete value into a new
     value of its type, then `Set`.
   - **Slice:** nil stays nil; otherwise `reflect.MakeSlice(len, len)` and
     recurse per element. Byte slices use `reflect.Copy`.
   - **Map:** nil stays nil; otherwise `MakeMapWithSize` and recurse on the
     values; keys are values.
   - **Struct:** `dst.Set(src)` first, which copies unexported fields such as
     `time.Time`'s. Then, for each exported field whose kind is Ptr, Slice, Map,
     Interface or Struct, recurse into `dst.Field(i)`.
   - **Array:** recurse per element.
   - **Everything else:** `dst.Set(src)`.

   Cache nothing; the type set is small.
2. Replace the body of `factoryCopy` with `return factoryDeepCopy(v)`.
3. Equivalence test, `TestFactoryDeepCopyMatchesJSONRoundTrip`: for each item
   in the store test fixtures (the journal fixtures under `web/bridge/testdata`
   that `factory_store_test.go` replays) plus `factorySampleItem`-style
   builders, check that
   `json.Marshal(factoryDeepCopy(i)) == json.Marshal(jsonRoundTrip(i))`.
   Keep the old JSON round trip as the test helper `jsonRoundTrip`.
4. Independence test, `TestFactoryDeepCopyIsIndependent`: mutate nested
   slices, maps and pointers of the copy; the original is unchanged.
5. `BenchmarkFactoryCopy`: compare both copies on a large item, at least 1 MB of
   JSON, built from repeated rounds. Assert at least 10× in a test that runs
   unless `testing.Short()`, which compares ns/op from `testing.Benchmark`.

**Verify:** `go test ./web/bridge -run 'FactoryDeepCopy|FactoryCopySpeed' -count=1`
passes.

## Task 2: archived items and the submission index

**Goal:** `List()` is the hot set, `ListAll()` keeps the old behaviour, and the
submission sizes come from an index.

**Files:**
- `web/bridge/factory_store.go`
- `web/bridge/factory_submission.go`
- `web/bridge/factory_store_test.go`

**Steps:**
1. Add `factoryArchiveAfter` and `factoryArchived`, as in Contracts.
2. Add `now func() time.Time` to `FactoryStore`, set to `time.Now` in
   `openFactoryStore`.
   - `List()` skips `factoryArchived(i, s.now())` items.
   - `ListAll()` is the old body.
3. Add `submissionSizes map[string]int`, rebuilt at the end of replay by
   counting `Submission.ID` over items that aren't discarded, exactly as
   `factorySubmissionSizes` does.
   - On `append`, adjust it for the old and new item: subtract the old item's
     contribution and add the new one's.
   - `SubmissionSizes()` returns a copy under `mu`.

**Tests:**
- `TestListSkipsArchived`: an item closed 25h ago is listed only by `ListAll`;
  one closed 1h ago is in both.
- `TestGetAnswersArchived`.
- `TestSubmissionSizesIndexMatchesCount`: after replay and after a sequence of
  appends, including a discard, the index equals
  `factorySubmissionSizes(ListAll())`.

**Verify:** `go test ./web/bridge -run 'ListSkipsArchived|GetAnswersArchived|SubmissionSizesIndex' -count=1`
passes.

## Task 3: move the callers

**Goal:** each caller reads the set it needs, and no item read lists the
journal.

**Files:**
- `web/bridge/factory_http.go`
- `web/bridge/factory_queue_context.go`
- `web/bridge/factory_retire.go`
- `web/bridge/factory_recovery.go`
- `web/bridge/mcp_factory_tools.go`
- `web/bridge/factory_store_test.go`
- `web/bridge/factory_http_test.go`

**Steps:**
1. **Single-item read** (`factory_http.go`): replace
   `factorySubmissionSizes(a.store.List())` with `a.store.SubmissionSizes()`.
2. **`factoryList(includeDiscarded)`** becomes
   `factoryList(includeDiscarded, includeClosed bool)`:
   - with `includeClosed` it reads `ListAll()`, else `List()`;
   - sizes come from `SubmissionSizes()`.

   The route reads `?include=closed`. `include` may repeat, or be
   comma-separated; parse it the way `discarded` is parsed now. The MCP
   `factory_list` passes `IncludeClosed`; add it to the tool's input schema and
   description.
3. **`factoryQueueContext.item(id)`:** when the id isn't in `q.byID` and
   `q.c != nil && q.c.store != nil`, return `q.c.store.Get(id)`, with `ok`
   meaning the error is nil.
4. **`Recover`:** use `ListAll()`.
5. **Retirement:** each pass keeps using `List()`. Add a controller field
   `retireSweptAt time.Time`; every 10 minutes, the retirement loop runs once
   over `ListAll()` instead, so an archived item that still holds a checkout is
   retired eventually.
6. **Every other `store.List()` caller** stays on the hot `List()`:
   - `coordinator*.go`, which uses a different store; leave it alone;
   - `factory_completion_batch.go`, `factory_controller.go`,
     `factory_health.go`, `factory_host_loss.go`, `factory_merge_target.go`,
     `factory_ownership.go`, `factory_placement.go`,
     `factory_provider_pool_schedule.go`, `factory_queue_context.go`,
     `factory_revision_*.go`, `factory_status.go`,
     `factory_worker_request.go`, `factory_worker_transcript.go` and
     `factory_yield.go`.

   For each, confirm that its filter excludes `closed` and `discarded` items,
   or only reads by id through the view from step 3. If one reads closed items'
   history for anything other than an id lookup, switch it to `ListAll()` and
   note why in a comment.
7. Add a test hook, a counter of `List` and `ListAll` calls on the store,
   incremented under `mu`.

**Tests:**
- `TestItemReadDoesNotListJournal`: a GET of one item makes 0 list calls.
- `TestListRouteOmitsArchivedByDefault`, `TestListRouteIncludeClosed`.
- `TestNeedOnArchivedItemResolves`: an item whose need was merged and closed
  25h ago schedules as satisfied.
- `TestRetireSweepsArchivedEveryTenMinutes`.
- `TestMCPFactoryListIncludeClosed`.

**Verify:** `go test ./web/bridge -run 'ItemReadDoesNotList|ListRoute|NeedOnArchived|RetireSweeps|FactoryListIncludeClosed' -count=1`
passes.

## Task 4: the Studio asks for closed items where it shows them

**Goal:** any Studio view that lists closed items keeps working.

**Files:**
- the factory client in `app/lib/src/client/`, where it requests
  `/api/factory/items`
- the views that show closed or done items: search `app/lib/src` for
  `'closed'` together with an item list

**Steps:**
1. Add an `includeClosed` parameter to the client's list call. It appends
   `include=closed`.
2. Pass it from the views that show done or closed items. Default views stay
   on the hot list.

**Tests:** a client test checking that the query carries `include=closed` when
asked.

**Verify:** in `app/`, the client and model tests pass.

## Final verification

```bash
gofmt -l web/ | (! grep .)
go vet ./web/...
go test ./web/bridge/... -count=1
```

In `app/`, the analyzer is clean and the test suite passes.
