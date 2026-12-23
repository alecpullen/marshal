# Marshal threads 6: ready plans, and the press that starts them

**Goal.** A thread's agent marks its plans as ready, the daemon checks them and keeps one card,
and a person's press creates the drafts, and starts them when the person chose that.

**Spec.** `docs/marshal-threads/feature-spec.md`, section 7 (T26 to T29), T25, and the *Plans
ready* row of T12.

**Base.** `main` at `209459ddb` with Marshal threads plans 1 and 2 merged. Names marked (plan 1)
or (plan 2) come from those plans; read them on `main` before you start, and use the name that
was merged if it differs. Plan 3 may or may not be merged: nothing here depends on it.

**Non-goals.** No Studio screen beyond the generated Dart contract: the card is drawn in step 7.
Nothing follows the items after the press (step 8): no progress lines, no waking the agent. No
card for an ordinary conversation, a coordinator or an outside agent. No new settings.

**Assumptions**, checked at the base commit:

- `factoryAPI.SubmitAuthorized` (`web/bridge/factory_http.go`) writes a submission's drafts all
  or none, and the same call again answers the drafts it made. It needs a principal with an
  `Action` and a `ClientID` or `SessionID`, and scopes the request by it with
  `factoryPrincipal.scoped`.
- A submission belongs to one project: `factorySubmission.ProjectRoot` reads its first plan.
- `factoryToolProposal` turns a project ID, texts, a raw config and edges into a
  `FactoryCreate`. `factoryAPI.PrepareDraft` resolves and checks one and writes nothing. A blank
  spec is allowed.
- `factoryAPI.PlanCheck` reads only `Draft.Plan` and `Draft.Config` of an item without
  approvals, so it works on a `FactoryItem` that was never stored.
- `factoryAPI.Command` with kind `approve` is the Studio's own approval. It refuses a draft whose
  CI choice is not settled (`factoryChecksSettled`) and a `SettingsVersion` that has moved.
- `factoryAPI.FactorySettingsVersion(root)` answers that version.
- `threadStore` (plan 1) keeps one folder per thread and has one lock per thread in
  `threadService`; `coordinatorWriteAtomic` writes a file in full or not at all.
- `SaveDocument` (plan 2) never changes a stored version, so a version number names one text.

## Contracts

`web/bridge/contract/thread_ready.go` (new):

```go
// ThreadReadyState is where a card stands.
type ThreadReadyState string

const (
	ThreadReadyOpen     ThreadReadyState = "open"     // waits for the person
	ThreadReadyChanged  ThreadReadyState = "changed"  // a document or the settings moved; it cannot be pressed
	ThreadReadyPartial  ThreadReadyState = "partial"  // pressed, and something is left
	ThreadReadyDone     ThreadReadyState = "done"     // pressed, and nothing is left
	ThreadReadyClosed   ThreadReadyState = "closed"   // the person kept talking, or the thread closed
)

// ThreadReadyPress is what the person chose.
type ThreadReadyPress string

const (
	ThreadPressStart  ThreadReadyPress = "start"  // create the drafts and approve them
	ThreadPressDrafts ThreadReadyPress = "drafts" // create the drafts only
)

// ThreadReadyPlan is one plan on the card, in build order.
type ThreadReadyPlan struct {
	Key        string        `json:"key"` // names it in Needs of a later plan
	DocumentID string        `json:"documentId"`
	Version    int           `json:"version"`
	SHA256     string        `json:"sha256"`
	Title      string        `json:"title"`
	ProjectID  string        `json:"projectId"`
	Config     FactoryConfig `json:"config"` // as it was resolved for the card
	// Needs are the earlier plans ("key:<key>") and items it waits for.
	Needs        []string `json:"needs,omitempty"`
	NotAlongside []string `json:"notAlongside,omitempty"`
	// Missing are the names the plan uses that its target branch does not have, without the
	// ones a plan it waits for mentions.
	Missing []FactoryPlanCheckName `json:"missing,omitempty"`
	// Unchecked says the names could not be looked up.
	Unchecked bool `json:"unchecked,omitempty"`
	ItemID    string `json:"itemId,omitempty"`
	// Started is true once the item is approved.
	Started bool `json:"started,omitempty"`
	// Problem is why the press left this plan, "" when it did not.
	Problem string `json:"problem,omitempty"`
}

// ThreadReady is a thread's one card.
type ThreadReady struct {
	ID    string           `json:"id"`
	State ThreadReadyState `json:"state"`
	Title string           `json:"title"`
	// Spec is the spec document every plan carries, nil when the thread has none.
	Spec  *ThreadDocument   `json:"spec,omitempty"`
	Plans []ThreadReadyPlan `json:"plans"`
	// Changed names the documents that moved since the card was made, and "settings".
	Changed []string `json:"changed,omitempty"`
	// Fingerprint covers everything a press acts on. A press sends it back.
	Fingerprint string            `json:"fingerprint"`
	Press       ThreadReadyPress  `json:"press,omitempty"`
	PressedBy   *Actor            `json:"pressedBy,omitempty"`
	PressedAt   *time.Time        `json:"pressedAt,omitempty"`
	CreatedAt   time.Time         `json:"createdAt"`
}

// ThreadPressRequest is POST /api/threads/{id}/ready/{card}/press.
type ThreadPressRequest struct {
	Press       ThreadReadyPress `json:"press"`
	Fingerprint string           `json:"fingerprint"`
}
```

