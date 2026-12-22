# Factory pause and close: a stop is a pause, and Close is the only manual end

## Problem

A stopped work item is final in the factory, but nothing about it is actually
thrown away. The stop path in `FactoryController.scheduleItem`
(`web/bridge/factory_controller.go`, around line 6917) parks each worker and
sets `stopped`; the workers, their sessions, the checkout, the branch and the
pull request all remain. Even so:

- every answer is refused on a stopped item ("the item is stopped and takes no
  decision answer", `factoryApplyCommandFrom`, around line 8937), and there is
  no command that resumes one;
- the factory never reads a stopped item's pull request again
  (`factoryOwnsState` is false for `stopped`), so closing or merging the PR on
  the forge leaves the item stopped for ever;
- a need on a stopped item fails (`factoryNeedFailed`, `factory_queue.go`), so
  its dependents raise a need conflict nobody can resolve except by dropping
  the need;
- retirement (`factory_retire.go`) only covers `closed` and `discarded`, so a
  stopped item's checkouts are never reclaimed;
- the Studio and MCP show `stopped` as terminal;
- two items, 812329a6 and fc80c6da, went to `stopped` with no `stop` event in
  the journal, so nobody can tell who or what stopped them.

What it cost on 2026-12-22:
- f84a080e's implementation was finished: 1,058 lines, with green checks. Its
  review was hung by a delegated-recovery bug, which was fixed in #689. The
  only way out was a stop, and once the item stopped it could not continue. It
  had to be submitted again as a new item, 12ec9535, whose first task merges
  the old branch.
- fc80c6da stayed stopped after its PR was closed as superseded.
- d2f3c785 sat in a need conflict on the stopped item until a person dropped
  the need.

## Design (approved 2026-12-22)

Two verbs, with different meanings:

| | Pause (the `stop` command) | Close (new `close` command) |
|---|---|---|
| Meaning | "Not now" | "This item is finished, whether or not it landed" |
| Reversible | Yes: `resume` | No: final, like a merged item |
| Workers and checkout | Kept for the checkout grace, then retired; a resume prepares the item again from its branch | Retired on the ordinary closed-item schedule |
| PR | Left open and still followed: merged or closed on the forge closes the item | Left open, or closed with the person's reason; the person chooses |
| Branch | Kept | Kept |
| Dependents | Wait: "need X is paused; resume it or drop the need" | Their need fails, as a closed need does today |
| Allowed from | Any running or waiting state (unchanged) | `stopped`, `needs_input` or `ready`; a live effect is stopped first |

- **D1 — resume.** `resume` is admitted only on a `stopped` item. It records
  a `resumed` event with the actor and reason, and puts the item back into the
  state its newest effect left (`factoryStateAfterRecovery(e)`), or `queued` if
  it has no effect. Then the ordinary derivation works out the next step from
  the PR, checks and review. Parked workers resume their sessions as after any
  park. A worker whose checkout was retired is prepared again from the item's
  branch through the same path restart recovery uses
  (`reprepareRestartCasualty`). The round allowance and approvals are
  unchanged.
- **D2 — a paused item still follows its PR.** A stopped item with an open PR
  is observed at a slow cadence: at most once every 10 minutes, and never
  ahead of live items. When the PR is merged or closed, the ordinary closure
  path closes the item (`factoryClosureRecorded` already accepts `stopped`).
  Nothing else is derived for a stopped item: no step, decision or worker
  turn.
- **D3 — close.** `close` is admitted on `stopped`, `needs_input` and `ready`,
  and carries `close: {closePR bool}` and a required reason. It records a
  `closed_by_person` event with the actor and reason, and settles the run
  through `factorySettleClosedRun`. That makes the item `closed`, or
  `stopping` first if an effect is live; the stop path then finishes it as
  `closed`. With `closePR`, a `close_pr` effect comments the reason on the PR
  and closes it through an optional forge capability, `FactoryPRCloser`. A
  forge without one leaves the PR open and says so in the event. Retirement
  measures its grace from `closed_by_person` as it does from `pr_closed`.
  Closed and discarded items stay final; there is no reopen.
- **D4 — every stop says who and why.** The `stop` command records a
  `stop_requested` event with the actor (person, MCP client or factory) and
  the reason. The settle that sets `stopped` records a `stopped` event. Any
  code path that sets `stopping` without a command records a
  `stop_requested` with actor `factory` and its cause. Find them all: search
  `State = "stopping"`.
- **D5 — dependents wait on a paused need.** In `factory_queue.go`, a need
  whose item is `stopped` is waiting, not failed. The dependent reports
  "need X is paused; resume it or drop the need". It doesn't raise
  `need_failed` or a need conflict while the need can still resume. A closed
  or discarded need still fails, as now.
- **D6 — retention.** Retirement covers `stopped` items too. Their workers
  are retired once the checkout grace has passed since the `stopped` event (or
  the item's last write, for journals older than this). The worker records are
  kept and marked retired, so D1 knows to prepare again rather than resume a
  session that no longer exists. The item stays `stopped`; nothing becomes
  final by itself.
- **D7 — words.** The Studio and MCP call the `stop` command **Pause** and the
  `stopped` state **Paused**. Its status is the kit's `Status.idle`, not
  `Status.failed`. The wire kind stays `stop` and the stored state stays
  `stopped`, so existing journals and clients keep working. The new commands
  are labelled **Resume** and **Close**. The audit log says "paused work on",
  "resumed work on" and "closed".

## Non-goals

- Reopening `closed` or `discarded` items.
- Withdrawing a stop already under way: `stopping` stays one-way.
- Renaming the stored state or the wire command.
- Changing how a stop parks workers.

## Acceptance

- A `stopped` item with parked workers resumes with `resume`. It derives its
  next step from the PR (review, CI wait, ready or repair) and continues its
  existing sessions.
- A `stopped` item whose workers were retired resumes by preparing again from
  its branch, with no lost commits.
- Closing or merging a stopped item's PR on the forge closes the item within
  one slow observation.
- `close` with `closePR: true` on a stopped item closes the item and the PR
  (with the reason commented). With `closePR: false` it leaves the PR open.
- A dependent of a stopped item waits with the paused-need reason, and
  continues by itself when the need resumes and becomes ready.
- Every `stopped` item's history names who stopped it and why.
- A stopped item's checkout is retired after the grace, and the item remains
  resumable.
- The Studio shows Paused items with Resume and Close, and MCP's `factory_act`
  offers `resume` and `close`.
