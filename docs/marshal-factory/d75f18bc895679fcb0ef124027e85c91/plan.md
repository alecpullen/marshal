# R7 — The command palette and list keys

**Goal.** ⌘K opens one palette, from anywhere, that finds:
- every place;
- every visible item;
- every action the current item admits.

Now's and Work's lists can be driven from the keyboard.

**Non-goals.**
- Full-text search of transcripts. The sidebar's existing search, if any,
  keeps that job: the palette lists it as an entry, "Search conversations
  for …".
- Phone gestures. The palette is the phone's search button (R5 hid it until
  now).

**Assumptions.** R0 (`CommandPalette`) and R2 (Now) are merged. R4 and R5
may or may not be; each step below says what to do in either case. Anchors
checked on `main` `f7444ecb0`, in `ui/shell/keys.dart`:
- the intents `NewWorkIntent`, `GoFloorIntent`, `GoOverviewIntent`,
  `GoInboxIntent`, `GoPullsIntent` and `FocusSearchIntent`;
- ⌘K focuses the sidebar's search;
- the tests are in `test/ui/shell/keys_test.dart`.

**Spec:** `../design.md` §9.3 (`CommandPalette`), `../README.md` (R7).
**Visual rules:** `README.md`. There is no mockup for the palette. It uses
the kit piece R0 specified and the look of the desktop Now mockup's search
field (`desktop-now-stopped.png`, at the top of the sidebar).

## Contracts

```dart
// ui/palette/palette_entries.dart
/// Every entry the palette offers at this moment, in group order:
/// Actions (for the selected item), Items (visible on Now and Work),
/// Places, then "Search conversations for …".
List<PaletteEntry> paletteEntries(BuildContext context, {
    required StudioServices services,
    required Place current,
    NowEntry? selected});

// ui/shell/keys.dart
class OpenPaletteIntent extends Intent { const OpenPaletteIntent(); }
class NextRowIntent extends Intent { const NextRowIntent(); }
class PreviousRowIntent extends Intent { const PreviousRowIntent(); }
class OpenRowIntent extends Intent { const OpenRowIntent(); }
class CloseDetailIntent extends Intent { const CloseDetailIntent(); }
class PrimaryActionIntent extends Intent { const PrimaryActionIntent(); }
```

## Task 1: Palette entries

**Goal.** One function lists what the palette can do now.

**Files.** `ui/palette/palette_entries.dart` (new),
`test/ui/palette/palette_entries_test.dart` (new).

**Steps.**
1. **Places:** Now, Work, Pull requests, Conversations, Marshal,
   Automations, Library, every Settings section (by name), and each
   project.
   - The subtitle is the path.
   - Shortcuts: ⌘1 Now, ⌘2 Work, ⌘3 Pull requests.
2. **Items:** every `NowEntry` from `nowGroups`, plus Work's queued items
   when R4 is merged.
   - The title is the item's title, and the subtitle is its group and
     sentence.
   - Running one opens the item.
3. **Actions:** when an item is selected, every action its row or page
   admits.
   - Answers come first, then retries, then everything under `⋯`.
   - The titles are the button labels, with the item named in the subtitle.
   - A destructive action (`AskAction.destructive`, from R5; if R5 is not
     merged, add the field here) runs its existing confirmation. The palette
     never skips one.
4. **Last:** "New work item" (⌘N), and "Search conversations for …", which
   opens the existing search with the query.

**Tests.** *places are always listed*; *a selected item's actions come
first*; *items carry their sentence*; *a destructive action still confirms*;
*settings sections are findable by name*.

**Verify.** `flutter test test/ui/palette/`.

## Task 2: ⌘K opens it

**Goal.** ⌘K (Ctrl+K off macOS) opens the palette over any place, including
from inside a text field. The phone's search button opens it too.

**Files.** `ui/shell/keys.dart`, `ui/shell/frame.dart`,
`ui/now/now_place.dart` (the phone's search button), `test/ui/shell/keys_test.dart`.

**Steps.**
1. Replace `FocusSearchIntent` on ⌘K with `OpenPaletteIntent`. The action
   shows `CommandPalette(entries: paletteEntries(...))` as a modal over the
   current place, and focus returns where it was on close.
2. ⌘1 to ⌘3 follow task 1's shortcuts, with ⌘2 opening Work (or the Floor,
   before R4).
