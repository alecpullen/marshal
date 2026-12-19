# Make the conversation readable at three detail levels

Use the existing Transcript and persisted density values across every caller. Do not alter wire
data, command semantics or inspector layout.

## Global Constraints

Base main at `b3b1d41ab`. Factory predecessors — none. Read [the design](../design.md) in
`docs/studio-supervision/` when available. Work from merged predecessors. Tests use
deterministic clocks and local fixtures. Preserve existing host, session and child boundaries.
Never infer missing evidence or expose unsupported actions. Use repository AGENTS.md and the
Studio kit. Run commands from repository root.

## Task 1: Group recorded activity without losing identity

Depends on: none

- `app/lib/src/model/transcript_activity.dart`
- `app/test/model/transcript_activity_test.dart`

Create both files. Project ordered visible node IDs into immutable display groups retaining
source IDs and first/last boundaries. Within each beat aggregate adjacent reads, searches,
commands and launches of the same kind, with counts and distinct child IDs. Keep pending
requests, failures needing action, changed speaker, steering, completions and risks as
boundaries. Coalesce equivalent consecutive diagnostics by cause and affected resource with
occurrence details. Do not collapse unrelated timeout causes into one silently. Test
interleaving, streaming to final, repeated calls, nonzero exit, missing duration and two
launches with one child ID. Assert flattening recovers every original ID in order.

**Verify**

```sh
cd app && flutter test test/model/transcript_activity_test.dart
```

## Task 2: Render conversation, activity and detail

Depends on: 1

- `app/lib/src/ui/thread/transcript.dart`
- `app/lib/src/ui/thread/thread_header.dart`
- `app/lib/src/model/thread_view_state.dart`
- `app/test/ui/thread/transcript_test.dart`
- `app/test/ui/thread/selection_test.dart`
- `app/test/ui/thread/performance_test.dart`
- `app/lib/src/ui/thread/thread_screen.dart`
- `app/test/ui/thread/thread_header_test.dart`

Use outline, comfortable and full for Conversation, Activity and Detailed. Retain cycleDensity
and saved values. Style signed user steering separately, render agent prose in regular body
type, remove prominent empty numbered rows, reserve mono for technical content. Replace generic
Open cards with compact child links through onOpenSubagent. Activity expands groups in place
with exact calls and results. Detailed renders all events. Conversation keeps outcomes,
approvals and risks. Distinguish user interruption from failure. Preserve rollback loss and
recovery guidance. Keep the selected node visible on mode change, expand its group on search
and retain original copy and inspect targets. Test taps, selection, keyboard folding,
chronology, all three modes and existing long-list performance limits. Wire the header control
at ThreadScreen and update the Enter help string alongside the visible labels.

**Verify**

```sh
cd app && flutter test test/ui/thread/transcript_test.dart test/ui/thread/selection_test.dart test/ui/thread/performance_test.dart test/model/thread_view_state_test.dart test/ui/thread/thread_header_test.dart
```

**Integration**

All named checks must pass. Format edited Dart sources and run `cd app && flutter analyze &&
flutter test`. For changed UI render the affected registered screens with `scripts/ui-shots.sh`
from the repository root and inspect the PNGs. Record any unavailable checks separately from
passing results.
