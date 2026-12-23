# R6: Triage and notifications

**Goal.** On a phone, everything that needs a person can be gone through one
card at a time, from *Go through N*, from Now's Triage view and from a
notification, and a simple question can be answered from its notification.

**Spec.** `docs/studio-r6-triage/feature-spec.md`, decisions T1 to T12.

**Base.** `main` at `8329c099e`. Every path and symbol below was checked there.

**Non-goals.** Triage at or above `Layout.narrow`; answering in the background;
iOS push; buttons on an approval's notification (T10).

**What already exists, and is used as it is.** Do not write a second one:

- `nowGroups` and `NowEntry` (`app/lib/src/model/now_model.dart`). Held items
  have a group of their own there, so they are already out of the deck.
- `NowAskDesk` (`app/lib/src/ui/now/now_asks.dart`): every action and card.
- `TriageDeck` and `TriageCard` (`app/lib/src/ui/kit/triage_deck.dart`), which
  no screen uses yet.
- `Place.now(host:, id:, show:)` (`app/lib/src/model/place.dart`).
  `parsePlace` and `formatPlace` already carry any `show`.
- `AskLink.parse` (`app/lib/src/model/inbox_model.dart`): the ask a
  notification's URL names, in its `ask` query.

Before any change under `app/lib/src/ui/`, read
`docs/studio-flutter/design-system.md`. A screen writes no number and no colour.

## Contracts

```go
// web/bridge/occurrences.go

// occurrencePendingChoices is the labels a notification may offer as buttons
// for a parked request: the one or two choices of a single question that takes
// one answer. It is nil for everything else, an approval included, because the
// bridge is not told whether an approval's rule is "always ask".
func occurrencePendingChoices(st AgentStatus) []string
```

New fields, all `Actions []string`: on `occurrenceAsk`; on `occurrenceRecord`
as `json:"actions,omitempty"`; on `notification` (`web/bridge/notify.go`) as
`json:"-"`, so a webhook's body does not change; on `pushPayload`
(`web/bridge/webpush.go`) as `json:"actions,omitempty"`.

