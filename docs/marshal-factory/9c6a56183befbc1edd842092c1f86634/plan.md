# Issue drafts 3: a draft's summary and decisions

**Goal:** a draft can carry a plain summary and the decisions behind it, a person can change a decision, and the draft cannot be approved until its plan follows that change.
**Spec:** `docs/issue-drafts/feature-spec.md`, I2 and I3
**Factory key:** `issue-drafts-3`
**Needs:** `issue-drafts-2`, for order only: both change `thread_ready.go` and the draft's contract
**Base commit:** `692f2df9c2308d0aa235272e41f26a7789678abe`, with `issue-drafts-2` on top
**Non-goals:** any screen; asking a person questions (`issue-drafts-4`); writing a summary for a draft that has none; decisions on an approved item.

**Assumptions, verified at the base:**

- A `FactoryCreate` is hashed for replay from its JSON, so a new field with `omitempty` leaves every earlier request's identity as it was.
- `factoryStoredDraft` keeps the fields it does not name. The replace mutation in `factory_store.go` copies field by field, so a new field has to be named there.
- `factorySummarize` copies the draft and blanks its long text by name.
- An item knows its thread from `item.History[0].Provenance.ThreadID`. `threadItemOf` gives a thread its items with a copy of the decision each waits on, and `threadFollowPass` wakes the thread's agent once for each decision ID after 30 seconds. `threadHandBacks` reads `item.Decision` itself, not that copy.
- `factory_update_draft` is refused for a draft the calling thread did not make (`threadDraftArgs`).
- An approval from a thread's card goes through `Command`, as every other one does.

Commit each task with the subject `issue-drafts-3: task N — <title>` and the trailer `Plan-step: N`.

## Contracts

```go
// web/bridge/contract/factory_brief.go (new)

// FactoryBrief is a draft in plain words, for the person who approves it. Every
// field may be empty.
type FactoryBrief struct {
	// Problem is what is wrong or missing now.
	Problem string `json:"problem,omitempty"`
	// Changes is what will be different, one entry each.
	Changes []string `json:"changes,omitempty"`
	// Notice is what a person using the product will see or notice.
	Notice string `json:"notice,omitempty"`
	// LeftOut is what the work does not do, one entry each.
	LeftOut []string `json:"leftOut,omitempty"`
	// Risk is the main thing that could go wrong.
	Risk      string                 `json:"risk,omitempty"`
	Decisions []FactoryBriefDecision `json:"decisions,omitempty"`
}

// The values of FactoryBriefDecision.Source.
const (
	FactoryBriefAssumed  = "assumed"  // the author chose it
	FactoryBriefAnswered = "answered" // a person chose it
)

// FactoryBriefDecision is one choice the plan rests on.
type FactoryBriefDecision struct {
	// ID is short and stays the same when the draft is rewritten.
	ID       string `json:"id"`
	Question string `json:"question"`
	Answer   string `json:"answer"`
	// Why is the reason for the answer.
	Why string `json:"why,omitempty"`
	// Options are other answers that would work, without Answer.
	Options []string `json:"options,omitempty"`
	// Source is assumed or answered. The daemon sets it; a request's own value
	// is ignored.
	Source string `json:"source,omitempty"`
	// Change is a person's new answer that the plan does not follow yet.
	Change *FactoryBriefChange `json:"change,omitempty"`
}

// FactoryBriefChange is a person's new answer to a decision.
type FactoryBriefChange struct {
	Answer string    `json:"answer"`
	By     *Actor    `json:"by,omitempty"`
	At     time.Time `json:"at"`
}

// FactoryDecisionChange is the payload of a person's `change_decision` command.
type FactoryDecisionChange struct {
	ID     string `json:"id"`
	Answer string `json:"answer"`
}

// web/bridge/contract/factory.go

// FactoryCreate gains:
	// Brief is the draft in plain words, with the decisions behind it. An update
	// that leaves it out keeps the draft's own.
	Brief *FactoryBrief `json:"brief,omitempty"`

// FactoryCommand gains:
	// DecisionChange is the payload of the `change_decision` command.
	DecisionChange *FactoryDecisionChange `json:"decisionChange,omitempty"`

// web/bridge/contract/factory_overview.go: FactoryItemOverview gains
	// DecisionsChange says a person can change this draft's decisions: its
	// thread is there to update the plan. It has no omitempty.
	DecisionsChange bool `json:"decisionsChange"`

// web/bridge/contract/thread_ready.go: ThreadReadyPlan gains
	Brief *FactoryBrief `json:"brief,omitempty"`

// web/bridge/factory_brief.go (new)

const (
	factoryBriefTextLimit = 1000 // bytes of Problem, Notice, Risk, one entry, one Why
	factoryBriefListLimit = 12   // entries of Changes and of LeftOut
	factoryBriefDecisions = 20
	factoryBriefOptions   = 5
	factoryBriefIDLimit   = 40 // bytes
)

// factoryBriefKind is the kind a thread's agent is woken with for a change.
const factoryBriefKind = "assumption_changed"

// factoryNormalizeBrief answers a trimmed copy of b, or a refusal that names the
// field. It drops every Change, sets every Source to assumed, and answers nil
// for a brief with nothing in it.
func factoryNormalizeBrief(b *FactoryBrief) (*FactoryBrief, error)

// factoryBriefCarried answers the brief a rewritten draft keeps: next with the
// person's decisions carried over from prev, or prev when next is nil. It
// refuses a rewrite that drops or contradicts one.
func factoryBriefCarried(prev, next *FactoryBrief) (*FactoryBrief, error)

// factoryBriefPending answers the decisions whose change the plan does not
// follow yet.
func factoryBriefPending(b *FactoryBrief) []FactoryBriefDecision

// factoryCloneBrief answers a copy that shares nothing with b.
func factoryCloneBrief(b *FactoryBrief) *FactoryBrief

// factoryApplyDecisionChange records a person's new answer on a draft.
func factoryApplyDecisionChange(i *FactoryItem, c FactoryCommand, p *factoryPrincipal, now time.Time) error

// factoryBriefWake answers the question a thread's agent is woken with for a
// draft with pending changes, nil when there is none.
func factoryBriefWake(item FactoryItem) *FactoryDecision

// factoryThreadCanUpdate reports whether the item's thread is open and has not
// failed, so it can bring a plan up to date.
func (a *factoryAPI) factoryThreadCanUpdate(item FactoryItem) bool
```