`Thread` gains `Ready *ThreadReady json:"ready,omitempty"`, absent for a closed card, and
`ThreadState` gains `ThreadPlansReady ThreadState = "ready"`. `ThreadDocument` (plan 2) gains
`ItemID string json:"itemId,omitempty"`, the item made from it.

`web/bridge/thread_ready.go` (new):

```go
const (
	threadReadyName     = "ready.json" // threadReadyRecord, in the thread's folder
	threadToolReady     = "thread_ready"
	threadReadyMaxPlans = 16
)

var (
	errThreadReadyUnknown = errors.New("bridge: unknown card")
	errThreadReadyChanged = errors.New("bridge: the plans changed since the card was shown")
	errThreadReadyPressed = errors.New("bridge: the card was pressed already")
)

// threadReadyPlanArgs is one plan as the agent names it.
type threadReadyPlanArgs struct {
	Document     string          `json:"document"` // a plan document's ID
	Key          string          `json:"key"`
	ProjectID    string          `json:"projectId,omitempty"` // may be left out with one project
	Config       json.RawMessage `json:"config"`              // as factory_create_draft takes it
	Needs        []string        `json:"needs,omitempty"`
	NotAlongside []string        `json:"notAlongside,omitempty"`
	AcceptanceCriteria []FactoryAcceptanceCriterion `json:"acceptanceCriteria,omitempty"`
}

// threadReadyRecord is what ready.json holds: the card as it was made, the arguments its
// drafts are built from, and what a press did so far.
type threadReadyRecord struct {
	Version  int                    `json:"version"`
	Card     contract.ThreadReady   `json:"card"`
	Args     []threadReadyPlanArgs  `json:"args"`
	Settings map[string]string      `json:"settings"` // project ID to settings version
	Closed   bool                   `json:"closed,omitempty"`
}

// threadReadyMake checks the plans and stores the card, in place of an earlier one that was not
// pressed. When a plan cannot be a card it stores nothing and answers a factoryToolFailure
// whose message says, plan by plan, what to fix.
func (s *Server) threadReadyMake(ctx context.Context, rec threadRecord, title string, plans []threadReadyPlanArgs) (contract.ThreadReady, error)

// threadReadyView is the stored card with its state worked out now, nil when there is none or
// it is closed. It reads documents and settings versions, and starts nothing.
func (s *Server) threadReadyView(rec threadRecord) *contract.ThreadReady

// threadReadyPress does what the person chose, or the rest of it. The caller holds the
// thread's lock.
func (s *Server) threadReadyPress(ctx context.Context, rec threadRecord, card string, req contract.ThreadPressRequest, by *contract.Actor) (contract.ThreadReady, error)

// threadReadyClose is "keep talking": it closes a card that was not pressed.
func (s *Server) threadReadyClose(rec threadRecord, card string) error

// threadReadyFingerprint covers the title, the spec's and each plan's document, version and
// SHA-256, and each plan's key, project, resolved config, edges and criteria, in order.
func threadReadyFingerprint(rec threadReadyRecord) string

// threadReadySubmissions rebuilds one submission per project, in the card's order, from the
// stored versions of the documents. It answers the same bytes each time it is called.
func (s *Server) threadReadySubmissions(rec threadRecord, ready threadReadyRecord) ([]factorySubmission, error)
```

Routes, beside plan 1's. Both answer the `Thread`.

| Route | Refusals |
|---|---|
| `POST /api/threads/{id}/ready/{card}/press` | 404 `not_found`; 409 `changed` with the `Thread` as it is now; 409 `pressed` for the other choice after a press; 409 `closed` |
| `POST /api/threads/{id}/ready/{card}/close` | 404 `not_found`; 409 `pressed` |

## Task 1: The card

**Goal.** The agent's `thread_ready` leads to one checked, stored card, or to what to fix.

**Files.** `web/bridge/contract/thread_ready.go`, `contract/thread.go`,
`web/bridge/thread_ready.go`, `thread_ready_test.go`, `thread_access.go`, `threads.go`,
`thread_documents.go`, `internal/app/planning.go`, and the generated Dart file.

