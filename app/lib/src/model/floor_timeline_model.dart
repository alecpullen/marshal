// The Floor's Timeline view (floor-attention D7, D8): the bridge's journalled
// spans on each item, grouped into the same programmes as the attention list.
//
// A timeline that has not arrived still has a row. The alternative — adding a
// row when its read finishes — makes the programme list move underneath the
// person just as they are about to open an item.

import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';
import '../ui/kit/time_track.dart';
import 'age.dart';
import 'floor_list_model.dart';
import 'floor_model.dart' show FloorOrderSummary, mergedAtOf;

/// The shared time windows, so the range control and every track agree on the
/// part of an item's journal being shown.
enum FloorRange {
  /// A short window keeps the current round's changes visible in detail.
  twoHours,

  /// Half a day shows a working session without making short spans vanish.
  twelveHours,

  /// Three days covers a whole submission, including a long wait on a person.
  threeDays,
}

/// One item's row on the Timeline: its existing Floor order and the spans the
/// bridge has read for it.
@immutable
class FloorTimelineRow {
  /// A row carries its opener so a title's tap does not need a new closure in
  /// every widget build.
  const FloorTimelineRow({
    required this.order,
    required this.spans,
    required this.onTap,
  });

  /// The order supplies the item's identity, title and programme to the view.
  final FloorOrderSummary order;

  /// Empty while the item's timeline is unread, keeping its row in place.
  final List<TimeSpanData> spans;

  /// Opens this row's item on its own host.
  final VoidCallback onTap;
}

/// The item timelines as programme-labelled rows (D4, D7).
///
/// Programme names and ranks come from the attention list itself: a programme
/// is ranked by its first open item, and ungrouped work comes last in *Other
/// work items*. Within each programme the rows use the list's Waiting on
/// order, rather than introducing a third ordering for the same work.
///
/// [statuses] is the same map the attention list was built from, so the two
/// order the same rows the same way: the bridge's `waitingSince` is the only
/// source of an age, and an empty map would silently fall back to item-id
/// order while the list beside it read oldest-wait-first.
///
/// [timelineOf] answers the last read for a host and item id, or null when
/// there has been no read. [range] and [now] bound the merge markers; [open]
/// is carried by each row for its title's tap.
List<(String programme, List<FloorTimelineRow> rows)> floorTimelineRows(
  List<FloorOrderSummary> orders,
  FactoryTimeline? Function(String host, String id) timelineOf,
  FloorRange range,
  DateTime now,
  void Function(String host, String id) open, {
  Map<(String, String), FactoryItemStatus> statuses = const {},
}) {
  // Only the rows this range can cover: an item merged before it started is
  // not on this axis (D8), however wide the model's own set is.
  final shown = floorTimelineOrders(orders, range, now);
  final waitingRows = floorListGroups(
    shown,
    statuses,
    FloorGrouping.waitingOn,
    now,
    includeEarlierMerges: true,
  ).expand((group) => group.rows).toList();
  final waitingOrder = <(String, String), int>{
    for (final (index, row) in waitingRows.indexed)
      (row.order.host, row.order.item.id): index,
  };
  final since = floorRangeSince(range, now);

  return [
    for (final group in floorListGroups(
      shown,
      statuses,
      FloorGrouping.programme,
      now,
      includeEarlierMerges: true,
    ))
      (
        group.title,
        List<FloorTimelineRow>.unmodifiable([
          for (final row in _inWaitingOrder(group.rows, waitingOrder))
            _timelineRow(row.order, timelineOf, since, now, open),
        ]),
      ),
  ];
}

/// The beginning of [range] at [now], for both the timeline read and its axis.
/// Keeping the calculation beside the enum prevents the control and the
/// request from naming different windows.
DateTime floorRangeSince(FloorRange range, DateTime now) => switch (range) {
  FloorRange.twoHours => now.subtract(const Duration(hours: 2)),
  FloorRange.twelveHours => now.subtract(const Duration(hours: 12)),
  FloorRange.threeDays => now.subtract(const Duration(days: 3)),
};

