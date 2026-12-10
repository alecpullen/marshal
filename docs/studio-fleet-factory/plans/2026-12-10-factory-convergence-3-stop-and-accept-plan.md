# Factory convergence 3: stop when not converging, and accept known findings

The factory stops and asks when review rounds stop improving, and the person
can accept an item with its known findings, recorded on the pull request. The
[design](../factory-convergence-design.md), C3 and C4, is the contract.

- **Authored against**: `main` at `296fb68c`.
- **Executed as**: one commit per task, `factory-convergence-3: task N — <title>`.
- **Depends on**: plan 1, which adds the "this review blocks" rule. Do not
  run this alongside plan 2: both change the controller and the factory
  contract. If plan 2 is on `main`, count a review's findings after its cap.

## Findings

All anchors are on `main` at `296fb68c`.

1. **Decisions are raised by `factoryDecision`**
   (`web/bridge/factory_controller.go:96`). It sets `needs_input` and records
   a `FactoryDecision` (`contract/factory.go:414`: id, kind, question,
   reason, effect, need, time).
2. **The `exhausted` decision** is raised when an implement round would
   exceed `factoryAllowance` (`:776`). `no_progress` is raised at `:771`.
3. **Commands live in one switch** in `factory_controller.go`:
   - `approve` is at `:3036`, `answer` beside it, then `stop`, `rank`,
     `set_edges` and `drop_need`;
   - `retry` is at `:3099`: it needs the decision id, rounds greater than
     zero and a reason, and it appends a `FactoryGrant`.
   - The command's preconditions are also checked before the switch
     (`:2901` for retry).
   - HTTP admits the commands in `web/bridge/factory_http.go` (`:466`, `:503`
     for retry).
4. **MCP capabilities** are in `web/bridge/mcp_factory_auth.go:20–31`:
   - `read`, `createDraft`, `editDraft`;
   - `answerQuestion` and `answerQuestion:delegated`;
   - `approveAndQueue`;
   - `approveRoutineRevision`.
5. **Readiness reads `factoryRoundReviewed`** (`:892`), and the ready
   evidence (`factoryReadyEvidence`, `:948`) depends on it.
6. **A restack carries a review** onto the rebased head through
   `CarriedReviewFrom` (`:1078–1083`, `:906`).
7. **The pull request description is rewritten at set_ready** by
   `composeFactoryPRBody` (`factory_prbody.go:15`). Plan 1 adds
   `## Review notes` there.

## Task 1: The not-converging stop

**Goal:** an item whose blocking and should-fix count has not fallen across
its last three reviews stops with a `not_converging` decision, instead of
running on to `exhausted`.

**Steps:**
1. **Count.** Write a function that takes the item. It collects the complete
   reviews of rounds under the current approval revision, oldest first. For
   each, it counts the blocking and should-fix findings, using plan 1's
   rule's severities.
   - Carried reviews count once, for the round they were made in.
   - Rounds with no review do not count: CI-only rounds, conflict repairs and
     restacks.
2. **Decide.** It reports "not converging" when there are at least three
   counts, and the last three are non-increasing and greater than zero.
   - The latest is at least the one before it.
   - That one is at least the one before it.
3. **Raise it.** Where the implement step is derived (before the `exhausted`
   check, after the set_ready check), raise `not_converging` when the
   function says so. Its reason names:
   - the counts, for example "should-fix and blocking per review: 2, 1, 1, 1";
   - the open findings' titles, the latest review's blocking and should-fix,
     shortened to fit.
4. **After a grant.** A retry that grants more rounds after `not_converging`
   must not trip it again at once. The rule only fires on a review completed
   after the newest grant. Use the grant's time, the same way the
   `no_progress` check does.

**Tests** (`web/bridge/factory_controller_test.go`):
- the counts 1, 1, 1 stop with `not_converging`;
- 3, 4, 2 do not stop, and neither do 2, 1, 1;
- 2, 1, 1, 1 stops at the fourth review;
- reviews under an earlier approval are ignored;
- a CI-only round between reviews does not break the window;
- after a retry grant, the same three reviews do not stop it again;
- with no reviews of a should-fix, the item goes to ready as plan 1 says.

**Verify:** `go test ./web/bridge -run 'FactoryLoop|Converg' -count=1`.

## Task 2: The acceptance in the contract

**Goal:** a round can carry a person's acceptance of its known findings.

**Steps:**
1. **Add the type.** In `web/bridge/contract/factory.go`, add a
   `FactoryAcceptance`. It holds:
   - the decision id it answered;
   - the head SHA it accepted;
   - the reason;
   - the findings it accepted, as a copy of the review's findings at the
     time;
   - the time;
   - optional provenance, as approvals carry it.
2. **On the round.** Add `acceptance` to `FactoryRound`, `omitempty`.
3. **The decision kind.** Add `not_converging` wherever decision kinds are
   enumerated, both in the contract's documentation and in any Go switch
   over kinds. Find them with
   `rg -n '"no_progress"' web/bridge app/lib`.
