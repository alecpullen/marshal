# Provider daily share 2: the screens

**Goal:** a person sees today's share, turns it on for a provider, and goes over it, from the usage panel, the *Inference* page or an item that waits.
**Spec:** `docs/provider-daily-share/feature-spec.md`, S12 to S20
**Factory key:** `provider-daily-share-2`
**Needs:** `provider-daily-share-1`, which adds `ProviderDay`, `ProviderShareRequest`, `FactoryProviderBudget.dailyShare`, `urgentKeepsShare`, `FactoryHold.share` and the client method `chooseProviderShare`
**Base commit:** `de7e584476f143829c4d64d685dbfcdf81bcce10`, with `provider-daily-share-1` on top
**Non-goals:** any change to the daemon; the tray menu; a share for a provider that reports no week and no month.

**Assumptions, verified at the base:**

- `ProviderBlock` (`app/lib/src/ui/kit/provider_block.dart`) draws every provider, in the panel and on the *Usage* tab. `providerReading` in `inference_button.dart` builds what it draws.
- `InferenceModel.providersOn` builds an `InferenceProvider` from a reading, the budgets and the health. `inferenceWarning` words the gauge button.
- `DayChart` draws an amount for each day, without a limit line and without days to come. Its bars are sized for a whole page.
- The rules on the *Order* tab are `_Rule` rows in a `Box.flush`. `OrderModel._save` writes host settings, and `setPeople` shows how to add and remove a field of one provider's budget.
- `heldWords` words a held item everywhere. `WorkItemScreen` draws one block for each thing an item waits for, such as `OptionalCheckBlock`, and `WorkItemPlace` gives it what to call.
- `RouteChangeSheet` takes the current routes, a count and what to send. `FactoryStore.repointRoutes` changes every item at once. The item command `set_route` changes one.

Read `docs/studio-flutter/design-system.md` before Task 1. Every colour, size and text role comes from `tokens.dart`.

Commit each task with the subject `provider-daily-share-2: task N — <title>` and the trailer `Plan-step: N`.

## Contracts

```dart
// app/lib/src/ui/kit/provider_block.dart

/// ProviderBar gains:
  /// What stands at the right in place of the percentage: "15/30%".
  final String? value;
  /// Where on the bar a small upright mark stands, from 0 to 1; null draws none.
  final double? mark;

/// ProviderReading gains:
  /// The plan's days, drawn when the block is given room for them.
  final List<ShareDay> days;
  /// Whether the first note is drawn in `warn`.
  final bool warnNote;
  /// What can be done about today's share, under the notes. The first is a
  /// plain button and the rest are quiet.
  final List<StateAction> actions;

/// ProviderBlock gains:
  /// Whether to draw [ProviderReading.days].
  final bool showDays; // default false

// app/lib/src/ui/kit/share_week.dart (new), exported by kit.dart

/// One day of a [ShareWeek].
@immutable
class ShareDay {
  const ShareDay({
    required this.label,
    required this.value,
    required this.tip,
    this.today = false,
    this.later = false,
    this.limit,
  });

  /// "Mon", or "Today".
  final String label;
  /// The fraction of the plan's window, 0 to 1.
  final double value;
  /// The day in full, for its tooltip and assistive technology.
  final String tip;
  final bool today;
  /// A day to come: drawn as a dashed outline, and its amount begins with "~".
  final bool later;
  /// Today's share, as a line across the bar.
  final double? limit;
}

/// How a plan's window is spread over its days (design-system.md §5).
class ShareWeek extends StatelessWidget {
  const ShareWeek({super.key, required this.days});
  final List<ShareDay> days;
}

// app/lib/src/model/inference_model.dart

/// InferenceProvider gains:
  /// How its week or month is spread over the days; null when it reports none.
  final ProviderDay? day;
  /// Whether the share is on, not ignored, and not on its last day.
  bool get sharing;
  /// Whether today's share is used.
  bool get shareUsed;

/// The one sentence under a provider with a share, "" when it is off.
String shareWords(InferenceProvider provider, DateTime now);

/// The days [ShareWeek] draws, or none for a month: thirty bars do not fit.
List<ShareDayFigure> shareDays(ProviderDay day, DateTime now);

/// One day as the model states it, which the widget layer turns into a ShareDay.
typedef ShareDayFigure = ({
  String label, double value, String tip, bool today, bool later, double? limit,
});

/// InferenceModel gains:
  /// Applies a person's choice about today's share and reads the plans again.
  /// It answers why it failed, or null.
  Future<String?> chooseShare(String host, String provider, String action);

// app/lib/src/model/order_model.dart

/// OrderModel gains:
  bool dailyShare(String profile);
  Future<void> setDailyShare(String profile, bool value);
  bool get urgentMayGoOver;
  Future<void> setUrgentMayGoOver(bool value);

// app/lib/src/model/factory_store.dart

/// FactoryStore gains:
  /// Changes the models of one item. A role left out keeps its own.
  Future<FactoryItem> repointItem(
    String host,
    String id, {
    required Map<RouteRole, RouteSpec> roles,
  });

// app/lib/src/ui/factory/share_wait_block.dart (new)

/// What an item waiting for a provider's daily share says, and the three ways
/// on (spec S20). It draws only the actions it is given.
class ShareWaitBlock extends StatelessWidget {
  const ShareWaitBlock({
    super.key,
    required this.provider,
    required this.window,
    this.onMore,
    this.onChangeModel,
    this.onIgnore,
    this.failure,
  });
  final String provider;
  final String window; // "week" or "month"
  final VoidCallback? onMore;
  final VoidCallback? onChangeModel;
  final VoidCallback? onIgnore;
  final String? failure;
}
```

