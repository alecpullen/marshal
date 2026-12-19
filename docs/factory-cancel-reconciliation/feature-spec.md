# Factory cancel reconciliation: settle `context canceled` effects without parking for a person

**Factory key** `factory-cancel-reconciliation`
**Authored against** `origin/main` at `4dfc11469`.

## Problem

Between 14 and 19 December 2026, the single largest source of internal Factory
stops in the local daemon's journal was `context canceled`:

- **31×** `factory effect outcome uncertain: context canceled`
- **15×** `implement outcome or worker ownership unconfirmed`
- **9×** `review outcome or worker ownership unconfirmed`
- **2×** `resume outcome or worker ownership unconfirmed`

Most of these happen when a bridge restart, drain, or scheduler cancellation
interrupts an in-flight effect whose worker runtime is either cleanly idle or
absent after the restart. Because the effect is journaled `uncertain` with
`context canceled` and no automatic reconciliation proves whether it mutated
state, the item parks in `needs_input` on a `recovery` decision and asks a
person to intervene for an internal lifecycle event.

## Decisions

### D1 — Classify cancellation separately from unknown remote/worker mutation

An effect whose `recovery` event records `context canceled` (or
`bridge shut down before effect outcome was confirmed`) is **not** assumed to
have failed or succeeded. Reconciliation classifies it from evidence the
recovery pass already reads (`FactoryObservation` + journal):

1. **Still running (`c.executing(e.ID)` or `obs.RuntimeKnown && !obs.TurnIdle`)** —
   leave it alone; never double-dispatch or park.
2. **Idempotent / read-only / lifecycle effects (`resume`, `park`, `rerun`, `describe`)** —
   if no runtime is executing the effect:
   - `park`: complete when the worker is absent or confirmed parked; otherwise
     re-dispatch `park`.
   - `resume`: if the worker has a live runtime matching `e.Worker.SessionID`,
     complete it; if absent and interrupted, re-dispatch `resume`.
   - `rerun` / `describe`: mark as definitely not completed (confirmed error) so
     the derivation re-runs it cleanly through the scheduler.
3. **Worker turn effects (`implement`, `review`)** —
   - If the journal names a turn (`e.TurnID != "" && e.PreTurn != nil`), defer
     to the existing `Collect` path so a live or finished turn is collected.
   - If no turn was admitted (`e.TurnID == ""`) and the worker is confirmed idle
     or absent, settle the effect as confirmed-cancelled (`not started`) and
     re-dispatch the same step without charging a round or raising a decision.
4. **Mutating Git/forge effects (`seed`, `publish`, `restack`, `set_ready`, `set_draft`)** —
   reuse the existing proof helpers (`recoveryOutcome`, `factorySeedDidNotRun`,
   `factoryPublishDidNotLand`, `factoryRestackDidNotRun`,
   `factoryRestackRefusedOnBase`, and `factory-unsettled-recovery`'s unclean
   restack rule). Only escalate to `needs_input` when observation genuinely
   cannot prove whether the remote or branch moved.

### D2 — Bounded retry budget and auditability

- Track automatic cancel retries in a journaled `omitempty` field (or reuse the
  existing scheduler retry budget) so a crash loop cannot spin indefinitely.
- Journal a `cancel_reconciled` history event naming the effect ID, evidence
  read, and action taken (settled vs. re-dispatched vs. escalated).
- When the budget is exhausted, raise a `recovery` decision carrying the
  specific unverified fact rather than generic `"outcome or worker ownership
  unconfirmed"`.

## Constraints

- `web/` stays standard library only; no wire change unless a status/contract
  field is strictly required (regenerate Dart contract if changed).
- Old journals remain byte-stable.
- Never double-dispatch an effect while `c.executing(e.ID)` is true or while
  `obs.TurnIdle` is unknown/false.
- Never auto-retry a mutating Git/forge effect without proof from observation.
- Run with real temporary Git repos and stubbed fleet/forge in tests; no real
  daemon, forge, or provider.
