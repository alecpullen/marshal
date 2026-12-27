# The Studio shows dates and times in the person's own time zone — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Factory key** `local-times`
**Needs:** `work-one-list` (item `5999d04c`), which rewrites the Work page's files.
**Base commit:** `main` at `7599a1a86` (#864). Anchors were checked there; the need moves some lines in `floor_list_model.dart`
and removes `floor_queue.dart`.
**Skill:** `marshal-writing-plans`

## Goal

Every date and time the Studio draws is in the device's own zone, from one function, and usage is grouped by the person's
days (L1–L6).

## Non-goals

The daily spending cap's reset, stored or sent times, logs, exports, the TUI, a setting to choose a zone, and 12-hour clocks.

## Assumptions (verified at the base)

- `exactTimeLabel` (`app/lib/src/model/work_item_model.dart`) formats in UTC and ends in " UTC". About 20 files import it with
  `show exactTimeLabel`.
- Copies of it: `_when` in `ui/automations/schedules_tab.dart`, `_resolvedAt` in `ui/library/suggestions_section.dart`,
  `_stampIn` in `ui/settings/hosts_section.dart`, and an inline one in `_standingRecord` in `ui/library/mcp_tab.dart`.
- `ui/inbox/answerable_ask.dart` passes `ask.since.toLocal().toString()` as `waitingSince`, which shows seconds and
  milliseconds.
- `_clockLabel` in `model/floor_list_model.dart` prints `at.hour` without converting, and `at` was parsed from a UTC stamp.
  `_clockLabel` in `model/floor_timeline_model.dart` is given converted times. The other clocks in `model/` convert.
- `_day` in `ui/thread/share_sheet.dart` prints a link's expiry date from the raw UTC stamp.
- The bridge groups usage in `usageKey` (`web/bridge/usage.go`) with `r.started().Format("2006-01-02")`, where `started()` is
  UTC, and fills empty days in `usageReport` with `from.UTC().Truncate(24 * time.Hour)`. `getUsage` is the only caller outside
  tests.
- `UsageModel.days` works out today's key from `_now().toUtc()`.
- CI runs in UTC, where a local time and a UTC time are the same. A test that only calls `toLocal()` proves nothing there, so
  the functions below take the conversion as a parameter.

## Contracts

New file `app/lib/src/model/local_time.dart`:

```dart
/// [at] in the zone of the device the Studio runs on.
DateTime deviceTime(DateTime at) => at.toLocal();

/// An exact time as a person reads it in their own zone: "2026-12-28 11:00"
/// (design-system.md §8). It names no zone, because every time the Studio
/// shows is in the same one.
///
/// [zone] converts the instant; only a test passes one, since a test host in
/// UTC cannot tell a local time from a UTC one.
String exactTimeLabel(
  DateTime at, {
  DateTime Function(DateTime at) zone = deviceTime,
});

/// [text] with every full RFC 3339 stamp in it as [exactTimeLabel] says it.
/// The factory writes such stamps inside its own sentences; anything that is
/// not a whole date, time and offset is left as it is.
String localTimesIn(
  String text, {
  DateTime Function(DateTime at) zone = deviceTime,
});
```

`work_item_model.dart` drops its own `exactTimeLabel` and has `export 'local_time.dart' show exactTimeLabel;`, so its importers
stay as they are.

`app/lib/src/client/bridge_client.dart`:

```dart
/// GET /api/usage?range=&by=&offset=: what the fleet spent over a window,
/// grouped by day, project, role or model. [offsetMinutes] is the reader's
/// offset from UTC, which decides where a day starts; without it the days are
/// UTC days. A daemon from before the offset ignores it.
Future<UsageReport> usage({
  String range = '7d',
  String by = 'project',
  int? offsetMinutes,
});
```

`web/bridge/usage.go`:

```go
// usageReport aggregates the ledger over the trailing window ending at now,
// grouped by day, project, role or model. A day is a day in loc.
func (f *Fleet) usageReport(window time.Duration, label, by string, now time.Time, loc *time.Location) (usageReport, error)

// usageOffset reads the offset parameter: the reader's minutes east of UTC.
// Empty is UTC. It reports false for anything that is not a whole number from
// -840 to 840.
func usageOffset(raw string) (*time.Location, bool)
```

## Task 1: Every exact time is local

**Goal:** L1, L2 and L3 hold for every time the Studio formats itself.

**Files:**
- Create: `app/lib/src/model/local_time.dart`, `app/test/model/local_time_test.dart`
- Modify: `app/lib/src/model/work_item_model.dart`, `app/lib/src/model/floor_list_model.dart`,
  `app/lib/src/ui/automations/schedules_tab.dart`, `app/lib/src/ui/library/suggestions_section.dart`,
  `app/lib/src/ui/library/mcp_tab.dart`, `app/lib/src/ui/settings/hosts_section.dart`,
  `app/lib/src/ui/inbox/answerable_ask.dart`, `app/lib/src/ui/thread/share_sheet.dart`,
  `app/lib/src/ui/gallery/gallery.dart`, `app/test/support/screens.dart`,
  `docs/studio-flutter/design-system.md`
- Test: the files named under Tests

**Steps:**
1. Add `local_time.dart` as declared. `localTimesIn` matches
   `\d{4}-\d\d-\d\dT\d\d:\d\d(?::\d\d(?:\.\d+)?)?(?:Z|[+-]\d\d:\d\d)`; a match `DateTime.tryParse` refuses stays as it was.
2. Move `exactTimeLabel` as the contract says. Replace the four copies with it: delete `_stampIn` and call `exactTimeLabel`
   from its callers in `hosts_section.dart`. `_when` and `_resolvedAt` keep their handling of an empty or unreadable stamp.
   Remove the doc comments that say a time is in UTC "so it reads the same wherever the window is".
3. `answerable_ask.dart`: `waitingSince: exactTimeLabel(ask.since)`. `_day` in `share_sheet.dart` takes the date from
   `deviceTime(at)`.
4. `floor_list_model.dart`'s `_clockLabel` converts with `deviceTime` before it reads the hour and minute. Give it the same
   `zone` parameter, make it public as `mergedClockLabel`, and mark it `@visibleForTesting`.
5. In `schedules_tab.dart`'s `_about`, the cron line always names its zone: `'$cron ${timezone.isEmpty ? 'UTC' : timezone}'`,
   except for "No cron yet", which names none.
6. Drop " UTC" from the `ageTip` fixtures in `gallery.dart` and `screens.dart`. They are tooltips, so no golden changes; if one
   does, stop and find out why.
7. In design-system.md §8, after "Exact times are in the tooltip.", say that every date and time is in the device's own zone
   and names no zone, that `exactTimeLabel` makes them, and that a schedule's cron line is the one place that names a zone.

**Tests:** in `local_time_test.dart`, with a `zone` that adds eleven hours:
- `an exact time is in the reader's zone and names none`: 2026-12-27 13:30 UTC reads `2026-12-28 00:30`.
- `a stamp inside a sentence is said as a local exact time`: one ending in `Z` and one ending in `+11:00`, each with the words
  around it unchanged.
- `a date alone and a broken stamp are left as they are`.

In `app/test/model/floor_list_model_test.dart`: `a merged row's time is in the reader's zone`, through `mergedClockLabel`.
In `app/test/ui/automations_test.dart`: `a schedule with no zone of its own says its cron is in UTC`.
Update the expectations that hold " UTC" in `work_item_model_test.dart`, `automations_test.dart`,
`factory/work_item_drill_in_test.dart`, `library/merge_grant_test.dart`, `recall_test.dart`, `kit/activity_row_test.dart` and
`kit/work_row_test.dart`. Where the screen formats the time, the expected text is `exactTimeLabel(<the instant>)`, so the test
passes in any zone.

**Verify:** `cd app && flutter analyze && flutter test test/model/local_time_test.dart test/model/work_item_model_test.dart
test/model/floor_list_model_test.dart test/ui/automations_test.dart test/ui/factory/work_item_drill_in_test.dart
test/ui/library/merge_grant_test.dart test/ui/recall_test.dart test/kit test/gallery_test.dart`

**Commit:** `Local times 1: every exact time is in the device's zone`, with the trailer `Plan-step: 1`.

## Task 2: Times inside the factory's sentences are local

**Goal:** L5.

**Files:**
- Modify: `app/lib/src/model/work_item_model.dart`, `app/lib/src/model/dag_model.dart`,
  `app/lib/src/model/floor_list_model.dart`, `app/lib/src/model/floor_model.dart`, `app/lib/src/model/marshal_blocker.dart`
- Test: `app/test/model/work_item_model_test.dart`, `app/test/model/marshal_blocker_test.dart`

**Steps:**
1. Wrap the text in `localTimesIn` where a model takes a decision's reason to show it: each `decision.reason` in the files
   above, and `item.decision?.reason` in `work_item_model.dart`. Leave the comparison `was.reason.trim() != now.reason.trim()`
   and any code that matches a reason against a pattern on the raw text.
2. In `activityOf`, apply it to the entry's `text` and `detail` after they are chosen, so the matching in `activitySentence`
   still reads the raw message. Do the same for the message `ConflictView` is given.

**Tests:**
- `work_item_model_test.dart`: `a decision's reason says its times as local exact times`, and
  `an activity entry says its times as local exact times, in its text and its detail`. Expect `exactTimeLabel(<the instant>)`
  in the text and no `T00:00:00Z`.
- `marshal_blocker_test.dart`: `a blocker's reason says its times as local exact times`.

**Verify:** `cd app && flutter test test/model`

**Commit:** `Local times 2: stamps in the factory's sentences are local`, with the trailer `Plan-step: 2`.

## Task 3: Usage is grouped by the person's days

**Goal:** L4.

**Files:**
- Modify: `web/bridge/usage.go`, `web/bridge/contract/usage.go` (the route's comment only),
  `web/bridge/testdata/studio_requests.json`, `app/lib/src/client/bridge_client.dart`, `app/lib/src/model/usage_model.dart`,
  `app/lib/src/model/overview_model.dart`, `app/lib/src/client/contract.g.dart` (regenerated)
- Test: `web/bridge/usage_test.go`, `web/bridge/reviewfix_test.go`, `app/test/client/requests_test.dart`,
  `app/test/model/usage_model_test.dart`, `app/test/model/overview_model_test.dart`

**Steps:**
1. Add `usageOffset` and give `usageReport` and `usageKey` the location. `getUsage` answers 400 with
   `offset must be whole minutes from -840 to 840` when `usageOffset` refuses. A row's day is `r.started().In(loc)`.
2. Fill empty days from the first local midnight, not with `Truncate`, which only finds midnight in UTC:

```go
first := from.In(loc)
for d := time.Date(first.Year(), first.Month(), first.Day(), 0, 0, 0, 0, loc); !d.After(now); d = d.AddDate(0, 0, 1) {
```

3. The existing tests pass `time.UTC` and keep their expectations.
4. The client sends `offset` only when `offsetMinutes` is given. `UsageModel.load` and `_readUsage` in `overview_model.dart`
   send it with `by: 'day'` only: `_now().timeZoneOffset.inMinutes` in the first, the device's clock in the second.
5. `UsageModel.days` works out today from `_now()` in the device's zone. Replace the comment that says the days are UTC days.
6. `requests_test.dart` calls `usage` with every parameter set, so the recorded request gains `offset`. Regenerate it with
   `UPDATE_STUDIO_REQUESTS=1` as that test's header says, and the Dart contract with
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.

**Tests:**
- `TestUsageReportGroupsByTheReadersDay`: with an offset of 660, a turn at 12:59 UTC and one at 13:01 UTC fall on different
  days, and the series has every local day of the window with no gap, the last being now's local day.
- `TestUsageReportDaysWestOfUTC`: the same at -480, around 08:00 UTC.
- `TestUsageRouteValidatesParams` gains `offset=660` and `offset=-480` (200), and `offset=900`, `offset=1.5` and `offset=east`
  (400).
- `usage_model_test.dart`: replace `days are the bridge's UTC days, the newest seven` with
  `today is the reader's day, not UTC's`; its `_Ahead` clock gains `timeZoneOffset`. Add
  `the days are asked for with the reader's offset, and the split is not`.
- `overview_model_test.dart`: `spend by day is asked for with the reader's offset`.

**Verify:** `go vet ./web/... && go test ./web/bridge/... && cd app && flutter test test/client test/model`

**Commit:** `Local times 3: usage days start at the reader's midnight`, with the trailer `Plan-step: 3`.

## Task 4: A guard against UTC on screen

**Goal:** L6.

**Files:**
- Modify: `app/test/design_rules_test.dart`

**Steps:**
1. Add a test beside the one that finds an error's own text, over the same trees. It fails on a string literal that ends in a
   space and `UTC`, reported as `path:line`, with the message "a time is shown in UTC; use exactTimeLabel". `'UTC'` alone and
   `'UTC or Australia/Sydney'` are allowed.

**Tests:** `no time is shown in UTC`. It checks its own pattern first: it matches `'${two(utc.minute)} UTC'` and
`'2026-11-17 11:52 UTC'`, and does not match `'UTC'` or `'UTC or Australia/Sydney'`.

**Verify:** `cd app && flutter test test/design_rules_test.dart`

**Commit:** `Local times 4: a test keeps UTC off the screens`, with the trailer `Plan-step: 4`.

## Final verification

```bash
gofmt -l web && go vet ./... && go test ./web/...
cd app && flutter analyze && flutter test
```

Then run the model and UI tests once more with `TZ=Australia/Sydney` set and once with `TZ=America/Los_Angeles`. They must pass
in both.

## Integration note

The daemon and the Studio ship together. An older daemon ignores `offset`, and an older Studio sends none, so either may be
updated first.