3. Remove the sidebar's search field if it only did what the palette now
   does. Keep it if it also searches conversations, and give it a "⌘K"
   hint.
4. On a phone, show R5's hidden search button. It opens the palette as a
   full-screen sheet.

**Tests.** *⌘K opens the palette from a text field*; *escape returns focus*;
*the phone's search opens the palette*; *⌘2 opens work*.

**Check.** Render a new registry case, `palette · an item selected`, at
1440 and 390. Is the palette centred over a dimmed page at 1440, and full
screen at 390? Are the actions listed first?

**Verify.** `flutter test test/ui/shell/ test/tooltips_test.dart`.

## Task 3: List keys on Now and Work

**Goal.** When a list has focus and no text field does:
- `j` / `↓` and `k` / `↑` move the selection;
- `Enter` opens the full page;
- `Esc` closes the detail pane;
- `a` runs the selected row's primary action, when it is not destructive.

**Files.** `ui/shell/keys.dart`, `ui/now/now_list.dart`,
`ui/floor/floor_list.dart` (if R4 is merged), `test/ui/now/now_keys_test.dart`
(new).

**Steps.**
1. Bind the intents in a `Shortcuts` around each list. They fire only when
   the list's `Focus` holds the primary focus. A text field keeps its
   letters.
2. Moving the selection changes the URL as a click does, and scrolls the
   row into view (`Scrollable.ensureVisible`, `Motion.fast`).
3. `a` on a destructive or multi-choice row does nothing. A `Notice` says
   "Choose in the detail pane".

**Tests.** *j selects the next row and updates the URL*; *k at the top stays
put*; *enter opens the full page*; *escape closes the pane*; *a answers a
one-choice ask*; *a does not merge*; *letters typed in a field are not
shortcuts*.

**Verify.** `flutter test test/ui/now/ test/ui/shell/`.

## Task 4: Final verification

```bash
cd app && dart format --set-exit-if-changed lib test && flutter analyze && flutter test
UI_SHOTS_WIDTHS=1440,390 scripts/ui-shots.sh palette
```

The renders go to the lead. Then, in a served build, a person checks that ⌘K
works in Chrome and Safari. The browser's own ⌘K (the search bar in some
browsers) must be prevented only while the Studio has focus.


---

# Appendix A — the visual loop (from `docs/studio-redesign/plans/README.md`)

Paths in this plan such as `mockups/desktop-now-stopped.png` and `../design.md`
are relative to `docs/studio-redesign/`. The spec and mockups are committed on
branch `studio-redesign-spec` (PR #661). If your checkout lacks them, follow step 0 below.

## The visual loop: building towards a picture

The design was settled with mockups, and an executor must not redesign it.
Any task that changes what a screen looks like carries a **Reference**
section. Its executor works through the loop below.

### 0. Make sure the mockups are in your checkout

The mockups are committed in `docs/studio-redesign/mockups/`. If your
checkout predates that, because its base is a `main` from before the spec PR
merged, extract them into the gitignored `.marshal/` folder rather than into
`docs/`. That way they never end up in your commit:

```bash
test -f docs/studio-redesign/mockups/README.md || {
  git fetch origin studio-redesign-spec
  mkdir -p .marshal/mockups
  git archive origin/studio-redesign-spec docs/studio-redesign/mockups \
    | tar -x -C .marshal/mockups --strip-components=3
}
```

Then read every `mockups/<file>` in a plan as `.marshal/mockups/<file>`. The
spec itself (`design.md`, `architecture.md`) can be read the same way, with
`git show origin/studio-redesign-spec:docs/studio-redesign/design.md`.

### 1. Look at the target

Open each PNG the task names with `image.view`, for example
`image.view {"path": "docs/studio-redesign/mockups/desktop-now-stopped.png"}`.

The task also names the matching `.html` file. Read it for exact strings and
for which elements are grouped together. Measurements come from the task's
**Measurements** list, never from the HTML. The mockups were drawn at
today's type sizes, and Ember v3 is one step larger (see
`../mockups/README.md`).

