# Factory manager 1: See — read tools, and factory decisions in Marshal's attention

Factory: `key: factory-manager-1`, `needs: [floor-attention-1]`, `notAlongside: []`.
The floor-attention 1 item on strix is `99e0a86eda63e172dcc7f182092027cb`.

Give agents the reads a manager explains from:
- `factory_status`;
- `factory_health`;
- `factory_activity`;
- `factory_transcript`;
- `factory_timeline`.

Add every item that waits on the person to Marshal's attention read, as a new
entry kind, `decision`.

- **Design:** [factory-manager.md](../factory-manager.md), D1 (attention) and
  D3 (reads, except `factory_changes`, which is plan 7).
- **Authored against:** `main` at `60ed74a3`, plus floor-attention plan 1 as
  written in draft PR #298 (`waitingOn`, `waitingSince`, the timeline route).
- **Executed as:** one commit per task, `factory-manager-1: task N — <title>`.

## Findings

1. **Statuses.**
   - `factoryAPI.Statuses(ctx)` (`web/bridge/factory_status.go:253`) answers
     `FactoryStatuses{Statuses: map[itemID]FactoryItemStatus}`.
   - `GET /api/factory/statuses` serves it (`factory_http.go:686`).
   - Floor-attention plan 1 adds `WaitingOn` and `WaitingSince` to
     `FactoryItemStatus`.
2. **Health.** `GET /api/factory/health` (`factory_http.go:700`) answers
   `factoryHealthReader.Health()`, or 404 when the service does not derive it.
3. **The worker transcript.** `GET /api/factory/workers/{id}/transcript`
   (`factory_worker_transcript.go:164`) is keyed by a worker id.
   `FactoryItemStatus.Worker` (`contract/factory_status.go`) carries the
   current worker's `AgentID` and `Role`.
4. **The timeline.** Floor-attention plan 1 adds `factoryTimeline(item, since,
   until)` and `GET /api/factory/items/{id}/timeline?since=`, answering
   `contract.FactoryTimeline`.
5. **History.**
   - An item's `History` is a list of `FactoryEvent`: kind, message, time,
     effect id and decision id.
   - Legibility 3 words it in the app (`activitySentence`), not in Go. The
     design (D3) serves the entries as facts.
6. **MCP tools.**
   - The factory tools are named at `mcp_factory_tools.go:23–58`, admitted in
     `factoryToolCall` (line 160), and described in `factoryMCPToolDefinitions`
     (line 2771).
   - `factoryToolGet` (line 311) is the pattern for a read: resolve the
     project with `factoryToolRoot`, check `read`, then answer.
   - `factoryToolProjectItem` (line 1678) refuses an item outside the project
     as not found.
7. **Attention.**
   - `coordinatorEvidence` (`marshal_studio_tools.go:445`) builds the entries
     per project root: agent asks, pending submissions, CI-fix asks, and
     reviews ready for a person.
   - The kinds are `ask` and `review` (`contract/coordinator.go:449–450`).
   - An entry's `Destination` is a Studio path.

## Decisions

1. **Each read is a thin view over the route the Studio reads.** No read
   re-derives anything. `factory_status` reads `Statuses`, `factory_health`
   reads `Health`, and `factory_timeline` reads `factoryTimeline`.
2. **Scope.** Every read takes `projectId` and needs `read` on it. An item
   outside the project is not found, as `factoryToolProjectItem` decides.
   `factory_status` with no `itemId` answers every item of the project.
3. **Compact by default** (design D3). `factory_status` answers, per item:
   - id, title, state;
   - `waitingOn` and `waitingSince`;
   - cause and next;
   - `retryNeedsRounds`;
   - the worker's role and state.

   `detail: true` adds the remaining status fields (checkout head, unpushed,
   mergeable and the rest of `FactoryItemStatus`).
4. **`factory_activity`** answers the newest N history entries, newest first.
   - The default N is 5, and `limit` is capped at 50.
   - Each entry is: `at`, `kind`, `message`, and, when the event names one, the
     effect's kind, role and status, or the decision's kind.
   - Nothing is reworded.
5. **`factory_transcript`** answers the tail of the item's worker transcript:
   - The worker is the status's current worker; otherwise the latest effect's
     worker.
   - It holds the last `turns` turns (default 3, at most 20), cut to 16 KiB
     from the end.
   - It reads through the same function the route serves, not over HTTP.
   - With no worker, it answers an empty tail and the sentence "this item has
     no worker".
6. **`factory_timeline`** takes `since` (RFC 3339, default 12 hours ago, at
   most 3 days ago) and answers `FactoryTimeline` as served.
7. **`factory_health`** answers the health. Where the service does not derive
   it, it answers `{"unavailable": "factory health is not available"}`, not an
   error.
8. **Decisions in attention.**
   - Add `CoordinatorAttentionDecision = "decision"`.
   - In `coordinatorEvidence`, every factory item whose status says
     `waitingOn == "person"` contributes one entry:
     - its text is the item's title, a colon, and the decision's reason, or the
       question for a question decision;
     - its age is measured from `waitingSince`;
     - its destination is the work item page's existing path,
       `/thread/<host>/<itemId>`. Plan 7 moves it to `/floor?item=`.
   - Items are grouped under their project root, as the other entries are.
   - A draft is never an entry. Drafts have `waitingOn: none`.

