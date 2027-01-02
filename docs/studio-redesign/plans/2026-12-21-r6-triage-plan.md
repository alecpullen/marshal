# R6 — Triage and notifications

**Goal.** On a phone, everything that needs a person can be gone through one
card at a time (D19, D20):
- from *Go through N*;
- from Now's Triage mode;
- from a notification.

A notification can also answer a question or a safe approval, after the
phone is unlocked (D21).

**Non-goals.**
- Triage on desktop (design §12.3).
- Background answering without unlocking.
- iOS notifications: the Studio has no iOS push today
  (`client/push_io.dart` is Android-only), so D21's iOS part waits for one.

**Assumptions.** R5 is merged:
- the phone branches;
- Now's List mode with the *Go through N* slot;
- `TriageDeck` and `TriageCard` (R0).

Anchors checked on `main` `f7444ecb0`:
- `InboxModel` (`model/inbox_model.dart` 560), with `asks`, `AskState`
  (waiting, sending, failed) and `AskReceipt`;
- `PushDelivery` and `linkOf` (`model/device_push.dart`);
- `PushNotifications` and `AndroidPushAdapter`
  (`client/push_android_io.dart` 91, 212), where `show` passes
  `payload: delivery.url`;
- the bridge's `pushPayload` (`web/bridge/webpush.go` 638), with
  `title`, `body`, `url` and `tag`;
- the bridge's `notification`, which carries `Host`, `Ask` and `Occurrence`
  (`web/bridge/notify.go` 167).

**Spec:** `../design.md` §8.3–§8.4 (D19–D21), §12.2. **Visual rules:**
`README.md`.

## Reference

| Mockup | What it decides |
|---|---|
| `mockups/phone-now-triage.png` | Now in Triage mode: "Needs you · 1 of 4" with progress dots, one card (eyebrow, age, context, question at 20/600, body, primary *Drop it · recommended*, *Keep the shim*, then *Answer in words* and *Skip for now* side by side), *Up next* as three compact rows, the one-line strip, the tab bar |
| `mockups/phone-triage-stopped.png` | A stopped item as a card: the cause, its excerpt, its retry actions |
| `.html` files of each | Strings and element order |

## Contracts

```dart
// model/triage_model.dart
class TriageModel extends ChangeNotifier {
  TriageModel({required InboxModel inbox,
      required List<NowGroup> Function() groups});
  /// Needs you, then Stopped (D19), with skipped entries moved to the end.
  List<NowEntry> get deck;
  int get position;               // 0-based index into deck
  NowEntry? get current;
  String? get notice;             // "Answered on desktop", shown once
  void openAt(String host, String id);
  void next();
  void previous();
  void skip();                    // moves current to the end
  /// model AskAction (model/inbox_model.dart), not the kit's: import the
  /// model as `model` here as ui/factory/item_asks.dart does.
  Future<void> answer(model.AskAction action); // sending → leaves on stream drop
}

// model/place.dart: Place.triage({String? host, String? id}); path
// /now/triage?at=<host>/<id>.

// web/bridge/webpush.go (Go; bridge-internal, not in the contract)
type pushPayload struct {
    Title   string       `json:"title"`
    Body    string       `json:"body"`
    URL     string       `json:"url"`
    Tag     string       `json:"tag"`
    Host    string       `json:"host,omitempty"`
    Ask     string       `json:"ask,omitempty"`
    Actions []pushAction `json:"actions,omitempty"` // at most two
}
type pushAction struct {
    ID    string `json:"id"`    // the ask's choice or approval option ID
    Label string `json:"label"`
}
```

## Task 1: The bridge names the ask in a push

**Goal.** A push about an ask carries its host and ask ID. It also carries
up to two actions, when they are safe to offer.

**Files.** `web/bridge/webpush.go`, `web/bridge/webpush_test.go`.

**Steps.**
1. Extend `pushPayload` as in Contracts. In `deliverPush`, set `Host` and
   `Ask` from `job.body.Host` and `job.body.Ask`.