## Words

| Where | Text |
|---|---|
| Share on, room left | `Today’s share is 15% of the week. What you do not use moves to later days.` |
| Share used | `Today’s share is used. New work goes to the next provider until midnight.` |
| A share added | `One more day’s share added. That leaves about 11% a day until Monday.` For more than one: `2 more days’ shares added. …` |
| Ignored | `No daily share until the week resets on Monday` |
| Last day | `Last day before the reset, so all that is left can be used` |
| Buttons | `Use more today`, `Ignore until Monday`, `Go back to the daily share` |
| Gauge button | `Claude: today’s share used` |
| Item | `Waiting for tomorrow’s share of Claude` |
| Under it | `It cannot move to another provider now. It starts by itself after midnight.` |
| Its buttons | `Use more today`, `Change the model`, `Ignore until Monday` |

The day of the reset is worded with `resetWhen`, so a month says `until 26 Jan`. A percentage has no decimals.

## Task 1: The kit

**Goal:** the block draws a share and the chart exists.
**Files:** `docs/studio-flutter/design-system.md`, `app/lib/src/ui/kit/share_week.dart`, `app/lib/src/ui/kit/provider_block.dart`, `app/lib/src/ui/kit/kit.dart`, `app/lib/src/ui/tokens.dart`, `app/lib/src/ui/gallery/gallery.dart`, `app/test/kit/share_week_test.dart`, `app/test/kit/inference_test.dart`, the gallery goldens.

**Steps:**

1. In the design system, extend the row of `ProviderBlock`, and add a row and a section for `ShareWeek`: what it is, that it is only for a plan's own days, and that a day series of tokens stays a `DayChart`.
2. Write `ShareWeek`. One slot for each day, with the amount above, the bar, and the label below. All amounts stand on one line, so the limit never crosses a number. Bars are `muted`, today is `accent`, and a day to come is a dashed outline in `muted`. The tallest of the values and the limit fills the height. Add the height to the `Chart` tokens as half of `Chart.height`. Where a slot is too narrow for its words, drop the amounts and leave them to the tooltips, as `DayChart` does.
3. Give `ProviderBlock` the mark, the value, the days, the warning note and the actions. The days come after the bars and before the notes. An action is a `Btn`; every one after the first is the quiet kind.
4. Add both to the gallery: a share with room, one used, and one added to. Regenerate the goldens on Linux.

**Tests:** the limit line stands above today's amount at its share and at twice its share; each day has its tooltip; at 320 wide with text at twice the size nothing overflows; an action answers a press and has the touch size on a phone.

**Verify:** `cd app && flutter analyze && flutter test test/kit test/gallery_test.dart test/design_rules_test.dart test/tooltips_test.dart test/contrast_test.dart`

## Task 2: The model

**Goal:** the panel's facts and words come from the model, and a choice reaches the daemon.
**Files:** `app/lib/src/model/inference_model.dart`, `app/lib/src/model/order_model.dart`, `app/lib/src/model/work_item_model.dart`, `app/lib/src/model/factory_store.dart`, and their tests under `app/test/model/`.

**Steps:**

