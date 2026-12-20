# Verify the approved laptop layout and narrow screens

Make session supervision a reproducible visual and interaction regression suite. No new
features or wholesale golden refresh.

## Global Constraints

Base main at `b3b1d41ab`. Factory predecessors — 08. Read [the design](../design.md) in
`docs/studio-supervision/` when available. Work from merged predecessors. Tests use
deterministic clocks and local fixtures. Preserve existing host, session and child boundaries.
Never infer missing evidence or expose unsupported actions. Use repository AGENTS.md and the
Studio kit. Run commands from repository root.

## Task 1: Register representative screens and failure cases

Depends on: none

- `app/test/support/screens.dart`
- `app/test/ui/thread/supervision_flow_test.dart`
- `app/test/gallery_test.dart`
- `app/test/goldens/`

Create supervision_flow_test.dart and register screens under the filter “session supervision”.
Build a real stack fixture with one of nine complete, second active, stale age 32m, five
running agents #6–10 for HTTP, controller, lifecycle, recovery and Studio UI, one concurrent
job, 38k of 1M, steering and two snapshot warnings. Include overview, expanded plan, split #10,
historical report, missing data, Inspect failure and attention variants. Exercise loading,
empty, stale, error and unavailable with the kit. Test the full click path from a folded
activity through child expansion and Back, then plan jump and return to live. Update only
reviewed affected Linux goldens. Confirm one active child and zero parent sends during child
steering.

**Verify**

```sh
cd app && flutter test test/ui/thread/supervision_flow_test.dart test/states_test.dart test/overflow_test.dart test/gallery_test.dart
```

## Task 2: Check rendered output and integration

Depends on: 1

- `app/test/support/screens.dart`
- `app/test/ui/thread/supervision_flow_test.dart`

Run the commands below from repository root. Open the actual dark and light PNGs with image
tooling. At 1440×900 and 1280×800 check plan first, readable normal-weight prose, usable
five-agent list, compact strip and no overlapping controls. At 390 px check sheet exit, wrapped
tasks, visible steering target and composer. Check keyboard traversal, text scaling, non-color
status cues and disabled unsupported actions. Verify a terminal-attached fixture keeps working
when Inspect fails. Record image paths, observations, exact failures and passing commands in
the work item. Fix fixture errors here and route product regressions to the owning change
before acceptance. A successful render alone does not pass visual review.

**Verify**

```sh
for theme in dark light; do
  UI_SHOTS_CASES=all UI_SHOTS_WIDTHS=390,1440 UI_SHOTS_HEIGHT=900 UI_SHOTS_BRIGHTNESS="$theme" scripts/ui-shots.sh "session supervision" || exit 1
  UI_SHOTS_CASES=all UI_SHOTS_WIDTHS=1280 UI_SHOTS_HEIGHT=800 UI_SHOTS_BRIGHTNESS="$theme" scripts/ui-shots.sh "session supervision" || exit 1
done
scripts/test.sh full && (cd app && flutter analyze && flutter test && flutter build web --wasm --web-content-hash --base-href / --no-web-resources-cdn --output ../share/marshal/studio)
```

**Integration**

All named checks must pass. Format edited Dart sources and run `cd app && flutter analyze &&
flutter test`. For changed UI render the affected registered screens with `scripts/ui-shots.sh`
from the repository root and inspect the PNGs. Record any unavailable checks separately from
passing results.
