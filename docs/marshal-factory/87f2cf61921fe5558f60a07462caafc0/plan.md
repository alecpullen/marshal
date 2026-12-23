# Factory hold H2: handing back — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md), D4, D10, D11, D13, D14, D20
**Factory key** `factory-hold-2-handback`
**Needs** `factory-hold-1-lock`.
**Authored against** `main` at `f5dd05e20`. Line numbers are from there. Re-find each anchor on your base.
**Executed as** one commit per task, `factory-hold-2: task N — <title>`.
**Skill:** `marshal-writing-plans`

## Goal

A released item carries on safely from whatever its owner pushed, and a forgotten hold asks about itself.

## Non-goals

The Studio's screens (H3).

## Assumptions (verified at the base)

- `factoryAdoptForwardHead(i, observed FactoryPR, now)` (`web/bridge/factory_adopt_head.go:171`) records a
  head that moved forward, and `factoryPRHeadAdvanced(i, observed)` decides whether it did, with git's
  ancestry proof.
- `syncAdoptedHead` (`factory_git.go`, called at `factory_workers.go:1054`) brings a worker's checkout onto an
  adopted head before its next turn.
- After a head is adopted, its checks are read and a review of it starts from the next boundary.
- A head that is not a descendant raises the `conflict` decision, which `adopt_head` answers.
- `occurrences.go` delivers one notification per ask, and `localRead` collects this daemon's asks.
- H1 keeps a push made under a hold as `PushedAt`, without adopting it.

## Task 1: release

**Files:** `web/bridge/factory_hold.go`, `factory_controller.go`, `factory_adopt_head.go`,
`factory_hold_release_test.go` (new).

**Steps:**
1. `release_hold` needs the hold's id and a mode. The owner may release. Anyone may once `AskedAt` is more than
   24 hours old. For everyone else, H1's refusal stands.
2. In `command`, read the pull request and the remote head **before** applying, as `adopt_head` does with
   `adoptHeadEvidence`. If they cannot be read, refuse with "the branch could not be read, so the hold stays".
3. Apply, by what the branch did since `hold.Head`:
   - **no branch yet, or unchanged:** remove the hold. The item goes on from its state;
   - **forward:** call `factoryAdoptForwardHead`, append `hold_head_adopted` with the owner's name and the number
     of commits, and remove the hold. Its checks and a review follow as they do for any adopted head;
   - **rewritten, or the branch is gone:** remove the hold and raise `conflict`, with a reason that names both
     heads: "The branch was rewritten while <owner> held it: <old> is not in <new>." Write nothing to the branch.
4. Mode `finished`: the item goes to checks and a review even when the head is unchanged and work remained in the
   plan. Record the round as handed in by the owner, with the cause `held_work`. An implementer runs again only to
   answer a blocking or should-fix finding, a failed check or a conflict with the target.
5. Mode `continue`: the next implement prompt gets one paragraph: who held the item, their reason, and the commits
   they added (subject lines, at most 20), as data in a fence.
6. An effect left uncertain by `StopStep` (H1) is settled first: once the worker is proved idle it completes as not
   finished, and its work is judged from the branch.

**Tests** (temp git repositories): `TestReleaseUnchangedContinues`, `TestReleaseForwardAdoptsAndReviews`,
`TestReleaseFinishedReviewsWithoutImplementing`, `TestReleaseRewrittenAsksAndKeepsBranch`,
`TestReleaseUnreadableBranchKeepsHold`, `TestWorkerBuildsOnHeldCommits`,
`TestReleaseContinuePromptNamesCommits`.

## Task 2: what the owner is given

**Files:** `factory_hold.go`, `mcp_factory_tools.go`, `contract/factory_hold.go`, tests.

**Steps:** add this type to `contract/factory_hold.go`, and answer it from `hold` and `take_over`, and in the status to the owner:

```go
// FactoryHoldHandover is what a hold's owner needs to work on the branch.
type FactoryHoldHandover struct {
	// Ready is false while a step still runs: the owner must not push yet.
	Ready    bool   `json:"ready"`
	Wait     string `json:"wait,omitempty"` // why it is not ready, in words
	Branch   string `json:"branch,omitempty"`
	Head     string `json:"head,omitempty"`
	Base     string `json:"base,omitempty"`
	PRNumber int    `json:"prNumber,omitempty"`
	PRURL    string `json:"prUrl,omitempty"`
	Checkout string `json:"checkout,omitempty"`
}
```

`Checkout` is one line:
`git fetch origin <branch> && git checkout -B <branch> origin/<branch>`. While the hold is `taking`, `Ready` is
false and `Wait` says "Wait for the running step to end before you push".

**Tests:** `TestHoldAnswersHandover`, `TestHandoverNotReadyWhileTaking`.

## Task 3: end times and reminders

**Files:** `factory_hold.go`, `factory_controller.go`, `occurrences.go`, tests.

**Steps:**
1. In the pass, when `Until` has passed and `AskedAt` is empty, set `AskedAt` and append `hold_overdue`. The hold stays
   in force. Nothing else changes.
2. A person's hold with no `Until` gets the same question 3 days after the later of `Since` and `PushedAt`.
3. Add asks to `localRead`, each keyed by the hold's id: *overdue*, addressed to its owner (for an agent's hold, to the
   person it names in `For`, or else to everyone); *taken over*, addressed to the previous owner, for 24 hours; and
   *released by someone else*, the same way. The words name the item, the people and the reason.
4. `extend_hold` clears the question.

**Tests** (injected clock): `TestHoldOverdueAsksOnceAndStays`, `TestQuietHoldAsksAfterThreeDays`,
`TestPushResetsQuietClock`, `TestForgottenHoldReleasableByAnyone`, `TestTakeOverNotifiesPreviousOwner`,
`TestExtendClearsQuestion`.

## Task 4: agents, names and docs

**Files:** `mcp_factory_tools.go`, `client.go` and its contract type, `docs/DEPLOYMENT.md`, the factory docs, tests.

**Steps:**
1. Describe the four commands in `factory_act`'s schema: hold before changing an item's branch outside the factory,
   extend while working, and release when done. Say that a hold must never be left behind.
2. Add an optional `person` to the MCP client record: whose client it is. Show it as the hold's `For` when the call names
   none. An existing client has none and works as before.
3. Marshal's own session may `hold` and `release_hold` its own holds. It may not `take_over`
   (`marshal_limits.go`, when that file is on your base).
4. In `docs/DEPLOYMENT.md`, add "Sharing a factory with a team": turning names on (link the Tailscale section), one token
   per person, and what a hold does and does not prevent.

**Tests:** `TestClientPersonBecomesHoldFor`, `TestMarshalCannotTakeOver`.

## Final verification

```bash
gofmt -l web | (! grep .)
go vet ./web/...
go test ./web/bridge/... -count=1
go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent
```
