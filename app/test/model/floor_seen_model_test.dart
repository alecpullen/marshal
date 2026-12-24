import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/dag_model.dart' show FloorDag;
import 'package:marshal_app/src/model/factory_priority.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/floor_seen_model.dart';
import 'package:marshal_app/src/model/thread_ref.dart';
import 'package:marshal_app/src/model/work_item_model.dart' show Stage;

import '../support/seen.dart';
import 'support.dart';

FloorOrderSummary _summary({
  String host = 'local',
  FactoryItem? item,
  Stage stage = Stage.implement,
  ThreadStatus status = ThreadStatus.running,
  String progressLabel = 'Round 1',
  String summaryLabel = 'Implementing',
  bool held = false,
  bool handover = false,
  FactoryHold? hold,
  FactoryWorkerAsk? workerAsk,
  PriorityInfo priority = const PriorityInfo.normal(),
  String placedHost = '',
  DateTime? unreachableSince,
  FactoryHostLoss? hostLoss,
}) => FloorOrderSummary(
  host: host,
  item: item ?? factoryItem(),
  code: '#wo-1',
  projectName: 'marshal',
  stage: stage,
  status: status,
  doneSteps: 0,
  totalSteps: 0,
  progressLabel: progressLabel,
  summaryLabel: summaryLabel,
  summaryStatus: status,
  dag: const FloorDag(nodes: [], edges: [], defaultSelectedId: null),
  held: held,
  hold: hold,
  handover: handover,
  workerAsk: workerAsk,
  priority: priority,
  placedHost: placedHost,
  unreachableSince: unreachableSince,
  hostLoss: hostLoss,
);