1. Read `day` into `InferenceProvider`. `shareWords` replaces the line about resets in `notes` only while a share is on.
2. In `inferenceWarning`, a provider whose share is used comes after one at its limit and before one that is nearly full. It is not a fault.
3. `shareDays` uses the dates of `past`, today, and the days left with `later`. A day nothing was read on is left out.
4. `chooseShare` sends the request to that host and then reads usage again.
5. In `OrderModel`, write the two settings as `setPeople` and `setWaitForFullSpeed` do. Turning a share off removes the field, and removes a budget that is then empty. An older daemon that drops the field gives the same refusal as `setPeople`. The row state `share` reads `Today’s share used`, and is tight.
6. `heldWords` answers `Waiting for tomorrow’s share of <provider>` for a hold with `share`, with the provider's name from `inferenceProviderName`.
7. `repointItem` sends `set_route` through `command`, with `implementerRouting`, `reviewerRouting` and `followUpReviewerRouting` set only for the named roles. `factoryApplySetRoute` keeps the route of a role that is left out.

**Tests:** one for each row of *Words*; the order of warnings; a week with a missing day; turning a share on keeps the budget's other fields; `repointItem` leaves the reviewer alone when only the builder moved.

**Verify:** `cd app && flutter analyze && flutter test test/model test/boundary_test.dart`

## Task 3: The panel and the page

**Goal:** *Inference* shows and changes the share.
**Files:** `app/lib/src/ui/inference/inference_button.dart`, `app/lib/src/ui/settings/inference_section.dart`, `app/test/support/inference.dart`, `app/test/support/screens.dart`, `app/test/ui/inference/`, `app/test/ui/settings/inference_section_test.dart` or the file that tests the section today.

**Steps:**

1. `providerReading` adds a *Today* bar between the short windows and the week, `warn` when the share is used, with the value `15/30%`. The week's bar gets the mark where today's room ends. Both are left out when the share is off, ignored, or on its last day.
2. The panel and the *Usage* tab pass the actions. While a choice is sent, its buttons are disabled. A failure is said under them in `err` and the block stays.
3. The *Usage* tab passes `showDays`. The panel does not: it has no room.
4. On the *Order* tab, add *Spread the week out* before *When a provider is busy*, with the line `Work uses a day’s share at most, then goes to the next provider. Work that is already running finishes.` It has one switch for each provider that reports a week or a month, in the order of the page, and then *Urgent work may go over*. A switch's detail is `On: about 15% of the week today` or `Off: a busy day can use the whole week`. The section is left out when no provider reports one.
5. The detail of *Keep some for high priority* becomes `For providers without a daily share: normal and low work stops at this much of the week`.
6. Register the cases *share used*, *share added* and *last day* for the panel and the *Usage* tab in `screens.dart`.

**Tests:** pressing *Use more today* sends `more` for that provider and its host; a refused choice is said; the switch saves; the section is absent without a week or a month; a phone's sheet shows the same block.

**Verify:** `cd app && flutter analyze && flutter test test/ui/inference test/ui/settings test/states_test.dart test/design_rules_test.dart test/tooltips_test.dart`

## Task 4: The item that waits

**Goal:** the item's page says why it waits and offers the three ways on.
**Files:** `app/lib/src/ui/factory/share_wait_block.dart`, `app/lib/src/ui/factory/work_item_screen.dart`, `app/lib/src/ui/factory/route_change_sheet.dart`, `app/lib/src/ui/places/work_item_place.dart`, `app/lib/src/model/work_item_model.dart`, `app/test/ui/factory/share_wait_block_test.dart`, `app/test/support/screens.dart`.

**Steps:**

1. Give the item's view its share hold, and draw `ShareWaitBlock` beside `OptionalCheckBlock` while the item is live and holds one. Its heading, line and spacing follow `AwaitedCheckBlock`. *Use more today* is the primary button.
2. In `WorkItemPlace`, *Use more today* and *Ignore* call `chooseShare` for the item's host, and then read the item's status again. *Change the model* opens `RouteChangeSheet` for this item alone, on the role whose step waits, with `repointItem` to send it. Give the sheet an optional title for one item, `Change this item’s models`, and word its button for one item.
3. Leave a button out when the person's host offers no way to do it.
4. Register the case *waiting for a share* for the work item screen.

**Tests:** the three buttons call the right thing; a failure is said in the block; an item held by a full plan window, and not by a share, draws no block; the block goes when the hold does.

**Verify:** `cd app && flutter analyze && flutter test test/ui/factory test/states_test.dart test/design_rules_test.dart test/tooltips_test.dart`

## Final verification

```bash
cd app && flutter analyze && flutter test --exclude-tags browser
scripts/ui-shots.sh
```

Look at the pictures of the panel, the *Usage* and *Order* tabs and the waiting item, on a wide window and on a phone, light and dark.

**Integration note:** against a daemon without `provider-daily-share-1` no provider has a day, so nothing new is drawn.
