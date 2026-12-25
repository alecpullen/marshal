# Factory health that can be read

**Goal:** every factory health message in Work can be read in full: short waits on the status line, trouble as a card that wraps.

**Spec:** `docs/factory-health-cards/feature-spec.md`, rules H1 to H9, and its picture `health.png`.

**Base commit:** `91852dee4` (`main`). Anchors were read there.

**Non-goals:** new health facts from the bridge; a restart route; the chips on a work item's own row (`row_signals.dart`); the provider pause line (`_pausedLines`).

**Assumptions:**

- `FactoryHealth` and `FactorySignal` keep their fields. Only the words of three host signals change, so no Dart contract is regenerated.
- An older daemon still sends the old signal words. They are drawn as the card's title, unchanged.
- `localClockLabel` (`app/lib/src/model/provider_words.dart`) is the Studio's clock for these messages: "02:51".

## Contracts

`app/lib/src/model/floor_model.dart`, replacing the present `HealthRow`:

```dart
/// How serious a [HealthRow] is (health cards H3), worst first.
enum HealthTone {
  /// Work has stopped.
  stopped,

  /// Work is slower, or something is failing.
  warning,

  /// Something on its way that needs nobody: a restart.
  note,
}

/// One of the factory's own troubles, as a card says it (health cards H3).
@immutable
class HealthRow {
  const HealthRow(
    this.title,
    this.detail, {
    this.tone = HealthTone.warning,
    this.command,
    this.age,
    this.host,
    this.pause,
  });

  /// What happened, in a few words and with no full stop.
  final String title;

  /// What it means, in one or two sentences, or empty when [title] says it all.
  final String detail;

  final HealthTone tone;

  /// The command that puts it right, run on the host, or null.
  final String? command;

  /// How long ago it began ("4m"), or null when that is not known.
  final String? age;

  /// The host whose update page the card opens, or null.
  final String? host;

  /// The pause the card offers, or null.
  final HealthPause? pause;

  /// This row with [name] in its title, for a Floor that shows several hosts.
  HealthRow onHost(String name);
}

/// The waits that end by themselves, as the status line says them (health cards
/// H2): the forge's pause, then each provider whose turns wait until a known
/// time. A provider that is paused is left out, because the line above the list
/// names it. Empty when [health] is null or every time has passed.
List<String> factoryWaits(FactoryHealth? health, DateTime now);
```

`HealthPause`, `factoryPassStuckAfter` and the signature of `factoryHealthRows` do not change.

`app/lib/src/model/floor_list_model.dart`: in `FloorHealthLine` and `floorHealthLine`, the `signals` field and parameter are replaced:

```dart
  /// Waits that end by themselves ("Checks resume at 02:51"), in the order they
  /// are said.
  final List<String> waits; // const []
```

`app/lib/src/ui/kit/alert_card.dart` (new, exported by `kit.dart` beside `attention_line.dart`):

```dart
/// Trouble above a list (design-system.md §5): what happened and what it means,
/// in full. It wraps at every width and never cuts a word.
class AlertCard extends StatelessWidget {
  const AlertCard({
    super.key,
    required this.title,
    this.detail = '',
    this.status = Status.needsYou,
    this.age,
    this.command,
    this.actions = const [],
  });

  final String title;

  /// Drawn under the title when it is not empty.
  final String detail;

  /// [Status.failed] is red, [Status.needsYou] amber, anything else plain.
  final Status status;

  /// Drawn at the end of the title's row when given.
  final String? age;

  /// A command, drawn in `mono` under [detail]. It wraps.
  final String? command;

  /// The card's buttons, under everything else.
  final List<Widget> actions;
}
```

`app/lib/src/ui/floor/floor_health.dart` (new):

```dart
/// The factory's own troubles above Work's list (health cards H3 to H6): the
/// worst first, two of them until a person asks for the rest. Draws nothing
/// when [rows] is empty.
class FloorHealthCards extends StatefulWidget {
  const FloorHealthCards({
    super.key,
    required this.rows,
    this.onOpenHostUpdate,
    this.onPause,
  });

  final List<HealthRow> rows;
  final void Function(String host)? onOpenHostUpdate;

  /// Opens the sheet that asks before running work is paused.
  final void Function(HealthPause pause)? onPause;
}

/// How many cards are drawn before "Show N more".
const floorHealthCardsShown = 2;
```

