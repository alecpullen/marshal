# MA-2: commitments, decisions and actions — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md) §3, §4.3, §4.4 (D10–D15), §4.6
**Factory key** `marshal-always-on-2-commitments`
**Needs** `marshal-always-on-1-agent`.
**Authored against** `main` at `411fdcf9f`. Re-find each anchor on your base.
**Executed as** one commit per task, `marshal-always-on-2: task N — <title>`.
**Skill:** `marshal-writing-plans`

## Goal

Marshal can record what it is watching and ask one clear question at a time. The
bridge enforces what it may do alone, and records what it did.

## Non-goals

Waking Marshal (MA-3), drawing any of this (MA-4), and adjustable limits (stage 3).

## Assumptions (verified at the base)

- `coordinatorDocument` (`coordinator_store.go`) is rewritten whole on each change
  and bounded by `coordinatorDocumentLimit`.
- Coordinator tools are defined in `marshal_studio_tools.go`
  (`coordinatorMCPToolDefinitions`, `coordinatorToolCall`) and served only to a
  session its store knows.
- `factoryToolAct` admits a built-in session through
  `WithAuthorizedMarshalUserDirectionList`. `admitMarshalUserDirectionLocked`
  (`mcp_factory_auth.go`) admits standing authority, a valid receipt, or answers a
  challenge.
- `marshalFactoryAccessDefault` (`client.go`) is read-only. An explicit `false` in a
  project layer is a denial.
- The occurrence ledger (`occurrences.go`) delivers one notification per
  `NotifyOccurrenceRef{InstanceID, Kind, ID}`. `localRead` collects this daemon's asks.

## Contracts

**Stub routes.** The page's pull request may already register `GET /api/marshal/watch`, `POST /api/marshal/decisions/{id}/answer` and
`POST /api/marshal/commitments/{id}/drop`
in `web/bridge/marshal_routes.go`, answering 501. If so, replace that handler and its 501 test
rather than registering the route again, and update the audit and route tables' wording to match.

**Shared files.** The page is built outside the factory in its own pull request,
which also adds `web/bridge/contract/marshal_home.go`,
`web/bridge/contract/marshal_watch.go` and their generated Dart. If a file is on
your base, use it as it is. If it is not, create it with exactly the declarations
given here, and nothing else, so the two versions merge as one.

