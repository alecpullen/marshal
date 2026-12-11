# Factory convergence 1: only defects block readiness

A review with only nits no longer starts a repair round. The pull request
records the nits instead, and the reviewer is told what each severity means.
The [design](../factory-convergence-design.md), C1, is the contract.

- **Authored against**: `main` at `296fb68c`.
- **Executed as**: one commit per task, `factory-convergence-1: task N — <title>`.
- **Depends on**: nothing.

## Findings

All anchors are on `main`.

1. **Readiness needs a review with no findings at all**, in three places:
   - `web/bridge/factory_controller.go:690`: after the reviewer parks, the
     item goes to set_ready only when the latest round's review is complete,
     has zero findings, and CI passed. Otherwise the implementer resumes.
   - `:766`: the same test when an implement step is derived.
   - `factoryRoundReviewed` (`:892`): `len(r.Review.Findings) != 0` makes a
     round unreviewed, which the ready evidence then refuses.
2. **The `no_progress` check** (`:770`) fires when a repair left the tree
   unchanged and the previous review had any finding.
3. **The severities are validated but never defined.**
   - `ParseFactoryReport` accepts `blocking`, `should-fix` and `nit`
     (`web/bridge/factory_prompts.go:95`).
   - The reviewer is told only the three words (`factoryReportFieldsPrompt`,
     `:378`).
   - The review instruction (`:320`) says nothing about what blocks.
4. **The repair prompt lists every finding of the previous review** with its
   severity (`:349–356`), with no hint that a nit is optional.
5. **The pull request description is rewritten at set_ready** from the round
   (`composeFactoryPRBody`, `web/bridge/factory_prbody.go:15`, called from
   `factory_effects.go:507`). It has a `## Limitations` section from the
   narration, and nothing from the review.

## Task 1: One rule for "this review blocks"

**Goal:** a single function decides whether a review blocks readiness, and
every place that decides readiness or no-progress uses it.

**Steps:**
1. **Add the function** beside `factoryRoundReviewed`. Given a review, it
   reports whether the review blocks: it has at least one finding whose
   severity is `blocking` or `should-fix`.
   - Any severity other than `nit` counts as blocking. `ParseFactoryReport`
     already rejects unknown severities, but a journalled record is not
     re-parsed, so fail safe.
   - A nil findings list stays "not a complete review", exactly as today. The
     outcome, inputs-accessible and nil checks stay where they are.
2. **Use it** at the three readiness sites, replacing the zero-findings test.
   Keep every other condition exactly as it is: the outcome, the approval
   revision, inputs accessible, and CI passed.
3. **The no-progress check.** In the `no_progress` condition, replace "any
   finding" with "a blocking review". A repair round can now follow only a
   blocking review or a CI failure.
4. **Comment** the function with the rule and a pointer to the design's C1.

**Tests** (`web/bridge/factory_controller_test.go`, beside
`TestFactoryLoopFreshEvidenceMarksReady`):
- a review with only nits and passed CI goes to set_ready, through both the
  reviewer-park path and the implement-derivation path;
- a review with one should-fix resumes the implementer, as today;
- a review with one blocking finding resumes the implementer;
- `factoryRoundReviewed` is true for a nit-only review of the round's head,
  and false with a should-fix;
- the no-progress decision is not raised when the previous review had only
  nits, and is raised as today with a should-fix;
- an unknown severity in a journalled review blocks.

**Mutation check:** make the function return false for `should-fix`, and
watch the should-fix test fail. Restore it.

**Verify:** `go test ./web/bridge -run 'FactoryLoop|FactoryReady|RoundReviewed' -count=1`.

## Task 2: The reviewer is told what the severities mean

**Goal:** the reviewer can grade findings consistently, and knows that nits
do not block.

**Steps:**
1. **Define the severities.** In the review instruction
   (`BuildFactoryPrompt`, the review branch), add a short paragraph:
   - **blocking:** the change breaks something, loses data, or cannot ship;
   - **should-fix:** a defect in behaviour the approved plan or spec
     requires, a regression, or a plan task left undone;
   - **nit:** everything else, including style, naming, comments,
     duplication, efficiency without a measured cost, and test shape.
2. **Say what they do.** The same paragraph states that only blocking and
   should-fix findings send the change back for repair, that nits are
   recorded in the pull request, and that a finding must not be graded
   higher in order to get it fixed.
3. **Keep the schema sentence.** Leave the sentence in
   `factoryReportFieldsPrompt` that names the three words. Do not repeat the
   definitions there.

**Tests** (`web/bridge/factory_prompts_test.go`):
- a review prompt contains the three definitions and the "only blocking and
  should-fix" sentence;
- an implement prompt contains neither.

**Verify:** `go test ./web/bridge -run 'FactoryPrompt' -count=1`.

## Task 3: Nits in a repair round are optional

**Goal:** a round repaired for a should-fix does not grow to chase nits.

**Steps:**
1. **Split the findings.** In the repair evidence, list the previous review's
   blocking and should-fix findings first, as today.
2. **List the nits separately,** under one sentence: these are optional; fix
   one only if it lies in code this repair changes anyway; never widen the
   change for a nit, and never undo an earlier round's fix for one.

**Tests:** a repair prompt after a review with a should-fix and two nits
lists the should-fix as a finding, and the nits under the optional sentence.

**Verify:** `go test ./web/bridge -run 'FactoryPrompt' -count=1`.

## Task 4: The pull request records the review's nits

**Goal:** the nits of the review that let the item become ready are visible on
the pull request.

**Steps:**
1. **Add the section.** In `composeFactoryPRBody`, after `## Limitations`,
   add a `## Review notes` section when the round's review is complete and
   has findings. Each nit is one line, with its title, then its path and line
   when it has them, then its body, shortened to one paragraph.
2. **Leave it out** when the review has none.
3. **Neutralise the text.** Review text is model output. Escape it the way
   the body already escapes narration text, so that a finding cannot inject
   markup that breaks the description or pings a person with an `@`.

**Tests** (`web/bridge/factory_prbody_test.go`):
- a round with two nits renders the section with both;
- a round with none has no section;
- an `@name` and a heading inside a finding's body are neutralised.

**Verify:** `go test ./web/bridge -run 'PRBody' -count=1`.

## Final verification

- `gofmt -l web/bridge` prints nothing.
- `go vet ./web/bridge` is clean.
- `go test ./web/bridge/... -count=1` passes in full. The known
  `Registry.Pending` flake may be rerun once; report it.
- `go test ./web/bridge -run TestWebIsStdlibOnly -count=1` passes.

**Live check on a factory host** after deploy. The next item whose review
reports only nits goes to ready without a repair round, and its pull request
shows `## Review notes`.
