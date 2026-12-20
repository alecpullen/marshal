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
