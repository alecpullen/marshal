The spec is the design document reproduced below, docs/studio-flutter/factory-legibility.md on branch docs/factory-legibility (draft PR #250). It is not in this checkout: wherever the plan links ../factory-legibility.md, read the text below.

State of main when these plans were submitted (2026-12-10): main is at dd9e6731 and carries #247 (attestation on a completed effect), #248 (restart reattach) and #249 (forge resilience), so the forge-resilience names the plans anchor on (obsMu, factoryObserveState, observeFor, the Run loop that backs off) are on main. A fix to the conflict-repair publish (the PR's recorded base after a repair merge) may land while this runs; it touches factory_controller.go near CompleteFactoryEffect and advanceFactory's base check. Re-read every anchor against main before editing.

Commit once per task, titled `legibility-<plan>: task <n> — <title>`.

---

# Factory legibility: a work item that explains itself

Status: design, 2026-12-09. Plans: 1 · 2 · 3 · 4 · 5 (docs/studio-flutter/plans/2026-12-09-factory-legibility-*-plan.md).

Authored against `main` at `59140ebd`.

## Why

The factory ran one plan (plan 22, delivery PR #227) between 2026-12-02 and
2026-12-09. It stopped eleven times. On every stop, someone had to SSH into the
host and read `state/factory/v1/journal.jsonl` to learn three things the
Studio should have said:

1. **What happened.**
   - Two report rejections, shown as "The work stopped" with
     `factory worker result invalid: factory: completed implementer report
     requires a narration`.
   - Four GitHub 502s, shown as "The work stopped" with
     `forge API returned 502`.
   - Three daemon restarts, shown as "What happened is not known".
2. **What the item would do next.**
   - Whether Retry would push the commits the worker had kept, merge `main`,
     or start a new round.
   - That a merge commit was sitting unpushed in the worker's checkout.
3. **Whether a button had done anything.**
   - Two attestations were accepted and changed nothing, so the buttons looked
     broken. The cause was a bridge bug, fixed separately.

That was with one item. The queue
([factory-queue design](../studio-fleet-factory/factory-queue-design.md)) is
meant to run several at once. Each item that cannot explain itself costs
someone a terminal session.

The reliability fixes are separate pull requests: the attestation fix (#247),
restart reattach (#248) and forge resilience (#249). With them,
fewer stops happen. This design is about the stops that remain: each must say
what happened and what happens next, in the Studio, in words.

## Principles

- **Say the cause, then the consequence.**
  - A stop card names what happened in a sentence a person can act on.
  - Every button says what the factory does next if it is pressed.
  - The bridge's own text is kept as evidence, never as the headline.
- **The bridge decides, the Studio words it.**
  - The causes and next steps are derived in Go, from the same rules that
    schedule the work, and served as structured fields.
  - The Studio never parses the bridge's prose to decide anything.
- **One click for the common case.**
  - A retry that is not about rounds takes no form.
  - Asking for rounds is reserved for the one case where the allowance is
    spent.
- **Every command answers.**
  - A command the bridge accepted but that left the item as it was says so,
    with what it found.
- **Live state at the top, reference below.**
  - What the item is doing now and what just happened lead the page.
  - The plan, the specification and the settings, which do not change, sit in
    a tab.
- **Kit only.**
  - Every surface here is built from existing kit components: `AskCard`,
    `AskAction.note`, `Rows`/`RowItem`, `Label`, `StateMessage`, `ActivityRow`
    and `TelemetryBar.subtitle`.
  - No kit extension is needed. If an executor finds one is, design-system.md
    §10 applies.

## Decisions

### D1. A served status projection

- The item record is the journal. Derived facts are served beside it as
  `contract.FactoryItemStatus`, one per item, from a new route
  `GET /api/factory/statuses`.
- The route answers `{"statuses": {"<itemId>": {...}}}`.
- It is computed on request from three local sources only:
  - the journal record;
  - the controller's last observation of the item;
  - local `git` in the worker's retained checkout.
- It makes no forge call, so a Studio poll never spends GitHub quota.

Fields:

| Field | Meaning |
|---|---|
| `cause` | Why the item stopped, as a closed vocabulary (D2), or empty when it has no decision. |
| `next` | The step the item continues into once its decision is cleared, from `factoryResumeTo` (an effect kind, or empty). |
| `nextRound` | The round number a `next` of `implement` would run, else 0. |
| `retryNeedsRounds` | Whether a retry must grant rounds: the allowance is spent. |
| `worker` | The newest worker's agent id, role and state: `live`, `parked` or `stopped`. |
| `checkoutHead` | `HEAD` of the newest implementer's retained checkout, or empty. |
| `unpushed` / `unpushedKnown` | Commits in that checkout that the delivery PR's head does not have. |
| `mergeable` | The forge's last word on merging the PR (`clean`, `conflicting`, `unknown`), or empty. |
| `observedAt` | When the controller last observed the item, or zero. |

### D2. Stop causes

`cause` refines a decision kind only where the kind covers more than one
situation:

| Decision kind | `cause` | When |
|---|---|---|
| `worker_failed` | `worker_stopped` | The last effect was completed by an operator attestation (`factoryLastAttested`). |
| | `report_rejected` | The last effect's outcome error starts with `factory worker result invalid` (`ErrFactoryInvalidResult`). |
| | `step_failed` | Anything else. |
| `invalid_result` | `report_rejected` | Always: a completed report that failed the controller's own checks. |
| `ci_unavailable` | `checks_blocked` | The reason is `CI evidence unavailable or blocked`. |
| | `forge_retrying` | The reason starts with `forge evidence unavailable (transient, retrying): `. The forge-resilience PR (#249) raises it after ten minutes of temporary failures and clears it itself on the next good read. |
| | `forge_unreachable` | Anything else: a permanent forge error. |
| `recovery` | `review_checkout_changed` | The last effect's `failureCode` is `review_checkout_changed`: the review ran on an older checkout than the round's head. |
| | `outcome_unconfirmed` | The last effect's `failureCode` is `outcome_unconfirmed`, or a legacy decision carries no code: the step's outcome could not be confirmed. |
| every other kind | the kind itself | |

### D3. Stop cards

Each kind or cause gets its own title, a one-sentence explanation and its
actions. The bridge's `reason` follows the explanation, after "The factory
said:". Needs, questions and delivery choices keep their existing cards.

| Kind / cause | Title | Explanation | Actions |
|---|---|---|---|
| `report_rejected` | The worker's report couldn't be read | The {role} finished its turn, but its final report was rejected. Its work is kept in the checkout. | Retry |
| `worker_stopped` | Ready to start again | You said the previous worker stopped. Retry starts a fresh session on the same checkout. | Retry |
| `step_failed` | {Step} failed | The factory could not finish {step words}. | Retry |
| `forge_retrying` | GitHub has been unreachable for a while | The factory keeps trying and carries on by itself when GitHub answers. | Retry (checks now) |
| `forge_unreachable` | GitHub can't be reached | The factory couldn't read the pull request or its checks. | Retry |
| `checks_blocked` | The checks can't pass as they are | A required check was cancelled, skipped or timed out, or needs approval on GitHub. | Retry |
| `ci_wait` | The checks are taking a long time | Required checks are still pending. | Keep waiting |
| `conflict` | The pull request changed outside the factory | Its branch, base or head moved without the factory. | Retry |
| `exhausted` | The repair rounds are used up | Every allowed round finished without a clean review. | Retry, with rounds |
| `no_progress` | The last repair changed nothing | The repair left the code exactly as the review saw it. | Retry, with rounds |
| `review_checkout_changed` | The review was on an older checkout | The Factory is replacing it with a review of the current head. | none |
| `outcome_unconfirmed` (or a legacy `recovery` with no code) | The factory can't confirm whether {step words} finished | A worker step ({step} is `implement`, `describe` or `review`): It can't tell whether {agent} is still running. Check again, and say it has stopped only if you know it isn't running. A bridge step: No worker is involved: check again to read it, and retrying runs the step again. | Check again · The worker has stopped (only when the item still has a worker) |

A recovery stop never says the factory lost track of the worker. Only a
worker's turn (`implement`, `describe` or `review`) can leave a worker running, so the
warning not to attest that it stopped stays on those steps and nowhere else;
an unknown step reads "a step", never "the worker". A legacy decision with no
`failureCode` keeps the `outcome_unconfirmed` wording: the unknown-outcome
message is conservative where the journal cannot say more.

Every Retry and Keep waiting button carries an `AskAction.note` from
`next` (D4):

| `next` | Note |
|---|---|
| `publish` | Pushes the kept work, then waits for checks |
| `implement` | Starts implementation round {nextRound} |
| `resume` | Reopens the implementer's session |
| `spawn` | Starts a new worker |
| `seed` | Prepares the checkout |
| `create_pr` | Opens the pull request |
| `park` | Waits for checks |
| `review` | Starts the review |
| `set_ready` | Marks the pull request ready |
| `set_draft` | Returns the pull request to draft |
| `restack` | Moves the work onto its new base |
| empty | No note |

### D4. One-click Retry

- **The bridge.** `retry` accepts `additionalRounds: 0` unless
  `retryNeedsRounds`.
  - A zero-round grant is still journalled, so the Retry is recorded.
  - It never masks `no_progress`: that rule now counts only grants with
    `AdditionalRounds > 0`.
- **The Studio.**
  - Retry sends the reason `Retry from the Studio` and zero rounds.
  - The rounds and profile form (`RecoveryForm`) is shown on the card only
    when `retryNeedsRounds` is true.
  - It is also reachable from a "Change rounds or profile" action on the card.
- Keep waiting (`ci_wait`) is a zero-round retry.

### D5. Every command answers

- After a recover, retry or answer returns, the card compares the item's
  decision before and after.
- If the kind and the reason are unchanged, the card shows one line under its
  actions: "Sent. Nothing changed: the factory still holds this decision."
- A refusal keeps the existing conflict text.
- The line clears when the item next changes.

### D6. Now, then activity, then reference

The work item page is reordered as follows:

1. Title and stage strip, as today.
2. Stop cards, as today.
3. **Now.** `Label('Now')` and a `Rows` block:
   - **Step**: the last effect in words, its status and how long it has been
     running or since it finished.
   - **Next**: the `next` words from D3, or "Nothing until you answer" while a
     decision waits.
   - **Pull request**: number, draft or ready, "conflicts with {target}" when
     `mergeable` is `conflicting`, and "{passed} of {total} checks passed"
     (the CI evidence carries no expected count).
   - **Unpushed work**: "{n} commits on the worker, not on the pull request".
     Shown only when `unpushedKnown` and `unpushed > 0`.
   - **Worker**: role and state (live, parked, not running).
4. **Latest activity.** The newest five history entries, in sentences (D7),
   newest first, with a "Show all" button that opens the full list.
5. The PR card, as today.
6. The tabs, as today. Plan, specification and settings stay in the Plan tab.

The old bottom Activity block is removed. Its full list is what "Show all"
opens.

### D7. Activity in sentences

`activityOf` words each history kind instead of passing the bridge's message
through:

- `effect_completed` reads "{Step words} finished".
- `pr_conflicting` reads "The pull request conflicts with {target}; the
  implementer will merge it".
- `parked_waiting` reads "The worker was parked while the item waits".
- `operator_attestation` reads "You said the worker had stopped".
- A decision kind reads as its D3 title.
- An unknown kind falls back to the message, as today.

The raw message stays available as the row's detail.

### D8. Factory health on the Floor

A new route, `GET /api/factory/health`, answers `contract.FactoryHealth`:

- **Scheduler**: waiting, running or stopped; its last good pass; its
  consecutive failed passes, last error and when that happened.
- **Forge pause**: until when, if a rate limit paused observations.
- **Failing items**: how many items the forge cannot currently be read for.
- **Restart**: the daemon's own pending restart, as `GET /api/daemon`
  reports it, so the Floor reads one route.

The Floor shows `Label('Factory health')` and a `Rows` block under its header,
only when a row is not normal:

- the scheduler is stopped, or its last passes failed;
- the forge is paused;
- items cannot be read from GitHub;
- a new daemon build is waiting to load, or failed to start.

Remaining GitHub quota is not shown. The bridge reads the rate-limit headers
only on failed responses, and recording them on every response touches every
forge call.

For a pending restart, the row reads "A new build is waiting to load (waiting
for: {waitingFor})". Its description names `marshal daemon restart` on the
host. The Studio does not offer the restart itself: `POST /api/daemon/restart`
is socket-only (one-daemon D10/D13), and this design does not widen that.

### D9. One name

- The thing is a **work item** everywhere a person reads it.
- "Work order", "New work order", "active orders" and "Where this work order
  runs" become "work item", "New work item", "active work items" and "Where
  this work item runs".
- The short id code (`_orderCode`) stays.

### D10. Attention across items

- The Floor's `TelemetryBar.subtitle` changes from "{n} active orders" to an
  attention line, leaving out zero counts:
  "{needsYou} need you · {checks} waiting on checks · {running} running ·
  {queued} queued".
- A factory decision becomes a notification:
  - The occurrence ledger reads each factory item with a decision as an
    occurrence of kind `factory`, identified by the decision id.
  - Its destination is `/thread/<host>/<itemId>`.
  - So a stop reaches a phone with no Studio open, exactly as an approval
    does.

## Not in this design

- New kit components, or changes to the floor's DAG and queue screens.
- Batch actions across items. Approve all is queue plan 6. Retrying temporary
  failures in a batch is made unnecessary by the forge-resilience fix, which
  retries them itself.
- Offering the daemon restart from the Studio (D8).
- GitHub quota before it runs out (D8).
- Making the parked-worker transcript read-only. The bridge already refuses to
  start a factory-controlled worker from a session read (PR #237).

## Order

| Plan | Runs after |
|---|---|
| 1. Item status projection (Go) | `main`; the forge-resilience PR merged first (it reshapes the observation plan 1 stores) |
| 2. Stop cards and one-click Retry (app) | 1 |
| 3. Now panel and activity (app) | 2 |
| 4. Factory health (Go, then app) | 1, the forge-resilience PR, the restart-reattach PR (#248) |
| 5. One name and attention (app, then Go) | 3; its Go task may run beside 2–4 |