If the model has no vision, `image.view` tells you so, or the image is
dropped. Then build from the **Measurements** list and the HTML alone, and
say so in the task's report.

### 2. Build

Use only the kit and tokens. The design-rule tests reject anything else.

### 3. Render your result

```bash
UI_SHOTS_WIDTHS=1440,390 scripts/ui-shots.sh "<screen name>"
```

The script prints the absolute path of each PNG it writes, named
`<screen>--ready--<width>px.png`. Open the ones for the widths the task names
with `image.view`.

### 4. Compare and fix

Put your render beside the mockup and go through the task's **Check** list
one item at a time. Each item is a yes/no question about the picture, for
example "Is the selected row's fill `selected`, with no border?". Fix every
*no*, then render again. Two rounds is normal. If you reach a fourth round,
stop and report the items that still fail.

### 5. Report

The task's report lists:
- the paths of the final PNGs;
- the mockup each one was compared with;
- each Check item, answered;
- anything that differs from the mockup on purpose, with the spec decision
  that requires it. The usual reasons are the v3 type step and D2's real
  wording.

### 6. A person looks

After the phase's last task, the lead (or the user) opens the final renders
beside the mockups. The subagent reviewers in
`.marshal/skills/marshal-reviewing-work.md` cannot see images, so this step
is the visual lane. A plan is not finished until it is done.

## What the pictures do not decide

- **Values**: type sizes, spacing, colours and radii come from `design.md`
  §9 and `tokens.dart`.
- **Words**: what each row and pane says comes from the bridge (D2). The
  mockups' text is sample data.
- **States the mockups do not show** (loading, empty, error, stale,
  unavailable): `StateMessage`, placed where the mockup puts content.

# Appendix B — the mockups (from `docs/studio-redesign/mockups/README.md`)

| File | Shows | Spec |
|---|---|---|
| `desktop-now-stopped.png` / `desktop-now.html` | Now at 1440: labelled sidebar with hosts, grouped list, the detail pane with a **stopped** item selected | D5, D6, D8–D10 |
| `desktop-now-question.png` | The same, with a **question** selected: the full question, both choices, *answer in your own words* | D10 |
| `desktop-now-approval.png` | The same, with an **approval** selected: the command excerpt and *Approve once* / *Deny* / *Always allow* | D10 |
| `desktop-work-item.png` / `desktop-work-item.html` | The work-item page at 1440, with the Work list on its left, the Why block, plan, agents and the property column | D11–D13 |
| `phone-now-list.png` / `phone-now-list.html` | Now on a phone in List mode: large title, grouped rows, inline answers, a row mid-swipe, the tab bar | D15–D17 |
| `phone-work-item.png` / `phone-work-item.html` | The phone item page: Why, plan, properties, the pinned action bar | D18 |
| `phone-now-triage.png` / `phone-now-triage.html` | Now in Triage mode: one card with answers in thumb reach, *Up next*, the one-line strip | D19, D20 |
| `phone-triage-stopped.png` / `phone-triage-stopped.html` | A stopped item as a deck card, with its actions | D20 |

## How a task uses them

**The mockup decides the layout. The spec and the tokens decide the values.**

The mockup decides where things are: what is shown, in what order and
grouping, which text is loud and which is quiet, and where the actions sit.

The spec's numbers win wherever the two differ: type sizes (`design.md` §9.1),
spacing (`Space`), colours (`Ember`), radii, and the touch-target minimum. The
mockups were drawn at today's type sizes, one step smaller than Ember v3.

Never copy a number out of the HTML into Dart. Find the token it corresponds
to. When none does, the kit lacks something: extend the design system
(design-system §10), don't hard-code it.

Data in the mockups is made up. The real screen shows the bridge's words
(`design.md` D2).

Some states have no mockup: an empty Now, a loading pane, Triage's "All
clear". For those, follow the spec and the visual language of the nearest
mockup. Do not invent a new pattern.
