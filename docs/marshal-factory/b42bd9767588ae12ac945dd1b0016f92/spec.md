# Factory CI blocked auto-clear: resume when blocked checks start running or finish

**Factory key** `factory-ci-blocked-autoclear`
**Authored against** `origin/main` at `bc79ac9cf`.

## Problem

On 19 December 2026, item `0aa9c013` (*factory-unsettled-recovery*, PR #601)
parked in `needs_input` with `ci_unavailable` (`"CI evidence unavailable or
blocked"`) right after `pr_base_advanced` and `park`, even though GitHub had 10
checks green, 0 failing, and 2 still running (and moments later 13/13 green).

`observeOK` in `web/bridge/factory_controller.go:6267-6288` already auto-clears:
- transient forge API `ci_unavailable` decisions (`factoryTransientDecision`),
- legacy `ci_wait` decisions.

It does **not** clear a `ci_unavailable` decision with
`Reason == factoryChecksBlockedReason` (`"CI evidence unavailable or blocked"`)
when a subsequent observation shows the round's required checks are no longer
blocked.

## Decisions

### D1 — Auto-clear `factoryChecksBlockedReason` when CI evidence is healthy again

When `observeOK` receives an observation `r` for an item whose open decision is:
- `i.Decision.Kind == "ci_unavailable"`, and
- `i.Decision.Reason == factoryChecksBlockedReason`,

and the observation carries CI for the item's latest round head
(`len(i.Rounds) > 0 && r.CI != nil && r.CI.HeadSHA == i.Rounds[len(i.Rounds)-1].HeadSHA`),
evaluate it with `EvaluateFactoryCI` using the latest approval's
`ExpectedChecks` and `NoRequiredCIAcknowledged`.

If the evaluated state is `"waiting"`, `"passed"`, or `"failed"` (i.e. **not**
`"blocked"` and not unavailable):
- Clear `dst.Decision = nil`.
- Set `dst.State = "checking"`.
- Journal `ci_unavailable_cleared` with a message saying the checks are no
  longer blocked, followed by `factoryEventChecksStarted`.

### D2 — Preserve genuine blocks

If CI is missing, for a different `HeadSHA`, or still evaluates to `"blocked"`
(or if there is no round/approval), leave the `ci_unavailable` decision intact.

## Constraints

- `web/` stays standard library only; no wire change.
- Old journals remain byte-stable.
- Reuse `EvaluateFactoryCI` and `factoryChecksBlockedReason`; do not duplicate
  CI classification logic.
- Guard the state update inside `c.internalUpdate` by re-checking the decision
  so concurrent commands never lose an update.
