# Marshal page 2: the page opens on what you were doing

**Goal:** coming to the Marshal page shows the last thread if it is recent, and a new thread otherwise.
**Spec:** `docs/marshal-page/feature-spec.md`, P1 to P5
**Factory key:** `marshal-page-2`
**Needs:** the item "Threads: always say what is happening", which changes the same pages
**Base commit:** `7deb48668b4c18d0255c7199e4d7c23ce2f33b33`
**Non-goals:** the Factory watch box; the rows; how a thread looks; a setting for the 30 minutes.

**Approved pictures:** `return-wide`, `later-wide`, `return-phone`, `later-phone`, `list-phone`. They show which page opens. Keep the Studio's present top bar, thread page and new thread page: the pictures simplify those.

**Assumptions, verified at the base:**

- `/marshal` with nothing after it is the bare place (`TalkPlaceHost._bare`, `app/lib/src/ui/places/talk_place.dart`). It draws Factory watch. `Place.marshal(host: …)` names Factory watch on a host, and is not bare.
- `Place.talk()` is a new thread, `Place.talk(host:, id:)` a thread, and `Place.threads()` the list as a page.
- `_movedToTalk` in `app/lib/src/ui/shell/shell.dart` already replaces a place by another without a step in the browser's history. This plan uses the same way.
- `PhoneTabs` (`app/lib/src/model/phone_tabs.dart`) keeps a stack of pages per tab. The Marshal tab's own page is the bare place.
- `TalkDesk` holds the threads, and `readPreference` and `writePreference`, which keep values on this device.

Commit each task with the subject `marshal-page-2: task N — <title>` and the trailer `Plan-step: N`.

## Contracts

```dart
// app/lib/src/model/marshal_return.dart (new)

/// How long after the person left it a thread is still what they were doing.
const marshalReturnAfter = Duration(minutes: 30);

/// The last page the Marshal page showed on this device, and when the person was last on it.
@immutable
class MarshalLast {
  const MarshalLast({required this.place, required this.at});
  final Place place; // a thread, Factory watch on a host, or a new thread
  final DateTime at;
}

/// Decides what the Marshal page opens on (marshal-page P1 to P4).
class MarshalReturn {
  MarshalReturn({
    required ThreadsModel threads,
    required DateTime Function() now,
    String? Function(String key)? read,
    void Function(String key, String value)? write,
  });

  /// Remembers that [place] is on screen now. A place outside Marshal, an old
  /// conversation and the list itself are not remembered.
  void seen(Place place);

  /// Where the bare place goes, or null while the threads that decide it are
  /// still being read.
  Place? destination();
}
```

`TalkDesk` gains `late final MarshalReturn returning`.

## Task 1: The rule

**Goal:** one tested class decides, and nothing else knows the rule.
**Files:** `app/lib/src/model/marshal_return.dart`, `app/lib/src/model/talk_desk.dart`, `app/test/model/marshal_return_test.dart`.

**Steps:**

1. Keep the last page under the preference `marshal-last` as JSON: `host`, `thread` (absent for Factory watch), `new`, `at`. A value that cannot be read counts as none.
2. `destination()` answers, in this order:
   1. No last page, or a new thread: `Place.talk()`.
   2. Factory watch: its place when `at` is less than 30 minutes ago, else `Place.talk()`.
   3. A thread that was read and is closed or missing: `Place.talk()`.
   4. A thread seen less than 30 minutes ago: that thread, also while the threads are being read.
   5. A thread seen longer ago: null while `threads.loading`. Then the thread if its `activeAt` is less than 30 minutes ago or its state is `threadWorking`, else `Place.talk()`.
   6. A thread whose host failed to answer: `Place.talk()`.
3. Expose it on `TalkDesk`.

**Tests:** `marshal_return_test.dart`, one test for each line of step 2, one for a broken stored value, and one that `seen` ignores the list and other places.

**Verify:** `cd app && flutter test test/model/marshal_return_test.dart test/boundary_test.dart`

## Task 2: The shell goes there

**Goal:** the bare place never stays on screen, on any width.
**Files:** `app/lib/src/ui/shell/shell.dart`, `app/lib/src/ui/places/talk_place.dart`, `app/lib/src/model/phone_tabs.dart`, `app/lib/src/model/place.dart` (doc comments only), `app/test/model/phone_tabs_test.dart`, `app/test/ui/shell/marshal_return_test.dart`.

**Steps:**

1. Where the shell calls `_movedToTalk`, resolve the bare place the same way: replace it by `destination()`, with no step in the history. While that is null, `TalkPlaceHost` draws the list, where it fits, beside `StateMessage.loading`. The shell asks again when the threads change.
2. On a window with room for both, `Place.threads()` resolves as the bare place does, since the list is always there. On a narrow one it stays the list.
3. Call `seen` when a Marshal place is shown, once a minute while it stays on screen, when it is left, and when the window is hidden.
4. Remove `bare` and `onWatch` from `TalkPlaceHost`. The selected row follows the place.
5. In `PhoneTabs`, make `Place.threads()` the Marshal tab's own page. Never put the bare place in a stack. `destination(PhoneTab.marshal)` is the bare place when another tab is on screen, so the rule decides, and the list when Marshal is. Back from a thread then opens the list.
6. The top bar's *Marshal* before a thread's title goes to `Place.threads()`.

Nothing else may change what is on screen: a thread that finishes or fails, or the clock passing 30 minutes, leaves the page alone.

**Tests:**

- In `marshal_return_test.dart` of the shell: coming back within the time opens the thread; later opens a new thread; a working thread opens after an hour; a link to another thread wins; the page stays put while the clock passes 30 minutes; text typed for a new thread is still there; Back in the browser does not land on the bare place.
- In `phone_tabs_test.dart`: pressing Marshal from another tab, pressing it again, and Back from a thread.
- Change the present tests that expect `/marshal` to draw Factory watch so they open `Place.marshal(host: …)`, and add none that skip the rule.

**Verify:** `cd app && flutter test test/model/phone_tabs_test.dart test/ui/shell test/ui/talk test/ui/marshal_place_test.dart`

## Task 3: The documents

**Goal:** the specs say what the page now does.
**Files:** `docs/marshal-threads/feature-spec.md`, `docs/studio-flutter/design-system.md`, `app/test/support/screens.dart`.

**Steps:**

1. Replace T14 in the threads spec: "**Opening Marshal** shows the last page open on this device when it is less than 30 minutes old, and a new thread otherwise."
2. In the design system's section on the phone's pages, replace "**Marshal** opens on Factory watch" with the same rule, and say that its tab pressed again and Back open the list.
3. Register the page while it waits for the threads as a screen fixture, at both widths.

**Verify:** `cd app && flutter test test/states_test.dart test/tooltips_test.dart test/design_rules_test.dart`

## Final verification

```bash
cd app && flutter analyze && flutter test --exclude-tags browser
```

Render `/marshal` on a wide window and a phone, in light and dark, for a recent thread and for none. Compare them with the approved pictures.

**Integration note:** the preference is new. A device without one opens a new thread the first time.