The four contract types get aliases in `web/bridge/factory_types.go`.

## Task 1: The contract

**Goal:** the wire types exist and the app's module knows them.
**Files:** `web/bridge/contract/factory_brief.go`, `web/bridge/contract/factory.go`, `web/bridge/contract/factory_overview.go`, `web/bridge/contract/thread_ready.go`, `web/bridge/contract/factory_tags_test.go`, `web/bridge/factory_types.go`, `app/lib/src/client/contract.g.dart`.

**Steps:**

1. Add the types and fields. Pin the new tags in `factoryJSONTags`, for the four new types as well.
2. In the comment above the item summary's type in `factory.go`, say that a draft's `brief` is left out.
3. Regenerate with `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
4. In the app, add `decisionsChange: false` where a test or fixture builds a `FactoryItemOverview` and no longer compiles.

**Verify:** `go test ./web/bridge/contract/... && cd app && flutter analyze`

## Task 2: Storing and rewriting a brief

**Goal:** a draft keeps its brief, and a rewrite keeps what a person decided.
**Files:** `web/bridge/factory_brief.go`, `web/bridge/factory_brief_test.go`, `web/bridge/factory_store.go`, `web/bridge/factory_sources.go`, `web/bridge/factory_item_summary.go`.

**Steps:**

1. `factoryNormalizeBrief` refuses with `factoryInputRefusal` and a field such as `brief.decisions`: a text over its limit, a list over its limit, an empty question or answer, an id that is empty, too long, used twice or holds anything but `a-z`, `0-9` and `-`. It drops empty list entries, and an option equal to the answer.
2. Call it in `factoryNormalize`, after the snapshot is checked, and store the answer in the request.
3. `factoryBriefCarried` works on each decision of `prev` that has a `Change` or the source `answered`. The wanted answer is the change's, or else the decision's own.
   - `next` has to hold the same id with that answer, compared after trimming. It becomes `answered`, without a change.
   - Otherwise refuse with `ErrFactoryConflict`: `the person decided "<question>": <wanted answer>. Follow it in the plan and send the brief with that decision`.
   - A nil `next` keeps `prev` when nothing is pending, and is refused with the same words when something is.
4. In the replace mutation that ends with the `draft replaced` event, set `i.Draft.Brief` from `factoryBriefCarried(i.Draft.Brief, draft.Brief)`. Do it before any other field is written, so a refusal changes nothing.
5. `factoryStoredDraft` clones the brief. `factorySummarize` sets it to nil. `RefreshDraftSources` does not touch it.

**Tests:**

- `TestBriefNormalize`, with a table: each refusal's field, an empty brief is nil, and a request that says `answered` is stored as `assumed`.
- `TestBriefRewriteCarriesThePersonsDecision`: a rewrite with the wanted answer clears the change and says `answered`.
- `TestBriefRewriteRefused`: one that drops the decision, one that keeps the old answer, and one without a brief while a change waits. The stored draft is the same afterwards.
- `TestBriefLeftOutIsKept`.
- `TestBriefIsNotInTheSummary`.
- `TestBriefKeepsOlderIdentities`: a create without a brief has the same request digest as before the field existed. Compare with a digest written into the test.

**Verify:** `go test ./web/bridge/ -run 'TestBrief|TestFactoryClone|TestFactorySummar'`

## Task 3: Changing a decision

**Goal:** a person changes one, and approval waits for the plan.
**Files:** `web/bridge/factory_brief.go`, `web/bridge/factory_brief_test.go`, `web/bridge/factory_controller.go`, `web/bridge/factory_http.go`, `web/bridge/factory_overview.go`, `web/bridge/factory_surfaces.go`, `web/bridge/audit_fragments.go`.

**Steps:**

1. `factoryApplyDecisionChange` refuses a principal for which `authorized()` is true, a state other than `draft`, an id the brief does not have, and an answer that is empty or over the text limit. An answer equal to the decision's own removes a waiting change, or does nothing. Otherwise it sets `Change`. It adds one `decision_changed` history entry with the question and the answer.
2. In `factoryApplyCommandFrom`, add the case `"change_decision"` beside `"set_review"`.
3. In its `approve` case, straight after the state check, refuse while `factoryBriefPending` has entries: `ErrFactoryConflict`, `the plan does not follow your answer to "<question>" yet`.
4. In `factoryAPI.Command`, refuse a `change_decision` before it reaches the controller when `factoryThreadCanUpdate` is false and the answer differs from the decision's own: `this draft has no open thread to update its plan. Ask its author for the change`. Read the service from `a.fleet.threads`. A failed thread cannot update a plan either.
5. In `factoryItemOverviewRoute`, set `DecisionsChange` for a draft with decisions from `factoryThreadCanUpdate`.
6. Add `"change_decision"` to `factory_surfaces.go` as `StudioOnly`, `the decision is the person's`, and to `audit_fragments.go` as `changed a decision of`.

