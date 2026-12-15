# The factory settles its own stops

Status: draft, 2026-12-15.

## Why

In the week to 15 December, strix's factory raised about 340 stops for a person. Most needed no judgement. The person, or an assistant on their behalf, sent the same command every time:

| Stop | Count | What resolved it |
|---|---|---|
| `recovery` after a daemon restart | 105 | Recover with the worker confirmed stopped |
| `worker_failed` ("retry requires additional allowance") right after that confirmation | 60 | Retry |
| `exhausted` | 60 | A grant. *Rounds that count* addresses this. |
| `conflict` ("changed outside factory ownership", "PR revision changed after review") | 55 | Adopt the head (18), a route change, or another conflict |
| Implementer `question` | 39 | An answer (38) |
| `delivery_decision` after the person's own Complete and merge | 6 | Finish |
| `need_conflict` | 5 | Fixed by #460 and #462 |
| `not_converging`, `no_progress` | 4 | Real judgement |

Breaking those down:

- **Restarts.** A daemon restart that does not drain leaves each in-flight effect `uncertain`, and the recovery pass asks the person.
  - The factory already handles a worker that was idle when the restart came (`factory_restart_worker.go`). It parks the worker and resumes it.
  - It does not handle a worker that was mid-turn. The person then confirms the worker stopped, which they can only know because the factory's own observation says the runtime is gone. Then they retry. On 15 December four items needed exactly that after an undrained `marshal daemon install`.
- **Ownership conflicts.**
  - **8 followed a head the person had just adopted:** "PR revision changed after review". Adopting a head starts checks, but the ready path then compares it with the reviewed head and stops again.
  - **11 came straight after a restart's recovery.**
  - **The rest were a head that moved forward on the forge:** another push on top of the factory's head, or the forge's own retarget after a need's branch was deleted. Some refusals that are not about ownership at all are also reported under this label, such as "round 2 carries no narration".
- **Questions.** The factory already answers a question with the worker's own recommended choice (`answerRecommendedQuestion`, on by default), but only when the worker marks one. Of the 39 questions:
  - **About 12 were CI failures the branch did not cause:** flaky tests, a test main itself broke, a Go module proxy error.
  - **About 6 asked whether to ship work that was done with only nits left.**
  - **About 6 asked for access no worker has:** a push, a token, a machine, a live service.
  - **About 4 could not read an approved input:** a design doc at a commit missing from the checkout, or a review input cut short.
  - **2 were rounds with no evidence.**
  - **About 9 were real design decisions.**
- **Delivery decisions.** A run that is still going when its delivery pull request merges asks what to do next. When the person pressed Complete and merge, they have already said: finish.

## Decisions

**D1. A restart's casualties are recovered by the factory when it has proof.**
- **When:** the factory recovers an effect left in flight by a restart itself, only with proof of both:
  - the daemon that dispatched the effect is not the one running now (its boot differs);
  - the fleet reports no runtime for the effect's worker.
- **How each kind of step is recovered:**
  - **A review turn:** run again. A review changes nothing, so re-running it is always safe.
  - **An implement turn:** the factory records the worker stopped, as `factory_attestation`, the counterpart of the person's `operator_attestation`. It resumes the worker in the same checkout, telling it the previous turn was cut off, and charges no allowance. The `worker_failed` "retry requires additional allowance" decision is not raised for a stop the factory attested.
  - **A publish, push or merge:** reconciled from the forge once, as a person's reconcile does today.
- **The bound:** an effect the factory has already recovered once, and that is uncertain again, goes to the person as today. So does any case without that proof.

**D2. A head that moved forward is adopted; a rewritten one is the person's.**
- **Adopted automatically:** a delivery pull request whose head descends from the head the factory recorded. Its checks and a review run again, as a person's adoption does today.
- **Still the person's:** a head that does not descend from it, such as a force-push or a reset.
- **The forge's own retarget:** a retarget onto the item's target branch, after a need merged and its branch was deleted, is accepted.
- **An adopted head is not a conflict:** its checks and its review follow. The ready path's "PR revision changed after review" is not raised for a head the journal adopted.
- **The label `conflict` means ownership only.** A refusal before dispatch that is about something else, such as a round without narration, says what it is. Where the factory can repair the cause itself, it does: a missing narration is written from the round's report.

