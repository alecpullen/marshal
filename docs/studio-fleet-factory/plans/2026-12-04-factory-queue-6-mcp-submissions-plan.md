# Factory queue 6: MCP submissions

Let an agent submit a whole feature's plans in one MCP call, with their order,
needs and not-alongside edges, and approve them in the same call when its grant
allows. Let it read the queue and change ranks and edges afterwards. The
[specification](../factory-queue-spec.md) §2.1's `submission`, §5.4 and §7.2 are
the contract; the [design](../factory-queue-design.md), decisions 24 and 26–29,
gives the reasons.

- **Authored against**: `main` at `1adcde45`.
- **Executed as**: one commit per task, `factory-queue-6: task N — <title>`.
- **Depends on**: plan 2 (edges, ranks, `UpdateWithView`,
  `FactoryQueueCommand`, `factoryCheckEdges`) and plan 1 (`Queue()`). Task 5's
  `factory_queue` waits for plan 1; everything else needs only plan 2.
  `backlogEntryId` on a submitted plan is accepted once plan 4 has merged.

## Findings

All read from `main`; nothing was run.

1. **A draft is created one at a time.** `factoryToolCreateDraft`
   (`mcp_factory_tools.go:280`) decodes `factoryToolCreateArgs` (line 1154),
   builds a `FactoryCreate` with `factoryToolProposal` (line 792), resolves it
   with `factoryAPI.PrepareDraft` (`factory_http.go:271`), and stores it
   through `withAuthorizedToolMutation` (`marshal_studio_tools.go:683`) and
   `CreateDraftAuthorized`
   (`factory_http.go:300`) into `FactoryStore.CreateAuthorized`
   (`factory_store.go:806`).
2. **A create's replay identity is what was sent, not what was resolved.**
   `createResolved` hashes the request (`"create:"` plus its canonical JSON)
   and replays a request id that already committed before it reads the
   resolved content. Item ids are random. A submission's drafts must keep the
   same rule: hash each plan as sent, with its edges still written as keys, so
   a repeat after a crash matches whatever ids the first attempt made.
3. **One journal record holds one item**, and the store's lock is held for
   one append at a time. There is no multi-item append.
4. **MCP approval needs a capability and an authority.**
   `factoryCapabilityApproveAndQueue` is held only with an approval authority
   of `user_directed` or `standing` (`mcp_factory_auth.go:266`).
   `factoryToolApproveAndQueue` (`mcp_factory_tools.go:359`) admits through
   `factoryMCPAuthorizer.WithAuthorizedMutationAuthority`
   (`mcp_factory_auth.go:116`), requires the
   client's asserted authority to equal the stored one and journals the
   approval under it. A built-in Marshal session acting on a person's
   direction needs a receipt minted for exactly one operation
   (`mcp_factory_auth.go:625`), so it cannot approve a set under one receipt.
5. **Tool schemas are built in one function** around
   `mcp_factory_tools.go:1335`, dispatched in `factoryToolCall` (line 127), and
   each tool's capability is checked through `factoryAuth`.

## Decisions

1. **The store validates the whole submission under its lock, then appends in
   order.** A new `FactoryStore.Submit` holds the lock across the check and
   every append, so no other write lands between a submission's drafts. One
   refusal writes nothing. A failed append part way leaves a prefix; a repeat
   replays it (finding 2) and writes the rest.
2. **Keys resolve to ids at write time; identity uses keys.** A plan's
   `needs: ["key:a"]` becomes the id of plan `a`'s item when written, but its
   replay hash is taken over the plan as sent.
3. **A key need must point backwards.** It names a plan earlier in the list,
   so the list is a valid approval order and cannot contain a cycle. A
   not-alongside key may point either way.
4. **The capability for approval is checked before anything is written.** The
   tool reads the client's stored authority first. Asking to approve without
   `approveAndQueue`, or with a different authority, refuses the call whole.
5. **A built-in session approves a submission only under a standing
   authority.** A user-directed built-in approval needs a receipt per item and
   stays with `factory_approve_and_queue`.
6. **Approval stops at the first refusal.** Drafts approved before it stay
   approved; the answer names the refused plan; a repeat continues.
7. **`factory_rank` and `factory_set_edges` sit under `editDraft`**, for any item
   in the client's project that the command itself allows (spec §5.1).