```dart
// app/lib/src/model/place.dart, on Place
/// Whether Now is asked for the deck: `?show=triage` (T2).
bool get showTriage;

// app/lib/src/model/now_model.dart
/// The entry [id] on [host] names: by the entry's own id first, then by the
/// work item its order or its ask's thread is. Null when no group holds it.
NowEntry? nowEntryNamed(List<NowGroup> groups, String host, String id);
/// The device's choice of Now's view on a phone: 'list' (the default) or
/// 'triage'.
const nowModePreference = 'now.mode';

// app/lib/src/model/triage_model.dart (new; imports foundation and models only)
/// The deck's order and position (T1, T6, T7). It answers nothing.
class TriageModel extends ChangeNotifier {
  /// Takes the groups as they are now. It is called while a screen builds, so
  /// it never notifies. [loaded] is false until the fleet has answered once.
  void update(List<NowGroup> groups, {required bool loaded});

  /// Needs you, then Stopped, with skipped entries last in the order skipped.
  List<NowEntry> get deck;

  /// 0-based; 0 when the deck is empty.
  int get index;
  NowEntry? get current;

  /// The entries after [current], at most three.
  List<NowEntry> get upNext;

  /// "That was answered elsewhere.", until the person moves or answers.
  String? get notice;

  /// Moves to the entry [host] and [id] name. Before the fleet has loaded, the
  /// request is kept and settled by a later [update].
  void openAt(String host, String id);

  /// The link [openAt] was given that the loaded deck does not hold, once: the
  /// caller opens the item's page instead. Null otherwise.
  ({String host, String id})? takeMissing();

  /// Goes to the first card and forgets what was skipped.
  void restart();
  void next();
  void previous();

  /// Moves [current] to the end of the deck; the next card takes its place.
  void skip();

  /// Records that this device acted on [entry], so its leaving says nothing.
  void acted(NowEntry entry);
}

// app/lib/src/model/inbox_model.dart, on InboxModel
/// Posts the choice labelled [label] of the question [id] on [host], waiting up
/// to [within] for the stream to list it. False, with nothing posted, when it
/// is not listed in time, is not a single question, or has no such choice.
Future<bool> answerChoice(String host, String id, String label,
    {Duration within = const Duration(seconds: 30)});

// app/lib/src/client/push.dart
/// A tap on a notification: the link it carries, and the label of the button
/// pressed, or null for a tap on the notification itself.
typedef PushTap = ({String payload, String? action});
// PushDelivery gains `final List<String> actions` (default const []).
// PushAdapter: listen's onTap becomes `void Function(PushTap tap)`;
// launchPayload() becomes `Future<PushTap?> launchTap()`;
// show(PushDelivery delivery, {required String channel, String? group}).
// PushNotifications (push_android_io.dart) changes in the same three ways, and
// its show also takes `List<String> actions`.

// app/lib/src/model/device_push.dart
/// The place a tap opens (T9): the deck at the ask [link] names, or [place]
/// when it names none the deck can hold.
Place triagePlaceOf(Place place, Uri link);
// DevicePush gains `void Function(String host, String id, String label)? answer`.

// app/lib/src/ui/kit/btn.dart, on both constructors
/// The least height, when a deck card asks for more than the usual one.
final double? height;

// app/lib/src/ui/kit/triage_deck.dart
// TriageCard gains:
/// The quiet actions side by side under the others: *Answer in words*, *Skip
/// for now*. At most two.
final List<AskAction> footer; // default const []
/// The least height; the room to spare goes above the actions. Null: as tall
/// as its content.
final double? minHeight;
// TriageDeck gains `final VoidCallback? onNext;` and `onPrevious`.

// app/lib/src/ui/now/now_asks.dart, on NowAskDesk
/// What a deck card offers for [entry]: its choices, the primary first, and
/// what *Answer in words* does, or null when no typed answer is taken.
({List<AskAction> choices, VoidCallback? words}) deckActions(
    BuildContext context, NowEntry entry);
// configure gains `List<inbox.Ask> asks = const []`.

// app/lib/src/ui/inbox/answerable_ask.dart
/// The kit's kind for [kind]: today's private `_kind`, made shared.
AskKind askKindOf(model.AskKind kind);
// AnswerableAsk gains:
/// Opens the reply field at once, for a caller that asked for words.
final bool replyOpen; // default false

// app/lib/src/ui/now/now_triage.dart (new)
/// The card for [entry], shared by the deck and Now's Triage view.
TriageCard triageCardOf(BuildContext context, NowEntry entry, {
  required DateTime now, required NowAskDesk desk, required TriageModel model,
  double? minHeight});

/// The deck across the screen (T2).
class TriagePage extends StatelessWidget {
  const TriagePage({super.key, required this.model, required this.desk,
      required this.groups, required this.now, required this.onBack,
      required this.onFullItem, this.state});
  final TriageModel model;
  final NowAskDesk desk;
  final List<NowGroup> groups;
  final DateTime now;
  final VoidCallback? onBack;
  final ValueChanged<NowEntry>? onFullItem;
  /// Loading, an error or an unreachable fleet, instead of the deck.
  final Widget? state;
}

/// Now's Triage view, under its title (T3).
class NowTriageView extends StatelessWidget {
  const NowTriageView({super.key, required this.model, required this.desk,
      required this.groups, required this.now, required this.downHosts,
      required this.onOpen, required this.onList});
  final TriageModel model;
  final NowAskDesk desk;
  final List<NowGroup> groups;
  final DateTime now;
  final List<String> downHosts;
  /// Opens the deck at an entry.
  final ValueChanged<NowEntry> onOpen;
  /// Goes back to the list.
  final VoidCallback onList;
}
```

## Task 1: The bridge sends a question's choices with its notification

**Files.** `web/bridge/occurrences.go`, `web/bridge/notify.go`,
`web/bridge/webpush.go`, `web/bridge/occurrences_test.go`.

**Steps.**

1. Add `occurrencePendingChoices` beside `occurrencePendingWords`, reading the
   same `params["questions"]`. It answers nil unless the request is a question,
   there is exactly one question, its `multi` is not true, and it has one or two
   options. An option is a string, or an object whose label is `label`, else
   `value`: the rule `_questionsOf` in the app's `inbox_model.dart` uses. Trim
   each label. If any is empty, longer than 60 runes, or the same as the other,
   answer nil: a button must say its whole choice.
2. Set `Actions` where both reads build an `occurrenceAsk` from
   `occurrencePendingWords(st)` (`localRead` and `remoteHosts`). No other ask
   sets it.
