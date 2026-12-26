# The Marshal page opens on Factory watch — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Factory key** `marshal-opens-on-watch`
**Base commit:** `main` at `b0e13da9c41a21d1447c27f3862156a452a254ad`. Every anchor was checked there.
**Skill:** `marshal-writing-plans`

## Goal

`/marshal` is Factory watch at every width, and a phone has a one-tap *New thread* and a way to its threads (W1–W7).

## Non-goals

How a transcript loads or scrolls (`transcript-light-touch`, `transcript-opens-fast`), what Factory watch says, the thread
page's body, and any daemon or wire change.

## Assumptions (verified at the base)

- Read `docs/studio-flutter/design-system.md` first: §5, §8, §9, "Navigation", "The top bar above every page", §10.
- `TalkPlaceHost` (`app/lib/src/ui/places/talk_place.dart`) draws the page. For the bare place it reads `talkLastOpenKey`
  when there is room for two columns, and otherwise draws `TalkList` alone.
- `Place.marshal()` is the bare place. `Place.marshal(host: h)` is that host's watch. `TalkList` marks its watch row
  selected only when the place has a host or a draft.
- `PhoneTabs.isRoot` already says the bare place is the tab's own page, so the tab bar is drawn and no way back is.
- `parsePlace` reads `/marshal/<one part>` as a task id, except `thread`. Task ids are 32 hex digits, so a new reserved
  word cannot collide with one.
- `MarshalBar` titles Factory watch "Marshal". On a phone its status sentence and menu are a second line.
- A phone's *New* is a `NewButton`: a plus opening `phoneNewChoices` from the `NewScope` the shell sets. `TopBar` draws it
  last on the title's row, and `LargeTitleScaffold` does in its own.
- `GaugeButton` has `iconOnly`; `InferenceButton` passes it through.
- `talkStatus(thread)` gives `Status.needsYou` for a thread that waits for the person.

## Contracts

`app/lib/src/model/place.dart`:

```dart
/// The word after `/marshal` that names the list of threads.
const marshalThreadsSegment = 'threads';

/// The list of threads as a page of its own (`/marshal/threads`), for a window
/// with no room for it beside what is open. Where there is room it is the bare
/// place, whose list is already on screen.
const Place.threads();

/// Whether this is [Place.threads].
final bool threadList;
```

`app/lib/src/ui/kit/new_button.dart`:

```dart
/// A phone's New where one thing is by far the likeliest: it starts that thing
/// at once, with no menu.
@immutable
class NewDirect {
  const NewDirect(this.label, {required this.onTap, this.words = false});

  /// "New thread": the button's words, or its tooltip when only a plus fits.
  final String label;
  final VoidCallback onTap;

  /// Draws [label] beside the plus.
  final bool words;
}
```

`NewScope` gains `final NewDirect? direct;` with `static NewDirect? directOf(BuildContext context)`. Where it is set,
`TopBar` draws it in the `NewButton`'s place: a `Btn` with a plus when `words`, otherwise an `IconBtn`. When the title
would have less than `Space.s32 * 4` left, a button with words is drawn as the plus.

`app/lib/src/ui/marshal/talk_list.dart`:

```dart
/// How many open threads wait for the person, over every host.
int talksWaiting(ThreadsModel threads);
```

## Task 1: The bare place is Factory watch

**Goal:** Marshal opens on Factory watch at every width, and the list has an address (W1, W2, W7).

**Files:** `app/lib/src/model/place.dart`, `app/lib/src/model/phone_tabs.dart`,
`app/lib/src/ui/places/talk_place.dart`, `app/lib/src/ui/marshal/talk_list.dart`, `app/lib/src/ui/shell/shell.dart`,
`app/test/model/place_test.dart`, `app/test/model/phone_tabs_test.dart`,
`app/test/ui/shell/marshal_opens_test.dart` (new).

**Steps**
1. Add `Place.threads`, its field in equality, `hashCode` and `pageOf`, and both directions of the address. It is not a
   root: on a phone it is pushed on the Marshal tab, whose way back is "Marshal".
2. In `TalkPlaceHost`, the bare place shows `watch(Place.marshal(host: watchHost))` at every width. The address stays
   `/marshal`. `Place.threads()` shows the list alone where there is no room for two columns, and the bare place where
   there is.