## Non-goals

- The Studio's Approve all (plan 5, task 3, groups drafts by submission).
- Editing a submission as a whole after it is made. Its drafts are edited one
  at a time with `factory_update_draft`.
- Submissions across projects. Every plan is in the call's project.

## Contracts

```go
// web/bridge/contract/factory.go
// FactoryItem gains:
//	Submission *FactorySubmissionRef `json:"submission,omitempty"`
type FactorySubmissionRef struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Position int    `json:"position"` // from 1
	Size     int    `json:"size"`
}

// web/bridge/factory_submission.go (new)
type factorySubmissionPlan struct {
	Key          string
	Create       FactoryCreate // as sent: the replay identity
	Resolved     FactoryCreate // configuration resolved, edges still keys
	Needs        []string      // "key:<key>" or an item id
	NotAlongside []string
}
type factorySubmission struct {
	ID        string
	RequestID string
	Title     string
	Plans     []factorySubmissionPlan
	Principal factoryPrincipal
}
const factorySubmissionMaxPlans = 32
func factorySubmissionID(clientID, projectID, requestID string) string
func factoryCheckSubmissionShape(sub factorySubmission) error // keys, order, limits
func (s *FactoryStore) Submit(sub factorySubmission, now time.Time) ([]FactoryItem, error)

// web/bridge/mcp_factory_auth.go
func (a *factoryMCPAuthorizer) MutationAuthority(clientID, projectID, repoID, capability string) (string, error)

// web/bridge/mcp_factory_tools.go
const (
	factoryToolSubmitPlans = "factory_submit_plans"
	factoryToolQueue       = "factory_queue"
	factoryToolRank        = "factory_rank"
	factoryToolSetEdges    = "factory_set_edges"
)
type factoryToolSubmitArgs struct {
	ProjectID string                      `json:"projectId"`
	RequestID string                      `json:"requestId"`
	Title     string                      `json:"title"`
	Defaults  json.RawMessage             `json:"defaults"`
	Plans     []factoryToolSubmitPlanArgs `json:"plans"`
	Approve   *factoryToolSubmitApprove   `json:"approve,omitempty"`
}
type factoryToolSubmitPlanArgs struct {
	Key            string          `json:"key"`
	Title          string          `json:"title"`
	Plan           string          `json:"plan"`
	Spec           string          `json:"spec"`
	Config         json.RawMessage `json:"config"`
	Needs          []string        `json:"needs"`
	NotAlongside   []string        `json:"notAlongside"`
	BacklogEntryID string          `json:"backlogEntryId"`
}
type factoryToolSubmitApprove struct {
	Authority string `json:"authority"`
}
type factoryToolSubmitResult struct {
	ProjectID    string                    `json:"projectId"`
	SubmissionID string                    `json:"submissionId"`
	Plans        []factoryToolSubmittedPlan `json:"plans"`
}
type factoryToolSubmittedPlan struct {
	Key     string `json:"key"`
	ItemID  string `json:"itemId"`
	Version uint64 `json:"version"`
	State   string `json:"state"` // draft or approved
	Refused string `json:"refused,omitempty"`
	Link    string `json:"link"`
}
type factoryToolRankArgs struct {
	ProjectID, ItemID, RequestID string
	ExpectedVersion              uint64
	Before, After                string
}
type factoryToolSetEdgesArgs struct {
	ProjectID, ItemID, RequestID string
	ExpectedVersion              uint64
	Needs, NotAlongside          []string
}
```

The two argument structs above are written compactly; give each field its
camel-case JSON tag as the other argument structs do.

## Task 1: The shape of a submission

**Goal.** A submission's keys, order, edges and limits are checked before any
store is touched.

**Files.** `web/bridge/contract/factory.go`,
`web/bridge/contract/factory_tags_test.go`,
`app/lib/src/client/contract.g.dart` (regenerated),
`web/bridge/factory_submission.go` (new),
`web/bridge/factory_submission_test.go` (new)

**Steps.**
1. Add `FactorySubmissionRef` and `FactoryItem.Submission` (Contracts) to the
   contract and the tag test; regenerate the Dart module.
2. `factorySubmissionID` is a digest of the client id, project id and request
   id, prefixed `sub-`, so a repeat names the same submission.
