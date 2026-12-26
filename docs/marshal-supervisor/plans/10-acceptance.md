# Verify the four supervisor workflows

## Global Constraints

Provide deterministic regression coverage and rendered visual review for the approved layout across laptop, desktop and phone. No live Factory mutations or unrelated golden updates.

Factory predecessors — 09. Base `main` at `b3b1d41ab` plus merged prerequisites.
Use the [supervisor design](../design.md) in `docs/marshal-supervisor/`.
Keep existing host-qualified identities, capability checks, freshness and route semantics.
Use Ember components. Keep wire types behind the model boundary. Tests use fake clients
and clocks. Never dispatch against a real daemon during verification.
Run commands from repository root. Commit each task after its checks pass.

## Task 1: Exercise all four journeys in one fixture

Depends on: none

**Files**

- `app/test/support/screens.dart`
- `app/test/ui/marshal_supervision_flow_test.dart`
- `app/test/gallery_test.dart`
- `app/test/goldens/`

**Regression cases**

Run the four journeys with pointer and keyboard. Assert deep-link reload, draft survival, selected owner and versions in fake calls, one answer decrement, partial results, no unintended worker command, recovered panel focus and unchanged global destinations.

**Steps**

1. Create marshal_supervision_flow_test.dart.
2. Register separate screens containing “Marshal supervisor” for check-in, nine-plan proposal, blocked PR with worker and empty entry.
3. Use fake clocks, clients and stores.
4. Show 5 of 8 occupied across two hosts, three attention items, four projects, the dependency fixture 01→03, {02,03,04}→05, 05→06→07→08→09 and a separate failing PR with two dependents.
5. Include ready, loading, empty, stale, unavailable and error.
6. Register a partial approval, an offline owner, an observed link and stopped conversation.
7. Update only inspected affected Linux goldens.

**Verify**

```sh
cd app && flutter test test/ui/marshal_supervision_flow_test.dart test/gallery_test.dart
```

The named tests must pass with the regression cases above.

## Task 2: Inspect the rendered screens and verify integration

Depends on: 1

**Files**

- `app/test/support/screens.dart`
- `app/test/ui/marshal_supervision_flow_test.dart`

**Regression cases**

Confirm a reviewer can identify the blocker and affected work, distinguish plan approval from actual dispatch and return from worker drill with the same unsent message. Record unavailable checks as incomplete.

**Steps**

1. Render all four cases and open the PNGs with image tooling.
2. At 1440×900 expect roughly 240 px navigation, 720 px maximum reading width and 400 px management panel.
3. At 1280×800 keep chat, active work and attention usable.
4. At 390 px verify one sheet, wrapped step names, safe keyboard insets and a reachable composer.
5. Test enlarged text, focus order, screen-reader labels, non-color state cues and dark/light contrast.
6. Include rendered paths and explicit observations in the work item.
7. Fix fixture omissions here and require product regressions to be corrected before acceptance.

**Verify**

```sh
for theme in light dark; do
  UI_SHOTS_CASES=all UI_SHOTS_WIDTHS=390,1440 UI_SHOTS_HEIGHT=900 UI_SHOTS_BRIGHTNESS="$theme" scripts/ui-shots.sh "Marshal supervisor" || exit 1
  UI_SHOTS_CASES=all UI_SHOTS_WIDTHS=1280 UI_SHOTS_HEIGHT=800 UI_SHOTS_BRIGHTNESS="$theme" scripts/ui-shots.sh "Marshal supervisor" || exit 1
done
scripts/test.sh full && (
  cd app && flutter analyze && flutter test &&
  flutter build web --wasm --web-content-hash --base-href / --no-web-resources-cdn --output ../share/marshal/studio
)
```

The named tests must pass with the regression cases above.

**Integration**

Format edited Dart files. Run `cd app && flutter analyze && flutter test` and resolve
regressions in this scope. For UI changes also render the affected registered screens
using `scripts/ui-shots.sh` from the repository root and inspect the PNGs. Record
commands, outcomes and any verification limitations in the work item.