3. In `planLocked`, set `Actions` on the new record. In `touchLocked`, after the
   loop over the strings, replace `rec.Actions` when it differs from the ask's
   (`slices.Equal`) and mark the record changed.
4. Carry it through `notificationFor` and the payload `deliverPush` encodes.
   Leave the other `pushPayload`, further down the same file, alone.
5. Correct the comment on `pushPayload`: it carries choice labels, still no
   request and no token, and the app sends the answer under its own sign-in.

**Tests.** `TestOccurrencePendingChoices`, a table: two string options; two
objects with labels; one option; three options; `multi: true`; two questions;
a 61-rune label; two equal labels; an approval; no params.
`TestOccurrenceChoicesReachADevice`: built as
`TestOccurrenceToADeviceCarriesAStableTag` is, with the question coming from the
rig's `remote` snapshot, and the payload's actions checked.
`TestOccurrenceChoicesStayOutOfAWebhook`: the same ask's webhook body has no
`actions`.

**Verify.** `go test ./web/bridge/ -run 'Occurrence|Push' && go vet ./web/...`

## Task 2: The place and the deck's model

**Files.** `app/lib/src/model/place.dart`, `app/lib/src/model/phone_tabs.dart`,
`app/lib/src/model/now_model.dart`, `app/lib/src/model/triage_model.dart` (new),
`app/test/model/place_test.dart`, `app/test/model/phone_tabs_test.dart`,
`app/test/model/now_model_test.dart`, `app/test/model/triage_model_test.dart`
(new).

**Steps.**

1. Add `showTriage` beside `showNeeds`. In `PhoneTabs.isRoot`, a Now place with
   `showTriage` is not a root, so the tab bar is hidden and Back returns to Now.
2. Add `nowEntryNamed` and `nowModePreference`.
3. Write `TriageModel`. It follows its current card by `(host, id)`, not by
   index. In `update`:
   - keep the skipped order for entries that are still there, and forget the
     others;
   - a new entry goes where the groups put it, ahead of the skipped ones;
   - if the current entry is gone, the one now at its index becomes current, or
     the last one. Set `notice` only when `acted` was not called for it;
   - forget `acted` for an entry whose ask is `AskState.failed`: the answer was
     refused, so its next change is not this device's.

   `next`, `previous`, `skip`, `restart`, `openAt` and `acted` clear the notice.
   `next` stops at the last card and `previous` at the first.
4. `openAt` resolves with `nowEntryNamed` over the Needs you and Stopped groups.
   When the fleet is loaded and it finds nothing, `takeMissing` answers the link
   once.

**Tests.** In `triage_model_test.dart`: *needs you comes before stopped*; *a held
item is not in the deck*; *skip moves the card to the end*; *a skipped card stays
last after an update*; *an answer elsewhere moves on with a notice*; *a card
acted on here leaves with no notice*; *a refused answer keeps the card*; *openAt
waits for the fleet*; *openAt finds an item by its id*; *a link the deck does not
hold is missing, once*; *restart forgets what was skipped*. In the others: *a
triage link survives parse and format, with and without an ask*; *the deck is not
a tab's root, and Back from it is Now*; *nowEntryNamed prefers the entry's own
id*.

**Verify.** `cd app && flutter test test/model/`

## Task 3: The kit's card reaches the thumb

**Files.** `app/lib/src/ui/tokens.dart`, `app/lib/src/ui/kit/btn.dart`,
`app/lib/src/ui/kit/triage_deck.dart`, `app/lib/src/ui/gallery/gallery.dart`,
`docs/studio-flutter/design-system.md`, `app/test/kit/triage_deck_test.dart`,
the gallery goldens.

**Steps.**

1. In `Sizes`, add `primaryTouch` = 52 and `choiceTouch` = 50, beside `touch`.
2. `Btn`: when `height` is given it is the minimum height.
3. `TriageCard`: draw the primary at `primaryTouch` and every other action at
   `choiceTouch`. With a `footer`, stack the others one to a row and draw the
   footer last, as one row at `Sizes.touch`. Without a footer, two still share a
   row, as now.
4. With `minHeight`, constrain the card to at least that, and make its column
   two children, the words and the actions, with
   `MainAxisAlignment.spaceBetween`. A taller card just grows. No `Spacer` and
   no `Expanded`: the card sits in a scroll view.