/// The orders [range] can draw rows for at [now]: every open item, and the
/// items that merged inside the range (D8).
///
/// [orders] may reach back further — the model keeps every item merged inside
/// its widest window so a change of range needs no rebuild — so this narrows
/// it. An open item has merged nowhere and is always drawn, however its clock
/// reads, which is also why a read asks for its timeline whatever the range.
List<FloorOrderSummary> floorTimelineOrders(
  List<FloorOrderSummary> orders,
  FloorRange range,
  DateTime now,
) {
  final since = floorRangeSince(range, now);
  return [
    for (final order in orders)
      if (!_mergedBefore(order, since)) order,
  ];
}

/// Whether [order] merged before [since], and so cannot be on its axis.
bool _mergedBefore(FloorOrderSummary order, DateTime since) {
  final merged = mergedAtOf(order.item);
  return merged != null && merged.isBefore(since);
}

/// Every order the Timeline view must read for [range] at [now]: the rows its
/// axis draws, and [owned] — every item the Floor owns.
///
/// The axis alone would not do. The health line's "Lost in 12h" is summed over
/// [owned] and printed only once each of them holds a twelve-hour read (D9),
/// so a read set narrowed to the axis leaves an item merged earlier today —
/// inside the twelve hours, outside a 12 h axis — unread, and the line says
/// nothing for as long as that range is shown. Reading both keeps the phrase
/// the measurement it claims to be, and costs the axis nothing: an owned item
/// the range draws is named once.
List<FloorOrderSummary> floorTimelineReads(
  List<FloorOrderSummary> orders,
  List<FloorOrderSummary> owned,
  FloorRange range,
  DateTime now,
) {
  final seen = <(String, String)>{};
  final reads = <FloorOrderSummary>[];
  for (final order in [...floorTimelineOrders(orders, range, now), ...owned]) {
    if (seen.add((order.host, order.item.id))) reads.add(order);
  }
  return reads;
}

/// A span as one sentence, e.g. "Waiting on you, 04:42 to now, 8h 23m".
///
/// An empty or zero [FactoryTimelineSpan.end] is the contract's open span, so
/// its words and duration run to [now]. Times read as the viewer's local wall
/// clock, while the duration remains the exact elapsed time between instants.
String spanLabel(FactoryTimelineSpan span, DateTime now) {
  final start = DateTime.parse(span.start).toLocal();
  final end = _spanEnd(span)?.toLocal();
  return _spanLabel(span.kind, start, end, now);
}

/// Where this device keeps the Timeline range, so a reload does not reset the
/// window the person was reading.
const floorRangePreference = 'floor.range';

/// The range a stored preference names, or the default — twelve hours — when
/// it names none. A value written by another version opens on the default
/// rather than failing, as a stored grouping does.
FloorRange floorRangeOf(String? name) {
  for (final value in FloorRange.values) {
    if (value.name == name) return value;
  }
  return FloorRange.twelveHours;
}

/// The range in the range control's own words: "2 h", "12 h", "3 d".
String floorRangeWords(FloorRange range) => switch (range) {
  FloorRange.twoHours => '2 h',
  FloorRange.twelveHours => '12 h',
  FloorRange.threeDays => '3 d',
};

/// The time the factory could not account for over the last twelve hours, or
/// null when it has not been measured over that window.
///
/// D9's number is a measurement, not a floor: it is answered only once every
/// [orders] item holds a timeline that reaches back over the whole trailing
/// twelve hours — a 2 h range cannot answer for it, so the phrase is left out.
/// A partial sum would understate the night, so the line says nothing rather
/// than less than the truth.
///
/// The sum comes from the held spans clipped to the trailing twelve hours, not
/// from the served totals: an incremental refresh keeps the range's first left
/// edge and moves only its right one (D8's caching), so the window a held
/// timeline declares grows as the view is left open, while the phrase it is
/// printed under keeps saying twelve hours.
Duration? floorLostInTwelveHours(
  List<FloorOrderSummary> orders,
  FactoryTimeline? Function(String host, String id) timelineOf,
) {
  if (orders.isEmpty) return null;
  var seconds = 0;
  for (final order in orders) {
    final timeline = timelineOf(order.host, order.item.id);
    if (timeline == null) return null;
    final since = DateTime.tryParse(timeline.since);
    final until = DateTime.tryParse(timeline.until);
    // An older daemon's empty answer has no window, so it says nothing about
    // the last twelve hours.
    if (since == null || until == null) return null;
    final from = until.subtract(_twelveHours);
    // The read must cover the trailing twelve hours; the 2 h range does not.
    // A read a few minutes short answers slightly short rather than at all, so
    // the drift between the two clocks never blanks the line.
    if (since.isAfter(from.add(_lostWindowSlack))) return null;
    seconds += _spanSeconds(timeline.spans, 'lost', from, until);
  }
  return Duration(seconds: seconds);
}