## Task 1: The host's early warnings are sentences

**Goal:** the three host signals read as sentences.

**Files:** `web/bridge/factory_signals.go`, `web/bridge/factory_signals_test.go`.

**Steps:**

1. In `factoryHostSignals`, the `tmp_space` text becomes `fmt.Sprintf("Temporary storage is %d%% full", tmp.UsedPercent)`.
2. In `factoryHostModelFailureSignals`, the `model_failures` text becomes `fmt.Sprintf("%s failed %d turns in the last hour", model, counts[model])`.
3. In `factoryHostReviewEscapeSignals`, the `review_escape` text becomes `fmt.Sprintf("%d%% of the work %s passed then failed its checks", percent, s.Model)`, where `percent` is the expression used today.

**Tests:** `TestHostSignalTmpSpace`, `TestHostSignalModelFailures` and `TestHostSignalReviewEscape` each also assert the signal's exact text.

**Verify:** `go test ./web/bridge/ -run HostSignal -count=1` passes.

**Commit:** `factory-health-cards: task 1 — the host's early warnings are sentences`, with the trailer `Plan-step: 1`.

## Task 2: The model says title, meaning and waits

**Goal:** `factoryHealthRows` answers rows in the new shape, and what ends by itself comes from `factoryWaits`.

**Files:** `app/lib/src/model/floor_model.dart`, `app/lib/src/model/floor_list_model.dart`, `app/test/model/floor_model_test.dart`, `app/test/model/floor_list_model_test.dart`, `app/lib/src/ui/floor/floor_screen.dart`, `app/lib/src/ui/floor/floor_list.dart`, `app/lib/src/ui/places/work_place.dart`, `app/test/support/screens.dart`, `app/test/ui/floor/floor_screen_test.dart`, `app/test/ui/floor/floor_list_test.dart`, `app/test/ui/floor/floor_signals_test.dart`.

**Steps:**

1. Replace `HealthRow` as Contracts declares it and add `HealthTone`. `onHost` answers the same row with the title `'$title on $name'`.
2. In `factoryHealthRows`, write each row with these exact words. `$host`, the conditions and the ages are today's.

| When | Title | Detail | Tone and command |
|---|---|---|---|
| `scheduler == 'stopped'` | `The factory has stopped` | `Nothing moves until Marshal restarts. Run this on $host:` | `stopped`, `marshal daemon restart` |
| `scheduler == 'stuck'` | `The factory is stuck` | `Nothing moves until Marshal restarts. Run this on $host:` | `stopped`, `marshal daemon restart` |
| a pass past `factoryPassStuckAfter` | `No new work is starting` | `The factory has been on one step since ${exactTimeLabel(passStartedAt)}.` | `warning` |
| `failures > 0` | `The factory hit an error` when it is 1, else `The factory hit an error $n times in a row` | `It keeps trying. The error: $reported`, or `It keeps trying.` when `reported` is empty | `warning` |
| `failingItems > 0` | `Checks can't be read for $n item` or `items` | `Their checks and merges wait. The factory keeps trying, and agents keep working.` | `warning` |
| `restart` with `refused` | `The new build failed to start` | the refusal | `warning` |
| `restart` without | `A new build is ready` | `It loads when nothing is running`, then ` (waiting for: $waitingFor)` when there is one, then `. To load it now, run this on $host:` | `note`, `marshal daemon restart` |

