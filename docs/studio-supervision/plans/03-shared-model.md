# Project plan and team from one conversation

Build a read-only projection usable by the Inspector, composer and parked viewer. No UI, new
endpoints or text inference.

## Global Constraints

Base main at `b3b1d41ab`. Factory predecessors — 01. Read [the design](../design.md) in
`docs/studio-supervision/` when available. Work from merged predecessors. Tests use
deterministic clocks and local fixtures. Preserve existing host, session and child boundaries.
Never infer missing evidence or expose unsupported actions. Use repository AGENTS.md and the
Studio kit. Run commands from repository root.

## Task 1: Project ordered tasks and freshness

Depends on: none

- `app/lib/src/model/stack_store.dart`
- `app/lib/src/model/session_overview.dart`
- `app/test/model/session_overview_test.dart`
- `app/test/model/stack_store_test.dart`
- `app/lib/src/model/thread_ref.dart`
- `app/test/model/thread_ref_test.dart`

Create session_overview.dart and its test. Expose immutable
SessionOverview.fromStack(StackStore store, {ThreadRef? thread, bool historical = false}) with
ordered WireTask tasks, done, total, active index, stale clock, entities, route and context
fields. Use store.node("band")?.band outside roots. Treat tasks separately from the live todos
flag. Only consult thread summaries when the band is absent. Never leak parent fallback into a
child. Test a nine-step list, repeated labels, missing IDs, pending only, last step active, all
done while idle, explicit clear, stale age, band removal, base revision mismatch and
replacement snapshot. Use actual timestamps, keep workMs distinct from elapsed and never
fabricate an ordinal from done. Carry an available Fleet context percentage through threadFor,
including equality and hash. Omitted usage remains unknown. Never replace session estimates
with a different agent’s usage.

**Verify**

```sh
cd app && flutter test test/model/session_overview_test.dart test/model/stack_store_test.dart
```

## Task 2: Reconcile running, released and completed agents

Depends on: 1

- `app/lib/src/model/session_overview.dart`
- `app/test/model/session_overview_test.dart`
- `app/test/model/thread_ref_test.dart`

Add immutable children and runningCount to SessionOverview. Scope by host, session, child and
store generation. Prefer band.children, falling back to matching ThreadRef.subagents for
top-level agents when absent. Join sub:N entities by validated ID for timing and current tool,
excluding jobs. Use legacy band entities where no structured roster exists. Reconcile launch
and completion evidence by subagentID. Dedupe terminal results, prefer explicit terminal
outcomes over a stale running row, keep report and failure text independently of drillability.
Explicit [] clears live entries. Never infer completion from disappearance or running from a
historical launch. Cache the launch/completion index per stack revision outside clock ticks.
Test two hosts sharing IDs, jobs, duplicate delivery, completion without launch, old stacks,
unknown status, absent drill and a disposed source.

**Verify**

```sh
cd app && flutter test test/model/session_overview_test.dart test/model/thread_ref_test.dart test/model/fleet_store_test.dart
```

**Integration**

All named checks must pass. Format edited Dart sources and run `cd app && flutter analyze &&
flutter test`. For changed UI render the affected registered screens with `scripts/ui-shots.sh`
from the repository root and inspect the PNGs. Record any unavailable checks separately from
passing results.
