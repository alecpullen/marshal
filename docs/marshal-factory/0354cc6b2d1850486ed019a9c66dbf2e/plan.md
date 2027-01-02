# One gallery picture for each section: plan

**Goal:** two pieces of work that change different components no longer conflict on a gallery picture.
**Spec:** `docs/gallery-section-pictures/feature-spec.md`
**Factory key:** `gallery-section-pictures`
**Needs:** `thread-thinking` (it changes the gallery and its whole-page pictures)
**Base commit:** `8dba4d0a2b0251ce290d77b58585ef1332dce16a`, plus the pull requests of `thread-progress` and `thread-thinking`
**Non-goals:** no change to a kit component; no rewriting of git history; the pictures stay pinned to Linux.

**Assumptions, verified at the base:**

- `_section(String name, List<Widget> specimens)` in `app/lib/src/ui/gallery/gallery.dart` returns a list: `Label(name)`, a gap of `Space.s12`, the specimens `Space.s12` apart, and a final gap of `Space.s32`. `_GalleryState.build` spreads about 85 of them into the children of a `PageBody`, which scrolls in a `SingleChildScrollView`, so every section is laid out at once.
- `app/test/gallery_test.dart` compares the whole page with `goldens/gallery_light.png` and `goldens/gallery_dark.png`, in the test `the gallery matches its $name golden`. `_pumpGallery` with `fullHeight` makes the window as tall as the page, and with `hoverGrip` hovers the row keyed `gallery-grip-row`, which one section draws.
- The menu and sheet pictures come from a separate test and do not depend on the sections.
- `matchesGoldenFile` captures the nearest `RepaintBoundary` at or above the widget it is given. A section has no background of its own, so without one its picture is transparent.

Read `docs/studio-flutter/design-system.md` before any file under `app/lib/src/ui/`. Commit each task with the subject `gallery-section-pictures: task N — <title>` and the trailer `Plan-step: N`.

## Contracts

```dart
// app/lib/src/ui/gallery/gallery.dart

/// The file-name form of a gallery section's [name]: lower case, with every run
/// of characters other than letters and digits as one hyphen, and none at
/// either end. 'RowMotion, Announcer' is 'rowmotion-announcer'.
String gallerySlug(String name);

/// One section of the gallery: its label and its specimens on the page's own
/// background, in a boundary that is pictured by itself.
class GallerySection extends StatelessWidget {
  const GallerySection({super.key, required this.name, required this.specimens});

  final String name;
  final List<Widget> specimens;

  /// The key of the boundary a test pictures.
  static Key pictureKey(String name) =>
      ValueKey('gallery-section-${gallerySlug(name)}');
}
```

## Task 1: Draw each section in its own boundary

**Goal:** R1's names and R6.
**Files:** `app/lib/src/ui/gallery/gallery.dart`, `app/test/gallery_section_test.dart` (new).

**Steps:**

1. Add `gallerySlug` and `GallerySection`. The section builds a `RepaintBoundary` with `pictureKey(name)`, holding a `ColoredBox` in `Ember.of(context).bg`, holding a `Column` with the label, the gaps and the specimens exactly as `_section` lays them out now. The final `Space.s32` gap stays outside the boundary.
2. Make `_section` return a list with that one `GallerySection` followed by the gap, so its callers do not change.
3. Give the `Column` the cross-axis alignment that `PageBody._scroll` gives its children, so every specimen keeps the width and position it has now.

**Tests** in `gallery_section_test.dart`:

- `a section's file name is its words joined by hyphens`: 'RowMotion, Announcer', 'Factory Floor' and 'Btn'.
- `every section has its own file name`: pumps the gallery and expects the slugs of all `GallerySection` widgets to be unique, with none empty.

**Verify:** `cd app && flutter test test/gallery_section_test.dart` and then, on Linux and before any picture is regenerated, `cd app && flutter test test/gallery_test.dart`. The second must pass against the old whole-page pictures: that is the proof of R6. If it differs, correct the layout, not the picture.

## Task 2: Picture each section

**Goal:** R1 to R5.
**Files:** `app/test/gallery_test.dart`, `app/test/goldens/gallery/*.png` (new), `app/test/goldens/gallery_light.png` and `app/test/goldens/gallery_dark.png` (deleted).

**Steps:**

1. Replace the body of `the gallery matches its $name golden`. Pump once with `fullHeight` and `hoverGrip`, then for each `GallerySection` compare `find.byKey(GallerySection.pictureKey(name))` with `goldens/gallery/<slug>_<light|dark>.png`. Catch the `TestFailure` of each comparison, and fail at the end with one message that names every section that differed.
2. Add the test `every gallery picture belongs to a section`. It lists `test/goldens/gallery/`, and expects exactly one light and one dark file for every section and no other file. It reads names only, so it runs on every computer; do not skip it off Linux.
3. Delete the two whole-page pictures, and generate the new ones on Linux with `flutter test --update-goldens test/gallery_test.dart`.
4. Update the comment at the top of the file: what is pictured, and that a renamed or removed section's old files must be deleted by hand.

**Tests:** the two above. Check them once by hand: change one component's padding, see that only its sections are named, and undo it; add a stray file to the folder, see the second test fail, and remove it.

**Verify:** `cd app && flutter test test/gallery_test.dart test/gallery_section_test.dart`

## Task 3: Say it where people look

**Goal:** the documents describe the new pictures.
**Files:** `docs/studio-flutter/design-system.md`, `AGENTS.md`, `.marshal/skills/marshal-building-screens.md`.

**Steps:**

1. In section 10 of the design system, step 3 (*Add it to the kit, to the gallery, and to the goldens*), add that each section has its own two pictures, and that a change regenerates only the sections it touched.
2. In section 11, change the `gallery_test.dart` row to: a kit component is missing from the gallery, a section's picture differs in light or dark, or a picture belongs to no section.
3. In `AGENTS.md`, in the paragraph on the gallery goldens, add one sentence: each gallery section has its own light and dark picture under `app/test/goldens/gallery/`.
4. In the skill, beside the command that regenerates the pictures, add: commit only the files of the sections you changed; if others changed too, find out why first.

**Verify:** `git grep -n 'gallery_light\|gallery_dark' -- app AGENTS.md .marshal docs/studio-flutter` finds nothing outside dated plans and past specs.

## Final verification

```bash
cd app && dart format --output=none --set-exit-if-changed lib test
cd app && flutter analyze
cd app && flutter test test/gallery_test.dart test/gallery_section_test.dart test/design_rules_test.dart test/tooltips_test.dart test/states_test.dart
```

**Integration note:** work that is open when this merges and still changes the whole-page pictures conflicts on them once. Its repair is to delete both files and regenerate the sections it changed.