5. `TriageDeck`: a horizontal drag that ends faster than a named constant in the
   file (300 logical pixels a second) calls `onNext` to the left and
   `onPrevious` to the right.
6. Update the two rows of design-system §5 and the §4 sizes, add a gallery
   example with a footer and a minimum height, and regenerate the goldens on
   Linux: `flutter test --update-goldens test/gallery_test.dart`.

**Tests.** *the primary is 52 high and a choice 50*; *the footer shares one row
under the choices*; *a short card with a minimum height keeps its actions at the
bottom*; *a tall card grows past its minimum*; *a swipe left is next and right is
previous*; *a slow drag does nothing*.

**Verify.** `cd app && flutter test test/kit/triage_deck_test.dart test/gallery_test.dart test/design_rules_test.dart`

## Task 4: The desk's actions for a card

**Files.** `app/lib/src/ui/now/now_asks.dart`,
`app/lib/src/ui/inbox/answerable_ask.dart`,
`app/test/ui/now/now_deck_actions_test.dart` (new).

**Steps.**

1. `deckActions`, for an entry with a controller (`controllerFor`): the choices
   are `controller.allActions(context)`, the primary moved first. When there are
   more than four, keep the first three and add *More choices*, which calls
   `_onOpenFullPage`. `words` is null: the item's own reply action is among its
   actions and opens its card in a sheet.
2. For an inbox ask, start from the actions `_askActions` offers for it, built
   the same way, and leave out the `reply` and `answer` kinds. When either kind
   was there, `words` opens the ask's card in a sheet (step 3). A request with
   several questions has one choice, *Answer*, primary, which does the same. Do
   not include *Hold…*.
3. Add a private method that opens an inbox ask's card in `Sheet.showLive`, in
   the way `_showCard` opens a controller's, guarded by the same `_cardOpen`.
   Its body is `card(...)` for the ask as it is now, looked up by `key` in the
   `asks` that `configure` was given, with `replyOpen: true`. If the ask is gone
   it says "That is no longer waiting on anyone." After an answer is sent and a
   frame has passed, close the sheet unless the ask is now
   `AskState.failed`: a refused answer keeps the sheet, the words typed and the
   reason.
4. `AnswerableAsk.replyOpen` starts `_replying` true when the ask offers a
   `reply` action. Make `_kind` the shared `askKindOf`.

**Tests.** *a question's choices post through the ask's own answer*; *answer in
words opens the field and posts what was typed*; *a refused reply keeps the sheet
and the words*; *a several-question ask offers Answer alone*; *a stopped item's
card offers its retry, primary first*; *five actions become three and More
choices*; *a held item offers nothing*.

**Verify.** `cd app && flutter test test/ui/now/ test/ui/inbox/`

## Task 5: The deck's page

**Files.** `app/lib/src/ui/now/now_triage.dart` (new),
`app/lib/src/ui/now/now_place.dart`, `app/lib/src/ui/now/now_phone.dart`,
`app/lib/src/ui/shell/shell.dart`, `app/test/support/screens.dart`,
`app/test/ui/now/triage_page_test.dart` (new).

**Layout.** Mockups `phone-now-triage.png` and `phone-triage-stopped.png` (see
*The mockups* below). Top to bottom:

- a row: `BackLink('Now')`, and *Full item* at the right as a plain `Btn`. *Full
  item* is left out for an entry with neither an order nor an ask's thread;
- the model's notice, when there is one, as one line in `small` `muted`;
- `TriageDeck`, its lip shown while there is a next card. The card's `minHeight`
  is the room left under the deck's own header and above the lip, measured with
  a `LayoutBuilder`, and the whole is in a scroll view.

**Steps.**

1. `triageCardOf`:
   - eyebrow: *Stopped* for a stopped entry; otherwise the word `AskCard` draws
     for `askKindOf(ask.kind)`. Add ` · sending` while the ask is sending;
   - context: the entry's title and its `where`, joined with ` · `, leaving out
     a title the card's own title repeats;
   - title: the ask's title, or for a stopped entry its sentence;
   - body: the ask's body, except that an approval's body goes in `detail` as an
     `OutputBlock` of its first six lines;
   - a failed ask says `nowSentenceOf(entry)` in `small` `err`, in `detail`;
   - actions: `desk.deckActions`. Wrap every tap, and `words`, so that it calls
     `model.acted(entry)` first;
   - footer: *Answer in words* when there are words, then *Skip for now*.