## Non-goals

- Any action (plan 2).
- `factory_changes` (plan 7).
- The Studio's rendering of `decision` entries (plan 3). Until it lands, an
  unknown kind must render as an ask. Task 4 checks this.
- Filtering `tools/list` (plan 4).

## Contracts

```go
// web/bridge/contract/coordinator.go
const CoordinatorAttentionDecision CoordinatorAttentionKind = "decision"

// web/bridge/mcp_factory_tools.go
const (
	factoryToolStatus     = "factory_status"
	factoryToolHealth     = "factory_health"
	factoryToolActivity   = "factory_activity"
	factoryToolTranscript = "factory_transcript"
	factoryToolTimeline   = "factory_timeline"
)
type factoryToolStatusView struct {
	ItemID           string    `json:"itemId"`
	Title            string    `json:"title"`
	State            string    `json:"state"`
	WaitingOn        string    `json:"waitingOn,omitempty"`
	WaitingSince     time.Time `json:"waitingSince,omitempty"`
	Cause            string    `json:"cause,omitempty"`
	Next             string    `json:"next,omitempty"`
	RetryNeedsRounds bool      `json:"retryNeedsRounds"`
	WorkerRole       string    `json:"workerRole,omitempty"`
	WorkerState      string    `json:"workerState,omitempty"`
	Link             string    `json:"link"`
	Detail           *FactoryItemStatus `json:"detail,omitempty"`
}
type factoryToolActivityEntry struct {
	At           time.Time `json:"at"`
	Kind         string    `json:"kind"`
	Message      string    `json:"message"`
	EffectKind   string    `json:"effectKind,omitempty"`
	EffectRole   string    `json:"effectRole,omitempty"`
	EffectStatus string    `json:"effectStatus,omitempty"`
	DecisionKind string    `json:"decisionKind,omitempty"`
}
```

## Task 1: Status and health

**Files:**
- `web/bridge/mcp_factory_tools.go`
- `web/bridge/mcp_factory_read_test.go` (new)

**Steps:** add the two tools (decisions 1–3 and 7): constants, admission in
`factoryToolCall`, schemas, and handlers.

**Tests:**
- `TestFactoryStatusAnswersOneItem`.
- `TestFactoryStatusAnswersTheProject`.
- `TestFactoryStatusIsCompactUnlessAskedForDetail`.
- `TestFactoryStatusNeedsRead`.
- `TestFactoryStatusOtherProjectIsNotFound`.
- `TestFactoryHealthAnswers`.
- `TestFactoryHealthUnavailableIsNotAnError`.

**Verify:** `go test ./web/bridge -run 'FactoryStatus|FactoryHealth'` passes.

## Task 2: Activity and transcript

**Files:**
- `web/bridge/mcp_factory_tools.go`
- `web/bridge/factory_worker_transcript.go` (expose the reader the route uses,
  if it is not already a function)
- tests

**Steps:** apply decisions 4 and 5.

**Tests:**
- `TestFactoryActivityNewestFirst`.
- `TestFactoryActivityNamesTheEffect`.
- `TestFactoryActivityLimitIsCapped`.
- `TestFactoryTranscriptTail`.
- `TestFactoryTranscriptIsBounded`.
- `TestFactoryTranscriptWithoutAWorker`.

**Verify:** `go test ./web/bridge -run 'FactoryActivity|FactoryTranscript'`
passes.

## Task 3: Timeline

**Files:**
- `web/bridge/mcp_factory_tools.go`
- tests

**Steps:** apply decision 6.

**Tests:**
- `TestFactoryTimelineDefaultsToTwelveHours`.
- `TestFactoryTimelineRefusesMoreThanThreeDays`.
- `TestFactoryTimelineMatchesTheRoute`: the tool's answer equals the route's
  for the same item and `since`.

**Verify:** `go test ./web/bridge -run FactoryTimeline` passes.

## Task 4: Decisions in Marshal's attention

**Files:**
- `web/bridge/contract/coordinator.go`
- `web/bridge/marshal_studio_tools.go`
- tests
- the regenerated `app/lib/src/client/contract.g.dart`

**Steps:**
1. Apply decision 8.
2. Read `app/lib/src/model/marshal_model.dart` (around line 1353, where it
   tests for `coordinatorAttentionReview`). Confirm that an unknown kind
   falls back to ask rendering, and that the regenerated enum does not break
   an exhaustive switch.
3. If it would break, add the `decision` case to the app's switch, rendered
   as an ask. Plan 3 gives it its own look.

**Tests:**
- `TestAttentionIncludesItemsWaitingOnThePerson`.
- `TestAttentionLeavesOutDraftsAndWorkingItems`.
- `TestAttentionDecisionAgeIsFromWaitingSince`.
- `TestAttentionStillSaysPartialForAnUnreadSource`: the existing all-clear rule
  is unchanged with the new kind.

**Verify:**
- `go test ./web/bridge -run Attention` passes.
- `cd app && flutter analyze` is clean.

## Final verification

- `gofmt -l web/` prints nothing.
- `go vet ./web/...` is clean.
- `go test ./web/...` passes.
- The Dart contract is regenerated, and its currency test passes.

**Needs a Mac:** nothing.