3. When the scheduler is `stuck` and `health.lastError` is not empty, that row's detail is `Nothing moves until Marshal restarts. The error: $lastError. Run this on $host:`. A stuck scheduler adds no row for a long pass: both say the same thing.
4. Delete the row for `forgePausedTil`, the loop over `providerPauses` and the loop over `providerPools`. Write `factoryWaits` beside `factoryHealthRows` with the same time checks: `'Checks resume at ${localClockLabel(until, now)}'` for the forge, and `'${providerDisplayName(pool.provider)} takes more work at ${localClockLabel(retry, now)}'` for each pool whose provider has no pause in force.
5. After the other rows, add one for each of `health.signals`: the title is the signal's `text`; the tone is `warning` when `severity == 'warn'`, else `note`; the detail is by `kind`: `tmp_space` → `Builds may start to fail.`, `model_failures` → `The factory tries them again, so work is slower.`, `review_escape` → `Its reviews may be missing problems.`, anything else empty.
6. In `_restartRow`, the title becomes `'Restarting to $to'`, the detail is `what` with its first letter in upper case, then `explanation`, then a full stop, and the tone is `note`. `value:` becomes `age:`. Nothing else in it changes.
7. Before it answers, `factoryHealthRows` sorts its rows by `tone.index`, keeping the order above among equals (`List.sort` is not stable: compare the original index second).
8. In `FloorHealthLine` and `floorHealthLine`, replace `signals` with `waits`. In `FloorHealthBar.build`, replace the `floorSignalPills` line with one `Text(wait, style: e.small.tint(e.muted))` for each wait, placed straight after the scheduler's word, and delete `floorSignalPills` and its doc comment. In `_scheduler`, `'stopped'` answers `(Status.failed, 'Stopped')`.
9. In `work_place.dart`, build the block's rows with `row.onHost(name)` in place of the `HealthRow('$name · ${row.name}', …)` copy. Pass `waits:` to `floorHealthLine`: every wait of every host in `healthHosts`, with `' on $name'` after it when there is more than one host. Delete the `signals:` argument.
10. So that the tree builds until Task 3, `_healthSection` in `floor_screen.dart` reads `row.title`, `row.detail` and `row.age`. Change the fixtures in `screens.dart` that build a `HealthRow` or pass `signals:`: `_floorUnwell` uses the exact words of the table's first and last rows, and `_floorHostSignal` becomes a `FloorHealthLine` with `waits: ['Checks resume at 02:51']`, its case renamed `floor · a wait that clears itself`.

**Tests,** in the group that has `a healthy factory has no health rows`; change that group's other tests to the new words:

- `a stopped factory shows the restart command`
- `a stuck factory has one row, with its last error`
- `a forge pause is a wait and not a row`
- `a waiting provider is a wait, and a paused one is neither`: the pause's own line above the list says it.
- `a wait whose time has passed is gone`
- `a host signal is a row with what it means`, for the three kinds and an unknown one
- `rows come worst first and keep their order among equals`
- `a row on one of several hosts names it in the title`
- in the `health line` group, `waits are carried in order`

In `floor_signals_test.dart`, `header shows host signal` becomes `the status line says a wait in full`: at width 304 with one wait, the whole text is found and nothing overflows. `floor_list_test.dart` finds `Stopped` where it found `Paused` for a `stopped` scheduler.

**Verify:** `cd app && flutter analyze && flutter test test/model/floor_model_test.dart test/model/floor_list_model_test.dart test/ui/floor` passes.

**Commit:** `factory-health-cards: task 2 — the model says title, meaning and waits`, with the trailer `Plan-step: 2`.

## Task 3: The card in the kit

**Goal:** `AlertCard` exists, documented, in the gallery, and never cuts a word.

**Files:** `app/lib/src/ui/kit/alert_card.dart`, `app/lib/src/ui/kit/kit.dart`, `app/lib/src/ui/gallery/gallery.dart`, `docs/studio-flutter/design-system.md`, `app/test/kit/alert_card_test.dart`, the gallery goldens.

**Steps:**

1. Build it on `Surface` with `level: SurfaceLevel.bg` and the tone from `status`: `failed` → `failing`, `needsYou` → `attention`, anything else → `plain`. Inside, a row: a `Dot` of `status` whose tooltip is `Stopped`, `Warning` or `On its way` for the three tones, `Space.s8`, then an `Expanded` column.
2. The column is: a row of the title (`e.strong`, in an `Expanded`) and `age` (`e.monoSmall` in `muted`); the detail (`e.small` in `muted`) `Space.s4` under it; the command (`e.mono`) `Space.s4` under that; the actions in a `Wrap` with `Space.s8` between them, `Space.s8` under everything. No `maxLines` and no `overflow` anywhere.
3. Wrap the card in `Semantics(container: true)` so a screen reader reads it as one thing.
4. Add an `AlertCard` section to the gallery after `AttentionLine`: one of each tone, the red one with a command and a button, the amber one with a detail long enough to wrap.
5. In the design system's §5 table, add a row after `AttentionLine`: "`AlertCard` | Trouble above a list | What happened (`strong`) and what it means (`small`, `muted`), in full: it wraps and never cuts a word. `failing` when work has stopped, `attention` when it is slower, plain for something on its way. A command is `mono`. A button only for something that can be done there. One line with one link is an `AttentionLine`".
6. Regenerate the goldens on Linux: `cd app && flutter test --update-goldens test/gallery_test.dart`.

