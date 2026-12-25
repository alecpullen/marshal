import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/attention.dart';
import 'package:marshal_app/src/model/floor_list_model.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/inbox_model.dart' show Ask, AskKind;
import 'package:marshal_app/src/model/now_model.dart';
import 'package:marshal_app/src/model/thread_ref.dart';

import 'support.dart';

/// The Now list's model (Studio redesign D8, D9): one pure function turns
/// today's asks and orders into groups, worded from the bridge's own lines.
void main() {
  final now = DateTime.utc(2026, 12, 12, 12);

  FactoryItemStatus statusOf({
    String id = 'item-1',
    String? waitingOn,
    String waitingSince = '',
    String cause = '',
    FactoryAwaitedCheck? awaitedCheck,
  }) => FactoryItemStatus(
    itemID: id,
    awaitedCheck: awaitedCheck,
    cause: cause,
    next: '',
    nextRound: 0,
    retryNeedsRounds: false,
    unpushed: 0,
    unpushedKnown: false,
    observedAt: now.toIso8601String(),
    waitingOn: waitingOn,
    waitingSince: waitingSince,
  );

  List<FloorOrderSummary> ordersOf(
    List<({String host, FactoryItem item})> items,
  ) => buildFloorModel(
    items: items,
    independentAgents: const [],
    hosts: const [],
    needsYouCount: 0,
    readyPullCount: 0,
  ).allOrders;

  ({String host, FactoryItem item}) order(
    String id, {
    String title = '',
    String state = 'implementing',
    String? waitingOn,
    Duration ago = const Duration(hours: 1),
  }) => (
    host: 'strix',
    item: factoryItem(
      id: id,
      title: title.isEmpty ? 'Work item $id' : title,
      state: state,
      updatedAt: now.subtract(ago),
    ),
  );

  Ask askOf(
    String id, {
    String host = 'strix',
    AskKind kind = AskKind.question,
    String title = 'A question',
    String body = 'Should this go ahead? It waits for you.',
    String project = '/home/u/alpha',
    Duration ago = const Duration(hours: 1),
  }) => Ask(
    host: host,
    id: id,
    kind: kind,
    thread: null,
    title: title,
    body: body,
    actions: const [],
    since: now.subtract(ago),
    source: AskSource.fleet,
    project: project,
    scope: AskScope.everyone,
  );

  test('groups come in D9 order', () {
    final orders = ordersOf([
      order('item-running', state: 'implementing'),
      order('item-ready', state: 'ready'),
      order('item-stopped', state: 'needs_input'),
    ]);
    final statuses = {
      ('strix', 'item-running'): statusOf(
        id: 'item-running',
        waitingOn: 'worker',
      ),
      ('strix', 'item-ready'): statusOf(id: 'item-ready', waitingOn: 'person'),
      ('strix', 'item-stopped'): statusOf(
        id: 'item-stopped',
        waitingOn: 'person',
        cause: 'restack_conflict',
      ),
    };
    final groups = nowGroups(
      asks: [askOf('a-1')],
      orders: orders,
      statuses: statuses,
      now: now,
    );
    expect(groups.map((g) => g.kind), [
      NowGroupKind.needsYou,
      NowGroupKind.stopped,
      NowGroupKind.running,
      NowGroupKind.ready,
    ]);
  });

  test('an empty group is left out', () {
    final orders = ordersOf([order('item-ready', state: 'ready')]);
    final statuses = {
      ('strix', 'item-ready'): statusOf(id: 'item-ready', waitingOn: 'person'),
    };
    final groups = nowGroups(
      asks: const [],
      orders: orders,
      statuses: statuses,
      now: now,
    );
    expect(groups.map((g) => g.kind), [NowGroupKind.ready]);
  });

  test('a stopped item takes its ask out of needs you', () {
    final orders = ordersOf([order('item-stopped', state: 'needs_input')]);
    final statuses = {
      ('strix', 'item-stopped'): statusOf(
        id: 'item-stopped',
        waitingOn: 'person',
        cause: 'restack_conflict',
      ),
    };
    final subject = askOf('item-stopped:recovery', title: 'Restack it');
    final other = askOf('item-other:recovery', title: 'A different ask');
    final groups = nowGroups(
      asks: [subject, other],
      orders: orders,
      statuses: statuses,
      now: now,
    );
    final stopped = groups.firstWhere((g) => g.kind == NowGroupKind.stopped);
    final needs = groups.firstWhere((g) => g.kind == NowGroupKind.needsYou);
    expect(stopped.entries.single.ask, subject);
    expect(needs.entries.map((e) => e.ask), [other]);
  });

  test('blocking asks sort first', () {
    final asks = [
      askOf('a-intake', kind: AskKind.intake, title: 'Intake'),
      askOf('a-question', kind: AskKind.question, title: 'Question'),
    ];
    final groups = nowGroups(
      asks: asks,
      orders: const [],
      statuses: const {},
      now: now,
    );
    final needs = groups.single.entries;
    expect(needs.map((e) => e.title), ['Question', 'Intake']);
    expect(needs.first.blocking, isTrue);
  });

  test('queued work is not on Now', () {
    final orders = ordersOf([order('item-queued', state: 'queued')]);
    final statuses = {
      ('strix', 'item-queued'): statusOf(id: 'item-queued', waitingOn: 'lane'),
    };
    final groups = nowGroups(
      asks: const [],
      orders: orders,
      statuses: statuses,
      now: now,
    );
    expect(groups, isEmpty);
  });

  test("done today holds only today's merges", () {
    final pr = factoryPR(number: 1, state: 'merged');
    // Both items have a merged pull request so both merged; only the one
    // merged today stays on Now.
    final mergedOrders = ordersOf([
      (
        host: 'strix',
        item: factoryItem(
          id: 'item-today',
          state: 'ready',
          prs: [pr],
          updatedAt: now.subtract(const Duration(hours: 1)),
        ),
      ),
      (
        host: 'strix',
        item: factoryItem(
          id: 'item-yesterday',
          state: 'ready',
          prs: [pr],
          updatedAt: now.subtract(const Duration(days: 2)),
        ),
      ),
    ]);
    final groups = nowGroups(
      asks: const [],
      orders: mergedOrders,
      statuses: const {},
      now: now,
    );
    final done = groups.firstWhere((g) => g.kind == NowGroupKind.doneToday);
    expect(done.entries.map((e) => e.id), ['item-today']);
  });

  test('the summary leaves out zeros', () {
    final orders = ordersOf([order('item-running', state: 'implementing')]);
    final statuses = {
      ('strix', 'item-running'): statusOf(
        id: 'item-running',
        waitingOn: 'worker',
      ),
    };
    final groups = nowGroups(
      asks: const [],
      orders: orders,
      statuses: statuses,
      now: now,
    );
    expect(nowSummary(groups), '1 running');
  });

  test('the summary words the counts it shows', () {
    final orders = ordersOf([
      order('item-running', state: 'implementing'),
      order('item-stopped', state: 'needs_input'),
      order('item-ready', state: 'ready'),
    ]);
    final statuses = {
      ('strix', 'item-running'): statusOf(
        id: 'item-running',
        waitingOn: 'worker',
      ),
      ('strix', 'item-ready'): statusOf(id: 'item-ready', waitingOn: 'person'),
      ('strix', 'item-stopped'): statusOf(
        id: 'item-stopped',
        waitingOn: 'person',
        cause: 'restack_conflict',
      ),
    };
    final groups = nowGroups(
      asks: [askOf('a-1')],
      orders: orders,
      statuses: statuses,
      now: now,
    );
    expect(
      nowSummary(groups),
      '1 need you · 1 stopped · 1 running · 1 ready to merge',
    );
  });

  test("nowEntryNamed prefers the entry's own id", () {
    final direct = NowEntry(
      host: 'local',
      id: 'x',
      kind: NowGroupKind.needsYou,
      title: 'Direct',
      sentence: 's',
    );
    final viaItem = NowEntry(
      host: 'local',
      id: 'other',
      kind: NowGroupKind.needsYou,
      title: 'Via thread',
      sentence: 's',
      ask: Ask(
        host: 'local',
        id: 'other',
        kind: AskKind.question,
        thread: ThreadRef(
          host: 'local',
          id: 'x',
          project: '/home/u/alpha',
          title: 'Work item x',
          kind: ThreadKind.workItem,
          status: ThreadStatus.needsYou,
          headline: '',
          lastActive: now,
        ),
        title: 'Via thread',
        body: '',
        actions: const [],
        since: now,
        source: AskSource.fleet,
        scope: AskScope.everyone,
      ),
    );
    final groups = [
      NowGroup(NowGroupKind.needsYou, [direct, viaItem]),
      NowGroup(NowGroupKind.stopped, const []),
    ];
    expect(nowEntryNamed(groups, 'local', 'x'), direct);
    expect(nowEntryNamed(groups, 'local', 'other'), viaItem);
    expect(nowEntryNamed(groups, 'elsewhere', 'x'), isNull);
  });

  test("the sentence is the bridge's line, unchanged", () {
    final orders = ordersOf([order('item-stopped', state: 'needs_input')]);
    final statuses = {
      ('strix', 'item-stopped'): statusOf(
        id: 'item-stopped',
        waitingOn: 'person',
        cause: 'restack_conflict',
      ),
    };
    final groups = nowGroups(
      asks: const [],
      orders: orders,
      statuses: statuses,
      now: now,
    );
    final entry = groups
        .firstWhere((g) => g.kind == NowGroupKind.stopped)
        .entries
        .single;
    // The Floor's own nowLine for the same order and status.
    final floorGroups = floorListGroups(
      orders,
      statuses,
      FloorGrouping.waitingOn,
      now,
    );
    final floorRow = floorGroups
        .expand((g) => g.rows)
        .firstWhere((r) => r.order.item.id == 'item-stopped');
    expect(entry.sentence, floorRow.nowLine);
  });

  test('an awaited check lists its item under Needs you once', () {
    const awaited = FactoryAwaitedCheck(
      name: 'Approval within Argos',
      detail: '328 added — waiting for your decision',
      url: 'https://argos.example.com/approval/1',
    );
    final orders = ordersOf([order('item-1', state: 'checking')]);
    final statuses = {
      ('strix', 'item-1'): statusOf(
        id: 'item-1',
        waitingOn: 'person',
        awaitedCheck: awaited,
      ),
    };
    final groups = nowGroups(
      asks: const [],
      orders: orders,
      statuses: statuses,
      now: now,
    );
    final needs = groups.firstWhere((g) => g.kind == NowGroupKind.needsYou);
    expect(needs.entries.length, 1);
    expect(needs.entries.single.id, 'item-1');
    expect(
      needs.entries.single.sentence,
      'Waiting for you: Approval within Argos',
    );
  });

  test('an awaited check attaches its own ask instead of dropping it', () {
    const awaited = FactoryAwaitedCheck(
      name: 'Approval within Argos',
      detail: '328 added — waiting for your decision',
      url: 'https://argos.example.com/approval/1',
    );
    final orders = ordersOf([order('item-1', state: 'checking')]);
    final statuses = {
      ('strix', 'item-1'): statusOf(
        id: 'item-1',
        waitingOn: 'person',
        awaitedCheck: awaited,
      ),
    };
    final groups = nowGroups(
      asks: [askOf('item-1:worker', title: 'A worker question')],
      orders: orders,
      statuses: statuses,
      now: now,
    );
    final needs = groups.firstWhere((g) => g.kind == NowGroupKind.needsYou);
    expect(needs.entries.length, 1);
    expect(needs.entries.single.id, 'item-1');
    expect(needs.entries.single.ask?.id, 'item-1:worker');
  });

  test('a person wait with no awaited check and no ask is not listed', () {
    final orders = ordersOf([order('item-1', state: 'checking')]);
    final statuses = {
      ('strix', 'item-1'): statusOf(id: 'item-1', waitingOn: 'person'),
    };
    final groups = nowGroups(
      asks: const [],
      orders: orders,
      statuses: statuses,
      now: now,
    );
    expect(groups.where((g) => g.kind == NowGroupKind.needsYou), isEmpty);
  });
}