**Tests:**

- `TestDecisionChangeStopsApproval`, and `TestDecisionChangeThenRewriteApproves`.
- `TestDecisionChangeBackToTheAnswer`: the change is removed and the draft can be approved.
- `TestDecisionChangeRefusals`, with a table: an agent, a thread, a queued item, an unknown id, a draft without a thread, a closed thread.
- `TestOverviewSaysWhetherDecisionsCanChange`.

**Verify:** `go test ./web/bridge/ -run 'TestBrief|TestDecisionChange|TestOverview|TestEveryCommandKindHas'`

## Task 4: The thread brings the plan up to date

**Goal:** a change wakes the thread that wrote the draft, once.
**Files:** `web/bridge/thread_items.go`, `web/bridge/thread_follow.go`, `web/bridge/factory_brief.go`, `web/bridge/thread_follow_test.go`.

**Steps:**

1. `factoryBriefWake` answers a `FactoryDecision` for a draft with pending changes. Its `Kind` is `factoryBriefKind`. Its `ID` is `chg-` and the first 16 hex digits of a SHA-256 over the item's id and each pending id, answer and time. Its `Question` holds every change as `<question> → <new answer> (was: <old answer>)`, joined with `; `. Its `CreatedAt` is the newest change's time, so changes made close together wake the agent once.
2. In `threadItemOf`, when `item.Decision` is nil, set `out.decision` from `factoryBriefWake(item)`. Nothing is journalled, and `item.Decision` stays nil, so Factory watch is never handed it.
3. In `threadWakes`, add `factoryBriefKind`.
4. In `threadUpdatePrompt`, add this paragraph after the last one when any item has that kind: `A kind of assumption_changed is different. The person changed an answer the plan rests on. Read the draft with factory_get, change its documents, check them with a dry run, and replace the draft with factory_update_draft, sending its brief with the new answer under the same id. Then say in one line what changed. Do not call thread_answer for it.`

