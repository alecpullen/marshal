# A way out of a thread's card

**Status:** draft, 2026-12-24. Extends `docs/marshal-threads/feature-spec.md` section 7.

## Why

A thread's card of plans can reach a state nobody can leave. A press of *Approve and
start* starts some plans and leaves others. If a project's settings then change, the
daemon refuses to press again (`threadReadyPress`), refuses to close the card because it
was pressed (`threadReadyClose`), and refuses a new card because the last press is not
finished (`threadReadyMake`). Plans that became drafts can be approved on the Work page.
A plan that was never submitted cannot be submitted from the thread again.

A card whose plans changed can be closed by the daemon, but the Studio draws no button
for it.

## Decisions

- **W1. A partly finished card can be put away.** What was submitted or started stays as
  it is. The plans that were not submitted go back to being documents, and the agent can
  show them on a new card.
- **W2. A finished card cannot be put away.** It records what was done.
- **W3. Only a person puts a card away.** No tool does, as with a press.
- **W4. The Studio offers it.** A partly finished card has *Put the rest away* beside its
  main button, and alone when there is no main button. A changed card has *Keep talking*.
- **W5. The agent is told how to continue.** While a card is partly finished,
  `thread_ready` is still refused, and the refusal says the person can finish it or put
  the rest away.

## Not included

- Which changes to a project's settings make a card out of date. Every change still does.
- Starting the left-over plans under the new settings without a new card. The person
  approved the plans under the old ones.
