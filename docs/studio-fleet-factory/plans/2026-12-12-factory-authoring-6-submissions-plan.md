# Factory authoring 6: a submission's own spec, and growing a submission

Factory: `key: factory-authoring-6`, `needs: [factory-authoring-1, factory-authoring-5]`, `notAlongside: []`.

Let `factory_submit_plans` state one `spec` or `specSource` for all its plans,
and append plans to an existing submission with `submissionId`. Let a single
create join a submission, and an update move a draft into or out of one.

- **Spec:** [factory-authoring-4-sources-and-submissions-spec.md](../factory-authoring-4-sources-and-submissions-spec.md),
  D4–D6.
- **Authored against:** `main` at `64aeb565`, with:
  - plan 1 merged, which made the size counted on read;
  - plan 5 merged, which added sources.
- **Executed as:** one commit per task, `factory-authoring-6: task N — <title>`.

## Findings

1. **A submission's identity is the call.**
   - `factorySubmissionID(clientID, projectID, requestID)`
     (`web/bridge/factory_submission.go:73`) digests the call.
   - `FactoryStore.Submit` (line 328) stores each draft with
     `Submission{ID, Title, Position: at+1, Size}` (line 429).
   - A repeat checks each written draft's ref against the call (line 399).
2. **The shape check reads the call alone.** `factoryCheckSubmissionShape`:
   - requires a title;
   - requires backward key needs;
   - refuses a need naming nothing in the call.

   An item id that is not a key is checked against the journal at write time.
3. **The MCP handler.** `factoryToolSubmitPlans` (`mcp_factory_tools.go:419`)
   lays `defaults` under each plan's config, builds each plan with
   `factoryToolProposal`, and refuses a plan without a spec through the
   schema's `required` list (line 2853).
4. **The size is counted on read** (plan 1 decision 6, `factorySubmissionSizes`).
   Positions are stored.
5. **Single creates and updates.**
   - `factoryToolCreateDraft` (line 333) goes through `CreateDraftAuthorized`
     (`factory_http.go:337`) into `FactoryStore.CreateAuthorized`
     (`factory_store.go:1020`).
   - Updates go through `ReplaceDraftAuthorized` (`factory_http.go:395`) into
     `FactoryStore.ReplaceDraft` (`factory_store.go:1227`), which refuses a
     non-draft at line 1244.

## Decisions

1. **The submission spec.**
   - `factoryToolSubmitArgs` gains `Spec` and `SpecSource`.
   - When a plan has neither `spec` nor `specSource`, the handler gives it the
     submission's, before resolution, so plan 5's reader runs once per plan
     that inherits. The repeated fetches are cheap, because the mirror holds
     the commit after the first.
   - `spec` leaves each plan's `required` list.
   - The replay identity is the call as sent, so a repeat matches whether or
     not the plans inherited.
2. **Appending.**
   - `factoryToolSubmitArgs` gains `SubmissionID`. With it, the store's
     `Submit` takes an existing submission:
     - it looks up the members by `Submission.ID` among the journal's items,
       under the lock;
     - it refuses an unknown or foreign id as "not found" (no member in this
       project);
     - positions continue from the highest stored position plus one;
     - the stored `Title` is the submission's existing title.
   - The call still has its own request id. Its replay identity is its own:
     the digest that names the submission is not recomputed. The call's
     request id alone keys the replay, under a store-namespaced request
     `append:<submissionId>:<requestId>`.
   - The repeat check at line 399 compares positions offset by the append's
     start, which is recorded on the first write of the call as the first
     plan's position.
3. **Key edges in an append** may name the call's own earlier plans. Existing
   members are named by item id, which the store already accepts.
