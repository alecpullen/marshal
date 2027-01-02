# Reuse supervision for Factory workers and history

Expose the same evidence for live workers, parked transcripts and reopened sessions. Preserve
read-only boundaries and existing Factory navigation. No new history retention.

## Global Constraints

Base main at `b3b1d41ab`. Factory predecessors — 07. Read [the design](../design.md) in
`docs/studio-supervision/` when available. Work from merged predecessors. Tests use
deterministic clocks and local fixtures. Preserve existing host, session and child boundaries.
Never infer missing evidence or expose unsupported actions. Use repository AGENTS.md and the
Studio kit. Run commands from repository root.

## Task 1: Connect live worker entry points

Depends on: none

- `app/lib/src/ui/shell/shell.dart`
- `app/lib/src/ui/floor/transcript_modal.dart`
- `app/test/ui/floor/transcript_modal_test.dart`
- `app/test/ui/floor/subagent_transcript_test.dart`

Wire the existing worker transcript opener and subagent opener to shared overview, plan and
transcript components. Preserve worker title, project and host, modal close, return-to-Floor
focus and existing permitted actions. Do not nest inspector sheets. A child opened from the
rack must select the same ID as from its parent roster. Test parent, child, compact window, two
hosts sharing an ID and a worker finishing with the modal open.

**Verify**

```sh
cd app && flutter test test/ui/floor/transcript_modal_test.dart test/ui/floor/subagent_transcript_test.dart
```

## Task 2: Render recorded evidence without live affordances

Depends on: 1

- `app/lib/src/model/parked_transcript_store.dart`
- `app/lib/src/ui/floor/parked_transcript_body.dart`
- `app/lib/src/ui/thread/thread_screen.dart`
- `app/test/model/parked_transcript_store_test.dart`
- `app/test/ui/floor/parked_overview_test.dart`

Create parked_overview_test.dart. Project from the retained stack in historical mode for parked
workers and explicitly historical snapshots. Keep idle reopenable sessions distinct. Show final
tasks including unfinished work, retained reports and recorded timings. Freeze durations and
describe last observed running states as historical. Preserve missing, unauthorized and
unreadable states. Never offer steer, stop or fabricated child links. Test reopening a
completed list, a pre-band snapshot, lost drill with report, no elapsed clock after pump and
zero live commands or child subscriptions.

**Verify**

```sh
cd app && flutter test test/model/parked_transcript_store_test.dart test/ui/floor/parked_overview_test.dart test/ui/floor/transcript_modal_test.dart
```

**Integration**

All named checks must pass. Format edited Dart sources and run `cd app && flutter analyze &&
flutter test`. For changed UI render the affected registered screens with `scripts/ui-shots.sh`
from the repository root and inspect the PNGs. Record any unavailable checks separately from
passing results.
