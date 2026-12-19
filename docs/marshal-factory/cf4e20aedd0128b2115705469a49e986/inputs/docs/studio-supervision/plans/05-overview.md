# Put the work plan first in Overview

Ship a responsive supervision panel for ordinary sessions and agents. Preserve work item tabs
and explicit pinned or routed choices. Use existing child navigation until 06.

## Global Constraints

Base main at `b3b1d41ab`. Factory predecessors — 02, 03, 04. Read [the design](../design.md) in
`docs/studio-supervision/` when available. Work from merged predecessors. Tests use
deterministic clocks and local fixtures. Preserve existing host, session and child boundaries.
Never infer missing evidence or expose unsupported actions. Use repository AGENTS.md and the
Studio kit. Run commands from repository root.

## Task 1: Render the compact and expanded work plan

Depends on: none

- `app/lib/src/ui/thread/work_plan.dart`
- `app/test/ui/thread/work_plan_test.dart`

Create both files. Consume SessionOverview and a callback taking the original task ref. Render
Work plan first, 1 of 9 done, segmented progress, four rows around the active step and View all
9 steps. Expand in the inspector with wrapped text, per-step timing and links into the first
recorded beat. Keep the agent list outside tasks unless an explicit binding exists. Test active
step 8, no list, summary only, long pending item, stale clock, idle incomplete and automatic
completion collapse. Preserve expansion across updates and reset on a different session. Report
a stale plan without declaring the agent stalled.

**Verify**

```sh
cd app && flutter test test/ui/thread/work_plan_test.dart
```

## Task 2: Compose a docked overview and narrow sheet

Depends on: 1

- `app/lib/src/model/inspector_state.dart`
- `app/lib/src/ui/inspector/inspector.dart`
- `app/lib/src/ui/inspector/host.dart`
- `app/lib/src/ui/inspector/session_overview.dart`
- `app/lib/src/ui/thread/thread_screen.dart`
- `app/test/ui/thread/inspector_tabs_test.dart`
- `app/test/ui/inspector/frame_test.dart`

Create the overview widget. Add Overview to the inspector enum and all exhaustive handlers.
ThreadScreen supplies content from its current stack and thread, independent of Inspect
requests. Default new session and agent conversations to Overview, honor explicit tab, pin,
selection and width. Keep capability-specific tabs and existing work item sets. Render Work
plan, collapsible Subagents and Session in that order. Show labelled statuses, IDs, headline or
tool, elapsed time, route, context and attached state when known. Use one visible clock and
dispose it. Implement task jumps via existing cursor and folds. Test five agents plus a job, 20
rows, retry failure, missing information, tab switches, a narrow sheet and keyboard return to
the selected task. At 1440 px aim for about 390 px dock and up to 720 px reading width. Keep
step 2 and the five-agent list easy to scan at 1280×800. On phones the strip remains in the
parent page while the sheet is closed.

**Verify**

```sh
cd app && flutter test test/ui/thread/inspector_tabs_test.dart test/ui/inspector/frame_test.dart test/ui/thread/work_plan_test.dart && flutter analyze
```

**Integration**

All named checks must pass. Format edited Dart sources and run `cd app && flutter analyze &&
flutter test`. For changed UI render the affected registered screens with `scripts/ui-shots.sh`
from the repository root and inspect the PNGs. Record any unavailable checks separately from
passing results.
