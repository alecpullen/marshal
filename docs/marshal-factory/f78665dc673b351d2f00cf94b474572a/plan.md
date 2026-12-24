# A thread can change a plan that has started: implementation plan

**Goal.** A thread's agent can propose new text for a plan already being built, and the person approves
it on a card in the thread.

**Spec.** `docs/threads-revise-started-plan/feature-spec.md` (G1 to G7).

**Base commit.** `b17ef1fc4` on `main`.

**Non-goals.** No new way to approve, no change to how an approved revision reaches the running worker,
nothing about routes, edges or criteria.

**Assumptions.**

- `revision_propose` (`factoryApplyRevisionPropose` in `web/bridge/factory_controller.go`) needs the active
  revision, its hash and the hash of the new text, and refuses while another proposal waits.
- The Studio draws a waiting proposal as an ask of kind `planChange`, with `PlanChangeCard`. A thread
  draws its items' asks from the same desk as Now (`app/lib/src/ui/marshal/talk_items.dart`).

## Contracts

`FactoryRevisionCommand` and `FactoryRevisionProposal` in `web/bridge/contract/factory.go` each gain, last:

```go
	// Reason is why the change is proposed, in one or two plain sentences, ""
	// when nobody said. It is shown to the person and never part of the hash.
	Reason string `json:"reason,omitempty"`
```

The tool, in `web/bridge/thread_revise.go` (new):

```go
const threadToolRevise = "thread_revise_plan"

// threadReviseArgs is what the agent sends. The text is never an argument: it
// is the document's latest saved version, which is what the person can read.
type threadReviseArgs struct {
	Document string `json:"document"` // a plan of this thread that became an item
	Reason   string `json:"reason"`
}

// threadRevise proposes the document's latest text, with the thread's latest
// spec, for the item it became, as the thread's own principal. It answers the
// proposal's ID.
func (s *Server) threadRevise(ctx context.Context, rec threadRecord, args threadReviseArgs) (string, error)
```

The tool's description: "Propose a change to a plan that has already started. Save the new text first. The
person sees a card and decides; nothing changes until they approve. Give the reason in one or two plain
sentences."

What it answers when it cannot propose:

| Case | Words |
|---|---|
| The plan has no item | "This plan has not started. Change it and show the card again." |
| The item is still a draft | "This work item is still a draft. Its text can be changed on the Work page." |
| The item is closed, or can take no change | "This work item can no longer be changed." |
| The text is what was approved | "The saved text is the same as the approved plan." |
| Another person's or thread's change waits | "Another change to this work item is waiting for an answer." |

## Task 1 — The tool

**Goal.** G1, G4, G5 and G7.

**Files.** `web/bridge/contract/factory.go`, `web/bridge/factory_controller.go`,
`web/bridge/thread_revise.go` (new), `web/bridge/thread_revise_test.go` (new),
`web/bridge/thread_access.go`, `web/bridge/audit_fragments.go` if its test asks for it,
`app/lib/src/client/contract.g.dart` (generated), `internal/app/planning.go` and its test.

**Steps.**

1. Add `Reason`, cut to 500 characters where the proposal is made. Regenerate the Dart contract with
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
2. Write `threadRevise`. Take the thread's lock, as `threadReadyMake` does. Find the document, its item and
   the item's latest approval. Refuse an item whose first history entry does not name this thread.
3. When the waiting proposal was made by this thread (`CreatedBy` is `"thread:" + rec.ID`), supersede it
   first through `revision_supersede`, naming the version that was read. If proposing then fails,
   answer that the earlier change was withdrawn and why the new one failed.
4. Derive the request ID from the thread, the document's version, the spec's version and the item's
   active revision, so a repeated call makes one proposal.
5. Go through the same command path as an outside caller. Let a thread's principal use only
   `revision_propose` and `revision_supersede`, and only on its own items. Authorizing stays refused, by
   that path and not only by leaving out the tool.
6. List the tool wherever `thread_answer` is listed: for Marshal's models and for external agents. In the
   role's instructions, beside the sentence on `thread_answer`, say: when a started plan is wrong, agree
   the change with the person, save it, then propose it.
7. In `threadUpdatePrompt`, where it says work that does not converge takes no answer, add that a wrong
   plan may be changed this way once the person agrees.

**Tests.**

- `TestAThreadProposesAChangeToItsItem`: the proposal carries the latest plan, spec and reason, and the
  active approval is unchanged.
- `TestRepeatingAProposalMakesOne`
- `TestANewerProposalReplacesTheThreadsOwn`, `TestAThreadLeavesAnotherProposalAlone`
- `TestAThreadCannotChangeAnotherThreadsItem`
- `TestAThreadCannotAuthorizeItsChange`: over the tool and over the command path.
- `TestReviseRefusals`: one case for each row of the table.
- `TestBothRunnersHaveTheReviseTool`
- `TestAProposalWithoutAReasonKeepsItsBytes`

**Verify.** `go test ./web/bridge/ -run 'Thread|Revision|Revise'`,
`go test ./web/bridge/contract/...` and `go test ./internal/app/ -run Planning`

**Commit.** `Threads, changing a started plan: Task 1 — the tool`

## Task 2 — The card and the answer

**Goal.** G2, G3 and G6.

**Files.** `app/lib/src/ui/factory/plan_change_card.dart`, the model that builds `PlanChangeView`,
`app/test/ui/talk/items_test.dart`, `app/test/support/talk_items.dart`, `app/test/support/screens.dart`,
the bridge file that writes an item's story lines, and its test.

**Steps.**

1. Show the reason first on the card. When a thread proposed it, say "Proposed by" and the thread's title,
   linking to the thread, except inside that thread.
2. If the card has no way to open the difference, add one with the kit's diff piece, in a `Sheet`: plan
   first, then spec, leaving out one that did not change.
3. Add a story line for each result: "Plan change approved" and "Plan change declined". The thread's
   progress reads those stories, so nothing else is needed for it.
4. Register a thread with a waiting change as a screen state. Fix whatever keeps the card from drawing or
   acting there; add no second card.

**Tests.**

- `a waiting change is a card in its thread`
- `approving it there sends one request and clears it from Now`
- `the card says why`, `the difference shows what changed`
- `a change from elsewhere names its thread`
- `TestAPlanChangeIsAStoryLine`: approved and declined.

**Verify.** `go test ./web/bridge/ -run 'Story|Progress'`, `flutter analyze`, the talk and factory tests, and
pictures of the thread at 390 and 1440 in both themes.

**Commit.** `Threads, changing a started plan: Task 2 — the card and the answer`

## Final verification

- `go vet ./...`, `gofmt -l .`, `scripts/test.sh`, `go test ./web/...`
- `cd app && flutter analyze`, then the app's whole suite
- `git diff --check`

**Integration note.** "Threads on the daemon: small faults" also edits `threadUpdatePrompt`, in its opening
sentence only. Keep both. Regenerate `contract.g.dart` after a merge rather than merging it by hand.