```go
// web/bridge/contract/marshal_watch.go — the whole file. Limits: title 80, goal 500,
// waitingOn and next 160, question 120, why 400 and label 32 characters; 30 items per
// commitment; 2 or 3 options, each with exactly one of command, openItem and reply;
// command kinds approve, retry, reconcile, stop and merge_pr; 50 actions and 100
// updates, newest first.
package contract

import "time"

// What Marshal is watching, asking and has done (docs/marshal-always-on).

// MarshalCommitmentStatus is where a commitment stands.
type MarshalCommitmentStatus string // "watching", "done", "dropped"

// MarshalCommitment is something Marshal watches until it is done.
type MarshalCommitment struct {
	ID        string                  `json:"id"`
	Title     string                  `json:"title"`               // at most 80 characters
	Goal      string                  `json:"goal"`                // at most 500
	WaitingOn string                  `json:"waitingOn,omitempty"` // one sentence, at most 160
	Next      string                  `json:"next,omitempty"`      // at most 160
	ItemIDs   []string                `json:"itemIds,omitempty"`   // at most 30
	Status    MarshalCommitmentStatus `json:"status"`
	Outcome   string                  `json:"outcome,omitempty"`
	CreatedAt time.Time               `json:"createdAt"`
	UpdatedAt time.Time               `json:"updatedAt"`
}

// MarshalDecisionStatus is where a decision stands.
type MarshalDecisionStatus string // "open", "answered", "superseded"

// MarshalDecisionBasis is one fact a decision rests on. When it stops being
// true, the decision lapses.
type MarshalDecisionBasis struct { // a fact the decision rests on
	ItemID string `json:"itemId"`
	State  string `json:"state"`
}

// MarshalDecisionOption is one way to answer a decision.
type MarshalDecisionOption struct {
	ID    string `json:"id"`
	Label string `json:"label"` // a verb and an object, at most 32 characters
	// Exactly one of the three. Command runs as the person who presses it.
	Command  *MarshalDecisionCommand `json:"command,omitempty"`
	OpenItem string                  `json:"openItem,omitempty"`
	Reply    string                  `json:"reply,omitempty"`
}

// MarshalDecisionCommand is a factory command an option runs as the person.
type MarshalDecisionCommand struct {
	Kind   string `json:"kind"` // approve, retry, reconcile, stop, merge_pr
	ItemID string `json:"itemId"`
	Reason string `json:"reason"`
}

// MarshalDecision is one question Marshal asks, with its recommendation.
type MarshalDecision struct {
	ID          string                  `json:"id"`
	Question    string                  `json:"question"`    // at most 120
	Why         string                  `json:"why"`         // at most 400
	Recommended string                  `json:"recommended"` // an option id
	Options     []MarshalDecisionOption `json:"options"`     // 2 or 3
	Basis       []MarshalDecisionBasis  `json:"basis"`
	Status      MarshalDecisionStatus   `json:"status"`
	Answer      string                  `json:"answer,omitempty"` // the option pressed
	Detail      string                  `json:"detail,omitempty"` // why it was superseded
	CreatedAt   time.Time               `json:"createdAt"`
	SettledAt   *time.Time              `json:"settledAt,omitempty"`
}

// MarshalAction is something Marshal did without being asked, as the bridge
// recorded it.
type MarshalAction struct {
	ID     string    `json:"id"`
	At     time.Time `json:"at"`
	Kind   string    `json:"kind"` // the factory command kind, or create_draft
	ItemID string    `json:"itemId"`
	Title  string    `json:"title"`
	Reason string    `json:"reason"`
}

// MarshalWatch is GET /api/marshal/watch.
type MarshalWatch struct {
	Commitments []MarshalCommitment `json:"commitments"`
	Decisions   []MarshalDecision   `json:"decisions"`
	Actions     []MarshalAction     `json:"actions"` // newest first, at most 50
	Watching    MarshalWatching     `json:"watching"`
}

// MarshalUpdatePrefix opens the first line of a prompt the bridge sent:
// "[marshal-update <id>]". A client draws that turn as an update, and only when
// the id is one the watch state lists.
const MarshalUpdatePrefix = "[marshal-update "

// MarshalUpdate is one turn the bridge started because something changed.
type MarshalUpdate struct {
	ID    string    `json:"id"`
	At    time.Time `json:"at"`
	Items []string  `json:"items,omitempty"`
	Cause string    `json:"cause"` // "changes", "factory_stopped"
}

// MarshalWatching is the state of the watch itself.
type MarshalWatching struct {
	Paused      bool            `json:"paused"`
	LastCheckAt time.Time       `json:"lastCheckAt"`
	QuietSince  *time.Time      `json:"quietSince,omitempty"`
	QuietChecks int             `json:"quietChecks"`
	Held        int             `json:"held"`    // changes waiting to be told
	Updates     []MarshalUpdate `json:"updates"` // newest 100
}

// DeltaMarshalWatch is the fleet delta that says Marshal's watch changed.
const DeltaMarshalWatch DeltaKind = "marshal_watch"

// MarshalWatchDelta says the watch changed and should be read again.
type MarshalWatchDelta struct { // says to read again; carries no rows
	Kind DeltaKind `json:"kind"`
}

// The commitment, decision and update values.
const (
	MarshalCommitmentWatching MarshalCommitmentStatus = "watching"
	MarshalCommitmentDone     MarshalCommitmentStatus = "done"
	MarshalCommitmentDropped  MarshalCommitmentStatus = "dropped"

	MarshalDecisionOpen       MarshalDecisionStatus = "open"
	MarshalDecisionAnswered   MarshalDecisionStatus = "answered"
	MarshalDecisionSuperseded MarshalDecisionStatus = "superseded"

	MarshalUpdateChanges        = "changes"
	MarshalUpdateFactoryStopped = "factory_stopped"
)

// MarshalAnswerRequest is POST /api/marshal/decisions/{id}/answer.
type MarshalAnswerRequest struct {
	OptionID string `json:"optionId"`
}

// MarshalWatchingRequest is POST /api/marshal/watching.
type MarshalWatchingRequest struct {
	Paused bool `json:"paused"`
}

// web/bridge/marshal_watch_store.go (new): <coordinator dir>/watch.json, 0600
type marshalWatchStore struct{ /* mutex, path, document */ }
func (s *marshalWatchStore) Snapshot() contract.MarshalWatch
func (s *marshalWatchStore) PutCommitment(contract.MarshalCommitment) (contract.MarshalCommitment, error)
func (s *marshalWatchStore) PutDecision(contract.MarshalDecision) (contract.MarshalDecision, error)
func (s *marshalWatchStore) SettleDecision(id string, st contract.MarshalDecisionStatus, answer, detail string) (contract.MarshalDecision, bool, error)
func (s *marshalWatchStore) RecordAction(contract.MarshalAction) error

// web/bridge/marshal_limits.go (new)
// marshalMayActAlone reports whether Marshal's own conversation may run one
// command with no person behind it.
func marshalMayActAlone(item FactoryItem, cmd FactoryCommand, recent []contract.MarshalAction, now time.Time) bool
```

