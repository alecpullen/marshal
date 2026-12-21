# Path-scoped conflict leases

**Factory key** `factory-queue-parallelism-4-path-leases`
**Authored against** `origin/main` at `29ded43f3`.
**Builds on** `factory-queue-parallelism-2-not-alongside-wait`.

## Problem

Even after releasing `notAlongside` during `checking` / `ready`, coarse
item-to-item `notAlongside` edges serialize entire features whenever two plans
might edit the same package or file — even when one only edits
`web/bridge/factory_recovery.go` and the other edits `web/bridge/factory_http.go`.

## Decisions

### D1 — Optional `touches` path globs on items and plans

Add `Touches []string \`json:"touches,omitempty"\`` to `FactoryCreate` /
`FactoryConfig` (normalized relative POSIX paths/globs, e.g.
`web/bridge/factory_recovery.go`, `app/lib/src/ui/floor/**`).

- An item **with** `touches` acquires leases for those path patterns only while
  it holds an active work lane (`factoryHoldsNotAlongsideLane` from Plan 2).
- Two items with non-overlapping `touches` may run concurrently even if they
  share a `notAlongside` edge.
- An item **without** `touches` keeps the existing item-level `notAlongside`
  behavior (backward compatible).

### D2 — Refine leases from observed changed paths after Round 1

Once an item publishes a PR, record its observed changed file paths on the
round/effect (or derive them from the existing diff read) so later conflict
checks compare actual touched files in addition to declared `touches`.

### D3 — Safe fallback on overlap or unknown paths

- Overlap is conservative: glob matching uses stdlib `path.Match` / prefix
  matching for `/**`.
- If either item declares no `touches` and has no observed paths, fall back to
  existing `notAlongside` item-level serialization.
- A lease never blocks `checking`, `ready`, or `needs_input`; it gates active
  worker turns only.

## Constraints

- `web/` stays standard library only (no third-party glob library).
- Regenerate `app/lib/src/client/contract.g.dart` for any contract change.
- Old journals remain byte-stable (`omitempty`).