2. `TriagePage` with an empty deck shows `StateMessage.empty` "All clear", then
   one line from `nowSummary` over the running and ready groups, then *Back to
   Now*. While the fleet is loading or failed it shows the same state message
   Now's list shows, passed in as `state`.
3. `NowPlace` gains `triage` (bool). Its state owns one `TriageModel`, updated on
   every phone build with the unfiltered groups. On a phone with `triage`, the
   deck covers the list exactly as the selected entry's page does, and that page
   is not drawn.
   - Pass `pageOpen: widget.id != null && !widget.triage` to `configure`.
     Otherwise the desk believes the item's page is on screen and never opens
     its confirmation sheet.
   - Pass `asks: widget.asks`, and in triage pass the full-page callback as
     `onSelect`, so *Answer* does not leave the deck for a list selection whose
     Back is the list.
   - Call `openAt` when `triage` is set and the link `(host, id)` is not the last
     one opened. Remember the last one, and forget it in the deck's Back. The
     shell gives Now a bare place while an item's page covers it, so without
     this memory, coming back from *Full item* would jump to the first card.
   - After the frame, when `takeMissing` answers a link and `itemPageFor` has a
     page for it, call `onOpenItem` with it.
   - At or above `Layout.narrow`, `triage` changes one thing: the selected entry
     is found with `nowEntryNamed`.
4. `NowPhoneList` gains `onTriage` and `triageCount`. The *Needs you* header, or
   the *Stopped* one when nothing needs the person, has *Go through N* at its
   right as a quiet text press in `accent`, when N is more than 1. Its tap must
   not fold the group. `NowPlace` calls `restart()` and then `onTriage`.
5. In the shell, pass `triage: nowPlace.showTriage` and
   `onTriage: () => navigation.go(const Place.now(show: 'triage'))`.
6. Register `now · triage`, `now · triage, stopped` and `now · triage, all
   clear` in `screens.dart`, with `requiredStates`, built with `_now`.

**Tests.** At 390 × 844: *the answers are in the lower half*; *skip for now shows
the next card*; *a swipe shows the next card and answers nothing*; *full item and
Back return to the same card*; *a confirmation opens over the deck*; *an answered
card stays, sending, until the stream drops it*; *a refusal is said on the card*;
*all clear at the end*; *go through N opens the deck at the first card and does
not fold the group*; *a link to a held item opens its page*; *at 1440 a triage
link selects the row*.

**Verify.** `cd app && flutter test test/ui/now/ test/ui/shell/ test/states_test.dart test/overflow_test.dart test/tooltips_test.dart`,
then render `UI_SHOTS_WIDTHS=390 scripts/ui-shots.sh "now · triage"` and check:

1. Is the question the largest text on the card?
2. Are the answers at the bottom, the filled one first?
3. Does the lip of the next card show below it?

## Task 6: Now's Triage view

**Files.** `app/lib/src/ui/now/now_triage.dart`,
`app/lib/src/ui/now/now_phone.dart`, `app/lib/src/ui/now/now_place.dart`,
`app/lib/src/ui/shell/shell.dart`, `app/test/support/screens.dart`,
`app/test/ui/now/now_triage_view_test.dart` (new).

**Steps.**

1. `NowPlace` gains `mode` (String, default `'list'`) and `onMode`. The shell
   reads and writes `nowModePreference` as it does `floorGroupingPreference`.
2. On a phone, draw `Tabs` with *List* and *Triage* under the summary. In Triage
   the filter line and the groups are replaced by `NowTriageView`.
3. `NowTriageView`, top to bottom:
   - `TriageDeck` with the current card, as tall as its content, and no lip;
   - *Up next* in `label` over the model's `upNext`: one line each, with a status
     dot, the title, and at the right the kind's word in `caption`, `warn` for an
     ask and `err` for a stopped item. A tap opens the deck at that entry;
   - a `Surface.flush` line: the running and ready parts of `nowSummary`, then
     "<host> down" for each down host, with a chevron. A tap returns to the list.

   With nothing in the deck: "Nothing needs you", and that line.
4. Register `now · triage view` in `screens.dart`, with its states.

**Tests.** *triage shows one card and up next*; *the line returns to the list*;
*the choice is written, and read at the next start*; *an up next row opens the
deck at it*; *the list's filter does not change the deck*.