3. Delete `talkLastOpenKey` with its read and write. The stored value is left where it is, unread.
4. `TalkList` marks Factory watch selected for the bare place too.
5. In the shell, a thread's path part *Marshal* keeps going to the bare place. Update the comments in `place.dart` and
   `shell.dart` that say the bare place restores the last talk.
6. When `watchHost` is empty, because no host has answered yet, draw the same state the watch page draws for no host.

**Tests**
- `marshal opens on factory watch at 390, 800 and 1440`
- `a wide window lists the threads beside it, with factory watch selected`
- `opening marshal after a thread opens factory watch`: at 1440, from another page.
- `a phone's marshal tab comes back to the thread it was left on, and a second press goes to factory watch`
- `the threads address opens the list on a phone and the page on a desktop`
- `the threads address is read back as it was written`
- `a link to a thread opens the thread`
- `a phone's marshal page has the tab bar and no way back`

**Verify:** `cd app && flutter test test/model test/ui/shell test/ui/routing && flutter analyze`

**Commit:** `Marshal opens on watch 1: the page opens on Factory watch` · `Plan-step: 1`

## Task 2: New thread, Threads and readable titles on a phone

**Goal:** the phone's bar has what the list used to offer (W3–W6).

**Files:** `docs/studio-flutter/design-system.md`, `app/lib/src/ui/kit/new_button.dart`,
`app/lib/src/ui/kit/top_bar.dart`, `app/lib/src/ui/marshal/marshal_place.dart`, `app/lib/src/ui/marshal/talk_page.dart`,
`app/lib/src/ui/marshal/talk_list.dart`, `app/lib/src/ui/shell/shell.dart`,
`app/lib/src/ui/inference/inference_button.dart`, `app/lib/src/ui/gallery/gallery.dart`, the goldens,
`app/test/ui/shell/marshal_phone_bar_test.dart` (new), `app/test/ui/shell/new_work_test.dart`,
`app/test/support/talk_screens.dart`.

**Steps**
1. Design system first: the `NewButton`, `NewScope` row, the "phone's *New*" paragraph (Marshal's pages start a thread at
   once), and the "Marshal opens on its list of threads" line. Add gallery cases for both forms, then the goldens on Linux.
2. The shell sets `NewScope.direct` on every Marshal page of a window without room for two columns: with words on Factory
   watch and the list, a plus on a thread, an earlier talk and a thread's documents. It calls `_barNewThread`. A page for a
   thread not started yet has none. Where threads are not available, nothing changes.
3. The title of Factory watch is "Factory watch" at every width. Its status line and menu stay under it on a phone.
4. The *Threads* button: an `IconBtn` with `Glyphs.chat_bubble_2`, tooltip "Threads", and the bar's own badge with
   `talksWaiting` while it is over zero, when the tooltip says "Threads · 1 waits for you". It goes to `Place.threads()`.
   It is on Factory watch only, and only where the list is not beside it.
5. The list as a page is titled "Threads", and its rows keep their form. Its empty state keeps its *New thread*.
6. On Marshal's phone pages the usage button is `iconOnly`, with its warning as the dot and in the tooltip.
7. Search, usage, Threads and New fit beside the title at 390 and at 320, and at twice the text size. When they do not,
   the words of *New thread* go first.

**Tests**
- `one tap on New thread starts a thread, with no menu`
- `an open thread has a plus that starts another`
- `the threads button opens the list, and back returns to factory watch`
- `the threads button counts the threads that wait`
- `a wide window has neither button`
- `a thread's title is readable beside a usage warning at 390`: "Card pricing metrics" is not cut.
- `the usage icon still opens its panel and says its warning`
- `every other phone page keeps its New menu`

**Verify:** `cd app && flutter test test/kit test/ui/shell test/ui/marshal test/gallery_test.dart test/tooltips_test.dart test/states_test.dart test/design_rules_test.dart`

**Commit:** `Marshal opens on watch 2: New thread and Threads on a phone` · `Plan-step: 2`

## Final verification

```bash
cd app && dart format --output=none --set-exit-if-changed lib test && flutter analyze && flutter test
UI_SHOTS_WIDTHS=390,1440 UI_SHOTS_BRIGHTNESS=both scripts/ui-shots.sh marshal
```

Compare the phone's three pages with `docs/marshal-opens-on-watch/marshal-phone.png`, and commit the spec and picture with
the work. `overflow_test.dart` is long: leave it to CI when the time runs short, and say so.

## Integration note

Only the Studio changes. `/marshal` links open Factory watch instead of the last talk. The preference `marshal-last` stays
in storage unread.
