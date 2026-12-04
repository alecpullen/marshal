# Factory queue 4: the backlog

Give each project a ranked backlog of work not yet planned, writable by the
person and by permitted MCP clients, from which a working draft or a factory
draft is started. The [specification](../factory-queue-spec.md) §6, §7.1's
backlog routes and §7.2's backlog tools are the contract; the
[design](../factory-queue-design.md), decisions 1–6, gives the reasons.

- **Authored against**: `main` at `5d1c29ea`.
- **Executed as**: one commit per task, `factory-queue-4: task N — <title>`.
- **Depends on**: nothing to build. Task 3 sets `FactoryItem.BacklogEntryID`,
  declared by plan 2; if plan 2 has not merged, task 3 adds the field itself
  exactly as plan 2's contract declares it.

## Findings

All read from `main`; nothing was run.

1. **`WorkingDraftStore` is the model to follow** (`working_draft_store.go`): a
   checksummed JSONL journal, request-id replay keyed by a digest of the
   operation, `expectedVersion` on every write, tombstones, and an owner lock
   (`working_draft_lock_unix.go`). It is opened in `Server.workingDraftSetup`
   (`working_draft_http.go:60`) under the fleet's state directory, and its
   routes are registered by `workingDraftRoutes`.
2. **A working draft is created with a `WorkingDraftContent`** through
   `WorkingDraftStore.Create(projectRoot, requestID, content)`.
3. **An item's completion status is `complete` or open**
   (`FactoryCompletion.Status`, `contract/factory.go:698`). An item is closed
   when its state is `closed`.
4. **A grant capability is threaded through five places**, as
   `AssessPlanChanges` shows: the contract grant
   (`contract/clients.go`, `MCPFactoryProjectGrant`), the stored grant and its
   layers (`client.go`), the capability name and lookup
   (`mcp_factory_auth.go:30`, 245, 271), the tool's authorization call, and the
   Studio's access editor.
5. **The controller exposes item changes to the server** through
   `SetPullRecorder` (`factory_controller.go`), called with the before and
   after of an update.

## Decisions

1. **The backlog is its own store**, `BacklogStore`, at
   `<state>/factory/backlog/v1`, opened beside the working drafts. It shares no
   journal with the factory: an entry is not a work item's history.
2. **An entry's link to its draft or item is written by the backlog store**,
   driven from the bridge: the Studio's start route, the MCP create-draft path,
   the working-draft conversion, and an item observer on the controller.
3. **The item observer is reconciling, not exact.** On start-up and on every
   item change it compares each started entry with its item and corrects the
   entry. A missed event is repaired by the next one or the next start.
4. **`backlog` is an optional grant capability**, absent meaning none, so every
   stored grant round-trips unchanged.
5. **Rank uses plan 2's `factoryRankBetween`** if plan 2 has merged; otherwise
   this plan adds it in `web/bridge/rank.go` with plan 2's tests, and plan 2
   reuses it.

## Non-goals

- Edges between entries.
- Studio surfaces (plan 5).
- Importing issues as entries. A link to an issue is enough for now.

## Contracts