**Verify.** `cd app && flutter test test/ui/now/ test/ui/shell/ test/overflow_test.dart test/states_test.dart`,
then render `now · triage view` at 390 and compare it with
`phone-now-triage.png` from top to bottom.

## Task 7: Notification taps and buttons

**Files.** `app/lib/src/client/push.dart`,
`app/lib/src/client/push_android_io.dart`, `app/lib/src/client/push_web.dart`,
`app/lib/src/model/device_push.dart`, `app/lib/src/model/inbox_model.dart`,
`app/lib/main.dart`, `app/test/support/fake_push.dart`,
`app/test/client/push_android_test.dart`,
`app/test/model/device_push_test.dart`, `app/test/model/inbox_model_test.dart`.

**Steps.**

1. `parsePushDelivery` reads `actions`: a list of non-empty strings, at most two.
   Anything else reads as none; it never drops the notification.
2. `triagePlaceOf`: with an `AskLink` of kind `approval` or `question` whose
   place is a thread, `Place.now(host: place.host, id: link.requestID, show:
   'triage')`. With a place that has a `floorItem`, the same with the item's host
   and id. Otherwise, the place unchanged. `openTap` applies it to the result of
   `_withKnownHost`. `linkOf` keeps answering the plain place.
3. In `openTap`, after opening the place, a tap with an action whose link is a
   question calls `answer(host, requestID, action)`, with the opened place's
   host. The action is never put in a place or a URL (T11).
4. `answerChoice`: find the question by host and id in `asks`, listening until it
   is there or `within` has passed. It answers false when the model is disposed.
   It takes only an action of kind `option` whose label is exactly the one given,
   on an ask with one question, and posts it through `answer`. `main.dart` passes
   it as `DevicePush.answer`, except to the background engine's `DevicePush`,
   which opens nothing.
5. In `_LocalNotifications`: pass each action as
   `AndroidNotificationAction(label, label, showsUserInterface: true)`. Opening
   the interface is what makes Android ask for the unlock. Read
   `response.actionId` for the tap and for the launch.
6. Grouping: `receive` passes `link.host` as `group`. A grouped notification has
   `groupKey` = `host:<name>`. After it, show that host's summary: the same key,
   `setAsGroupSummary: true`, `GroupAlertBehavior.children`, the id
   `pushNotificationId('group:<name>')`, the host's name as its title, and a
   payload of the delivery's origin followed by `/now`. Android draws no group
   without a summary.

**Tests.** *a question's push opens the deck at it*; *a factory push opens the
deck at the item*; *a pull request's push keeps its place*; *actions become
buttons that open the app*; *a payload with bad actions is still shown*; *a
button answers through the inbox*; *a plain tap answers nothing*; *a link with an
answer in its query answers nothing*; *answerChoice waits for the question to be
listed*; *answerChoice refuses a label that is not a choice, and an approval*;
*two notifications from one host share a group and its summary*.

**Verify.** `cd app && flutter test test/model/ test/client/`

**Left for a person with a phone.** Say in the pull request that these were not
tested: a button on a locked phone asks for the unlock before the answer is
sent; a button starts the app when it is closed; two asks are grouped.

## Task 8: Final verification

```bash
go test ./web/... && go vet ./web/... && gofmt -l web
cd app && dart format --set-exit-if-changed lib test && flutter analyze && flutter test
cd .. && UI_SHOTS_WIDTHS=390 scripts/ui-shots.sh now
```

`gofmt -l` prints nothing. Add both files under `docs/studio-r6-triage/` to the
pull request. No contract type changes, so the generated Dart contract does not.

## The mockups

They are on the branch `studio-redesign-spec`, not on `main`. Extract them into
the ignored `.marshal/` folder, never into `docs/`:

```bash
git fetch origin studio-redesign-spec
mkdir -p .marshal/mockups
git archive origin/studio-redesign-spec docs/studio-redesign/mockups \
  | tar -x -C .marshal/mockups --strip-components=3
```

Open a PNG with `image.view`; the `.html` beside it has the element order. They
decide where things are. The tokens decide sizes and colours, the bridge decides
the words, and this plan wins over both. If the model cannot see images, build
from the layouts above and say so in the report. After three rounds of fixing a
render, stop and report what still differs.
