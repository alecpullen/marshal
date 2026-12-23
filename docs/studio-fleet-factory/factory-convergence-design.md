# Factory convergence: review rounds that end

Status: design, 2026-12-10. Plans:
[1 severity gate](plans/2026-12-10-factory-convergence-1-severity-gate-plan.md) ·
[2 repair reviews](plans/2026-12-10-factory-convergence-2-repair-reviews-plan.md) ·
[3 stop and accept](plans/2026-12-10-factory-convergence-3-stop-and-accept-plan.md) ·
[4 Studio](plans/2026-12-10-factory-convergence-4-studio-plan.md).

Authored against `main` at `296fb68c`.

## Why

On the night of 2026-12-09, neither factory item on strix reached ready. Both
ran until they had used every implementation round they were allowed.

**Plan 22** (working drafts, PR #227) ran 13 rounds. Blocking plus should-fix
findings per review:

| Round | 4 | 5 | 6 | 7 | 8 | 9 | 10 | 11 | 12 | 13 |
|---|---|---|---|---|---|---|---|---|---|---|
| Blocking and should-fix | 3 | 4 | 2 | 1 | 1 | 1 | 2 | 1 | 1 | 1 |
| Nits | 3 | 4 | 6 | 2 | 3 | 2 | 2 | 3 | 3 | 3 |

- From round 7 on, every review found one or two new should-fixes. Each was a
  different edge case in the same drafts and conversion code.
- Some came from the repair itself. Round 9 flagged a blank repository
  inheriting the project's intake. Round 12 flagged the repair of that as a
  behaviour change the plan did not authorise.
- The person merged #227 by hand in the end, with one should-fix open.

**Legibility 1** (item status projection, PR #252) ran 6 rounds.

| Round | 2 | 3 | 4 | 5 |
|---|---|---|---|---|
| Blocking and should-fix | 1 | 0 | 0 | 0 |
| Nits | 2 | 2 | 3 | 5 |

- From round 3 on, every review found only nits, and each repair round
  produced new ones.
- The reviewer contradicted itself. Round 4 asked for the controller's clock
  instead of `time.Now()`. Round 5, after the fix, asked for `time.Now()`
  instead of the controller's clock.

There are three causes, all in the bridge:

1. **Any finding blocks readiness.** An item is ready only when its latest
   review has no findings at all, nits included:
   - `web/bridge/factory_controller.go:690`, after the reviewer parks;
   - `:766`, when the next implement step is derived;
   - `factoryRoundReviewed`, `:892`.

   A reviewer can always find a nit, so a nit-only review starts another
   repair round.
2. **Every review starts from scratch.**
   - The review prompt (`web/bridge/factory_prompts.go:320`) gives the
     reviewer the whole pull request, `ExpectedBase..ExpectedHead`, every
     round.
   - It never says what earlier rounds found or settled.
   - So round n reviews the whole change with fresh eyes, finds something new,
     and can reverse an earlier round's ruling.
   - The severity words are named once, with no meaning
     (`factory_prompts.go:378`).
3. **Nothing notices that the rounds are not converging.** The only stops
   are:
   - `no_progress`: the repair did not change the tree (`:770`);
   - `exhausted`: the round allowance ran out (`:776`).

   The person's only answers to either are more rounds (`retry`) or `stop`. No
   answer says "this is good enough, mark it ready with these findings known",
   so the person merges by hand outside the factory.

A fourth cause has already been fixed: both items' reviewers ran on the host's
default model, not the approved one (PR #257).

## Principles

- **A review blocks on defects, not on taste.** Nits are worth recording, but
  never worth another round on their own.
- **A repair is reviewed as a repair.** Once a round has been reviewed, later
  rounds ask two questions: did the repair fix what was found, and did it
  break anything? They do not review the whole change again.
- **The factory notices when it is going in circles, and asks.** It stops
  early with the evidence, rather than spending every round first.
- **The person can accept known findings.** Marking an item ready with open
  findings is the person's decision. It is recorded, named in the pull
  request, and never made by the factory.

## Decisions

### C1. Only blocking and should-fix findings block readiness

- **One rule:** a review blocks readiness when it has a blocking or should-fix
  finding. It is one function, used at all three places above, and by the
  `no_progress` check, which today counts any finding.
- **Nits don't start a repair round.** When a review has only nits and CI
  passed, the item goes to ready.
- **Nits a repair round sees:** when a round is repaired for a should-fix,
  its prompt still lists that review's nits, marked optional. It asks the
  implementer to fix a nit only if it is in code the repair touches anyway,
  and never to widen the change for one.
- **Nits are not lost.** The pull request description gains a
  `## Review notes` section listing the latest review's nits. That review's
  head is the one marked ready.
- **The reviewer is told what the words mean.** The review prompt defines the
  severities:
  - **blocking:** the change breaks something, loses data, or cannot ship;
  - **should-fix:** a defect in behaviour the approved plan requires, a
    regression, or a plan task left undone;
  - **nit:** everything else, including style, naming, comments, duplication,
    efficiency without a measured cost, and test shape.

  It also says that nits do not block, so that a reviewer does not raise a
  should-fix just to get a nit fixed.

### C2. A repair round's review checks the repair

From the second reviewed round under an approval on, the review prompt adds a
repair section.

- **The previous findings,** with the round that raised them. These are all
  the findings of every earlier reviewed round under this approval, not only
  the last, so that the reviewer can see what was already settled.
- **The repair's range:** the head the previous review saw, and the candidate
  head. The full range is still given too, because the reviewer must be able
  to read the context.
- **The rules:**
  - Re-report any earlier blocking or should-fix that is still unresolved,
    with its original title.
  - New findings in the repair's own changes take their real severity.
  - A new finding outside the repair's changes is at most a nit, unless it is
    blocking. Earlier rounds already reviewed that code. A defect the item's
    own change introduced is not outside the repair, whichever round finds it
    (`docs/factory-own-defects/feature-spec.md`).
  - Do not raise a finding that undoes an earlier finding's fix unless the
    fix is itself a blocking defect. Say so in the finding's body when you do.
- **The bridge enforces the cap.** A should-fix whose path the repair did not
  touch, and whose title does not match an earlier finding, is recorded as a
  nit, and its original severity is kept on the finding (`reportedSeverity`).
  The path is checked, not the line. This is coarse on purpose: line numbers
  move between rounds, and a model's line numbers are unreliable. Blocking
  findings are never capped.
- **The first review of an approval is unchanged.** It is a full review, as
  today.

### C3. The factory stops when the rounds are not converging

- **The rule:** after a complete review under the current approval, count its
  blocking and should-fix findings. If this is at least the third reviewed
  round of the approval, and that count has not fallen across the last three
  reviews, the item stops with a new decision, `not_converging`. Not falling
  means: this review's count is at least the previous one, and the previous
  one is at least the one before. Counts alone are not enough: the newest
  review's sending-back findings must also substantially repeat the earlier
  findings in the window (the same path and an overlapping title or body), so
  a repair that keeps finding different defects keeps running.
- **The reason** lists the counts and the open findings' titles.
- **Against the evidence:**
  - Plan 22 would have stopped at round 9, with counts 1, 1, 1, instead of
    round 13.
  - Legibility 1 would have reached ready at round 3 under C1 alone.
- **Exempt rounds:** CI failures and conflict repairs are not reviews, so
  they neither feed nor trip the rule. Rounds from an earlier approval do not
  count. A review that follows a conflict-merge round (a target merge or a
  restack repair) does not count either when its findings concern only the
  pull request description.
- **The window is a constant, not a setting.** Revisit it with real runs.

### C4. The person can accept an item with known findings

- **A new command, `accept`.** It answers an `exhausted` or `not_converging`
  decision, and it requires:
  - a reason;
  - the latest round's review complete, with its inputs accessible;
  - CI passed on that head;
  - everything else set_ready already requires: needs met, and ready
    evidence.

  It never bypasses CI, a blocking finding, or a need.
- **A blocking finding cannot be accepted.** If the latest review has one, the
  command is refused, and the person retries or stops.
- **What it records:** an acceptance on the round: the decision, the head,
  the reason, the findings accepted, the time and its provenance. The round
  then counts as reviewed for that head only. A restack that carries the
  review onto a rebased head carries the acceptance with it, because they are
  the same patches. Any other new head drops it.
- **What happens next:** the item derives set_ready. The pull request
  description gains `## Known findings`, which lists the accepted findings
  and the person's reason.
- **Who may accept:** the Studio; or an MCP client whose grant may approve,
  under the same authority. The current Claude Code grant (read, createDraft,
  editDraft) cannot accept.
- **Answering `no_progress`:** accept also answers it, under the same
  conditions.

### C5. The Studio offers the three answers

- **The card:** the decision card for `exhausted`, `not_converging` and
  `no_progress` lists the open findings of the latest review: blocking,
  should-fix, then nits, each with its path. It also shows the counts per
  round as a short trend, for example "4 → 2 → 1 → 1 → 1".
- **The actions:**
  - **Accept and mark ready:** asks for a reason, and is disabled with a
    tooltip that says why when a finding is blocking or CI has not passed;
  - **More rounds:** the existing retry;
  - **Stop.**
- **Kit only:** it is built from `AskCard` and the kit, per the design
  system.

## Not in this design

- **Turning accepted findings into a backlog entry automatically.** The
  backlog exists; a person can add one. Revisit once acceptances are common.
- **A second reviewer, or a different reviewer model per round.**
- **Changing the default round allowance.** C3 makes it a backstop rather
  than the usual stop.
- **Plan size guidance.** Plan 22 was large, and smaller plans would converge
  sooner, but that is advice for plan authors, not a factory rule.

## Existing items

- **Existing items replay unchanged.** The journal stores decisions and
  rounds; it does not re-derive them. The rules apply from the next step each
  item takes after deploy.
- **An item already stopped** on `exhausted`, such as legibility 1 today, can
  be answered with `accept` once plan 3 is deployed.

## Order

| Plan | What | Runs after |
|---|---|---|
| 1. Severity gate (Go) | C1 | `main` |
| 2. Repair reviews (Go, contract) | C2 | 1 |
| 3. Stop and accept (Go, contract, MCP) | C3, C4 | 1; not at the same time as 2, since both change the controller and the contract |
| 4. Studio (app) | C5 | 3 |

Plan 1 alone fixes the legibility-shaped failure, and should go first and
alone. The subagent and legibility drafts waiting for approval should wait for
at least plan 1.

## Open questions

1. **Is three reviews the right window for C3?** Two stops sooner but is more
   likely to stop an item that would have converged. Three is the choice
   here.
2. **Should accept also be offered on an ordinary review with should-fixes,**
   before any stop? This design says no: the factory repairs first, and
   accept is the answer to a stop.
3. **Should C2's cap use lines** (the repair's hunks) instead of paths? Paths
   are coarse but robust. Lines would stop more fresh-eyes findings, but
   misfire when line numbers drift.