3. `factoryCheckSubmissionShape` refuses, with `ErrFactoryConflict` wrapped in
   a reason naming the plan's key (as plan 2's edge refusals are, which the
   tools answer as invalid input): no plans; more than 32; a key that is empty,
   longer than 64 characters, outside `a-z`, `0-9` and `-`, or repeated; a
   `key:` need naming no plan, itself, or a plan at or after its own position;
   a `key:` not-alongside naming no plan or itself; an empty title.
4. Tests: `TestFactorySubmissionShapeRefusesAForwardNeed`,
   `TestFactorySubmissionShapeRefusesDuplicateKeys`,
   `TestFactorySubmissionShapeAllowsNotAlongsideEitherWay`,
   `TestFactorySubmissionShapeLimits`, `TestFactorySubmissionIDIsStable`.

**Verify.** `go test ./web/bridge -run 'TestFactorySubmission' -count=1 && go test ./web/bridge/contract/... -count=1`

## Task 2: The store writes a submission

**Goal.** `FactoryStore.Submit` writes every draft or none, in order, and a
repeat finishes an interrupted one.

**Files.** `web/bridge/factory_submission.go`, `web/bridge/factory_store.go`,
`web/bridge/factory_submission_test.go`

**Steps.**
1. `Submit` takes the store's lock once. For each plan in order it computes the
   replay hash over `Create` as sent (finding 2), with request id
   `<RequestID>:<key>`. A plan whose request id already committed with the same
   hash is taken as written; one with a different hash refuses the whole
   submission as a conflict.
2. For the plans not yet written it resolves `key:` edges to the ids of the
   earlier plans' items (written now or before), normalises `Resolved` with
   `factoryNormalize`, and checks every edge with plan 2's `factoryCheckEdges`
   against a view holding the existing items plus the submission's items so
   far. Any refusal returns before the first append of this call.
3. Then it appends the unwritten plans in order, each as `createResolved` would
   (random id, draft state, provenance event), with `Submission` set to the
   submission's id, title, position and size. A failed append returns the
   error; the drafts appended before it stay.
4. Add a test-only seam on the journal writer that fails the Nth append, if the
   store has none.
5. Tests: `TestFactorySubmitWritesAllInOrder` (positions, sizes, resolved
   needs), `TestFactorySubmitWritesNothingWhenOnePlanIsRefused` (a need on an
   item in another repository at position 3),
   `TestFactorySubmitReplaysAnInterruptedSubmission` (fail the third append,
   repeat, five drafts and no duplicates, the first two keep their ids),
   `TestFactorySubmitRefusesChangedContentOnRepeat`,
   `TestFactorySubmitEdgesNameExistingItems`.

**Verify.** `go test ./web/bridge -run 'TestFactorySubmit' -count=1`

## Task 3: `factory_submit_plans`

**Goal.** An MCP client with `createDraft` submits a feature's plans in one
call.

**Files.** `web/bridge/mcp_factory_tools.go`,
`web/bridge/mcp_factory_tools_test.go`, `web/bridge/factory_http.go`

**Steps.**
1. Register the tool, its schema and its dispatch. The schema's description
   says, in a few sentences: list the plans in the order they should run;
   write a need on another plan of the submission as `key:<key>`; a need on an
   item that already exists uses its id from `factory_list`; `approve` is only
   for a client allowed to approve.
2. Decode the arguments. Each plan's configuration is `defaults` with the
   plan's `config` laid over it field by field, then passed through
   `factoryToolProposal`'s rules. Each plan is resolved with `PrepareDraft`.
3. Check the shape (task 1). Authorise `createDraft` for every distinct
   repository the plans name, before anything is written, so a plan in a
   repository the grant does not cover refuses the call.
4. Hand the submission to a new `factoryAPI.SubmitAuthorized`, which calls
   `Submit` with the client's principal so every draft carries provenance.
5. Answer `factoryToolSubmitResult`, every plan `draft`, with links.
6. Map refusals as `factory_create_draft` does: invalid input names the key,
   denial names nothing.
7. Tests: `TestMCPFactorySubmitPlansCreatesTheSet`,
   `TestMCPFactorySubmitPlansAppliesDefaults`,
   `TestMCPFactorySubmitPlansNeedsCreateDraftOnEveryRepository`,
   `TestMCPFactorySubmitPlansRepeatIsIdempotent`.