**Steps.**

1. Add `thread_ready` to `threadTools` (plan 2) and serve it in `threadToolCall`. Its arguments
   are `title` and `plans`, a list of `threadReadyPlanArgs`. Its description is: "Show the person
   your finished plans as one card, in build order. They choose to start them, to keep them as
   drafts, or to go on talking. Call it once the person agrees with the documents. Call it again
   after you change one."
2. `threadReadyMake` checks in this order and gathers every plan's problems before it answers:
   - 1 to `threadReadyMaxPlans` plans, each a plan document of this thread, named once, with a
     project of the thread;
   - a document without an `ItemID`: "It is already item <id>. Change that draft with
     factory_update_draft.";
   - the keys and edges, with `factoryCheckSubmissionShape` for each project's plans. A `key:`
     need on a plan of another project is refused: "A plan can wait only for plans of its own
     project.";
   - `AuthorizeMarshalCapability` for `createDraft` in each project, so a project that denies
     Marshal gets no card;
   - `factoryToolProposal` with the document's text and the spec document's text, then
     `factoryToolCheckEdges` for the item needs, then `PrepareDraft`;
   - `factoryChecksSettled` on the resolved config. Its refusal is `factoryChecksRefusal`'s text:
     a card that could not be started is not shown.
3. Run `PlanCheck` for each plan on an unstored draft, with 15 seconds for each. Drop a missing
   name that the text of a plan it waits for, directly or through others, contains. A check that
   fails sets `Unchecked` and does not refuse the card.
4. The tool answers the card's plans with `missing` and `unchecked`, and the sentence "The card
   is shown. Say in one line what it holds, and stop."
5. A new card replaces one that is open or changed. While one is partly done, `thread_ready` is
   refused: "The person's last press is not finished." After a done one, a new card may be made
   for other documents.
6. In plan 2's `factory_create_draft`, a call with `planDocument` records the item on that
   document, so a card cannot make it twice.
7. In `planningPrompt`, replace the sentence "Create the drafts when the person asks for them."
   with: "When the person agrees with them, call thread_ready. It shows the plans as a card they
   can start, and you create no drafts yourself unless they ask."

**Tests.**

- `TestThreadReadyMakesACard`: two plans and a spec; the texts' hashes, the order, the edge and
  the resolved config are on it.
- `TestThreadReadyRefusals`, one case per rule in step 2, each leaving the earlier card as it was;
  two wrong plans are both named in one answer.
- `TestThreadReadyMissingNames`: a name the target branch lacks is listed; one that an earlier
  needed plan adds is not; one that an earlier plan it does **not** need adds is.
- `TestThreadReadyReplacesAnOpenCard`, and that the old card's ID is then `not_found`.
- `TestThreadReadyIsNotForOthers`: a project session, a coordinator and an outside client are
  refused the tool and are not offered it.
- `TestThreadReadyWithoutASpec`.
- `TestCreateDraftMarksItsDocument`.

**Verify.** `go test ./web/bridge/... ./internal/app -run 'TestThread|TestCreateDraft|TestPlanning|TestDartContract'`

## Task 2: The press

**Goal.** One press does exactly what the card shows, and pressing again finishes the rest.

**Files.** `web/bridge/thread_ready.go`, `thread_ready_press_test.go`.

**Steps.**

1. `threadReadyPress` runs in this order. Each write comes before what follows it.

   ```go
   // 1. the card must be this thread's and not closed
   // 2. not pressed yet:
   //      req.Fingerprint, the stored one and one worked out now must be equal, and each
   //      project's settings version must be the stored one; else errThreadReadyChanged
   //      store Press, PressedBy, PressedAt               <- from here the versions are fixed
   //    pressed already:
   //      another choice, or another fingerprint, is errThreadReadyPressed
   // 3. for each submission of threadReadySubmissions, in order:
   //      SubmitAuthorized; store every plan's ItemID, the documents' and the thread's ItemIDs
   // 4. ThreadPressStart only, for each plan in the card's order:
   //      Get the item; not a draft: Started, next
   //      its texts are not the card's: Problem "The draft was changed. Approve it on the Work page.", next
   //      Command approve with the stored settings version; store Started, or Problem
   ```

2. After step 2's write, documents are read at the card's versions, never the newest. A document
   changed in the middle of a press therefore does not change what is submitted or stop a repeat.
3. The submission's principal is
   `factoryPrincipal{ClientID: "thread:" + rec.ID, ProjectID: …, Action: factoryCapabilityCreateDraft, ThreadID: rec.ID, Actor: *by}`.
   It has no session: a thread's session may be replaced between two presses, and a repeat must
   name the same request. `ThreadID` makes the drafts the thread's own (plan 2), so its agent can
   revise them.