```go
// web/bridge/contract/backlog.go (new)
type BacklogEntry struct {
	ID          string        `json:"id"`
	ProjectRoot string        `json:"projectRoot"`
	Title       string        `json:"title"`
	Notes       string        `json:"notes,omitempty"`
	Tags        []string      `json:"tags,omitempty"`
	Links       []BacklogLink `json:"links,omitempty"`
	Rank        string        `json:"rank"`
	State       string        `json:"state"` // open | started | done | dropped
	Source      BacklogSource `json:"source"`
	Started     *BacklogStart `json:"started,omitempty"`
	Note        string        `json:"note,omitempty"`
	Version     uint64        `json:"version"`
	CreatedAt   time.Time     `json:"createdAt"`
	UpdatedAt   time.Time     `json:"updatedAt"`
}
type BacklogLink struct {
	Kind  string `json:"kind"` // issue | pr | item | finding | entry | url
	Ref   string `json:"ref"`
	Title string `json:"title,omitempty"`
}
type BacklogSource struct {
	Kind     string `json:"kind"` // person | client
	ClientID string `json:"clientId,omitempty"`
}
type BacklogStart struct {
	DraftID string `json:"draftId,omitempty"`
	ItemID  string `json:"itemId,omitempty"`
}
type BacklogEntryCreate struct {
	RequestID   string        `json:"requestId"`
	ProjectRoot string        `json:"projectRoot"`
	Title       string        `json:"title"`
	Notes       string        `json:"notes,omitempty"`
	Tags        []string      `json:"tags,omitempty"`
	Links       []BacklogLink `json:"links,omitempty"`
}
type BacklogEntryUpdate struct {
	RequestID       string        `json:"requestId"`
	ExpectedVersion uint64        `json:"expectedVersion"`
	Title           *string       `json:"title,omitempty"`
	Notes           *string       `json:"notes,omitempty"`
	Tags            *[]string     `json:"tags,omitempty"`
	Links           *[]BacklogLink `json:"links,omitempty"`
	State           string        `json:"state,omitempty"` // open | dropped
	Before          string        `json:"before,omitempty"`
	After           string        `json:"after,omitempty"`
}
// MCPFactoryProjectGrant gains:  Backlog bool `json:"backlog,omitempty"`
// WorkingDraftContent gains:     BacklogEntryID string `json:"backlogEntryId,omitempty"`

// web/bridge/backlog_store.go (new)
func OpenBacklogStore(dir string, now func() time.Time) (*BacklogStore, error)
func (s *BacklogStore) Create(c BacklogEntryCreate, source BacklogSource) (BacklogEntry, error)
func (s *BacklogStore) Update(id string, u BacklogEntryUpdate) (BacklogEntry, error)
func (s *BacklogStore) Delete(id, requestID string, expectedVersion uint64) (BacklogEntry, error)
func (s *BacklogStore) Start(id, requestID string, expectedVersion uint64, start BacklogStart) (BacklogEntry, error)
func (s *BacklogStore) Settle(id string, start BacklogStart, state, note string) (BacklogEntry, error) // reconciler only
func (s *BacklogStore) Get(id string) (BacklogEntry, error)
func (s *BacklogStore) List(projectRoot string) ([]BacklogEntry, error) // rank order, no tombstones
```

## Task 1: The store

**Goal.** Entries persist, replay, rank, and refuse stale and invalid writes.

**Files.** `web/bridge/contract/backlog.go` (new),
`web/bridge/backlog_store.go` (new), `web/bridge/backlog_store_test.go` (new),
`web/bridge/contract/factory_tags_test.go`,
`app/lib/src/client/contract.g.dart` (regenerated)