/// The item's totals per kind over the trailing [window] ending at the read's
/// own `until`, in the kit's vocabulary, so a chip names the same thing a
/// span's colour does (D7).
///
/// They are recomputed from the held spans rather than copied from the served
/// totals, for the same reason the health line is: an incremental refresh keeps
/// the range's first left edge and moves only its right one, so a held timeline
/// declares a window that grows while the heading above the chips still says
/// "Last 12 hours". Clipping makes the words true.
Map<TimeSpanKind, Duration> floorTimelineTotals(
  FactoryTimeline? timeline, {
  Duration window = const Duration(hours: 12),
}) {
  if (timeline == null) return const {};
  final until = DateTime.tryParse(timeline.until);
  if (until == null) return const {};
  var from = until.subtract(window);
  final since = DateTime.tryParse(timeline.since);
  if (since != null && since.isAfter(from)) from = since;
  final totals = <TimeSpanKind, Duration>{};
  for (final span in timeline.spans) {
    final clipped = _clipSpan(span, from, until);
    if (clipped == null) continue;
    final elapsed = clipped.end.difference(clipped.start);
    if (elapsed <= Duration.zero) continue;
    final kind = _timeSpanKind(span.kind);
    totals[kind] = (totals[kind] ?? Duration.zero) + elapsed;
  }
  return totals;
}

const _twelveHours = Duration(hours: 12);

/// How far a read may fall short of the trailing window and still count as
/// covering it: the bridge's window is its own `now`, so only clock drift and
/// the round trip sit between the two stamps. Five minutes is more than either
/// and far less than the gap a 2 h or 3 d range leaves.
const _lostWindowSlack = Duration(minutes: 5);

/// How many seconds of [kind]'s spans fall inside [from]..[until]. An open span
/// runs to [until], as it does on every axis this file draws.
int _spanSeconds(
  List<FactoryTimelineSpan> spans,
  String kind,
  DateTime from,
  DateTime until,
) {
  var seconds = 0;
  for (final span in spans) {
    if (span.kind != kind) continue;
    final clipped = _clipSpan(span, from, until);
    if (clipped == null) continue;
    seconds += clipped.end.difference(clipped.start).inSeconds;
  }
  return seconds;
}

/// [span]'s part inside [from]..[until], or null when none of it is inside.
/// An open span ends at [until].
({DateTime start, DateTime end})? _clipSpan(
  FactoryTimelineSpan span,
  DateTime from,
  DateTime until,
) {
  final start = DateTime.tryParse(span.start);
  if (start == null) return null;
  final end = _spanEnd(span) ?? until;
  final clippedStart = start.isBefore(from) ? from : start;
  final clippedEnd = end.isAfter(until) ? until : end;
  if (!clippedEnd.isAfter(clippedStart)) return null;
  return (start: clippedStart, end: clippedEnd);
}

/// One item's spans as the kit draws them, with the merge marker D7 asks for.
/// The same mapping the timeline rows use, so the item view and the Timeline
/// view can never disagree about a span's kind.
List<TimeSpanData> floorTimelineSpans(FactoryTimeline? timeline, DateTime now) {
  final spans = <TimeSpanData>[];
  for (final span in timeline?.spans ?? const <FactoryTimelineSpan>[]) {
    final data = _spanData(span, now);
    // An unreadable timestamp is not evidence for a span at the epoch.
    if (data != null) spans.add(data);
  }
  return spans;
}