4. **Pins, fixtures, Dart.**
   - Update the tag pins and the shared factory fixture: one round with an
     acceptance.
   - Regenerate the Dart module:
     `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
   - Check that the journal replay tests still pass with old records.

**Verify:**
- `go test ./web/bridge/contract/... -count=1`;
- `go test ./web/bridge -run 'Journal|Replay' -count=1`.

## Task 3: The `accept` command

**Goal:** the person answers `exhausted`, `not_converging` or `no_progress`
with an acceptance, and the item goes to ready under the usual evidence.

**Steps:**
1. **Admit it.** Add `accept` to the command switch, and to the checks before
   it, beside `retry`. It is admitted only when all of these hold:
   - **The decision:** the item's decision is the one named, and its kind is
     `exhausted`, `not_converging` or `no_progress`.
   - **A reason:** the reason is not blank.
   - **The latest round's review:** it is complete, with its inputs
     accessible, under the current approval, and it reviewed that round's
     head. A carried review counts.
   - **No blocking finding** in that review.
   - **CI passed** on that round (`factoryRoundCIState`).
   - **Nothing is in flight:** no effect dispatched or uncertain, and the
     item is not recovering. These are the same guards as retry.
   - **Not waiting on an amendment:** no authorized amendment waiting for
     activation (`factoryRevisionActivationPending`). Accepting would mark a
     head ready that the amendment is about to replace.

   Anything else returns `ErrFactoryConflict`, with a reason the Studio can
   show.
2. **Apply it.**
   - Record the acceptance on the latest round, with the review's findings
     copied in.
   - Clear the decision.
   - Append a history event "accepted with known findings", with the reason.
   - Leave the state for the controller to derive.
3. **Count the round as reviewed.** `factoryRoundReviewed` returns true when
   the round has an acceptance whose head is the round's head, under the
   current approval. A restack carries the acceptance too: where
   `CarriedReviewFrom` is set, the acceptance's head may equal it, by the
   same patch-id reasoning.
4. **Derive.** With the decision cleared, the next advance derives set_ready
   from the reviewed round. Readiness still requires the needs and the ready
   evidence. Check that the reviewer-park path and the implement path both
   reach set_ready for an accepted round, and that neither starts another
   implement round.
5. **A head that moves.** If the head later changes for any reason other
   than a carried restack, the acceptance no longer applies. The item
   behaves as today for an unreviewed head.

**Tests:**
- accept after `exhausted` with a should-fix and passed CI goes to set_ready
  and records the acceptance;
- accept after `not_converging` does the same;
- accept with a blocking finding is refused;
- accept with CI not passed is refused;
- accept without a reason is refused;
- accept on a `question` decision is refused;
- accept with an effect in flight is refused;
- an accepted round carried through a restack stays reviewed;
- a new head made by an implement round drops it.

**Mutation check:** remove the blocking-finding guard, and watch its test
fail. Restore it.

**Verify:** `go test ./web/bridge -run 'FactoryLoop|Accept' -count=1`.

## Task 4: HTTP and MCP

**Goal:** the Studio can accept, and an MCP client can accept only under the
approval authority.

**Steps:**
1. **HTTP.** Admit `accept` in `factory_http.go` beside `retry`, with the
   same body checks: the decision id and a reason.
2. **MCP.**
   - Accepting is a person's readiness decision, so it needs
     `approveAndQueue`. Accept it through the tool that answers decisions,
     or add `factory_accept` if that is the existing pattern for one command
     per tool. Follow `factory_answer_question`'s shape.
   - Record provenance as the approve command does.
   - A client holding only `read`, `createDraft`, `editDraft` or
     `answerQuestion` is refused.
3. **Docs.** Update the MCP tool list in
   `docs/studio-fleet-factory/mcp-factory-handoff-spec.md` (or the current
   tool reference), and note the authority.

**Tests:**
- an HTTP accept with a valid body succeeds;
- an HTTP accept with no reason is a 4xx;
- an MCP accept under `approveAndQueue` succeeds and records provenance;
- an MCP accept under `answerQuestion` alone is refused.

**Verify:** `go test ./web/bridge -run 'FactoryHTTP|MCP.*Factory' -count=1`.

## Task 5: Known findings on the pull request

**Goal:** an accepted item's pull request says what was accepted, and why.

**Steps:**
1. **Add the section.** In `composeFactoryPRBody`, when the round has an
   acceptance, add `## Known findings` after `## Limitations`. It holds the
   person's reason, then one line per accepted blocking and should-fix
   finding: severity, title, path. Nits stay in plan 1's `## Review notes`.
2. **Neutralise the text,** as plan 1 does for review notes.

**Tests:** an accepted round renders the section with its reason and
findings, and an unaccepted round has none.

**Verify:** `go test ./web/bridge -run 'PRBody' -count=1`.

## Final verification

- `gofmt -l web/bridge` prints nothing.
- `go vet ./web/bridge` is clean.
- `go test ./web/bridge/... -count=1` passes in full. The known
  `Registry.Pending` flake may be rerun once; report it.
- `go test ./web/bridge -run TestWebIsStdlibOnly -count=1` passes.
- `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -count=1`
  passes.
- `cd app && flutter analyze` is clean.

**Live check on a factory host.** An item stopped on `exhausted` with only
should-fix or nit findings and passed CI, such as legibility 1 today, is
accepted through the HTTP route. It goes to ready, and its pull request shows
`## Known findings` with the reason.
