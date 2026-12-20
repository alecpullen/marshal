# Spec: Self-resolve `nothing_to_repair` instead of parking for a person

## Observed (`b578bb15`, Queue parallelism 5, 2026-12-20 12:06Z)
After recovering from a transient forge 503, `b578bb15` parked in `needs_input` with `nothing_to_repair`: "round 3 has nothing to repair: the journal records no conflict, finding, failed check, answered question, interrupted turn or hand-back for it to answer... check the item again to re-read its pull request and checks, or stop it." Running `reconcile` bumped the version without clearing it.

## Principle
When the controller detects it has no repair cause for an open PR, that is an internal state-derivation mismatch — not a decision for a person.
