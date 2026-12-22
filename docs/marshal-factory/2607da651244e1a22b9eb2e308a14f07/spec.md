# Factory revision visibility — spec

## Context

On 2026-12-21, seven plan revisions were proposed through the API
(`revision_propose`), and none of them appeared in the Studio. Three causes:

1. **The bridge serves the pending change, but the Studio never reads it.**
   `FactoryItemStatus.PendingRevision` is derived by `factoryPendingPlanChange`
   (`factory_revision_types.go`). No Dart code outside the generated contract
   reads `pendingRevision`.
   - The Floor and the inbox build asks with `asksOf(…, status:)`
     (`app/lib/src/model/work_item_model.dart`), which has no plan-change ask.
   - The only place a change shows is the Plan change card on the item page,
     built from the full item's `proposals` (`PlanChangeView.of`,
     `revision_model.dart`). The lists read item summaries, and those carry no
     proposals.
2. **The assessment waits for a pass that may never assess.** With automatic
   assessment on, a proposal starts in assessment `pending`, and only a
   scheduler pass moves it on. `factoryRevisionAwaitingPerson` hides `pending`
   and `assessing` proposals.
   - Production installs no planner: `revisionPlannerOrDefault` returns
     `unavailableRevisionPlanner`.
   - So every proposal waits for a pass only to become `unavailable`. With the
     slow passes of 2026-12-21, that took about 27 minutes.
3. **The card says nothing about the missing assessment.** A person
   authorizing without one must choose the routing and the strategy, and
   nothing tells them why.

## Design

- **D1 — a plan-change ask.** `asksOf` adds an ask of the new kind
  `AskKind.planChange` when `status.pendingRevision` is non-null.
  - Title: "Plan change proposed".
  - Body: who proposed it and when, and the assessment state in words.
  - Action: open the item's Plan change card.
  - It is blocking, like an approval, so it is listed under Needs you, and the
    Floor row shows it as that row's ask.
- **D2 — no planner, no wait.** When the command path finds that the controller
  has no planner installed, it journals the proposal with `autoAssess = false`.
  The assessment is then `not_requested`, so the proposal reaches the person in
  the same request, with no pass involved. A configured planner keeps today's
  flow.
- **D3 — the card says so.** When the assessment is `not_requested`,
  `unavailable` or `failed`, the Plan change card shows one line:
  "No automatic assessment on this host. Read the change, then choose how it's
  delivered." The authorization sheet opens with `amend` and `wait_safe`
  preselected.

## Decisions and trade-offs

- A new ask kind instead of reusing `approval`: the actions differ, the card
  opens the diff, and an approval approves a draft.
- A real planner is not added; that's a separate feature. D2 makes its absence
  cost nothing.

## Assumptions

- A blocking ask is the right weight: a proposed plan change stops the item
  from taking the new plan until a person acts.

## Non-goals

- Implementing a revision planner.
- Showing proposal history on the Floor (the Plan tab has it).

## Acceptance

- A proposal made on a host without a planner shows `pendingRevision` in the
  very next status read, and shows as a Needs-you ask on the Floor.
- The card shows the no-assessment line, and the sheet defaults to amend and
  wait_safe.
- With a planner installed (in a test), a proposal still starts `pending`.
