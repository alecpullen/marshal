# Rounds that count: the allowance pays for repairs, not for main moving

Status: draft, 2026-12-15.

## Why

An approval allows five implementation rounds. On strix the person keeps granting more, one at a time, and items still do not converge. The journal on 15 December shows where the rounds went. These figures cover the 38 items that reached five or more rounds, 281 rounds in all:

| What used the round | Rounds |
|---|---|
| Merging the target branch after a conflict | 68 (24%) |
| A CI failure, some in tests the branch does not touch | 64 |
| Blocking or should-fix review findings | 64 |
| No implementation recorded: a question and its answer (about 20), restarts, recoveries, failed workers | 42 |
| A round that changed nothing | 8 |

Five rounds is enough for the repairs themselves. The allowance runs out on everything else.

The failures behind those figures:

- **Main moving costs a round every time.** With eight lanes merging into the same busy files, a branch conflicts with main again and again. Each conflict is a full round: the implementer merges, then checks and review run again. A conflict seen while the review is still running costs a second round after the review's own repair.
- **A round granted for a conflict does nothing.** When the allowance is spent during a conflict, the person grants a round. The round's prompt names the conflict only while `factoryConflictRepairTarget` still finds it for that implement. After a grant and a resume it does not. The prompt then says "no findings, no failed check", so the implementer changes nothing, and the pull request still conflicts. *CI speed 2* (6e82b0c1) went round that loop four times on 14 and 15 December.
- **Rounds are charged for work that is not repair.** An implementer's question and the person's answer, a daemon restart, a recovery and an ownership conflict each start a new round.
- **Repeat reviews re-audit.** Across these items, 154 findings were new when raised and only 7 repeated an earlier one. In 42 reviews after the first round, the reviewer raised should-fix findings the earlier reviews had not, often in code the repair did not touch. Some items read S4 → S2 → S1 → S1 → S1 and never reach a clean review.

  The repair review prompt already narrows to the delta, but only when the previous review was clean. After a review with findings, the reviewer is told to read the repair's range "first", with the whole branch still open to it.
- **An unrelated failure costs a round.** A flaky test, or one main itself breaks, sends the item back. The implementer either chases it or asks the person what to do: *Factory reliability 6* asked about `TestWatcherCoalescesBurst`.

What already exists, and is kept:
- the `not_converging` stop (design C3: the last reviews' counts stopped falling);
- `no_progress` (a repair that left the tree unchanged);
- restack repairs, which already spend no allowance;
- *CI speed 4*'s rule: a pre-push failure resumes the implementer in the same round, spends nothing, and three in a row raise a decision.

## Decisions

**D1. A round has a cause, and only repair causes count.**
- **The causes:**
  - `first`: the first implementation;
  - `ci`: a failed check;
  - `review`: review findings;
  - `continuation`: a hand-back;
  - `conflict`: a merge of the target or its needs;
  - `question`: an answered question;
  - `resume`: a resume after a stop, a restart or a recovery.

  A round may have more than one cause.
- **The allowance** counts rounds with a `first`, `ci`, `review` or `continuation` cause. A round whose only causes are `conflict`, `question` or `resume` is free.
- **Rounds journalled before this change** have no cause, and count as they do today.
- **The allowance number stays the same.** Five rounds is now five repairs.

**D2. Work that is not a repair stays in its round.**
- **An answered question resumes the same round.** The answer is part of that round's work.
- **An interrupted implement resumes in the same round.** This covers an implement that ended with no outcome because of a restart, a recovery or a confirmed-stopped worker.
- **The bound on free work:** the free work is bounded the way *CI speed 4* bounds pre-push failures. After three free resumes in a row on one round, the factory raises the item's existing repeated-failure decision rather than resuming again.

**D3. Conflict merges are free, ride with a repair when one is coming, and have a cap of their own.**
- **No round is charged:** a conflict merge opens a `conflict` round, which spends no allowance.
- **Riding with a repair:**
  - **A conflict seen while a review is in flight waits for the review.** If the review sends the item back, the merge rides in that repair round, and the prompt carries both the findings and the merge. If the review is clean, a merge-only round runs, and its review is the delta review the prompt already gives a merge after a clean review.
  - **A conflict seen while CI is pending waits for CI the same way.**
- **The cap:** conflict merges have their own limit per approval: six by default, set per factory. Past it, the item stops with a decision that says how many merges main has cost and offers more. The person still decides when main is moving faster than the work can follow.

**D4. A round's prompt always says why it exists.** The prompt names every cause the round has:
- a pending conflict, from the journal's own record of it rather than from the implement that first saw it;
- the findings;
- the failed checks;
- the question and its answer;
- the interrupted work.

A grant does not change what the round is for. A round with no cause the prompt can state is not started: the factory raises a decision instead of sending a no-change round.

**D5. A repeat review checks the repair.**
- **What a review after the first does:**
  - reports, for each blocking or should-fix finding of the review before, whether the repair fixed it;
  - reviews the repair's own diff for new defects.
- **Findings in code the repair did not touch** are reported as outside the repair.
- **What the factory sends back for:**
  - an earlier finding that is not fixed;
  - a finding inside the repair's diff;
  - any blocking finding.
- **A should-fix outside the repair** goes to the project's factory backlog, linked to the item, and does not send it back. The person sees these on the item and in the backlog.
- **The first review is unchanged.** It reads the whole branch.

**D6. A CI failure is confirmed before it costs a round.**
- **Re-run once:** a failed check is re-run once, through the forge, before the item is sent back for it, where the forge offers re-runs. A pass on the re-run costs nothing, and the flake is recorded on the round.
- **The same failure on the target:** a failure the target branch's head also has, in the same check, is the target's. The item waits on the target, as it waits on a need, and costs no round.

**D7. The Studio shows what the rounds were for.**
- **An item's line:** reads "Repair 2 of 5 · 3 merges · 1 question" rather than a bare round count.
- **The item's rounds:** each round names its causes.
- **A stop for rounds:** says which kind ran out: the repair allowance or the merge cap. The grant is offered for that kind.

## Out of scope

- **Fewer conflicts at the source,** by keeping items that touch the same files apart. The factory queue page work (claim order) and `notAlongside` are where that belongs.
- **Changing the default allowance.**
- **A reviewer's mode, model or tools.** Reviewer verify owns those.

## Plans

1. [A round says why it exists](plans/2026-12-15-01-round-reason-plan.md): D4, and the granted-conflict loop. It goes first because it is a bug costing rounds now.
2. [Round causes and the allowance](plans/2026-12-15-02-round-causes-plan.md): D1 and D2, after plan 1.
3. [Conflict merges ride with repairs](plans/2026-12-15-03-conflict-merges-plan.md): D3, after plan 2.
4. [Repeat reviews check the repair](plans/2026-12-15-04-repair-reviews-plan.md): D5, after plan 2.
5. [A CI failure is confirmed first](plans/2026-12-15-05-confirmed-ci-plan.md): D6, after plan 2.
6. [The Studio shows what rounds were for](plans/2026-12-15-06-studio-rounds-plan.md): D7, after plans 2 and 3.