4. The submission's request ID is the card's ID with the project's ID, and an approval's is the
   card's ID, the plan's key and `approve`. The approval goes through `Command`, as the person's
   own press on the Work page does, never through the thread's access.
5. A refusal in step 3 stops there: the first project's drafts stay and are shown, and the plans
   left carry the reason as `Problem`. A refusal in step 4 sets that plan's `Problem`, and also
   that of each plan that waits for it, as "Waits for <title>, which was not started."; the others
   go on. The next press clears `Problem` and tries what is left.
6. The state is worked out: `done` when each plan has an item and, for `start`, is started or has
   been changed on the Work page since; else `partial`.
7. A second press at the same moment waits for the thread's lock and then finds nothing left.

**Tests.** With a real factory store in a temporary folder:

- `TestThreadPressStart`: two items, the second waiting for the first, both approved, each with
  its plan and the spec, the approvals attributed to the person.
- `TestThreadPressDrafts`: the same two as drafts, and the thread's credential can revise one.
- `TestThreadPressNeedsWhatWasShown`, one case each: a changed plan, a changed spec, another
  fingerprint, and changed project settings. Nothing is written, and the card says what changed.
- `TestThreadPressTwice`: the same press again, and two at once, make no second item.
- `TestThreadPressFinishesTheRest`: a store that fails after the first project's submission, then
  works. The repeat makes only what is missing.
- `TestThreadPressSurvivesARestart`, one case for a stop after each write in step 1: a new server
  over the same folder finishes with a second press, and no item is there twice.
- `TestThreadPressAfterTheSessionWasReplaced`: the repeat names the same request.
- `TestThreadPressUsesTheCardsVersions`: a document saved again after the press was stored; the
  repeat submits the card's text.
- `TestThreadPressApprovalRefused`: the first plan's approval fails. It and the one waiting for it
  say why; an independent third is started.
- `TestThreadPressLeavesAnEditedDraft`.
- `TestThreadPressTwoProjects`: two submissions, one press.

**Verify.** `go test -race ./web/bridge -run TestThreadPress`

## Task 3: Routes, state and the thread's life

**Goal.** Only a person can press, and lists show that plans are ready.

**Files.** `web/bridge/threads.go`, `threads_http_test.go`, `thread_access_test.go`, `http.go`,
`audit_fragments.go`, `docs/marshal-threads/feature-spec.md`.

**Steps.**

1. Register the two routes with plan 1's. They are not on `/mcp`, and a request that carries an
   MCP client's or a thread's credential is refused as the other person-only routes refuse it.
2. `threadView` adds the card. The states are tried in this order: closed, asking, failed,
   working, then `ready` for an open, changed or partial card, then idle. Lines: open "1 plan
   ready for you" or "<n> plans ready for you"; changed "The plans changed since they were shown";
   partial "<n> of <m> plans submitted". An idle thread whose card is done says "Started <n>
   items" or "Created <n> drafts" until its next message.
3. A new message leaves the card as it is: the person may still press it, and a changed document
   shows by itself. Closing a thread closes a card that was not pressed.
4. Deleting is refused as `submitted` when the thread has items (plan 2) or its card was pressed:
   a press may have made an item that was not recorded yet.
5. `thread_documents` answers each document's `itemId` and the card's state, so the agent learns of
   a press the next time it looks.
6. Audit fragments: "started a thread's plans", "submitted a thread's plans as drafts", "closed a
   thread's card". Each change of a card emits `ThreadsDelta`.
7. In the spec's T26, add: "A plan names what an earlier plan adds; the card leaves those names out
   of what the check found."

**Tests.**

- `TestThreadReadyRoutes`: press and close, and each refusal in the table.
- `TestThreadCannotPressItsOwnCard`: every tool in `threadTools`, and both routes with the
  thread's credential, leave the card unpressed.
- `TestThreadReadyStates`: one case per line above.
- `TestThreadReadyListStartsNothing`: listing threads with cards starts no child and fetches no
  repository.
- `TestThreadCloseClosesItsCard`; `TestThreadWithAPressIsNotDeleted`.
- `TestThreadDocumentsNameTheirItems`.

**Verify.** `go test -race ./web/bridge -run 'TestThread|TestAudit|TestFactoryHTTP'`

## Task 4: Full verification

Run and fix until clean: `gofmt -l web internal cmd` (no output), `go vet ./...`,
`go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent`,
`go test -race ./web/bridge -run TestThread`, `scripts/test.sh`.

**Integration.** One pull request. Nothing shows on screen yet: step 7 draws the card from
`Thread.ready` and calls the two routes.
