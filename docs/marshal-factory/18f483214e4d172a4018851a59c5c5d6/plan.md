# Work says something about a provider only when something is wrong: implementation plan

**Goal.** A healthy factory shows no health box and a line that says only "Running".

**Spec.** `docs/quiet-factory-health/feature-spec.md` (Q1 to Q5).

**Base commit.** `bde0e14d5` on `main`.

**Non-goals.** The bridge's health answer, the usage menu, item rows, any wire type.

**Assumptions.**

- `factoryHealthRows` in `app/lib/src/model/floor_model.dart` adds a row for each entry of `health.providerPools` that has
  turns reserved, a cap or a wait, and a row for each entry of `health.providerPauses` still in force.
- `_healthSection` in `app/lib/src/ui/floor/floor_screen.dart` draws nothing when there are no rows, so it needs no change.
- `FloorHealthBar` in `app/lib/src/ui/floor/floor_list.dart` draws the lanes and the idle slots.
- `QueueModel.idleSlots` has one reader, `work_place.dart`, which passes it to `floorHealthLine`.

## Contracts

```dart
// app/lib/src/model/provider_words.dart — the doc comment gains its last sentence:

/// A provider's name as a person reads it: the configuration's `ollama-cloud`
/// is "Ollama Cloud". A name that is a web address loses its ending:
/// `openscale.so` is "Openscale".
String providerDisplayName(String provider)
```

`FloorHealthLine.idleSlots`, `floorHealthLine`'s `idleSlots` parameter and `QueueModel.idleSlots` are removed. The
contract's own `idleSlots` stays.

## Task 1 — Quiet when healthy

**Goal.** Q1 to Q5.

**Files.** `app/lib/src/model/floor_model.dart`, `app/lib/src/model/provider_words.dart`,
`app/lib/src/model/floor_list_model.dart`, `app/lib/src/model/queue_model.dart`,
`app/lib/src/ui/floor/floor_list.dart`, `app/lib/src/ui/places/work_place.dart`,
`app/test/model/floor_model_test.dart`, `app/test/ui/floor/floor_list_test.dart`,
`app/test/ui/floor/work_list_test.dart`.

**Steps.**

1. In `factoryHealthRows`, the provider pools' loop adds a row only for a wait that is still in force (`retryAt` after
   `now`), and not when a pause row for the same provider was added. The row's description is
   `Waiting until <localClockLabel> before it takes more work`, and its value is `waiting`. The reserved, in-flight and
   `full` wording goes, with the variables only it used. Rewrite the comment above the loop to say this.
2. In `providerDisplayName`, before splitting: a name that matches
   `^[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}$` loses its last dot and what follows. Nothing else changes, so a name
   with a version in it, such as `qwen3.5`, is kept.
3. In `FloorHealthBar`, draw `All <lanes> lanes busy` when `lanes` is above zero and `lanesBusy` is at least `lanes`, in
   the style the lanes have now. Otherwise draw nothing about lanes. Remove the idle slots text, then the three
   `idleSlots` members named above, and the sentences about them in the doc comments. The class comment says what the
   line shows now.

**Tests.** Update the existing tests that expect the old wording, keeping one behaviour each:

- `a provider with work adds no row`, with one place of six taken
- `a provider with every place taken adds no row`
- `a wait names when it lifts and fades when it passes`
- `a paused provider that also waits has one row`, the pause's
- `an unreadable request count adds no row`
- `a web address loses its ending, and a version does not`: `openscale.so`, `ollama-cloud`, `qwen3.5`
- in `floor_list_test.dart`: `the health line is quiet about free lanes` and `the health line says when every lane is busy`
- remove the two tests about idle slots

**Verify.** In `app/`: the tests in the three files above, `flutter analyze`, and `dart format` on the changed files.

**Commit.** `Quiet factory health: Task 1 — quiet when healthy`, ending with the line `Plan-step: 1`

## Final verification

- in `app/`: `dart format lib test`, `flutter analyze` and the app's tests
- `git diff --check`

**Integration note.** No setting, bridge code or wire type changes. The Studio needs a rebuild to show it.