**Verify.** `go test ./web/bridge -run 'TestMCPFactorySubmit' -count=1`

## Task 4: Approving in the same call

**Goal.** A submission that asks to approve is approved in order by a client
allowed to, and refused whole by one that is not.

**Files.** `web/bridge/mcp_factory_tools.go`, `web/bridge/mcp_factory_auth.go`,
`web/bridge/mcp_factory_tools_test.go`

**Steps.**
1. `MutationAuthority` answers the client's stored approval authority for the
   project and repository under a capability, or a denial, without running
   anything. It shares the admission `WithAuthorizedMutationAuthority` uses.
2. Before `Submit`, when `approve` is present: refuse unless every
   repository's stored authority under `approveAndQueue` equals
   `approve.authority`. A built-in principal is refused unless the authority is
   `standing` (decision 5).
3. After `Submit`, approve each plan in order whose item is still a draft,
   through the same path as `factoryToolApproveAndQueue`'s external branch,
   with request id `<requestId>:<key>:approve` and the item's current version.
   An item already approved (a repeat) is skipped. Stop at the first refusal
   and report it on that plan.
4. Tests: `TestMCPFactorySubmitPlansApprovesInOrder` (ranks follow the list),
   `TestMCPFactorySubmitPlansRefusesApprovalWithoutTheCapability` (nothing
   written), `TestMCPFactorySubmitPlansRefusesAMismatchedAuthority`,
   `TestMCPFactorySubmitPlansStopsAtARefusedApprovalAndResumes`,
   `TestMCPFactorySubmitPlansBuiltinApprovesOnlyUnderStanding`.

**Verify.** `go test ./web/bridge -run 'TestMCPFactorySubmit' -count=1`

## Task 5: Reading the queue and changing its order

**Goal.** An MCP client reads the queue with `read`, and ranks and edits edges
with `editDraft`.

**Files.** `web/bridge/mcp_factory_tools.go`,
`web/bridge/mcp_factory_tools_test.go`

**Steps.**
1. `factory_queue`: plan 1's `Queue()` filtered to the project's items, each
   with its rank, whether it holds a lane, why it waits, its needs and their
   states, and its submission.
2. `factory_rank`: the `rank` command with `queue.before` or `queue.after`,
   which must name an item in the same project.
3. `factory_set_edges`: the `set_edges` command. Refusals from the command's
   rules answer invalid input with the reason.
4. `factory_get` and `factory_list` add rank and submission to what plan 2
   already shows.
5. Tests: `TestMCPFactoryQueueShowsWhyItemsWait`,
   `TestMCPFactoryRankMovesAnItem`, `TestMCPFactoryRankRefusesAnotherProject`,
   `TestMCPFactorySetEdgesRefusesANeedOnAStartedItem`,
   `TestMCPFactoryQueueToolsNeedTheirCapabilities`.

**Verify.** `go test ./web/bridge -run 'TestMCPFactory' -count=1`

## Final verification

1. `gofmt -l web/` prints nothing; `go vet ./...`;
   `CGO_ENABLED=1 go build ./...`.
2. `scripts/test.sh` from the repository root.
3. `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent`.
4. Mutation: let `Submit` append before checking every plan and watch
   `TestFactorySubmitWritesNothingWhenOnePlanIsRefused` fail; drop the
   capability check before `Submit` and watch
   `TestMCPFactorySubmitPlansRefusesApprovalWithoutTheCapability` fail.
5. On a throwaway daemon with its own home and state, built from this tree,
   connect an MCP client with `createDraft` only. Submit a four-plan
   submission with one need between keys, repeat it, and confirm four drafts.
   Then grant `approveAndQueue` with a standing authority, submit another with
   `approve`, and confirm the items are queued in list order. Record the calls
   and answers in the PR description.

## Integration notes

- Plan 5's Approve all reads `FactoryItem.Submission` to group drafts, and
  approves them in `position` order through spec §5.3.
- Until plan 4 merges, `backlogEntryId` is absent from the plan schema.
- The Claude Code grant on alec-strix holds `read`, `createDraft` and
  `editDraft`. Submitting with `approve` there is refused until the person
  grants `approveAndQueue`.