**Steps.**
1. Add the contract types to the tag test and regenerate.
2. Write the store after `WorkingDraftStore`: the same record format, digest
   replay, lock and fsync rules, its own subpath. Create ranks at the bottom of
   its project. Update applies the given fields, the state change (only between
   `open` and `dropped`, and only from those), and a move (`Before`/`After`, as
   plan 2's `rank`). Delete writes a tombstone.
3. Limits (spec §6.1): title 1–200 runes, notes ≤ 64 KiB, ≤ 16 tags of ≤ 40
   runes, ≤ 32 links, a link kind from the list and a reference ≤ 512 runes. A
   `url` link must be `https`.
4. `Start` is allowed only from `open` and records `started`; `Settle` is the
   reconciler's: it may set `done` or return to `open` with a note, and moves
   the start record from draft to item.
5. Tests: `TestBacklogStoreReplaysAfterRestart`,
   `TestBacklogStoreRefusesAStaleVersion`,
   `TestBacklogStoreReplaysARepeatedRequest`,
   `TestBacklogStoreRanksAndMoves`,
   `TestBacklogStoreRefusesInvalidEntries` (one case per limit),
   `TestBacklogStoreStartsOnlyOpenEntries`,
   `TestBacklogStoreListLeavesOutTombstones`.

**Verify.** `go test ./web/bridge -run 'TestBacklogStore' -count=1 && go test ./web/bridge/contract/... -count=1`

## Task 2: The HTTP API

**Goal.** The Studio can list, add, edit, delete and start entries.

**Files.** `web/bridge/backlog_http.go` (new),
`web/bridge/backlog_http_test.go` (new), `web/bridge/working_draft_http.go`

**Steps.**
1. Open the store in the same setup that opens the working drafts, under the
   fleet's state directory; register the routes of spec §7.1. A project root
   must be a project the fleet knows, as the working drafts require.
2. `POST …/{id}/start` creates a working draft whose title is the entry's
   title and whose plan is its notes followed by its links as a list, then
   records the start with the draft's id. It answers both. A lost response is
   replayed by request id; the draft's request id is derived from the start's.
3. Tests: `TestBacklogHTTPListsInRankOrder`,
   `TestBacklogHTTPRefusesAnUnknownProject`,
   `TestBacklogHTTPStartMakesAWorkingDraft`,
   `TestBacklogHTTPStartReplays`.

**Verify.** `go test ./web/bridge -run 'TestBacklogHTTP' -count=1`

## Task 3: Entries follow their work

**Goal.** An entry moves from draft to item to done, or back to open, by
itself.

**Files.** `web/bridge/backlog_reconcile.go` (new),
`web/bridge/backlog_reconcile_test.go` (new),
`web/bridge/working_draft_convert.go`, `web/bridge/factory_controller.go`,
`web/bridge/contract/factory.go` (only if plan 2 has not added
`BacklogEntryID`)

**Steps.**
1. Add an item observer to the controller beside `SetPullRecorder`
   (`SetItemObserver`), called with the item after each update.
2. The reconciler, for a started entry: when its draft converted, `Settle` to
   the item; when its draft was deleted, back to `open` with the note "Its
   working draft was deleted on <date>"; when its item's completion is
   `complete`, `done`; when its item is `closed` otherwise or `stopped`, back
   to `open` with a note naming which. It runs over every started entry once at
   start-up.
3. A working draft created from an entry carries the entry id in its content,
   and the conversion copies it to `FactoryItem.BacklogEntryID`.
4. Tests: `TestBacklogEntryFollowsDraftToItem`,
   `TestBacklogEntryIsDoneWhenItsItemCompletes`,
   `TestBacklogEntryReopensWhenItsItemCloses`,
   `TestBacklogEntryReopensWhenItsDraftIsDeleted`,
   `TestBacklogReconcilerRepairsAMissedEvent` (an item changed while the
   reconciler was not running).

**Verify.** `go test ./web/bridge -run 'TestBacklogEntry|TestBacklogReconciler' -count=1`

## Task 4: MCP

**Goal.** A client with the `backlog` capability can read and write entries,
and one that may create drafts can start an entry.

**Files.** `web/bridge/contract/clients.go`, `web/bridge/client.go`,
`web/bridge/mcp_factory_auth.go`, `web/bridge/mcp_factory_tools.go`, their
tests, `app/lib/src/client/contract.g.dart` (regenerated)

**Steps.**
1. Thread `Backlog` through the five places of finding 4, as
   `AssessPlanChanges` is: optional, absent meaning none. The Studio's access
   editor gains its checkbox in plan 5; until then it is settable over HTTP.
2. Tools `factory_backlog_list` (project id; answers entries in rank order),
   `factory_backlog_add` (title, notes, tags, links) and
   `factory_backlog_update` (id, expected version, the editable fields, state
   `open` or `dropped`, before/after). No tool deletes. The source is the
   client.
3. `factory_create_draft` accepts `backlogEntryId`; with it, the draft is
   created and the entry started with the item's id in the same request, and a
   started or missing entry refuses the draft before it is made.
4. Tests: `TestMCPBacklogNeedsItsCapability`,
   `TestMCPBacklogAddRecordsTheClient`, `TestMCPBacklogCannotDelete`,
   `TestMCPCreateDraftStartsAnEntry`,
   `TestMCPCreateDraftRefusesAStartedEntry`,
   `TestFactoryGrantWithoutBacklogRoundTrips`.

**Verify.** `go test ./web/bridge -run 'TestMCPBacklog|TestMCPCreateDraft|TestFactoryGrant' -count=1`

## Final verification

1. `gofmt -l web/` prints nothing; `go vet ./...`;
   `CGO_ENABLED=1 go build ./...`.
2. `scripts/test.sh` from the repository root.
3. `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent`.
4. Mutation: skip the capability check and watch
   `TestMCPBacklogNeedsItsCapability` fail; drop the start-up pass and watch
   `TestBacklogReconcilerRepairsAMissedEvent` fail.
5. On a throwaway daemon: add an entry over HTTP, start it, convert the working
   draft, close the item, and record the entry at each step in the PR
   description.

## Integration notes

- Plan 5 draws the backlog and the review finding's "Add to backlog".
- The working-draft content gains an optional entry id; a draft saved by an
  older Studio has none and converts as before.