**Tests:**

- `TestAssumptionChangeWakesItsThread`: the prompt holds the question and both answers.
- `TestAssumptionChangesGatherIntoOneTurn`: two changes ten seconds apart give one turn that names both.
- `TestAssumptionChangeWakesOnce`: a second pass sends nothing, and a different new answer sends again.
- `TestAssumptionChangeIsNotHandedBack`.

**Verify:** `go test ./web/bridge/ -run 'TestAssumption|TestThreadFollow|TestThreadItem|TestThreadHand'`

## Task 5: Authors send a brief

**Goal:** the draft tools and the thread's card take one.
**Files:** `web/bridge/mcp_factory_tools.go`, `web/bridge/thread_ready.go`, `web/bridge/factory_brief.go`, their tests.

**Steps:**

1. Add `Brief *FactoryBrief` as `brief` to `factoryToolCreateArgs`, `factoryToolUpdateArgs`, `factoryToolSubmitPlanArgs` and `threadReadyPlanArgs`. Set it on the proposal where each handler already sets `SubmissionID` or its neighbour, so `factoryToolProposal` keeps its signature.
2. Add one schema function beside the other shared ones in `mcp_factory_tools.go` and use it in all four tools. Its description reads: `The draft in plain words, for the person who approves it: the problem, what changes, what they will notice, what is left out and the main risk. In decisions list each choice you made for them, with the answer, why, and other answers that would work. Leave out what the code settles.`
3. `threadReadyMake` normalises each plan's brief and adds a refusal to the card's problems. The brief goes on the card's plan, into `threadReadySubmissions`, and into `threadReadyFingerprintPlan` as `brief,omitempty`, so a press covers it and an older card's fingerprint stays the same.
4. A dry run of `factory_create_draft` answers the brief as it would be stored.

**Tests:**

- `TestDraftToolsTakeABrief`: create, update and submit each store one.
- `TestThreadCardCarriesABrief`: the card shows it, the press stores it, and a card with another brief has another fingerprint.
- `TestThreadCardWithoutABriefKeepsItsFingerprint`: a record written before this can still be pressed.

**Verify:** `go test ./web/bridge/ -run 'TestDraftTools|TestThreadCard|TestThreadReady|TestMCP'`

## Task 6: A thread writes one

**Goal:** the planning role sends a brief with every plan.
**Files:** `internal/app/planning.go`, `internal/app/planning_test.go`, `internal/agentskill/bundle/submit.md`, and `internal/agentskill/agentskill.go` when the version is kept there.

**Steps:**

1. In `planningRoleText`, after the sentence `When the person agrees with them, call thread_ready.`, add: `Give each plan a brief: the problem, what changes, what the person will notice, what is left out and the main risk, in plain words and without file names. List as decisions what you chose without asking.`
2. In `submit.md`, where it says what a draft is sent with, add one line that says the same about `brief`. When `current_test.go` fails on the changed bundle, do what its message says.

**Tests:** extend `TestPlanningPrompt` with the word `brief`. The skill's own tests pass.

**Verify:** `go test ./internal/app/ -run TestPlanning && go test ./internal/agentskill/... ./internal/agentsetup/...`

## Final verification

```bash
gofmt -l web/bridge internal
go vet ./...
go test ./web/... ./internal/app/... ./internal/agentskill/... ./internal/agentsetup/...
cd app && flutter analyze && flutter test test/client test/model
```

**Integration note:** drafts made before this have no brief and are approved as before. The Studio draws the wake-up of Task 4 as it draws a work item's question until its own words arrive with the screens.