**D3. Complete and merge means finish.** When the delivery pull request was merged by a completion the person started with Complete and merge, a run still going is finished, and no `delivery_decision` is raised. A merge the factory did not make, such as someone merging on the forge, still asks.

**D4. Workers ask only what a person must decide.** The implementer's prompt gains standing rules:
- **Access the worker does not have:** a push, a token, a machine, a live service, or a release tag. The worker does everything else and completes. The steps it could not do go in its report as *left for a person*, each with what it needs. It does not ask.
- **A CI failure in code the branch does not touch:** the worker says so in its report and does not ask. The factory's rules for such failures apply (*Rounds that count* plan 5).
- **Shipping:** the worker never asks whether to ship. A round with nothing left to repair reports complete, and the review decides.
- **Asking:** when a worker does ask, it marks its recommended choice unless the question is about product intent or scope. The factory's existing policy then answers it.

The *left for a person* list is carried on the item, written into the pull request's body, and shown on the item in the Studio, so nothing is forgotten after merge.

**D5. Approved inputs are reachable before a run starts.**
- **At approval:** an approved input that names a commit or file the repository does not have is refused when the draft is approved, with the reason.
- **In the checkout:** the seed writes every approved input into the checkout's factory folder (`docs/marshal-factory/<item>/`), beside the plan and spec, so a worker never depends on a commit it cannot fetch.
- **A review input cut short:** an input the factory had to shorten says so, and says where the rest is, rather than ending mid-sentence.

**D6. What stays the person's:**
- design and scope questions;
- `not_converging` and `no_progress`;
- a rewritten head;
- a second uncertain recovery of the same effect;
- an exhausted allowance, after *Rounds that count* has made rounds count only repairs.

**D7. The pull request a person merges says what it does.**
- **The whole change:** the description covers the whole change the branch carries against its base, whichever round wrote it last. A repair round updates it and adds its own short note; it never replaces the description with an account of the repair.
- **Round history:** the bridge assembles each round's note into the description itself.
- **Checked:** a description that does not describe the diff is a review finding, and an item described under the old prompt is described again before it is ready.

## Related work

- **Fast restart 1–8:** agents survive a drained re-exec, which removes most restarts. D1 covers the restarts that still happen.
- ***Rounds that count*:**
  - plan 1 stops rounds with no evidence;
  - plan 2 makes resumes free;
  - plan 5 settles unrelated CI failures.
- **Reviewer verify:** settles reviewers' own requests for Act and for another model.

## Plans

1. [Restart casualties recover themselves](plans/2026-12-15-01-restart-recovery-plan.md): D1.
2. [Heads that moved forward are adopted](plans/2026-12-15-02-ownership-plan.md): D2.
3. [Complete and merge finishes the run](plans/2026-12-15-03-finish-on-merge-plan.md): D3.
4. [Workers ask only what a person must decide](plans/2026-12-15-04-worker-questions-plan.md): D4.
5. [Approved inputs are reachable](plans/2026-12-15-05-reachable-inputs-plan.md): D5.
6. [A worker never waits on the factory's own steps](plans/2026-12-15-06-factory-steps-plan.md): D4. Pushing, CI and review are the factory's steps after a worker completes, and a retry's reason reaches the worker.
7. [A plan change waiting for you is shown, and you can authorize it](plans/2026-12-15-07-plan-change-review-plan.md): D6. What stays the person's must be visible as theirs. The Studio can send a proposed plan change, but nothing shows one waiting and nothing authorizes it.
8. [The Floor survives an unreadable item, and a recovery stop names its step](plans/2026-12-15-08-floor-legibility-plan.md): D6. One item the Studio could not decode emptied the whole Floor, and a restack's uncertain outcome was titled "lost track of the worker".
9. [A ready item that goes back to work returns its pull request to draft](plans/2026-12-16-09-ready-pr-draft-plan.md): D6. Three items sat in *Waiting on checks* for hours, finished and green, because a refused merge or an answered need conflict sent them back to work with their pull requests still marked ready, and the ready step only fires on a draft.
10. [A pull request describes the whole change, whichever round wrote it last](plans/2026-12-16-10-whole-change-description-plan.md): D7. Six of eleven open factory pull requests were described by their last repair round alone: #414's Issue was its merge conflict with main, and nothing said what the feature does.

The plans are independent of one another. Plan 6 does not run alongside plan 4, because both change the implementer prompt's rules.
