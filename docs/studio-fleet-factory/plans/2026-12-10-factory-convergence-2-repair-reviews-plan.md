# Factory convergence 2: a repair round's review checks the repair

From the second reviewed round of an approval on, the reviewer is shown what
earlier rounds found and which commits the repair added. It is asked about
the repair, and a should-fix outside the repair is recorded as a nit. The
[design](../factory-convergence-design.md), C2, is the contract.

- **Authored against**: `main` at `296fb68c`.
- **Executed as**: one commit per task, `factory-convergence-2: task N — <title>`.
- **Depends on**: plan 1, which adds the "this review blocks" rule and the
  severity definitions. Re-read both on `main` before starting. Do not run
  this alongside plan 3: both change the controller and the factory
  contract.

## Findings

All anchors are on `main` at `296fb68c`. Plan 1 moves the lines around them.

1. **The review prompt** (`web/bridge/factory_prompts.go:320`, the review
   branch of `BuildFactoryPrompt`) gives:
   - the plan and spec;
   - `effect.ExpectedBase` and `effect.ExpectedHead`;
   - the reviewer instructions;
   - the built-on section.

   It does not give earlier rounds' findings.
2. **Earlier rounds are on the item.** Each `FactoryRound` keeps its `Review`
   (`contract/factory.go:330`), whose `HeadSHA` is the head that review saw,
   and its `ApprovalRevision`.
3. **A review's findings are `ReviewFinding`** (`contract/factory.go:84`):
   severity, path, line, title, body, step node.
4. **The review's report is recorded onto its round** where the controller
   applies a completed review outcome (around `factory_controller.go:1078`,
   which also sets `CarriedReviewFrom` for a restack).
5. **The worker layer runs git through the fleet's git runner** when it
   observes a head (`web/bridge/factory_workers.go`). The controller itself
   runs no git: it is a pure function of the item and its observations.

## Task 1: Previous findings and the repair's range in the review prompt

**Goal:** a repair round's reviewer knows what was found before, and which
commits are the repair.

**Steps:**
1. **Find the previous review.** In the review branch of
   `BuildFactoryPrompt`, look for an earlier round with a complete review
   under the same approval revision as the effect. If there is none, the
   prompt is exactly today's, so that a first review is unchanged.
2. **When there is one, add a repair section** after the reviewer
   instructions. It holds:
   - **The repair's range:** the previous review's head, then the candidate
     head. Name both as SHAs, and say that the full range remains available
     for context.
   - **The earlier findings:** every finding of every earlier complete
     review under this approval, oldest round first. Each line has its round
     number, severity, title and path.
   - **The rules,** from the design's C2:
     - re-report an earlier blocking or should-fix that is still unresolved,
       using its original title;
     - new findings in the repair's own changes take their real severity;
     - a new finding outside the repair's changes is at most a nit, unless
       it is blocking;
     - do not raise a finding that undoes an earlier finding's fix, unless
       the fix is itself a blocking defect, and say so in the body when you
       do.
3. **Size limit.** Cap the earlier findings at the newest 40, saying how
   many were left out, so that a long item cannot crowd out the plan.

**Tests** (`web/bridge/factory_prompts_test.go`):
- a first review has no repair section, byte for byte as before. Compare
  with a golden string built before the change;
- a second review names the previous head and the candidate head, and lists
  both rounds' findings with their round numbers;
- a review after a new approval revision is a first review again;
- the cap at 40 is stated.

**Verify:** `go test ./web/bridge -run 'FactoryPrompt' -count=1`.

## Task 2: The finding keeps the severity the reviewer gave

**Goal:** the contract can record that the bridge capped a finding.

**Steps:**
1. **Add the field.** Add `reportedSeverity` to `ReviewFinding`, with
   `omitempty`. It is set only when the bridge recorded a different severity
   than the reviewer reported.
2. **Pins and fixtures.**
   - Update the contract's tag pins (`contract/factory_tags_test.go`).
   - Update the shared fixture that carries a finding, so that one finding
     shows the field.
   - Regenerate the Dart module:
     `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
3. **Replay.** A journalled finding without the field replays unchanged.
   Check it with the journal replay tests.

**Verify:**
- `go test ./web/bridge/contract/... -count=1`;
- `go test ./web/bridge -run 'Journal|Replay' -count=1`;
- `cd app && flutter test test/client/contract_fixture_test.dart`.

## Task 3: The worker layer reports the paths a repair changed

**Goal:** a completed review's outcome carries the list of paths changed
between the previous review's head and the reviewed head.

**Steps:**
1. **Compute the paths.** When a review effect completes in the worker layer,
   and the item has a previous complete review under the same approval, list
   the paths changed between that review's head and the reviewed head:
   `git diff --name-only <prev>..<head>`, in the reviewer's checkout, through
   the fleet's git runner. It is read-only and makes no fetch.
2. **Attach them to the outcome** as a list of repository-relative paths, on
   the outcome type the controller already receives. This is a field of the
   bridge's internal outcome. If the outcome is journalled, make the field
   `omitempty`, and check that replay stays byte-stable.
3. **Fail open.** If the diff cannot be computed, attach nothing and log
   once. A missing list means "no cap": the controller records the
   reviewer's severities as given. Cases include the previous head no longer
   being present after a restack, or a git error. Say so in a comment.

**Tests:**
- a review after a repair that touched two files carries exactly those
  paths. Use a real temporary repository with three commits;
- a first review carries no list;
- a missing previous head carries no list, and logs.

**Verify:** `go test ./web/bridge -run 'FactoryWorker|Review' -count=1`.

## Task 4: The controller caps a should-fix outside the repair

**Goal:** a should-fix in code the repair did not touch is recorded as a nit,
and its original severity is kept.

**Steps:**
1. **Where.** When the controller records a completed review onto its round,
   and the outcome carries the changed paths, check each finding.
2. **Cap it** when all of these hold:
   - its severity is `should-fix`;
   - its path is set and is not in the list;
   - its title does not match the title of any earlier finding under this
     approval. Compare trimmed and case-folded.

   Record it with severity `nit` and `reportedSeverity` set to `should-fix`.
3. **Never cap these:**
   - a `blocking` finding;
   - a finding with no path;
   - a finding whose title matches an earlier one, because a re-reported
     unresolved finding keeps its severity.
4. **Before readiness.** The cap is applied before plan 1's "this review
   blocks" rule reads the review, so that a capped review can go to ready.

**Tests** (`web/bridge/factory_controller_test.go`):
- a should-fix on an untouched path is recorded as a nit with
  `reportedSeverity`, and the item goes to ready when nothing else blocks;
- a should-fix on a touched path stays a should-fix;
- a blocking finding on an untouched path stays blocking;
- a re-reported finding, same title on an untouched path, stays a
  should-fix;
- with no changed-paths list, nothing is capped;
- a first review is never capped.

**Mutation check:** drop the title-match exemption, and watch the
re-reported test fail. Restore it.

**Verify:** `go test ./web/bridge -run 'FactoryLoop|Review' -count=1`.

## Final verification

- `gofmt -l web/bridge` prints nothing.
- `go vet ./web/bridge` is clean.
- `go test ./web/bridge/... -count=1` passes in full. The known
  `Registry.Pending` flake may be rerun once; report it.
- `go test ./web/bridge -run TestWebIsStdlibOnly -count=1` passes.
- `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -count=1`
  passes.
- `cd app && flutter analyze` is clean.

**Live check on a factory host.** On the next item that needs a repair round,
the second review's prompt shows the repair section, and its findings outside
the repair are recorded as nits with `reportedSeverity`.