List<FloorListRow> _inWaitingOrder(
  List<FloorListRow> rows,
  Map<(String, String), int> waitingOrder,
) {
  final ordered = [...rows]
    ..sort((a, b) {
      final byOrder =
          (waitingOrder[(a.order.host, a.order.item.id)] ?? rows.length)
              .compareTo(
                waitingOrder[(b.order.host, b.order.item.id)] ?? rows.length,
              );
      if (byOrder != 0) return byOrder;
      final byID = a.order.item.id.compareTo(b.order.item.id);
      if (byID != 0) return byID;
      return a.order.host.compareTo(b.order.host);
    });
  return ordered;
}

FloorTimelineRow _timelineRow(
  FloorOrderSummary order,
  FactoryTimeline? Function(String host, String id) timelineOf,
  DateTime since,
  DateTime now,
  void Function(String host, String id) open,
) {
  final spans = floorTimelineSpans(timelineOf(order.host, order.item.id), now);

  final mergedAt = mergedAtOf(order.item);
  if (mergedAt != null && !mergedAt.isBefore(since) && !mergedAt.isAfter(now)) {
    final at = mergedAt.toLocal();
    spans.add(
      TimeSpanData(
        kind: TimeSpanKind.merged,
        start: at,
        // A merge is a moment. TimeTrack gives zero-width spans their minimum
        // visible width and paints this one's diamond at its start.
        end: at,
        label: 'Merged, ${_clockLabel(at)}',
      ),
    );
  }

  return FloorTimelineRow(
    order: order,
    spans: List<TimeSpanData>.unmodifiable(spans),
    onTap: () => open(order.host, order.item.id),
  );
}

TimeSpanData? _spanData(FactoryTimelineSpan span, DateTime now) {
  final parsed = DateTime.tryParse(span.start);
  if (parsed == null) return null;
  final start = parsed.toLocal();
  final end = _spanEnd(span)?.toLocal();
  return TimeSpanData(
    kind: _timeSpanKind(span.kind),
    start: start,
    end: end,
    label: _spanLabel(span.kind, start, end, now),
  );
}

TimeSpanKind _timeSpanKind(String kind) => switch (kind) {
  'working' => TimeSpanKind.working,
  'reviewing' => TimeSpanKind.reviewing,
  'checks' => TimeSpanKind.checks,
  'person' => TimeSpanKind.person,
  'lost' => TimeSpanKind.lost,
  'queued' => TimeSpanKind.queued,
  // The contract deliberately allows a newer bridge to add a kind. Keep that
  // time visible as lost rather than dropping work the Studio cannot explain.
  _ => TimeSpanKind.lost,
};

String _spanLabel(String kind, DateTime start, DateTime? end, DateTime now) {
  final words = switch (kind) {
    'working' => 'Working',
    'reviewing' => 'Reviewing',
    'checks' => 'Checks',
    'person' => 'Waiting on you',
    'queued' => 'Queued',
    'lost' => 'Lost: the factory could not tell what happened',
    _ => 'Lost: the factory could not tell what happened',
  };
  return '$words, ${_clockLabel(start)} to '
      '${end == null ? 'now' : _clockLabel(end)}, '
      '${_spanDuration(start, end ?? now)}';
}

DateTime? _spanEnd(FactoryTimelineSpan span) {
  final raw = span.end.trim();
  if (raw.isEmpty) return null;
  final end = DateTime.tryParse(raw);
  // Go's zero time is year one; an empty string is its hand-written fixture
  // equivalent. Neither says that work ended at the beginning of the calendar.
  if (end == null || end.year <= 1) return null;
  return end;
}

String _spanDuration(DateTime start, DateTime end) {
  final elapsed = end.difference(start);
  if (elapsed.inDays > 0) {
    // relativeAge intentionally reduces an old age to whole days. A span still
    // names its remaining hours, because "2d" and "2d 23h" are different waits.
    final hours = elapsed.inHours.remainder(24);
    return hours == 0 ? '${elapsed.inDays}d' : '${elapsed.inDays}d ${hours}h';
  }
  // A duration is not an age: a just-started span is "0m", not another "now".
  if (elapsed.inMinutes < 1) return '0m';
  return relativeAge(start, end);
}

String _clockLabel(DateTime at) {
  String two(int value) => value.toString().padLeft(2, '0');
  return '${two(at.hour)}:${two(at.minute)}';
}
