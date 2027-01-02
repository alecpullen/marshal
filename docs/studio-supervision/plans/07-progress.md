# Keep progress and steering in reach

Show current work, safe steering feedback and reliable navigation when the inspector is closed.
Avoid a second polling loop or a competing density control.

## Global Constraints

Base main at `b3b1d41ab`. Factory predecessors — 06. Read [the design](../design.md) in
`docs/studio-supervision/` when available. Work from merged predecessors. Tests use
deterministic clocks and local fixtures. Preserve existing host, session and child boundaries.
Never infer missing evidence or expose unsupported actions. Use repository AGENTS.md and the
Studio kit. Run commands from repository root.

## Task 1: Attach the progress strip and receipts

Depends on: none

- `app/lib/src/ui/thread/thread_screen.dart`
- `app/lib/src/ui/thread/thread_composer.dart`
- `app/lib/src/ui/thread/session_progress.dart`
- `app/test/ui/thread/session_progress_test.dart`
- `app/test/ui/thread/composer_test.dart`

Create session_progress.dart and its test. Reuse SessionOverview above the input. Independently
open the plan and roster from Step 2 of 9 and 5 running. Show waiting only for an active wait.
Prioritize pending approvals and connection loss over activity. Keep the active step visible on
a phone and leave typing room when the keyboard opens. Expose target, mode, supported stop,
queue, sent, delivered, interrupted and failed states from the existing composer and receipt
model. Do not treat submission as acknowledgement. Test planless, agentless, long label, dock
closed, no receipt, retry and approval during a wait.

**Verify**

```sh
cd app && flutter test test/ui/thread/session_progress_test.dart test/ui/thread/composer_test.dart test/model/composer_receipts_test.dart test/ui/thread/asks_in_place_test.dart
```

## Task 2: Preserve reading position and expose history

Depends on: 1

- `app/lib/src/ui/thread/thread_screen.dart`
- `app/lib/src/ui/thread/transcript.dart`
- `app/lib/src/model/thread_view_state.dart`
- `app/test/ui/thread/following_test.dart`
- `app/test/ui/thread/browse_keys_test.dart`
- `app/test/ui/thread/browser_selection_test.dart`

Keep the visible source node and pixel offset when activity groups expand, the dock resizes,
children switch or patches arrive. Respect ThreadViewState.following. Count newly appended
events once while detached from live, excluding clock ticks, edits and snapshot replay. Jump to
live resets the count. Add transcript find and previous/next user instruction, error, approval,
report and file-change navigation to existing browse controls. Search folded content by source
node, reveal the match and restore the prior anchor on cancel. Test long scrollback, a removed
anchor, two patches, an unseen completion, browser text selection and keyboard focus in the
composer.

**Verify**

```sh
cd app && flutter test test/ui/thread/following_test.dart test/ui/thread/browse_keys_test.dart test/ui/thread/browser_selection_test.dart test/ui/thread/performance_test.dart
```

**Integration**

All named checks must pass. Format edited Dart sources and run `cd app && flutter analyze &&
flutter test`. For changed UI render the affected registered screens with `scripts/ui-shots.sh`
from the repository root and inspect the PNGs. Record any unavailable checks separately from
passing results.