4. **Joining one at a time.**
   - `factory_create_draft` and `POST /api/factory/items` take `submissionId`.
     `CreateAuthorized` (and `CreateResolved` for HTTP) give the new draft the
     submission's ref at the next position.
   - `factory_update_draft` and the replace route take `submissionId`:
     - an id moves the draft to that submission's next position;
     - `""` clears the ref;
     - absent changes nothing.
   - `ReplaceDraft` already refuses non-drafts. The refusal for this case
     reads "only a draft can move between submissions".
   - `submissionId` is a request option on update, outside `FactoryCreate`'s
     hashed content. On create it is part of the request, so it is in the
     replay identity.
5. **Who may append.** Any client with `createDraft` on every repository the
   new plans name, as for any submission (spec 4 D5). No owner check.
6. **The stored size on new writes** is the size the submission reaches with
   this write. Readers count anyway (plan 1).

## Non-goals

- Moving drafts from the Studio.
- Renaming a submission.
- Reordering positions. `rank` orders the queue.

## Contracts

```go
// web/bridge/mcp_factory_tools.go
// factoryToolSubmitArgs gains:
//	Spec         string            `json:"spec,omitempty"`
//	SpecSource   *FactorySourceRef `json:"specSource,omitempty"`
//	SubmissionID string            `json:"submissionId,omitempty"`
// factoryToolCreateArgs gains SubmissionID; factoryToolUpdateArgs gains
//	SubmissionID *string `json:"submissionId,omitempty"` // nil: unchanged; "": leave

// web/bridge/factory_submission.go
// factorySubmission gains:
//	Append bool // true when ID names an existing submission
func (s *FactoryStore) submissionMembers(id, root string) []FactoryItem // under s.mu

// web/bridge/contract/factory.go
// FactoryCreate gains:
//	SubmissionID string `json:"submissionId,omitempty"` // create only; a request option on replace
```

## Task 1: The submission spec

**Files:**
- `web/bridge/mcp_factory_tools.go`
- tests

**Steps:** apply decision 1.

**Tests:**
- `TestSubmissionSpecIsInherited`.
- `TestPlanSpecOverridesTheSubmissions`.
- `TestSubmissionSpecSourceIsReadOncePerPlan`.
- `TestEveryStoredDraftIsCompleteAlone`.
- `TestSubmissionRepeatWithInheritedSpecReplays`.

**Verify:** `go test ./web/bridge -run Submission` passes.

## Task 2: Appending to a submission

**Files:**
- `web/bridge/factory_submission.go`
- `web/bridge/mcp_factory_tools.go`
- tests

**Steps:** apply decisions 2, 3, 5 and 6.

**Tests:**
- `TestAppendContinuesPositions`.
- `TestAppendKeepsTheSubmissionsTitle`.
- `TestAppendResolvesKeysAndMemberIds`.
- `TestAppendToAnUnknownSubmissionIsNotFound`.
- `TestAppendToAnotherProjectsSubmissionIsNotFound`.
- `TestAppendReplays`.
- `TestAppendFinishesAPartialWrite`.
- `TestOriginalSubmissionStillReplaysAfterAnAppend`.
- `TestCountedSizeIncludesAppendedPlans`.

**Verify:** `go test ./web/bridge -run 'Append|Submission'` passes.

## Task 3: Joining and leaving one draft at a time

**Files:**
- `web/bridge/factory_store.go`
- `web/bridge/factory_http.go`
- `web/bridge/mcp_factory_tools.go`
- tests

**Steps:** apply decision 4.

**Tests:**
- `TestCreateJoinsASubmission`.
- `TestUpdateMovesADraftIn`.
- `TestUpdateMovesADraftOut`.
- `TestUpdateWithoutSubmissionIdLeavesItAlone`.
- `TestAQueuedItemCannotMove`.

**Verify:** `go test ./web/bridge -run 'Joins|Moves|CannotMove'` passes.

## Final verification

- `gofmt -l web/` prints nothing.
- `go vet ./web/...` is clean.
- `go test ./web/...` passes.
- The Dart contract is regenerated, and its currency test passes.

**Needs a Mac:** nothing.
