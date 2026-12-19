# Inspect a child beside its parent

Opening one readable agent shows its own conversation in the right panel. Expansion uses
existing navigation. No remote controls outside authorized child capabilities.

## Global Constraints

Base main at `b3b1d41ab`. Factory predecessors — 05. Read [the design](../design.md) in
`docs/studio-supervision/` when available. Work from merged predecessors. Tests use
deterministic clocks and local fixtures. Preserve existing host, session and child boundaries.
Never infer missing evidence or expose unsupported actions. Use repository AGENTS.md and the
Studio kit. Run commands from repository root.

## Task 1: Bind one selected child at a time

Depends on: none

- `app/lib/src/ui/shell/shell.dart`
- `app/lib/src/model/child_thread_model.dart`
- `app/test/model/child_thread_model_test.dart`
- `app/test/ui/thread/child_thread_test.dart`

Use childStoreFor and childThreadFor on the parent thread place to lazily obtain a single
selected child. Separate child view, draft and scroll state by host, parent and child. Borrow
the parent store without disposing it. Release subscriptions and owned stores on switch, close
and navigation. Reject stale async results on A→B or host change. Test zero child viewers on
overview, at most one in split view, read-only fallback on release, parent survival and no
accidental parent send after a child closes.

**Verify**

```sh
cd app && flutter test test/model/child_thread_model_test.dart test/ui/thread/child_thread_test.dart
```

## Task 2: Integrate side view, controls and full page

Depends on: 1

- `app/lib/src/ui/thread/thread_screen.dart`
- `app/lib/src/ui/thread/child_panel.dart`
- `app/lib/src/ui/inspector/session_overview.dart`
- `app/lib/src/ui/shell/shell.dart`
- `app/test/ui/thread/child_thread_test.dart`
- `app/test/ui/shell/back_and_resume_test.dart`

Create child_panel.dart using Transcript, the child work plan and ChildThreadModel. Route both
launch links and roster clicks into it. Keep a status-only row when unavailable and open a
recorded report without a live drill. On supported live agents label steer and stop with child
ID and assignment, use existing confirmation and delivery semantics. Parent target remains
explicit. Expand via Place.withSubagent and restore parent position, selection and drafts on
Back. Escape closes the nearest layer. Use a single sheet on phones. Test #10 alongside parent,
expand and return, #6 switch, child completing mid-draft, stop confirmation, failed report and
status-only cards. Assert recorded command targets in fake clients.

**Verify**

```sh
cd app && flutter test test/ui/thread/child_thread_test.dart test/ui/shell/back_and_resume_test.dart test/ui/thread/thread_stop_test.dart
```

**Integration**

All named checks must pass. Format edited Dart sources and run `cd app && flutter analyze &&
flutter test`. For changed UI render the affected registered screens with `scripts/ui-shots.sh`
from the repository root and inspect the PNGs. Record any unavailable checks separately from
passing results.
