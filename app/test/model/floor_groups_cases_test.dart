import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/dag_model.dart' show FloorDag;
import 'package:marshal_app/src/model/floor_list_model.dart';
import 'package:marshal_app/src/model/floor_model.dart' show FloorOrderSummary;
import 'package:marshal_app/src/model/thread_ref.dart' show ThreadStatus;
import 'package:marshal_app/src/model/work_item_model.dart' show Stage;

/// The Floor list's shared cases (floor design D3): the same JSON files the
/// TUI's Go port reads, so a grouping rule changed on one side and not the
/// other fails CI.
///
/// A case pins the *list* rules alone. Its `stage`, `status` and `summary` are
/// the Studio's derived values for the item, taken as given, so nothing here
/// re-derives them; see `testdata/floor-groups/README.md`.
void main() {
  final dir = Directory('../testdata/floor-groups');
  final cases =
      dir
          .listSync()
          .whereType<File>()
          .where((file) => file.path.endsWith('.json'))
          .toList()
        ..sort((a, b) => a.path.compareTo(b.path));

  test('the shared cases are where both suites look for them', () {
    expect(
      cases,
      isNotEmpty,
      reason: 'no cases in ${dir.absolute.path}; the Go port reads them too',
    );
  });

  for (final file in cases) {
    final raw = jsonDecode(file.readAsStringSync()) as Map<String, dynamic>;
    final name = raw['name'] as String? ?? file.uri.pathSegments.last;
    if (raw['grouping'] == 'stage') continue;
    test(name, () {
      final case_ = _Case(raw);
      final groups = floorListGroups(
        case_.orders,
        case_.statuses,
        case_.grouping,
        case_.now,
      );

      final want = (raw['groups'] as List).cast<Map<String, dynamic>>();
      expect(groups.map((group) => group.key).toList(), [
        for (final group in want) group['key'],
      ], reason: 'group keys');
      expect(groups.map((group) => group.title).toList(), [
        for (final group in want) group['title'],
      ], reason: 'group titles');

      for (var i = 0; i < want.length; i++) {
        final got = groups[i];
        final expected = want[i];
        expect(got.rows.map((row) => row.order.item.id).toList(), [
          for (final row in (expected['rows'] as List)) (row as Map)['item'],
        ], reason: '${expected['key']} rows');
        if (expected.containsKey('blockerLine')) {
          expect(
            got.blockerLine,
            expected['blockerLine'],
            reason: 'blocker line',
          );
        }
        if (expected.containsKey('mergedLine')) {
          expect(got.mergedLine, expected['mergedLine'], reason: 'merged line');
        }

        final rows = (expected['rows'] as List).cast<Map<String, dynamic>>();
        for (var r = 0; r < rows.length; r++) {
          final row = got.rows[r];
          final wantRow = rows[r];
          final where = '${expected['key']}/${wantRow['item']}';
          expect(
            row.forLabel,
            _expectedFor(wantRow['for'] as String, row.order.item),
            reason: '$where for',
          );
          if (wantRow.containsKey('now')) {
            expect(row.nowLine, wantRow['now'], reason: '$where now');
          }
          if (wantRow.containsKey('action')) {
            expect(row.action, wantRow['action'], reason: '$where action');
          }
          if (wantRow.containsKey('programme')) {
            expect(
              row.programmeLine,
              wantRow['programme'],
              reason: '$where programme',
            );
          }
        }
      }
    });
  }
}

/// A merged row shows its clock in the reader's zone; the shared case names it
/// in UTC, which is the TUI's own clock, so an "HH:mm" is converted here.
String _expectedFor(String want, FactoryItem item) {
  if (!RegExp(r'^\d\d:\d\d$').hasMatch(want)) return want;
  DateTime? latest;
  for (final record in item.completion?.records ?? const []) {
    final at = DateTime.tryParse(record.at);
    if (at == null) continue;
    if (latest == null || at.isAfter(latest)) latest = at;
  }
  return latest == null ? want : mergedClockLabel(latest);
}

/// One case file, read into the types `floorListGroups` takes.
class _Case {
  _Case(this.raw);

  final Map<String, dynamic> raw;

  DateTime get now => DateTime.parse(raw['now'] as String);
  String get host => raw['host'] as String? ?? 'strix';

  FloorGrouping get grouping => raw['grouping'] == 'programme'
      ? FloorGrouping.programme
      : FloorGrouping.waitingOn;

  List<FloorOrderSummary> get orders {
    final base = (raw['base'] as Map?)?.cast<String, dynamic>() ?? const {};
    final items = (raw['orders'] as List).cast<Map<String, dynamic>>();
    return [for (final order in items) _order(order, base)];
  }

  FloorOrderSummary _order(
    Map<String, dynamic> order,
    Map<String, dynamic> base,
  ) {
    final item = FactoryItem.fromJson({
      ...base,
      ...(order['item'] as Map).cast<String, dynamic>(),
    });
    final status = _threadStatus(order['status'] as String?);
    final ask = order['workerAsk'];
    return FloorOrderSummary(
      host: host,
      item: item,
      code: '',
      projectName: '',
      stage: _stage(order['stage'] as String?),
      status: status,
      doneSteps: 0,
      totalSteps: 0,
      progressLabel: '',
      summaryLabel: order['summary'] as String? ?? '',
      summaryStatus: status,
      dag: const FloorDag(nodes: [], edges: [], defaultSelectedId: null),
      workerAsk: ask == null
          ? null
          : FactoryWorkerAsk.fromJson((ask as Map).cast<String, dynamic>()),
    );
  }

  /// What the bridge derived for each item, by item id: a status it does not
  /// name is an item the bridge said nothing about.
  Map<(String, String), FactoryItemStatus> get statuses {
    final named =
        (raw['statuses'] as Map?)?.cast<String, dynamic>() ?? const {};
    return {
      for (final entry in named.entries)
        (host, entry.key): FactoryItemStatus.fromJson({
          'itemId': entry.key,
          'retryNeedsRounds': false,
          'unpushed': 0,
          'unpushedKnown': false,
          'observedAt': now.toIso8601String(),
          'waitingSince': '',
          ...(entry.value as Map).cast<String, dynamic>(),
        }),
    };
  }

  Stage _stage(String? name) => switch (name) {
    'plan' => Stage.plan,
    'implement' => Stage.implement,
    'checks' => Stage.checks,
    'review' => Stage.review,
    'ready' => Stage.ready,
    _ => Stage.plan,
  };

  ThreadStatus _threadStatus(String? name) => switch (name) {
    'needsYou' => ThreadStatus.needsYou,
    'running' => ThreadStatus.running,
    'ready' => ThreadStatus.ready,
    'failed' => ThreadStatus.failed,
    _ => ThreadStatus.idle,
  };
}