2. Fill `Actions` only for these cases:
   - a **question** with at most two choices: those choices;
   - an **approval** whose request offers *once* and *deny*, with
     *Approve once* and *Deny*. Leave it out when the request's permission
     rule is *always ask* (design §12.2).

     Find where the request's rule is known. Search the occurrence for the
     permission request's options in `occurrences.go`. If the bridge cannot
     tell that the rule is *always ask* for a request, send **no** actions
     for it. The safe side is none.
   - Nothing that discards, merges or is irreversible.
3. The web Studio's service worker ignores unknown fields, so no change is
   needed there.

**Tests.** `TestPushPayloadNamesTheAsk`;
`TestPushActionsForATwoChoiceQuestion`; `TestPushActionsNoneForAlwaysAsk`;
`TestPushActionsNoneWhenTheRuleIsUnknown`;
`TestPushActionsNoneForThreeChoices`.

**Verify.** `go test ./web/bridge/ -run Push` and `go vet ./web/...`.

## Task 2: The triage model

**Goal.** A model that holds the deck, its position, skips, live removals
and answers.

**Files.** `app/lib/src/model/triage_model.dart` (new),
`app/test/model/triage_model_test.dart` (new).

**Steps.**
1. The deck is `nowGroups(...)`'s Needs you entries, then its Stopped
   entries, rebuilt whenever `inbox` notifies.
   - A skipped entry is kept at the end by its key `(host, id)`.
   - When the current entry leaves the deck and this model did not answer
     it, set `notice` to "Answered elsewhere" (or "Answered on desktop" when
     the receipt names the desktop), and move to the entry that took its
     index.
   - A new ask joins at the end.
2. `answer` calls the same answer path the Inbox uses today (`InboxModel`'s
   answer method; find it by `AskState.sending`). The entry stays `sending`
   until the stream stops reporting it. Then the deck advances. On a
   refusal, the card comes back with the bridge's reason in `notice`.

**Tests.** *needs you comes before stopped*; *skip moves to the end*; *an
answer elsewhere removes the card with a notice*; *a new ask joins the end*;
*sending holds the card until the stream drops it*; *a refusal brings the card
back with the reason*; *openAt finds the card*.

**Verify.** `flutter test test/model/triage_model_test.dart`.

## Task 3: The deck place

**Goal.** `/now/triage` shows the deck: one card, the lip of the next, and
the answers within thumb reach.

**Files.** `ui/triage/triage_place.dart` (new), `model/place.dart`,
`ui/routing/router.dart`, `test/ui/triage/triage_place_test.dart` (new),
`test/support/screens.dart` (`triage`, `triage · stopped`, `triage · all
clear`, and the states).

**Reference.** `phone-now-triage.png` (the card) and
`phone-triage-stopped.png`.

**Measurements.**
- Header row:
  - back to Now (‹ *Now*, `accent`);
  - "1 of N · needs you" in `small`;
  - *Full item* at the right, which pushes the item page; Back returns to
    the deck at the same card.
- `TriageDeck` with the current entry as a `TriageCard`:
  - eyebrow: the ask's kind and source ("Question · implementer"), or
    "Stopped" for a stopped item;
  - context: item title · project;
  - title: the question or cause;
  - body: the ask's body, or the cause sentence;
  - detail: the excerpt in mono, at most 6 lines;
  - actions:
    - the primary at 52 high (`Sizes.primaryTouch` = 52; add it);
    - the other choices at 50;
    - *Answer in words* (opens a `Sheet` with a `Composer`) and *Skip for
      now* side by side at `Sizes.touch`.
- The answers sit in the lower half of the screen. When the card is short,
  the space goes above the card's actions, not below them.
- Horizontal swipe: left is `next`, right is `previous`, and neither
  dismisses. The card moves with `Motion.emphasized`.
- The `notice` shows as a one-line `Notice` above the card for 4 seconds.
- End of the deck: a `StateMessage` "All clear", one line of running and
  ready work, and *Back to Now*.