## Task 1: the watch store and its read

**Files:** `contract/marshal_watch.go`, `marshal_watch_store.go`, `coordinator.go`,
tests, and the generated Dart.

**Steps:**
1. Write the types, and the store with the same write-then-publish and atomic-write
   rules as `coordinatorStore`. A file from a newer version is refused, never treated
   as empty.
2. Bounds: 50 open commitments, 5 open decisions, 200 actions (oldest dropped), 100
   settled commitments and decisions (oldest dropped). A sixth open decision is refused
   with "five decisions are already waiting; settle one first".
3. Add `GET /api/marshal/watch`, and emit `MarshalWatchDelta` after each change. Until MA-3
   lands, `watching` is its zero value.
4. Add `POST /api/marshal/commitments/{id}/drop`, Studio principals only. It settles the
   commitment as `dropped`, and repeating it answers the same record.
5. Regenerate Dart.

**Tests:** `TestWatchStoreRoundTrip`, `TestWatchStoreBounds`,
`TestWatchStoreRefusesNewerVersion`, `TestWatchDeltaOnChange`,
`TestDropCommitment`.

## Task 2: Marshal's two tools

**Files:** `marshal_studio_tools.go`, `internal/app/coordinator.go` (prompt), tests.

**Steps:**
1. `marshal_commit {id?, title, goal, waitingOn, next, itemIds, status, outcome}`
   creates or updates a commitment. Every item must be readable in the task's scope.
2. `marshal_decide {question, why, recommended, options, basisItemIds}` raises a
   decision. The bridge fills each basis entry's state from the item as it is now.
   Refuse it when an option sets other than one of its three fields, when a command kind
   is outside the list, or when an open decision already has the same command and item.
3. Offer both only to the primary task's session.
4. Rewrite `coordinationPromptAddendum`. It says: you supervise this host's factory;
   report what changed and why, never that nothing did; record what you are asked to
   follow with `marshal_commit`; ask with `marshal_decide`, one question at a time,
   recommended option first; what you may do alone, what to ask about, and what is only
   ever the person's; say what you could not read. Keep "You cannot run commands or edit
   files". Pin its key sentences in a test.