void main() {
  final base = DateTime.utc(2026, 12, 12, 10);

  group('snapshotOf', () {
    void differs(FloorOrderSummary changed) {
      final before = _summary(item: factoryItem());
      expect(snapshotOf(changed), isNot(snapshotOf(before)));
    }

    test('two equal orders snapshot equal', () {
      expect(snapshotOf(_summary()), snapshotOf(_summary()));
    });

    test('stage', () => differs(_summary(stage: Stage.checks)));

    test('status', () => differs(_summary(status: ThreadStatus.failed)));

    test('item.state', () {
      differs(_summary(item: factoryItem(state: 'checking')));
    });

    test('decision kind', () {
      differs(
        _summary(
          item: factoryItem(
            decision: FactoryDecision.fromJson({
              'id': 'dec-1',
              'kind': 'question',
              'question': '',
              'reason': '',
              'effectId': '',
              'createdAt': '2026-12-12T09:00:00Z',
            }),
          ),
        ),
      );
    });

    test('decision id', () {
      differs(
        _summary(
          item: factoryItem(
            decision: FactoryDecision.fromJson({
              'id': 'dec-2',
              'kind': 'question',
              'question': '',
              'reason': '',
              'effectId': '',
              'createdAt': '2026-12-12T09:00:00Z',
            }),
          ),
        ),
      );
    });

    test('PR headSHA', () {
      differs(
        _summary(
          item: factoryItem(prs: [factoryPR(headSHA: 'head-9')]),
        ),
      );
    });

    test('PR state', () {
      differs(
        _summary(
          item: factoryItem(prs: [factoryPR(state: 'merged')]),
        ),
      );
    });

    test('PR draft', () {
      differs(_summary(item: factoryItem(prs: [factoryPR(draft: true)])));
    });

    test('PR mergeable', () {
      final json = factoryPR().toJson()..['mergeable'] = 'conflicting';
      differs(_summary(item: factoryItem(prs: [FactoryPR.fromJson(json)])));
    });

    test('round count', () {
      differs(_summary(item: factoryItem(rounds: [factoryRound(number: 1)])));
    });

    test('last round CI head', () {
      differs(
        _summary(
          item: factoryItem(
            rounds: [
              factoryRound(
                ci: factoryCI(headSHA: 'head-9', checks: [factoryCheck()]),
              ),
            ],
          ),
        ),
      );
    });

    test('last round check status', () {
      differs(
        _summary(
          item: factoryItem(
            rounds: [
              factoryRound(
                ci: factoryCI(checks: [factoryCheck(status: 'in_progress')]),
              ),
            ],
          ),
        ),
      );
    });

    test('last round check conclusion', () {
      differs(
        _summary(
          item: factoryItem(
            rounds: [
              factoryRound(
                ci: factoryCI(checks: [factoryCheck(conclusion: 'failure')]),
              ),
            ],
          ),
        ),
      );
    });

    test('summaryLabel', () => differs(_summary(summaryLabel: 'Checking')));

    test('progressLabel', () => differs(_summary(progressLabel: 'Round 2')));

    test('held', () => differs(_summary(held: true)));

    test('handover', () => differs(_summary(handover: true)));

    test('hold', () {
      differs(
        _summary(
          hold: FactoryHold.fromJson({
            'reason': 'daemon_update',
            'step': 'implement',
            'until': '',
          }),
        ),
      );
    });

    test('workerAsk', () {
      differs(
        _summary(
          workerAsk: FactoryWorkerAsk.fromJson({
            'agentId': 'ag-1',
            'kind': 'question',
            'requestId': 'req-1',
            'since': '2026-12-12T09:00:00Z',
          }),
        ),
      );
    });

    test('placedHost', () => differs(_summary(placedHost: 'box')));

    test('unreachableSince', () {
      differs(_summary(unreachableSince: DateTime.utc(2026, 12, 12, 9)));
    });

    test('hostLoss', () {
      differs(
        _summary(
          hostLoss: FactoryHostLoss.fromJson({'host': 'box', 'key': 'k-1'}),
        ),
      );
    });

    test('priority', () {
      differs(
        _summary(
          priority: const PriorityInfo(
            own: FactoryPriority.urgent,
            effective: FactoryPriority.urgent,
          ),
        ),
      );
    });

    test('updatedAt', () {
      differs(
        _summary(item: factoryItem(updatedAt: DateTime.utc(2026, 12, 12, 9))),
      );
    });
  });

  group('describeMoved', () {
    test('stage', () {
      final before = snapshotOf(_summary(stage: Stage.implement));
      final after = snapshotOf(_summary(stage: Stage.checks));
      expect(describeMoved(before, after), ['Stage: Implement → Checks']);
    });

    test('needs you', () {
      final before = snapshotOf(_summary());
      final after = snapshotOf(
        _summary(
          item: factoryItem(
            decision: FactoryDecision.fromJson({
              'id': 'dec-1',
              'kind': 'decision',
              'question': '',
              'reason': '',
              'effectId': '',
              'createdAt': '2026-12-12T09:00:00Z',
            }),
          ),
        ),
      );
      expect(describeMoved(before, after), ['Needs you: decision']);
    });

    test('PR new commit', () {
      final before = snapshotOf(
        _summary(
          item: factoryItem(prs: [factoryPR(headSHA: 'head-1')]),
        ),
      );
      final after = snapshotOf(
        _summary(
          item: factoryItem(prs: [factoryPR(headSHA: 'head-2')]),
        ),
      );
      expect(describeMoved(before, after), ['PR: new commit']);
    });

    test('checks failed', () {
      final before = snapshotOf(
        _summary(
          item: factoryItem(
            rounds: [
              factoryRound(ci: factoryCI(checks: [factoryCheck()])),
            ],
          ),
        ),
      );
      final after = snapshotOf(
        _summary(
          item: factoryItem(
            rounds: [
              factoryRound(
                ci: factoryCI(checks: [factoryCheck(conclusion: 'failure')]),
              ),
            ],
          ),
        ),
      );
      expect(describeMoved(before, after), ['Checks: failed']);
    });

    test('several sentences in a fixed order', () {
      final before = snapshotOf(_summary(stage: Stage.implement));
      final after = snapshotOf(
        _summary(
          stage: Stage.checks,
          item: factoryItem(
            prs: [factoryPR(headSHA: 'head-2')],
            rounds: [
              factoryRound(
                ci: factoryCI(checks: [factoryCheck(conclusion: 'failure')]),
              ),
            ],
          ),
        ),
      );
      final sentences = describeMoved(before, after);
      expect(
        sentences,
        containsAll([
          'Stage: Implement → Checks',
          'PR: new commit',
          'Checks: failed',
        ]),
      );
      expect(
        sentences.indexOf('Stage: Implement → Checks'),
        lessThan(sentences.indexOf('PR: new commit')),
      );
      expect(
        sentences.indexOf('PR: new commit'),
        lessThan(sentences.indexOf('Checks: failed')),
      );
    });

    test('an identical pair gives an empty list', () {
      final one = snapshotOf(_summary());
      expect(describeMoved(one, one), isEmpty);
    });
  });

  group('the look rules', () {
    late Map<String, String> store;
    late FakeClock clock;
    late FloorSeenModel seen;

    setUp(() {
      store = {};
      clock = FakeClock(base);
      seen = FloorSeenModel(
        read: (key) => store[key],
        write: (key, value) => store[key] = value,
        now: clock.call,
      );
    });

    test('first look stamps silently', () {
      seen.beginLook([_summary(item: factoryItem(updatedAt: base))]);
      expect(seen.movedFor('local', 'item-1'), isNull);
      final stored = jsonDecode(store[floorSeenKey]!) as Map;
      expect(stored.keys, [
        jsonEncode(['local', 'item-1']),
      ]);
    });

    test('a change away latches Moved with its age and tooltip', () {
      seen.beginLook([_summary(item: factoryItem(updatedAt: base))]);
      seen.endLook();
      final changedAt = base.subtract(const Duration(minutes: 3));
      clock.now = base;
      seen.beginLook([
        _summary(
          stage: Stage.checks,
          item: factoryItem(state: 'checking', updatedAt: changedAt),
        ),
      ]);
      final mark = seen.movedFor('local', 'item-1');
      expect(mark, isNotNull);
      expect(mark!.label, 'Moved · 3m ago');
      expect(mark.tooltip, contains('Stage: Implement → Checks'));
    });

    test('a change while looking stamps without marking', () {
      seen.beginLook([_summary(item: factoryItem(updatedAt: base))]);
      clock.now = base.add(const Duration(minutes: 1));
      seen.witness([
        _summary(
          stage: Stage.checks,
          item: factoryItem(state: 'checking', updatedAt: base),
        ),
      ]);
      expect(seen.movedFor('local', 'item-1'), isNull);
      final stored = jsonDecode(store[floorSeenKey]!) as Map;
      final entry =
          jsonDecode(stored[jsonEncode(['local', 'item-1'])] as String) as Map;
      expect((entry['s'] as String), contains('"stage":"checks"'));
    });

    test('markSeen clears the mark and stamps', () {
      seen.beginLook([_summary(item: factoryItem(updatedAt: base))]);
      seen.endLook();
      seen.beginLook([
        _summary(
          stage: Stage.checks,
          item: factoryItem(state: 'checking', updatedAt: base),
        ),
      ]);
      expect(seen.movedFor('local', 'item-1'), isNotNull);
      var notified = 0;
      seen.addListener(() => notified++);
      seen.markSeen('local', 'item-1');
      expect(seen.movedFor('local', 'item-1'), isNull);
      expect(notified, 1);
    });

    test('an item opened before the first look is stamped without a mark', () {
      // A link opened the item on a cold mount: no look has run, so there is
      // no order to stamp here. The next look stamps it without latching.
      seen.markSeen('local', 'item-1');
      seen.beginLook([
        _summary(
          stage: Stage.checks,
          item: factoryItem(state: 'checking', updatedAt: base),
        ),
      ]);
      expect(seen.movedFor('local', 'item-1'), isNull);
      final stored = jsonDecode(store[floorSeenKey]!) as Map;
      final entry =
          jsonDecode(stored[jsonEncode(['local', 'item-1'])] as String) as Map;
      expect((entry['s'] as String), contains('"stage":"checks"'));
    });

    test('beginLook twice with the same state does not mark', () {
      seen.beginLook([_summary(item: factoryItem(updatedAt: base))]);
      seen.endLook();
      seen.beginLook([_summary(item: factoryItem(updatedAt: base))]);
      expect(seen.movedFor('local', 'item-1'), isNull);
    });

    test('an unseen item is stamped silently', () {
      seen.beginLook([_summary(item: factoryItem(updatedAt: base))]);
      expect(seen.movedFor('local', 'item-1'), isNull);
    });

    test('a change with foreground false does not stamp', () {
      seen.beginLook([_summary(item: factoryItem(updatedAt: base))]);
      final before = store[floorSeenKey];
      seen.setForeground(false);
      seen.beginLook([
        _summary(
          stage: Stage.checks,
          item: factoryItem(state: 'checking', updatedAt: base),
        ),
      ]);
      expect(store[floorSeenKey], before);
      expect(seen.movedFor('local', 'item-1'), isNull);
    });

    test('endLook then beginLook compares again', () {
      seen.beginLook([_summary(item: factoryItem(updatedAt: base))]);
      seen.endLook();
      seen.beginLook([
        _summary(
          stage: Stage.checks,
          item: factoryItem(state: 'checking', updatedAt: base),
        ),
      ]);
      expect(seen.movedFor('local', 'item-1'), isNotNull);
    });

    test('notice marks a moved item without stamping it', () {
      seen.beginLook([_summary(item: factoryItem(updatedAt: base))]);
      seen.endLook();
      final stored = store[floorSeenKey];
      seen.notice([
        _summary(
          stage: Stage.checks,
          item: factoryItem(state: 'checking', updatedAt: base),
        ),
      ]);
      final mark = seen.movedFor('local', 'item-1');
      expect(mark, isNotNull);
      expect(mark!.tooltip, contains('Stage: Implement → Checks'));
      // Now shows what moved without the person having looked: nothing is
      // written or stamped back.
      expect(store[floorSeenKey], stored);
    });

    test('notice does nothing for an unknown item', () {
      seen.notice([
        _summary(
          stage: Stage.checks,
          item: factoryItem(state: 'checking', updatedAt: base),
        ),
      ]);
      expect(seen.movedFor('local', 'item-1'), isNull);
      expect(store[floorSeenKey], isNull);
    });

    test('notice is left alone while a look at Work runs', () {
      seen.beginLook([_summary(item: factoryItem(updatedAt: base))]);
      seen.notice([
        _summary(
          stage: Stage.checks,
          item: factoryItem(state: 'checking', updatedAt: base),
        ),
      ]);
      expect(seen.movedFor('local', 'item-1'), isNull);
    });

    test('endLook and beginLook after going behind marks', () {
      seen.beginLook([_summary(item: factoryItem(updatedAt: base))]);
      seen.setForeground(false);
      seen.setForeground(true);
      seen.beginLook([
        _summary(
          stage: Stage.checks,
          item: factoryItem(state: 'checking', updatedAt: base),
        ),
      ]);
      expect(seen.movedFor('local', 'item-1'), isNotNull);
    });
  });

  group('persistence', () {
    test('the map is read from and written to floor.seen as JSON', () {
      final store = <String, String>{};
      final seen = FloorSeenModel(
        read: (key) => store[key],
        write: (key, value) => store[key] = value,
        now: () => base,
      );
      seen.beginLook([_summary(item: factoryItem(updatedAt: base))]);
      final decoded = jsonDecode(store[floorSeenKey]!) as Map<String, dynamic>;
      final entry = jsonDecode(
        decoded[jsonEncode(['local', 'item-1'])] as String,
      ) as Map<String, dynamic>;
      expect(entry['s'], isA<String>());
      expect(entry['at'], base.toIso8601String());
    });

    test('reread reloads the map and leaves a latched mark alone', () {
      final store = <String, String>{};
      final seen = FloorSeenModel(
        read: (key) => store[key],
        write: (key, value) => store[key] = value,
        now: () => base,
      );
      seen.beginLook([_summary(item: factoryItem(updatedAt: base))]);
      seen.endLook();
      seen.beginLook([
        _summary(
          stage: Stage.checks,
          item: factoryItem(state: 'checking', updatedAt: base),
        ),
      ]);
      expect(seen.movedFor('local', 'item-1'), isNotNull);
      store[floorSeenKey] = jsonEncode({
        jsonEncode(['local', 'item-2']): jsonEncode({
          's': snapshotOf(_summary(item: factoryItem(id: 'item-2'))),
          'at': base.toIso8601String(),
        }),
      });
      seen.reread();
      expect(seen.movedFor('local', 'item-1'), isNotNull);
    });

    test('an entry older than 30 days is dropped on read', () {
      final old = base.subtract(const Duration(days: 31));
      final store = {
        floorSeenKey: jsonEncode({
          jsonEncode(['local', 'item-1']): jsonEncode({
            's': snapshotOf(_summary()),
            'at': old.toIso8601String(),
          }),
        }),
      };
      final seen = FloorSeenModel(
        read: (key) => store[key],
        write: (key, value) => store[key] = value,
        now: () => base,
      );
      expect(seen.movedFor('local', 'item-1'), isNull);
      seen.beginLook([_summary(item: factoryItem(updatedAt: base))]);
      expect(seen.movedFor('local', 'item-1'), isNull);
    });

    test('a malformed whole value reads as no stamps', () {
      final store = {floorSeenKey: 'not json'};
      final seen = FloorSeenModel(
        read: (key) => store[key],
        write: (key, value) => store[key] = value,
        now: () => base,
      );
      seen.beginLook([_summary(item: factoryItem(updatedAt: base))]);
      expect(seen.movedFor('local', 'item-1'), isNull);
    });

    test('a bad entry among good ones drops only the bad one', () {
      final good = snapshotOf(
        _summary(
          item: factoryItem(id: 'item-2', updatedAt: base),
        ),
      );
      final store = {
        floorSeenKey: jsonEncode({
          jsonEncode(['local', 'item-1']): 'garbage',
          jsonEncode(['local', 'item-2']): jsonEncode({
            's': good,
            'at': base.toIso8601String(),
          }),
        }),
      };
      final seen = FloorSeenModel(
        read: (key) => store[key],
        write: (key, value) => store[key] = value,
        now: () => base,
      );
      // item-1 has no usable stamp, so it is stamped silently; item-2 keeps its.
      seen.beginLook([
        _summary(item: factoryItem(updatedAt: base)),
        _summary(
          item: factoryItem(id: 'item-2', updatedAt: base),
        ),
      ]);
      expect(seen.movedFor('local', 'item-1'), isNull);
      final written = jsonDecode(store[floorSeenKey]!) as Map;
      expect(written.keys, contains(jsonEncode(['local', 'item-2'])));
      // The good entry's snapshot was unchanged, so no mark.
      expect(seen.movedFor('local', 'item-2'), isNull);
    });

    test('a bad at drops its entry', () {
      final store = {
        floorSeenKey: jsonEncode({
          jsonEncode(['local', 'item-1']): jsonEncode({
            's': snapshotOf(_summary()),
            'at': 'not a date',
          }),
        }),
      };
      final seen = FloorSeenModel(
        read: (key) => store[key],
        write: (key, value) => store[key] = value,
        now: () => base,
      );
      seen.beginLook([
        _summary(
          stage: Stage.checks,
          item: factoryItem(state: 'checking', updatedAt: base),
        ),
      ]);
      // Its stamp was dropped, so it is unseen and stamped silently.
      expect(seen.movedFor('local', 'item-1'), isNull);
    });

    test('an at in the future reads Moved · now', () {
      final store = <String, String>{};
      final clock = FakeClock(base);
      final seen = FloorSeenModel(
        read: (key) => store[key],
        write: (key, value) => store[key] = value,
        now: clock.call,
      );
      seen.beginLook([_summary(item: factoryItem(updatedAt: base))]);
      seen.endLook();
      final future = base.add(const Duration(minutes: 5));
      seen.beginLook([
        _summary(
          stage: Stage.checks,
          item: factoryItem(state: 'checking', updatedAt: future),
        ),
      ]);
      expect(seen.movedFor('local', 'item-1')!.label, 'Moved · now');
    });

    test('a write that throws leaves the in-memory map working', () {
      final store = <String, String>{};
      final seen = FloorSeenModel(
        read: (key) => store[key],
        write: (key, value) => throw StateError('refused'),
        now: () => base,
      );
      seen.beginLook([_summary(item: factoryItem(updatedAt: base))]);
      seen.endLook();
      seen.beginLook([
        _summary(
          stage: Stage.checks,
          item: factoryItem(state: 'checking', updatedAt: base),
        ),
      ]);
      expect(seen.movedFor('local', 'item-1'), isNotNull);
    });

    test('two models over one map converge (merge-on-write)', () {
      final store = <String, String>{};
      FloorSeenModel model() => FloorSeenModel(
        read: (key) => store[key],
        write: (key, value) => store[key] = value,
        now: () => base,
      );
      final a = model();
      final b = model();
      a.beginLook([
        _summary(
          item: factoryItem(id: 'item-a', updatedAt: base),
        ),
      ]);
      b.beginLook([
        _summary(
          item: factoryItem(id: 'item-b', updatedAt: base),
        ),
      ]);
      final written = jsonDecode(store[floorSeenKey]!) as Map;
      expect(written.keys, contains(jsonEncode(['local', 'item-a'])));
      expect(written.keys, contains(jsonEncode(['local', 'item-b'])));
    });

    test('the store key is floor.seen', () {
      final keys = <String>[];
      final seen = FloorSeenModel(
        read: (key) {
          keys.add(key);
          return null;
        },
        write: (key, value) {},
        now: () => base,
      );
      seen.beginLook([_summary(item: factoryItem(updatedAt: base))]);
      expect(keys, everyElement('floor.seen'));
    });
  });
}