**Tests.** *the primary answer is in the lower half at 390×844*; *skip for
now moves on and keeps the card*; *swiping left shows the next card*; *full
item returns to the same card*; *all clear when the deck is empty*;
*answer in words opens the composer*.

**Check.** Render `triage` and `triage · stopped` at 390, and compare them
with the two mockups:
1. Is the question the largest text on the card?
2. Are the answers stacked in the lower half, with the primary filled?
3. Is there a lip of the next card under it?

**Verify.** `flutter test test/ui/triage/ test/overflow_test.dart
test/states_test.dart test/tooltips_test.dart`, then render and compare.

## Task 4: Now's Triage mode and *Go through N*

**Goal.** On a phone, Now can show the first card inline, with *Up next* and
the strip below it. *Go through N* opens the deck.

**Files.** `ui/now/now_place.dart`, `ui/now/now_list.dart`,
`test/ui/now/now_triage_mode_test.dart` (new). Add a preference key
`now.mode` (List or Triage), kept through `Preferences`.

**Reference.** `phone-now-triage.png`, the whole screen.

**Measurements.**
- A two-way `Segments` control under the title switches between List and
  Triage. The choice is remembered.
- In Triage mode, top to bottom:
  - "Needs you · 1 of N", with the dots;
  - the `TriageCard` (as in task 3, without the deck header);
  - a `label` *Up next*;
  - the next three entries as compact narrow `WorkRow`s, each with its kind
    at the right in its status colour;
  - one strip in a `card`-filled bar: "N running · N ready to merge ·
    <the first unhealthy host's state>" in `small`, with › at its right. It
    opens the List.
- *Go through N →* in List mode opens `/now/triage`.

**Tests.** *triage mode shows one card and up next*; *the strip opens the
list*; *the mode is remembered*; *go through opens the deck*.

**Check.** Render `now · triage mode` at 390. Compare it with
`phone-now-triage.png` region by region, top to bottom.

**Verify.** `flutter test test/ui/now/`, then render and compare.

## Task 5: Notification taps and actions on Android

**Goal.** Tapping a push opens the deck at its ask. A push with actions shows
them as buttons, which run only after the phone is unlocked.

**Files.** `app/lib/src/model/device_push.dart` (`PushDelivery` gains `host`,
`ask` and `actions`; `linkOf` returns `Place.triage(host:, id:)` when `ask`
is set), `app/lib/src/client/push_android_io.dart`, `app/test/model/device_push_test.dart`,
`app/test/client/push_android_test.dart`.

**Steps.**
1. Parse the new fields in `PushDelivery`'s decoder. A push without `ask`
   keeps today's link.
2. In `_LocalNotifications.show`, pass `AndroidNotificationDetails(actions:
   [...])`. Give each `AndroidNotificationAction(id, label,
   showsUserInterface: true)`. Showing the UI is what forces an unlock on
   a locked phone (D21).
   - The payload becomes JSON: `{url, host, ask, action?}`.
   - Use `groupKey` = the host, so notifications are grouped per host.
3. In the response handler:
   - With an `actionId`, open `/now/triage?at=<host>/<ask>`, and then call
     `TriageModel.answer` with the matching choice. The card shows *sending*,
     so the person sees what happened.
   - Without one, just open the deck at that card.
4. Truncate the body at 180 characters, the platform's collapsed limit,
   with an ellipsis.

**Tests.**
- *a push with an ask links to the deck*;
- *a push without an ask keeps its old link*;
- *actions become notification actions that show the UI*;
- *an action answers through the triage model*;
- *notifications group by host*.

**Verify.** `flutter test test/model/device_push_test.dart test/client/`.
**Needs a phone:** a person installs a debug build, sends a test ask, and
checks that the lock screen requires an unlock before the answer is sent.

## Task 6: Final verification

```bash
go test ./web/... && go vet ./web/...
go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent
cd app && dart format --set-exit-if-changed lib test && flutter analyze && flutter test
UI_SHOTS_WIDTHS=390 scripts/ui-shots.sh triage now
```

The renders and the two triage mockups go to the lead.