**Tests:** `TestMarshalCommitTool`, `TestMarshalDecideFillsBasis`,
`TestMarshalDecideRefusesBadOption`, `TestMarshalToolsOnlyForPrimary`,
`TestCoordinationPromptStatesLimits`.

## Task 3: what it may do alone

**Files:** `marshal_limits.go`, `mcp_factory_tools.go`, `mcp_factory_auth.go`,
`client.go`, tests.

**Steps:**
1. For a binding with a `CoordinatorTaskID` whose task is primary, the base access
   beneath the project's layers is: `read` and `createDraft` true; `operate` true with
   `user_directed`; `approveAndQueue` true with `user_directed`; `merge` false. A
   project's explicit denial still wins. Every other session keeps today's default.
2. `marshalMayActAlone` is true only for:
   - `reconcile` with no attestation;
   - `retry` with no additional rounds, merges or route, when Marshal has retried that
     item fewer than 2 times in the last 24 hours.
3. In `factoryToolAct`, when every command in the call passes that check, admit it
   without a receipt under authority `standing` and origin `marshal_limits`, inside the
   same policy lock. Anything else takes today's path and gets the challenge.
4. After a successful apply by the primary session, and after a successful
   `factory_create_draft`, call `RecordAction`. Record only what the journal accepted,
   and once per request id.

**Tests:** `TestMarshalReconcilesAlone`, `TestMarshalRetriesTwiceThenAsks`,
`TestMarshalRetryWithRoundsAsks`, `TestMarshalStopNeedsDirection`,
`TestMarshalNeverMerges`, `TestProjectDenialBeatsMarshalDefault`,
`TestActionRecordedOnce`, `TestOrdinarySessionLimitsUnchanged`.

## Task 4: answering and lapsing

**Files:** `marshal_decisions.go` (new), `coordinator_supervise.go`, `http.go`, tests.

**Steps:**
1. `POST /api/marshal/decisions/{id}/answer {"optionId": …}`, Studio principals only;
   it is not an MCP tool. Under one lock per decision:
   - re-read the basis; if an item's state differs, settle as superseded and answer 409
     with the detail;
   - for a command, run it through the same service call as
     `POST /api/factory/items/{id}/commands`, as the request's person, at the item's
     current version. For `merge_pr`, use the Studio's existing merge path with its
     checks. A refusal leaves the decision open and answers the bridge's reason;
   - a `command` or a `reply` settles the decision as answered. For a `reply`, also send its
     text to Marshal's session as the person's message;
   - an `openItem` option never settles it: reading is not answering. The page opens the item
     itself and sends nothing, so answer an `openItem` option with 400 and leave the decision
     open.
2. On every coordinator pass, settle as superseded each open decision whose basis no
   longer holds. The detail names the item and the change: "#688 went back to draft".
3. A repeat of the same answer returns the settled decision. A different answer to a
   settled decision is a 409.

**Tests:** `TestDecisionMergeRunsAsPerson`, `TestDecisionSupersededOnStateChange`,
`TestDecisionRefusalStaysOpen`, `TestDecisionAnswerIsIdempotent`,
`TestDecisionNotAnswerableOverMCP`,
`TestOpenItemOptionLeavesDecisionOpen`.

## Task 5: notify a decision

**Files:** `occurrences.go`, `contract/notifications.go`, tests.

**Steps:**
1. In `localRead`, add an ask of kind `marshal` per open decision, with its question as
   the text and `/marshal` as its link. A settled decision leaves the read, so the ledger
   suppresses an undelivered one by its own rule.
2. Skip it when every basis item already has a `factory` ask in the same read.

**Tests:** `TestOccurrenceForDecision`, `TestDecisionAboutKnownAskNotSentTwice`.

## Final verification

```bash
gofmt -l internal web | (! grep .)
go vet ./...
go test ./web/bridge/... ./internal/app/... -count=1
```