**Tests,** in `alert_card_test.dart`: `a long title and detail are drawn in full at 280 wide and text scale 2`, `the command is drawn and wraps`, `each status has its border`, `no detail, age, command or action draws nothing for it`.

**Verify:** `cd app && flutter test test/kit/alert_card_test.dart test/gallery_test.dart test/design_rules_test.dart test/contrast_test.dart` passes.

**Commit:** `factory-health-cards: task 3 — the card in the kit`, with the trailer `Plan-step: 3`.

## Task 4: The cards in Work

**Goal:** Work draws the block as cards, as the picture shows.

**Files:** `app/lib/src/ui/floor/floor_health.dart`, `app/lib/src/ui/floor/floor_screen.dart`, `app/test/ui/floor/floor_health_test.dart`, `app/test/ui/floor/floor_screen_test.dart`, `app/test/support/screens.dart`.

**Steps:**

1. Write `FloorHealthCards`. It draws the first `floorHealthCardsShown` rows as `AlertCard`s, `Space.s8` apart, in the order it was given. With more, a `Press` under them in `e.small` `accent` says `Show $n more`, and `Show fewer` once open. The state holds only whether it is open.
2. `HealthTone.stopped` is `Status.failed`, `warning` is `Status.needsYou`, `note` is `Status.idle`.
3. A row's buttons, in this order: `Copy command` when it has a `command`, which puts the command on the clipboard as `Copy details` does in `floor_list.dart`; `Pause running work now` when it has a `pause` and `onPause` is given; `See the update` when it has a `host` and `onOpenHostUpdate` is given.
4. In `floor_screen.dart`, `_healthSection(model)` becomes a `Padding` of `Space.s16` left and right around `FloorHealthCards`, with `onPause: _pauseRunningWork` only when `widget.onPauseRunningWork` is not null. Delete its unused `maxHeight` parameter, the `Factory health` label and the `Rows`.
5. Add two screen cases beside `floor · factory unwell`, both built through `factoryHealthRows`: `floor · checks can't be read` with `failingItems: 2`, and `floor · several troubles` with a stopped scheduler, a `tmp_space` signal at 91% and `failingItems: 2`.

**Tests,** in `floor_health_test.dart`:

- `every word of a card is drawn in a 304 wide column`: pump the `failingItems` row at width 304 and assert that the detail's `RenderParagraph.didExceedMaxLines` is false and the text is found whole
- `two cards are shown, and the third on asking`
- `Show fewer puts them back`
- `Copy command copies the command`
- `a restart offers the pause and the update`
- `a row with nothing to do has no button`

In `floor_screen_test.dart`, `an unwell factory shows its rows above the assembly line` and the two pause sheet tests use the new words. `a healthy floor shows no factory health` asserts there is no `AlertCard`.

**Verify:** `cd app && flutter test test/ui/floor test/overflow_test.dart test/states_test.dart test/tooltips_test.dart` passes. Then run `scripts/ui-shots.sh --review "floor · factory unwell" "floor · several troubles" "floor · a wait that clears itself"` and compare the pictures with `health.png`.

**Commit:** `factory-health-cards: task 4 — the cards in Work`, with the trailer `Plan-step: 4`.

## Final verification

```
gofmt -l web
go vet ./web/...
go test ./web/bridge/... -count=1
cd app && flutter analyze && flutter test
git grep -n "floorSignalPills\|Factory health'" -- app/lib app/test
```

The first and last print nothing.

## Integration note

Studio and bridge ship together. A newer Studio on an older daemon draws the old signal words as titles. No setting, contract field or stored data changes.
