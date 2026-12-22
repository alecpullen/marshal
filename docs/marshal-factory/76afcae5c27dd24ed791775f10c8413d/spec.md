# Factory nothing-to-repair: a round with no cause re-reads the item instead of stopping

## Problem

On 2026-12-20 at 12:06Z, `b578bb15` ("Queue parallelism 5") recovered from a
transient forge 503 and then stopped in `needs_input` with a
`nothing_to_repair` decision:

> round 3 has nothing to repair: the journal records no conflict, finding,
> failed check, answered question, interrupted turn or hand-back for it to
> answer, so an implementer would change nothing; check the item again to
> re-read its pull request and checks, or stop it

The person's way out, "check the item again" (`reconcile`), bumped the version
and left the decision in place. The decision is raised in `deriveFactoryEffect`
(`web/bridge/factory_controller.go`, around line 2944) when
`factoryRoundRepairsNothing(i, round)` is true. Nothing re-derives the item
afterwards, so it waits for a person who has nothing useful to decide.

A round with no stateable cause means the derivation and the journal disagree:
something opened a round, such as a retry grant or a recovery, that the
evidence doesn't support. The right next step is the one the evidence
supports, not a question.

## Design

- **D1 — re-read the evidence first.** Before raising `nothing_to_repair`,
  derive from the newest round's evidence instead of opening the empty round:
  - **Checks still running:** the round has a published head
    (`HeadSHA == ` the PR's head) and `factoryRoundCIState(i, prev)` is
    `pending` or unknown. The next step is the post-publish CI wait: no effect,
    and the state is `checking`.
  - **No review yet:** the head is published and `prev.Review == nil` for the
    current head. The next step is the reviewer, as the existing post-publish
    rule does (`spawn`/`review`).
  - **Review clean and checks passed:** `set_ready`, the same condition as the
    readiness branch above it.
  - **Checks failed:** a failed check is a cause. If `factoryRoundCausesOf`
    missed it because the check result arrived after the round was recorded,
    the round proceeds as an ordinary CI repair.
- **D2 — only an unplaceable item asks.** `nothing_to_repair` is raised only
  when none of D1 applies. That means the PR's head isn't the round's head and
  nothing is unpublished. The message then states what it saw: PR head, round
  head, CI state and review outcome.
- **D3 — "check again" clears it.** `reconcile` on an item whose decision is
  `nothing_to_repair` clears the decision and re-derives, so D1 runs at once.
  This replaces today's version bump that changes nothing.

## Non-goals

- Changing how causes are recorded (`factoryRoundCausesOf`).
- Changing `no_progress`.

## Acceptance

- An item with round 3 granted and nothing recorded, but a published head with
  CI pending, moves to `checking`, with no decision.
- The same item with CI passed and a clean review gets `set_ready`.
- The same item with no review of the head gets a reviewer.
- An item whose PR head and round head disagree, with nothing unpublished,
  still raises `nothing_to_repair`, and the message names both heads.
- `reconcile` on a `nothing_to_repair` item re-derives and clears it when the
  evidence allows.
