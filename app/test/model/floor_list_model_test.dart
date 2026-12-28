import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/factory_priority.dart';
import 'package:marshal_app/src/model/floor_list_model.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/overview_model.dart';
import 'package:marshal_app/src/model/queue_model.dart';
import 'package:marshal_app/src/model/thread_ref.dart';
import 'package:marshal_app/src/model/work_item_model.dart'
    show completeLabel, statusOfItem;

import 'support.dart';

/// The attention list's model (floor-attention spec D3, D4, D9): who has each
/// item's next move, how long it has waited, and the factory's one health
/// line. Every case reads the same way the shell does — the Floor's own orders,
/// with the bridge's statuses beside them — so a test that passes here is a
/// list the Floor can draw.
void main() {
  final now = DateTime.utc(2026, 12, 12, 12);

  /// One bridge status: who the item waits on, since when, and the cause that
  /// words a stop.
  FactoryItemStatus statusOf({
    String id = 'item-1',
    String? waitingOn,
    List<String>? waitingItems,
    String waitingReason = '',
    String waitingSince = '',
    String cause = '',
    String next = '',
    String? priority,
    String? effectivePriority,
    String? inheritedFrom,
    String? route,
    FactoryAwaitedCheck? awaitedCheck,
  }) => FactoryItemStatus(
    route: route == null ? null : FactoryProviderPoolRoute(model: route),
    itemID: id,
    awaitedCheck: awaitedCheck,
    cause: cause,
    next: next,
    nextRound: 0,
    retryNeedsRounds: false,
    unpushed: 0,
    unpushedKnown: false,
    observedAt: now.toIso8601String(),
    waitingOn: waitingOn,
    waitingItems: waitingItems,
    waitingReason: waitingReason.isEmpty ? null : waitingReason,
    waitingSince: waitingSince,
    priority: priority,
    effectivePriority: effectivePriority,
    inheritedFrom: inheritedFrom,
  );

  /// The Floor's orders over [items], exactly as the shell builds them.
  List<FloorOrderSummary> ordersOf(
    List<({String host, FactoryItem item})> items,
  ) => buildFloorModel(
    items: items,
    independentAgents: const [],
    hosts: const <HostCapacity>[],
    needsYouCount: 0,
    readyPullCount: 0,
  ).allOrders;

  /// One item that waits on [waitingOn] since [ago].
  ({String host, FactoryItem item}) itemWaiting(
    String id, {
    String? waitingOn,
    Duration ago = const Duration(hours: 1),
    String state = 'implementing',
    String title = '',
    FactoryDecision? decision,
    List<String> needs = const [],
    FactorySubmissionRef? submission,
    String? rank,
    List<FactoryPR> prs = const [],
    List<FactoryEffect> effects = const [],
    FactoryCompletion? completion,
    DateTime? updatedAt,
    FactoryStack? stack,
    String? priority,
  }) => (
    host: 'strix',
    item: factoryItem(
      id: id,
      title: title.isEmpty ? 'Work item $id' : title,
      state: state,
      decision: decision,
      needs: needs,
      submission: submission,
      rank: rank,
      prs: prs,
      effects: effects,
      completion: completion,
      updatedAt: updatedAt,
      stack: stack,
      priority: priority,
    ),
  );

  /// A question a person has to answer, as the bridge journals one.
  FactoryDecision question(String text) => FactoryDecision.fromJson({
    'id': 'dec-1',
    'kind': 'question',
    'question': text,
    'reason': '',
    'effectId': 'effect-1',
    'createdAt': '2026-12-12T03:35:00Z',
  });

  /// An item whose merge batch completed, with its pull request merged.
  FactoryCompletion mergedCompletion(String at) => FactoryCompletion.fromJson({
    'status': 'complete',
    'records': [
      {
        'id': 'rec-1',
        'at': at,
        'actor': 'you',
        'goal': 'ship it',
        'criteria': '',
        'links': <Object?>[],
      },
    ],
  });

  test('a working line ends with the provider the turn runs on', () {
    final orders = ordersOf([itemWaiting('item-1', waitingOn: 'worker')]);
    final groups = floorListGroups(
      orders,
      {
        ('strix', 'item-1'): statusOf(
          waitingOn: 'worker',
          route: 'openscale.so/deepseek-v4.1-flash',
        ),
      },
      FloorGrouping.waitingOn,
      now,
    );
    expect(groups.single.rows.single.nowLine, endsWith(' \u00B7 Openscale'));
  });

  group('waiting on', () {
    test('items group by who has the next move', () {
      final orders = ordersOf([
        itemWaiting(
          'item-you',
          waitingOn: 'person',
          decision: question('Ship it?'),
        ),
        itemWaiting('item-working', waitingOn: 'worker', state: 'implementing'),
        itemWaiting('item-checks', waitingOn: 'checks', state: 'checking'),
        itemWaiting('item-queued', waitingOn: 'need', state: 'queued'),
        itemWaiting(
          'item-merged',
          waitingOn: 'none',
          state: 'ready',
          prs: [factoryPR(number: 412, state: 'merged')],
          completion: mergedCompletion(now.toIso8601String()),
        ),
      ]);
      final statuses = {
        for (final order in orders)
          (order.host, order.item.id): statusOf(
            id: order.item.id,
            waitingOn: waitWordsOf(order.item),
            waitingSince: now
                .subtract(const Duration(hours: 2))
                .toIso8601String(),
          ),
      };

      final groups = floorListGroups(
        orders,
        statuses,
        FloorGrouping.waitingOn,
        now,
      );

      expect(groups.map((group) => group.title), [
        'Needs you',
        'Running',
        'Waiting on checks',
        'Queued',
        'Merged today',
      ]);
      expect(groups.map((group) => group.count), [1, 1, 1, 1, 1]);
      expect(groups.map((group) => group.key), [
        'you',
        'working',
        'checks',
        'queued',
        'merged',
      ]);
    });

    test('queued work and checks stay put when scheduler status arrives', () {
      final orders = ordersOf([
        itemWaiting('item-queued', state: 'queued'),
        itemWaiting('item-checks', state: 'checking'),
        itemWaiting('item-running', state: 'implementing'),
      ]);
      List<(String, String)> placement(
        Map<(String, String), FactoryItemStatus> statuses,
      ) => [
        for (final group in floorListGroups(
          orders,
          statuses,
          FloorGrouping.waitingOn,
          now,
        ))
          for (final row in group.rows) (group.key, row.order.item.id),
      ];

      final before = placement(const {});
      final after = placement({
        ('strix', 'item-queued'): statusOf(waitingOn: 'lane'),
        ('strix', 'item-checks'): statusOf(waitingOn: 'checks'),
        ('strix', 'item-running'): statusOf(waitingOn: 'worker'),
      });

      expect(before, [
        ('working', 'item-running'),
        ('checks', 'item-checks'),
        ('queued', 'item-queued'),
      ]);
      expect(after, before);
      expect(
        attentionLine(orders),
        '1 waiting on checks · 1 running · 1 queued',
      );
    });

    test('a queued row moves once its worker has been prepared', () {
      final statuses = {('strix', 'item-1'): statusOf(waitingOn: 'worker')};
      String groupAt(String state) => floorListGroups(
        ordersOf([itemWaiting('item-1', state: state)]),
        statuses,
        FloorGrouping.waitingOn,
        now,
      ).single.key;

      expect(groupAt('queued'), 'queued');
      expect(groupAt('preparing'), 'working');
    });

    test('decision timestamps keep the initial order when wait ages load', () {
      FactoryDecision datedQuestion(String at) => FactoryDecision.fromJson({
        ...question('Answer this').toJson(),
        'createdAt': at,
      });
      const early = '2026-12-12T01:00:00Z';
      const late = '2026-12-12T02:00:00Z';
      final orders = ordersOf([
        itemWaiting('alphabetically-first', decision: datedQuestion(late)),
        itemWaiting('alphabetically-last', decision: datedQuestion(early)),
      ]);
      List<FloorListRow> rows(
        Map<(String, String), FactoryItemStatus> statuses,
      ) => floorListGroups(
        orders,
        statuses,
        FloorGrouping.waitingOn,
        now,
      ).single.rows;
      final initial = rows(const {});
      final later = rows({
        ('strix', 'alphabetically-first'): statusOf(
          waitingOn: 'person',
          waitingSince: late,
        ),
        ('strix', 'alphabetically-last'): statusOf(
          waitingOn: 'person',
          waitingSince: early,
        ),
      });

      expect(
        initial.map((row) => row.order.item.id),
        later.map((row) => row.order.item.id),
      );
      expect(initial.map((row) => row.forLabel), everyElement(isEmpty));
    });

    test('active rows keep their journal order when wait ages load', () {
      const early = '2026-12-12T01:00:00Z';
      const late = '2026-12-12T02:00:00Z';
      FactoryEffect dispatchAt(String at) => FactoryEffect.fromJson({
        ...factoryEffect('implement').toJson(),
        'createdAt': at,
      });
      final orders = ordersOf([
        itemWaiting('alphabetically-first', effects: [dispatchAt(late)]),
        itemWaiting('alphabetically-last', effects: [dispatchAt(early)]),
      ]);
      List<String> ids(Map<(String, String), FactoryItemStatus> statuses) =>
          floorListGroups(
            orders,
            statuses,
            FloorGrouping.waitingOn,
            now,
          ).single.rows.map((row) => row.order.item.id).toList();

      expect(ids(const {}), ['alphabetically-last', 'alphabetically-first']);
      expect(
        ids({
          ('strix', 'alphabetically-first'): statusOf(
            waitingOn: 'worker',
            waitingSince: late,
          ),
          ('strix', 'alphabetically-last'): statusOf(
            waitingOn: 'worker',
            waitingSince: early,
          ),
        }),
        ids(const {}),
      );
    });

    test('the longest wait comes first', () {
      final orders = ordersOf([
        itemWaiting(
          'item-short',
          waitingOn: 'person',
          decision: question('A?'),
        ),
        itemWaiting('item-long', waitingOn: 'person', decision: question('B?')),
      ]);
      final statuses = {
        ('strix', 'item-short'): statusOf(
          id: 'item-short',
          waitingOn: 'person',
          waitingSince: now
              .subtract(const Duration(minutes: 45))
              .toIso8601String(),
        ),
        ('strix', 'item-long'): statusOf(
          id: 'item-long',
          waitingOn: 'person',
          waitingSince: now
              .subtract(const Duration(hours: 8, minutes: 23))
              .toIso8601String(),
        ),
      };

      final groups = floorListGroups(
        orders,
        statuses,
        FloorGrouping.waitingOn,
        now,
      );

      final you = groups.first;
      expect(you.title, 'Needs you');
      expect(you.rows.map((row) => row.order.item.id), [
        'item-long',
        'item-short',
      ]);
      expect(you.rows.first.forLabel, '8h 23m');
      expect(you.rows.last.forLabel, '45m');
      expect(
        you.rows.first.since,
        now.subtract(const Duration(hours: 8, minutes: 23)),
      );
      expect(you.rows.last.since, now.subtract(const Duration(minutes: 45)));
    });

    test(
      'an item without a status falls back by its thread status, with no time',
      () {
        final orders = ordersOf([
          itemWaiting('item-draft', state: 'draft'),
          itemWaiting('item-running', state: 'implementing'),
          itemWaiting('item-idle', state: 'ready'),
        ]);

        final groups = floorListGroups(
          orders,
          const {},
          FloorGrouping.waitingOn,
          now,
        );

        // A ready item with no status is the person's merge, not an idle one.
        expect(groups.map((group) => group.key), ['ready', 'you', 'working']);
        for (final group in groups) {
          for (final row in group.rows) {
            // Never a guessed time: the bridge said nothing, so there is none.
            expect(row.forLabel, isEmpty);
            expect(row.since, isNull);
          }
        }
        expect(groups.first.rows.single.order.item.id, 'item-idle');
        expect(groups[1].rows.single.order.item.id, 'item-draft');
        expect(groups.last.rows.single.order.item.id, 'item-running');
      },
    );

    test('an unreadable entry has a row in waiting on you, not a decision', () {
      final orders = ordersOf([itemWaiting('item-1', waitingOn: 'worker')]);
      final statuses = {
        ('strix', 'item-1'): statusOf(
          id: 'item-1',
          waitingOn: 'worker',
          waitingSince: now
              .subtract(const Duration(hours: 1))
              .toIso8601String(),
        ),
      };
      const unreadable = [
        FloorUnreadableRow(
          host: 'strix',
          id: 'item-2',
          title: 'Legacy approval',
          error: 'type error',
        ),
      ];

      final groups = floorListGroups(
        orders,
        statuses,
        FloorGrouping.waitingOn,
        now,
        unreadable: unreadable,
      );

      final you = groups.firstWhere((group) => group.key == floorYouGroupKey);
      expect(you.title, 'Needs you');
      expect(you.rows, isEmpty);
      expect(you.unreadable.single.id, 'item-2');
      expect(you.unreadable.single.title, 'Legacy approval');
      expect(you.unreadable.single.error, 'type error');
      // The row is a reading failure, not a decision: the attention line
      // still counts only the readable item.
      expect(attentionLine(orders), '1 running');
    });

    // A turn that kept running through a restart (fast restart, R2 decision 6):
    // the factory is collecting it, so the item waits on its worker with the
    // bridge's reason, drawn under Running — never as waiting on the person,
    // with no action button, and not counted in Needs you.
    test('a collected live turn draws its reason under Running', () {
      const reason = 'the turn kept running through a restart; collecting it';
      final orders = ordersOf([
        itemWaiting(
          'item-collecting',
          waitingOn: 'worker',
          effects: [factoryEffect('implement')],
        ),
      ]);
      final statuses = {
        ('strix', 'item-collecting'): statusOf(
          id: 'item-collecting',
          waitingOn: 'worker',
          waitingReason: reason,
          waitingSince: now
              .subtract(const Duration(minutes: 2))
              .toIso8601String(),
        ),
      };

      final groups = floorListGroups(
        orders,
        statuses,
        FloorGrouping.waitingOn,
        now,
      );

      expect(groups.map((group) => group.title), ['Running']);
      final row = groups.single.rows.single;
      expect(row.group, FloorWaitGroup.working);
      expect(row.nowLine, reason);
      // Nothing leaves the screen from the row: only a row waiting on the
      // person or ready to merge carries a primary action.
      expect(row.action, isNull);
      // It is not counted as needing the person, and it is not stopped: the
      // item reads as running.
      expect(attentionLine(orders), '1 running');
      expect(
        statusOfItem(orders.single.item, waiting: 'worker'),
        ThreadStatus.running,
      );
    });

    // The bridge's checks-answered reason beside the same worker wait (design
    // D6) is a different wait: the item is in checking with every effect
    // completed, so the row keeps the worker's last activity and never draws
    // that reason under Running.
    test('a checks-answered reason is not drawn under Running', () {
      const reason =
          "the scheduler is about to derive this item's next step: its checks finished on head-1 and nothing else is running";
      final orders = ordersOf([
        itemWaiting(
          'item-answered',
          waitingOn: 'worker',
          state: 'checking',
          effects: [factoryEffect('implement', status: 'completed')],
        ),
      ]);
      final statuses = {
        ('strix', 'item-answered'): statusOf(
          id: 'item-answered',
          waitingOn: 'worker',
          waitingReason: reason,
          waitingSince: now
              .subtract(const Duration(minutes: 2))
              .toIso8601String(),
        ),
      };

      final groups = floorListGroups(
        orders,
        statuses,
        FloorGrouping.waitingOn,
        now,
      );

      expect(groups.map((group) => group.title), ['Running']);
      final row = groups.single.rows.single;
      expect(row.group, FloorWaitGroup.working);
      expect(row.nowLine, isNot(reason));
    });

    // A reason beside a party that is not the worker is a newer bridge's and is
    // never drawn: an item waiting on checks still reads as waiting on checks.
    test('a reason is drawn only beside a worker wait', () {
      const reason = 'the turn kept running through a restart; collecting it';
      final orders = ordersOf([
        itemWaiting('item-checking', waitingOn: 'checks', state: 'checking'),
      ]);
      final statuses = {
        ('strix', 'item-checking'): statusOf(
          id: 'item-checking',
          waitingOn: 'checks',
          waitingReason: reason,
          waitingSince: now
              .subtract(const Duration(hours: 1))
              .toIso8601String(),
        ),
      };

      final groups = floorListGroups(
        orders,
        statuses,
        FloorGrouping.waitingOn,
        now,
      );

      expect(groups.single.title, 'Waiting on checks');
      expect(groups.single.rows.single.nowLine, isNot(reason));
      expect(groups.single.rows.single.nowLine, 'Waiting for checks to start');
    });

    test('a forge-failing item sits in waiting on checks', () {
      final orders = ordersOf([
        itemWaiting('item-forge', waitingOn: 'forge', state: 'checking'),
      ]);
      final statuses = {
        ('strix', 'item-forge'): statusOf(
          id: 'item-forge',
          waitingOn: 'forge',
          waitingSince: now
              .subtract(const Duration(hours: 8))
              .toIso8601String(),
          cause: 'forge_unreachable',
        ),
      };

      final groups = floorListGroups(
        orders,
        statuses,
        FloorGrouping.waitingOn,
        now,
      );

      final checks = groups.single;
      expect(checks.title, 'Waiting on checks');
      expect(
        checks.rows.single.nowLine,
        "GitHub can't be read; the factory retries",
      );
    });

    test('a question is answered and a plan is reviewed', () {
      final orders = ordersOf([
        itemWaiting(
          'item-q',
          waitingOn: 'person',
          decision: question('Ship it?'),
        ),
        itemWaiting('item-draft', waitingOn: 'person', state: 'draft'),
      ]);
      final statuses = {
        ('strix', 'item-q'): statusOf(
          id: 'item-q',
          waitingOn: 'person',
          waitingSince: now
              .subtract(const Duration(hours: 1))
              .toIso8601String(),
        ),
        ('strix', 'item-draft'): statusOf(
          id: 'item-draft',
          waitingOn: 'person',
          waitingSince: now
              .subtract(const Duration(hours: 2))
              .toIso8601String(),
        ),
      };

      final rows = floorListGroups(
        orders,
        statuses,
        FloorGrouping.waitingOn,
        now,
      ).single.rows;

      final byId = {for (final row in rows) row.order.item.id: row};
      expect(byId['item-q']!.action, 'Answer');
      expect(byId['item-q']!.nowLine, 'Ship it?');
      expect(byId['item-draft']!.action, 'Review plans');
    });

    test('a merge older than today is left out', () {
      final yesterday = now.subtract(const Duration(days: 1));
      final orders = ordersOf([
        itemWaiting(
          'item-today',
          waitingOn: 'none',
          state: 'ready',
          prs: [factoryPR(number: 411, state: 'merged')],
          completion: mergedCompletion(
            DateTime.utc(2026, 12, 12, 4).toIso8601String(),
          ),
        ),
        itemWaiting(
          'item-yesterday',
          waitingOn: 'none',
          state: 'ready',
          prs: [factoryPR(number: 410, state: 'merged')],
          completion: mergedCompletion(yesterday.toIso8601String()),
          updatedAt: yesterday,
        ),
        // Waiting on nobody and not merged: it is not work with a next move.
        itemWaiting('item-draft', waitingOn: 'none', state: 'draft'),
      ]);
      final statuses = {
        for (final order in orders)
          (order.host, order.item.id): statusOf(
            id: order.item.id,
            waitingOn: 'none',
          ),
      };

      final groups = floorListGroups(
        orders,
        statuses,
        FloorGrouping.waitingOn,
        now,
      );

      final merged = groups.single;
      expect(merged.title, 'Merged today');
      expect(merged.rows.map((row) => row.order.item.id), ['item-today']);
      expect(
        merged.rows.single.forLabel,
        mergedClockLabel(DateTime.utc(2026, 12, 12, 4)),
      );
    });

    test("a merged row's time is in the reader's zone", () {
      DateTime plusEleven(DateTime at) =>
          at.toUtc().add(const Duration(hours: 11));
      expect(
        mergedClockLabel(DateTime.utc(2026, 12, 12, 4), zone: plusEleven),
        '15:00',
      );
    });
  });

  group('programme', () {
    test('a programme names what blocks it', () {
      final submission = FactorySubmissionRef(
        id: 'sub-1',
        title: 'The queue spec',
        position: 1,
        size: 2,
      );
      final orders = ordersOf([
        itemWaiting(
          'item-first',
          waitingOn: 'person',
          title: 'Draft the queue spec',
          decision: question('Approve the plan?'),
          submission: submission,
          rank: 'a1',
        ),
        itemWaiting(
          'item-second',
          waitingOn: 'need',
          title: 'Build the queue spec',
          state: 'queued',
          needs: ['item-first'],
          submission: FactorySubmissionRef(
            id: 'sub-1',
            title: 'The queue spec',
            position: 2,
            size: 2,
          ),
          rank: 'a2',
        ),
      ]);
      final statuses = {
        ('strix', 'item-first'): statusOf(
          id: 'item-first',
          waitingOn: 'person',
          waitingSince: now
              .subtract(const Duration(hours: 3))
              .toIso8601String(),
        ),
        ('strix', 'item-second'): statusOf(
          id: 'item-second',
          waitingOn: 'need',
          waitingSince: now
              .subtract(const Duration(hours: 2))
              .toIso8601String(),
        ),
      };

      final groups = floorListGroups(
        orders,
        statuses,
        FloorGrouping.programme,
        now,
      );

      final programme = groups.single;
      expect(programme.title, 'The queue spec');
      expect(programme.key, 'programme:sub-1');
      expect(programme.rows.map((row) => row.order.item.id), [
        'item-first',
        'item-second',
      ]);
      expect(
        programme.blockerLine,
        'Blocked on you: Draft the queue spec holds 1 more',
      );
      expect(programme.mergedLine, '0 of 2 merged');
      expect(programme.progress, hasLength(2));
      // The row says where it sits in the programme and which pull request it
      // reached.
      expect(programme.rows.first.programmeLine, 'The queue spec · 1 of 2');
    });

    test('items without a submission group as other work items', () {
      final orders = ordersOf([
        itemWaiting(
          'item-sub',
          waitingOn: 'person',
          submission: FactorySubmissionRef(
            id: 'sub-1',
            title: 'A programme',
            position: 1,
            size: 1,
          ),
        ),
        itemWaiting('item-loose', waitingOn: 'person'),
      ]);
      final statuses = {
        for (final order in orders)
          (order.host, order.item.id): statusOf(
            id: order.item.id,
            waitingOn: 'person',
            waitingSince: now
                .subtract(const Duration(hours: 1))
                .toIso8601String(),
          ),
      };

      final groups = floorListGroups(
        orders,
        statuses,
        FloorGrouping.programme,
        now,
      );

      expect(groups.map((group) => group.title), [
        'A programme',
        'Other work items',
      ]);
      expect(groups.last.key, 'other');
      expect(groups.last.rows.single.order.item.id, 'item-loose');
    });
  });

  group('health line', () {
    test('a stopped scheduler is reported', () {
      final line = floorHealthLine(scheduler: 'stopped');

      expect(line.scheduler, 'stopped');
      expect(line.schedulerKnown, isTrue);
    });

    test('health line accepts stuck', () {
      final line = floorHealthLine(scheduler: 'stuck');

      expect(line.scheduler, 'stuck');
      expect(line.schedulerKnown, isTrue);
    });

    test('a bridge that says nothing is not drawn as a running factory', () {
      expect(floorHealthLine().scheduler, 'unknown');
      expect(floorHealthLine(scheduler: '').schedulerKnown, isFalse);
    });

    test('lost now counts uncertain items', () {
      final orders = ordersOf([
        itemWaiting(
          'item-uncertain',
          waitingOn: 'worker',
          effects: [
            FactoryEffect.fromJson({
              'id': 'effect-1',
              'kind': 'implement',
              'status': 'uncertain',
              'workerRole': 'implementer',
              'round': 1,
              'approvalRevision': 1,
              'expectedHead': 'head-1',
              'expectedBase': 'base-1',
              'createdAt': '2026-12-12T03:35:00Z',
            }),
          ],
        ),
        itemWaiting(
          'item-recovery',
          waitingOn: 'person',
          decision: FactoryDecision.fromJson({
            'id': 'dec-2',
            'kind': 'recovery',
            'question': '',
            'reason': 'The worker may still be running',
            'effectId': 'effect-2',
            'createdAt': '2026-12-12T04:00:00Z',
          }),
        ),
        itemWaiting('item-fine', waitingOn: 'checks', state: 'checking'),
      ]);

      final line = floorHealthLine(scheduler: 'running', orders: orders);

      expect(line.lostNow, 2);
    });

    test('lost in 12h is left out when no timeline was read', () {
      final line = floorHealthLine(scheduler: 'running');

      expect(line.lostRecent, Duration.zero);
      expect(line.hasLostRecent, isFalse);
    });

    test('lanes busy is what the queue holds', () {
      final line = floorHealthLine(scheduler: 'running', lanes: 3, held: 2);

      expect(line.lanes, 3);
      expect(line.lanesBusy, 2);
    });

    test('waits are carried in order', () {
      final line = floorHealthLine(
        scheduler: 'running',
        waits: const [
          'Checks resume at 02:51',
          'Ollama Cloud takes more work at 03:20',
        ],
      );

      expect(line.waits, [
        'Checks resume at 02:51',
        'Ollama Cloud takes more work at 03:20',
      ]);
    });
  });

  group('folded groups', () {
    test('merged folds at every width and queued does not', () {
      final folded = defaultFloorFolded(const [
        FloorListGroup(key: 'you', title: 'Waiting on you', rows: []),
        FloorListGroup(key: 'queued', title: 'Queued', rows: []),
        FloorListGroup(key: 'merged', title: 'Merged today', rows: []),
      ], narrow: false);

      expect(folded, {'merged'});
    });

    test('a narrow list folds the programmes that block nobody', () {
      const blocked = FloorListGroup(
        key: 'programme:blocked',
        title: 'Blocked programme',
        rows: [],
        blockerLine: 'Blocked on you: A holds 1 more',
      );
      const free = FloorListGroup(
        key: 'programme:free',
        title: 'Free programme',
        rows: [],
      );

      expect(defaultFloorFolded(const [blocked, free], narrow: true), {
        'programme:free',
      });
      expect(defaultFloorFolded(const [blocked, free], narrow: false), isEmpty);
    });

    test('a stored choice is kept for its group and no other', () {
      const groups = [
        FloorListGroup(key: 'you', title: 'Waiting on you', rows: []),
        FloorListGroup(key: 'queued', title: 'Queued', rows: []),
        FloorListGroup(key: 'merged', title: 'Merged today', rows: []),
      ];

      // A person opened Merged today and said nothing about the rest.
      final stored = floorFoldedValue({'merged': false});
      expect(stored, 'merged:0');

      final folded = resolvedFloorFolded(
        groups,
        narrow: false,
        overrides: floorFoldedOf(stored),
      );
      // Their choice holds, every group they did not touch keeps its default.
      expect(folded, isNot(contains('merged')));
    });

    test('a key of its own may carry a colon', () {
      // "stage:queued" and "programme:<id>" both do, so the flag is read from
      // the last colon rather than the first.
      expect(floorFoldedOf('stage:queued:1'), {'stage:queued': true});
      expect(floorFoldedOf('programme:sub-1:0'), {'programme:sub-1': false});
      expect(floorFoldedOf(''), isEmpty);
      expect(floorFoldedOf(null), isEmpty);
    });
  });

  group('ready to merge', () {
    /// A stack on [needs], each one not yet merged unless named in [merged].
    FactoryStack stackOn(List<String> needs, {Set<String> merged = const {}}) =>
        FactoryStack.fromJson({
          'baseBranch': 'factory/${needs.first}',
          'kind': 'need',
          'state': 'stacked',
          'needs': [
            for (final need in needs)
              {
                'itemId': need,
                'headSha': 'head-$need',
                'merged': merged.contains(need),
              },
          ],
        });

    /// The groups of [items] when each waits on the person since its own age.
    List<FloorListGroup> groupsOf(
      List<({String host, FactoryItem item})> items,
      Map<String, Duration> ages,
    ) {
      final orders = ordersOf(items);
      final statuses = {
        for (final order in orders)
          (order.host, order.item.id): statusOf(
            id: order.item.id,
            waitingOn: 'person',
            waitingSince: now.subtract(ages[order.item.id]!).toIso8601String(),
          ),
      };
      return floorListGroups(orders, statuses, FloorGrouping.waitingOn, now);
    }

    test('a ready item the bridge says waits on the person comes first', () {
      final groups = groupsOf(
        [
          itemWaiting(
            'item-ask',
            state: 'needs_input',
            decision: question('Which branch?'),
          ),
          itemWaiting('item-ready', state: 'ready'),
        ],
        {
          'item-ask': const Duration(hours: 9),
          'item-ready': const Duration(hours: 1),
        },
      );

      expect(groups.map((group) => group.key), ['ready', 'you']);
      expect(groups.first.title, 'Ready to merge');
      final row = groups.first.rows.single;
      expect(row.order.item.id, 'item-ready');
      expect(row.group, FloorWaitGroup.ready);
      expect(row.forLabel, '1h');
      expect(row.nowLine, 'Ready to merge');
      // The row's button is the finish ask's own primary action.
      expect(row.action, completeLabel);
      expect(row.action, 'Complete');
    });

    test('a ready item that holds a decision stays in Waiting on you', () {
      final groups = groupsOf(
        [
          itemWaiting(
            'item-failed',
            state: 'ready',
            decision: FactoryDecision.fromJson({
              'id': 'dec-2',
              'kind': 'completion_merge_conflict',
              'question': '',
              'reason': 'The merge did not go through',
              'effectId': 'effect-2',
              'createdAt': '2026-12-12T03:35:00Z',
            }),
          ),
        ],
        {'item-failed': const Duration(hours: 2)},
      );

      expect(groups.map((group) => group.key), ['you']);
      expect(groups.single.rows.single.group, FloorWaitGroup.you);
    });

    test('a ready item with no status falls back into Ready to merge', () {
      final groups = floorListGroups(
        ordersOf([itemWaiting('item-ready', state: 'ready')]),
        const {},
        FloorGrouping.waitingOn,
        now,
      );

      expect(groups.map((group) => group.key), ['ready']);
      expect(groups.single.rows.single.since, isNull);
    });

    test('the oldest ready item comes first', () {
      final groups = groupsOf(
        [
          itemWaiting('item-new', state: 'ready'),
          itemWaiting('item-old', state: 'ready'),
          itemWaiting('item-mid', state: 'ready'),
        ],
        {
          'item-new': const Duration(minutes: 30),
          'item-old': const Duration(hours: 5),
          'item-mid': const Duration(hours: 2),
        },
      );

      expect(groups.single.rows.map((row) => row.order.item.id), [
        'item-old',
        'item-mid',
        'item-new',
      ]);
    });

    test('a stacked item sorts after the unmerged need it stands on', () {
      final groups = groupsOf(
        [
          // Ready longest, but its need has not merged: it waits for it.
          itemWaiting(
            'item-top',
            state: 'ready',
            title: 'The top of the stack',
            stack: stackOn(['item-base']),
          ),
          itemWaiting('item-other', state: 'ready'),
          itemWaiting('item-base', state: 'ready', title: 'The base'),
        ],
        {
          'item-top': const Duration(hours: 6),
          'item-other': const Duration(hours: 3),
          'item-base': const Duration(hours: 1),
        },
      );

      final rows = groups.single.rows;
      expect(rows.map((row) => row.order.item.id), [
        'item-base',
        'item-top',
        'item-other',
      ]);
      expect(rows[1].nowLine, 'Ready to merge after “The base” (item-bas)');
      expect(rows[0].nowLine, 'Ready to merge');
    });

    test('a need that has merged does not hold a stacked item back', () {
      final groups = groupsOf(
        [
          itemWaiting(
            'item-top',
            state: 'ready',
            stack: stackOn(['item-base'], merged: {'item-base'}),
          ),
          itemWaiting('item-base', state: 'ready'),
        ],
        {
          'item-top': const Duration(hours: 6),
          'item-base': const Duration(hours: 1),
        },
      );

      expect(groups.single.rows.map((row) => row.order.item.id), [
        'item-top',
        'item-base',
      ]);
      expect(groups.single.rows.first.nowLine, 'Ready to merge');
    });

    test('the Programme grouping is unchanged', () {
      final orders = ordersOf([itemWaiting('item-ready', state: 'ready')]);
      final statuses = {
        ('strix', 'item-ready'): statusOf(
          id: 'item-ready',
          waitingOn: 'person',
        ),
      };

      expect(
        floorListGroups(
          orders,
          statuses,
          FloorGrouping.programme,
          now,
        ).map((group) => group.key),
        ['other'],
      );
    });
  });

  group('a queued row says what it waits for', () {
    /// The Now line of the one queued row [statuses] produces.
    String queuedLine(
      ({String host, FactoryItem item}) item,
      Map<(String, String), FactoryItemStatus> statuses,
    ) {
      final groups = floorListGroups(
        ordersOf([item]),
        statuses,
        FloorGrouping.waitingOn,
        now,
      );
      final queued = groups.singleWhere((group) => group.key == 'queued');
      return queued.rows.single.nowLine;
    }

    test('a lane is named as a lane', () {
      final item = itemWaiting('item-1', state: 'queued');
      expect(
        queuedLine(item, {('strix', 'item-1'): statusOf(waitingOn: 'lane')}),
        'Waits for a free lane',
      );
    });

    test('a need the Floor can name is named', () {
      final items = [
        itemWaiting('item-1', waitingOn: 'person', title: 'The queue spec'),
        itemWaiting('item-2', state: 'queued', needs: const ['item-1']),
      ];
      final statuses = {
        ('strix', 'item-1'): statusOf(id: 'item-1', waitingOn: 'person'),
        ('strix', 'item-2'): statusOf(id: 'item-2', waitingOn: 'need'),
      };
      final groups = floorListGroups(
        ordersOf(items),
        statuses,
        FloorGrouping.waitingOn,
        now,
      );
      final queued = groups.singleWhere((group) => group.key == 'queued');
      expect(queued.rows.single.nowLine, 'Waits for “The queue spec”');
    });

    test('a title that starts with a name keeps its capital', () {
      final items = [
        itemWaiting(
          'item-1',
          waitingOn: 'person',
          title: "Claude's plan usage",
        ),
        itemWaiting('item-2', state: 'queued', needs: const ['item-1']),
      ];
      final statuses = {
        ('strix', 'item-1'): statusOf(id: 'item-1', waitingOn: 'person'),
        ('strix', 'item-2'): statusOf(id: 'item-2', waitingOn: 'need'),
      };
      final groups = floorListGroups(
        ordersOf(items),
        statuses,
        FloorGrouping.waitingOn,
        now,
      );
      final queued = groups.singleWhere((group) => group.key == 'queued');
      expect(queued.rows.single.nowLine, 'Waits for “Claude\'s plan usage”');
    });

    test('the need the daemon names is the one named', () {
      final items = [
        itemWaiting('item-1', waitingOn: 'person', title: 'First need'),
        itemWaiting('item-3', waitingOn: 'person', title: 'Named need'),
        itemWaiting(
          'item-2',
          state: 'queued',
          needs: const ['item-1', 'item-3'],
        ),
      ];
      final statuses = {
        ('strix', 'item-1'): statusOf(id: 'item-1', waitingOn: 'person'),
        ('strix', 'item-3'): statusOf(id: 'item-3', waitingOn: 'person'),
        ('strix', 'item-2'): statusOf(
          id: 'item-2',
          waitingOn: 'need',
          waitingItems: const ['item-3'],
        ),
      };
      final groups = floorListGroups(
        ordersOf(items),
        statuses,
        FloorGrouping.waitingOn,
        now,
      );
      final queued = groups.singleWhere((group) => group.key == 'queued');
      expect(queued.rows.single.nowLine, 'Waits for “Named need”');
    });

    test('a need the Floor does not hold is not called a lane', () {
      // The bridge says it waits on a need, but the item it needs is not on
      // this Floor — another project's work, filtered out of the orders.
      final item = itemWaiting(
        'item-2',
        state: 'queued',
        needs: const ['elsewhere'],
      );
      expect(
        queuedLine(item, {('strix', 'item-2'): statusOf(waitingOn: 'need')}),
        'Waits for a need',
      );
    });

    test('an unlisted need under a named party is still called a need', () {
      // The bridge named a party the Floor does not know, and the item's own
      // need is not on this Floor either: it waits for a need, not its turn.
      final item = itemWaiting(
        'item-2',
        state: 'queued',
        needs: const ['elsewhere'],
      );
      expect(
        queuedLine(item, {('strix', 'item-2'): statusOf(waitingOn: 'newer')}),
        'Waits for a need',
      );
    });

    test('a need with no item listed is not called a lane either', () {
      final item = itemWaiting('item-2', state: 'queued');
      expect(
        queuedLine(item, {('strix', 'item-2'): statusOf(waitingOn: 'need')}),
        'Waits for a need',
      );
    });

    test('an item waiting on a party the bridge named anew claims no lane', () {
      // A party a newer bridge named is drawn in Queued, and nothing said why
      // it waits, so the row does not invent a free lane.
      final item = itemWaiting('item-3', state: 'implementing');
      expect(
        queuedLine(item, {
          ('strix', 'item-3'): statusOf(id: 'item-3', waitingOn: 'newer'),
        }),
        'Waits for its turn',
      );
    });

    test('a not-alongside wait names its one partner', () {
      final items = [
        itemWaiting('item-1', waitingOn: 'worker', title: 'The base work'),
        itemWaiting('item-2', state: 'queued', title: 'The next work'),
      ];
      final statuses = {
        ('strix', 'item-1'): statusOf(id: 'item-1', waitingOn: 'worker'),
        ('strix', 'item-2'): statusOf(
          id: 'item-2',
          waitingOn: 'not_alongside',
          waitingItems: const ['item-1'],
        ),
      };
      final groups = floorListGroups(
        ordersOf(items),
        statuses,
        FloorGrouping.waitingOn,
        now,
      );
      final queued = groups.singleWhere((group) => group.key == 'queued');
      expect(
        queued.rows.single.nowLine,
        'Waiting for “The base work” to finish',
      );
    });

    test('a not-alongside wait counts the partners after the first', () {
      final items = [
        itemWaiting('item-1', waitingOn: 'worker', title: 'The base work'),
        itemWaiting('item-2', waitingOn: 'worker', title: 'Another work'),
        itemWaiting('item-3', state: 'queued', title: 'The next work'),
      ];
      final statuses = {
        ('strix', 'item-1'): statusOf(id: 'item-1', waitingOn: 'worker'),
        ('strix', 'item-2'): statusOf(id: 'item-2', waitingOn: 'worker'),
        ('strix', 'item-3'): statusOf(
          id: 'item-3',
          waitingOn: 'not_alongside',
          waitingItems: const ['item-1', 'item-2'],
        ),
      };
      final groups = floorListGroups(
        ordersOf(items),
        statuses,
        FloorGrouping.waitingOn,
        now,
      );
      final queued = groups.singleWhere((group) => group.key == 'queued');
      expect(
        queued.rows.single.nowLine,
        'Waiting for “The base work” and 1 more to finish',
      );
    });
  });
  // A worker agent parked on a request only a person answers: the bridge's
  // queue reports it as `ask`, and the row says what is asked in the words the
  // queue's own reason uses, never the bare "Waits for you".
  group('a worker that asks', () {
    Map<String, Object?> ask({
      String kind = 'approval',
      String text = 'Subagent will use glm-5.3-flash. Approve?',
    }) => {
      'agentId': 'agent-reviewer',
      'role': 'reviewer',
      'kind': kind,
      'requestId': 'req-1',
      'text': text,
      'since': '2026-12-12T09:00:00Z',
    };

    /// The Floor's orders for one reviewing item the queue says waits on the
    /// person, joined with [entry]'s ask the way the shell joins the queue.
    List<FloorOrderSummary> ordersWith({
      Map<String, Object?>? ask,
      String state = 'reviewing',
      FactoryDecision? decision,
    }) {
      final item = factoryItem(
        id: 'item-1',
        title: 'Factory reliability 2',
        state: state,
        decision: decision,
      );
      return buildFloorModel(
        items: [(host: 'strix', item: item)],
        independentAgents: const [],
        hosts: const <HostCapacity>[],
        needsYouCount: 0,
        readyPullCount: 0,
        queueHost: 'strix',
        queueRows: [
          QueueRow(
            entry: FactoryQueueEntry.fromJson({
              'itemId': 'item-1',
              'lane': true,
              'waiting': 'person',
              'ask': ?ask,
            }),
            item: item,
            on: const [],
          ),
        ],
      ).allOrders;
    }

    FloorListRow rowOf(
      List<FloorOrderSummary> orders, {
      String waitingOn = 'person',
    }) {
      final statuses = {
        for (final order in orders)
          (order.host, order.item.id): statusOf(
            id: order.item.id,
            waitingOn: waitingOn,
            waitingSince: now
                .subtract(const Duration(hours: 2))
                .toIso8601String(),
          ),
      };
      return floorListGroups(
        orders,
        statuses,
        FloorGrouping.waitingOn,
        now,
      ).expand((group) => group.rows).single;
    }

    test('the row says what is asked, as the queue\'s reason does', () {
      final row = rowOf(ordersWith(ask: ask()));

      expect(row.group, FloorWaitGroup.you);
      expect(
        row.nowLine,
        'Waiting for you: Subagent will use glm-5.3-flash. Approve?',
      );
      expect(row.action, 'Answer');
      expect(row.order.workerAsk?.agentID, 'agent-reviewer');
      expect(row.order.workerAsk?.kind, PendingKind.pendingApproval);
    });

    test('a question reads the same way', () {
      final row = rowOf(
        ordersWith(
          ask: ask(kind: 'question', text: 'Keep the old shim?'),
        ),
      );

      expect(row.nowLine, 'Waiting for you: Keep the old shim?');
      expect(row.order.workerAsk?.kind, PendingKind.pendingQuestion);
    });

    test('an ask with no text is still just "Waits for you"', () {
      final row = rowOf(ordersWith(ask: ask(text: '')));

      expect(row.nowLine, 'Waits for you');
      expect(row.action, 'Answer');
    });

    test('a person wait the queue gave no ask for says nothing more', () {
      final row = rowOf(ordersWith());

      expect(row.order.workerAsk, isNull);
      expect(row.nowLine, 'Waits for you');
      expect(row.action, 'Open');
    });

    test('an item holding a decision shows the decision, not an ask', () {
      final row = rowOf(
        ordersWith(
          ask: ask(),
          state: 'needs_input',
          decision: question('Ship it?'),
        ),
      );

      expect(row.nowLine, 'Ship it?');
    });

    test('a ready item whose worker asks is answered, not merged', () {
      final row = rowOf(ordersWith(ask: ask(), state: 'ready'));

      expect(row.group, FloorWaitGroup.you);
      expect(row.action, 'Answer');
    });

    test('an item the queue joined to no ask is never given one', () {
      final orders = buildFloorModel(
        items: [(host: 'strix', item: factoryItem(id: 'item-1'))],
        independentAgents: const [],
        hosts: const <HostCapacity>[],
        needsYouCount: 0,
        readyPullCount: 0,
      ).allOrders;

      expect(orders.single.workerAsk, isNull);
    });

    test('an ask of another host\'s queue is not joined', () {
      final item = factoryItem(id: 'item-1', state: 'reviewing');
      final orders = buildFloorModel(
        items: [(host: 'other', item: item)],
        independentAgents: const [],
        hosts: const <HostCapacity>[],
        needsYouCount: 0,
        readyPullCount: 0,
        queueHost: 'strix',
        queueRows: [
          QueueRow(
            entry: FactoryQueueEntry.fromJson({
              'itemId': 'item-1',
              'lane': true,
              'waiting': 'person',
              'ask': ask(),
            }),
            item: item,
            on: const [],
          ),
        ],
      ).allOrders;

      expect(orders.single.workerAsk, isNull);
    });
  });

  group('priority', () {
    test('a row reads the bridge\u2019s priority and names its donor', () {
      final orders = ordersOf([
        itemWaiting(
          'item-1',
          waitingOn: 'worker',
          title: 'Fix the sign-in redirect',
        ),
        itemWaiting('item-2', waitingOn: 'worker'),
      ]);
      final statuses = {
        ('strix', 'item-1'): statusOf(id: 'item-1', waitingOn: 'worker'),
        ('strix', 'item-2'): statusOf(
          id: 'item-2',
          waitingOn: 'worker',
          priority: 'normal',
          effectivePriority: 'urgent',
          inheritedFrom: 'item-1',
        ),
      };

      final rows = floorListGroups(
        orders,
        statuses,
        FloorGrouping.waitingOn,
        now,
      ).expand((group) => group.rows).toList();
      final dependent = rows.firstWhere((row) => row.order.item.id == 'item-2');
      expect(dependent.priority.own, FactoryPriority.normal);
      expect(dependent.priority.effective, FactoryPriority.urgent);
      expect(dependent.priority.inherited, isTrue);
      expect(dependent.priority.inheritedFromTitle, 'Fix the sign-in redirect');
      expect(dependent.priority.isNotable, isTrue);

      final donor = rows.firstWhere((row) => row.order.item.id == 'item-1');
      expect(donor.priority.own, FactoryPriority.normal);
      expect(donor.priority.inherited, isFalse);
      expect(donor.priority.isNotable, isFalse);
    });

    test('an item without a status reads its own stored tier', () {
      final orders = ordersOf([
        itemWaiting('item-1', waitingOn: 'worker', priority: 'high'),
      ]);

      final row = floorListGroups(
        orders,
        const <(String, String), FactoryItemStatus>{},
        FloorGrouping.waitingOn,
        now,
      ).expand((group) => group.rows).single;
      expect(row.priority.own, FactoryPriority.high);
      expect(row.priority.effective, FactoryPriority.high);
      expect(row.priority.inherited, isFalse);
    });
  });

  group('a check that waits for a person', () {
    const awaited = FactoryAwaitedCheck(
      name: 'Approval within Argos',
      detail: '328 added — waiting for your decision',
      url: 'https://argos.example.com/approval/1',
    );

    FloorListRow rowOf({FactoryDecision? decision}) {
      final item = factoryItem(
        id: 'item-1',
        title: 'Argos',
        state: 'checking',
        decision: decision,
      );
      final orders = buildFloorModel(
        items: [(host: 'strix', item: item)],
        independentAgents: const [],
        hosts: const <HostCapacity>[],
        needsYouCount: 0,
        readyPullCount: 0,
        queueHost: 'strix',
        queueRows: [
          QueueRow(
            entry: FactoryQueueEntry.fromJson({
              'itemId': 'item-1',
              'lane': false,
              'waiting': 'ci',
            }),
            item: item,
            on: const [],
          ),
        ],
      ).allOrders;
      final statuses = {
        ('strix', 'item-1'): statusOf(
          id: 'item-1',
          waitingOn: 'person',
          awaitedCheck: awaited,
          waitingSince: now
              .subtract(const Duration(hours: 2))
              .toIso8601String(),
        ),
      };
      return floorListGroups(
        orders,
        statuses,
        FloorGrouping.waitingOn,
        now,
      ).expand((group) => group.rows).single;
    }

    test('an item whose check waits for a person is in Needs you and names the check', () {
      final row = rowOf();

      expect(row.group, FloorWaitGroup.you);
      expect(row.nowLine, 'Waiting for you: Approval within Argos');
      expect(row.action, 'Open');
    });

    test('a decision is worded before the awaited check', () {
      final row = rowOf(decision: question('Ship it?'));

      expect(row.group, FloorWaitGroup.you);
      expect(row.nowLine, 'Ship it?');
    });
  });

  test('ready items that build on each other stand together in one stack', () {
    final base = factoryItem(
      id: 'item-base',
      title: 'The base',
      state: 'ready',
      updatedAt: now.subtract(const Duration(hours: 5)),
    );
    final top = factoryItem(
      id: 'item-top',
      title: 'The top',
      state: 'ready',
      needs: ['item-base'],
      stack: FactoryStack.fromJson({
        'baseBranch': 'factory/item-base',
        'kind': 'need',
        'state': 'stacked',
        'needs': [
          {'itemId': 'item-base', 'headSha': 'head', 'merged': false},
        ],
      }),
      updatedAt: now.subtract(const Duration(hours: 3)),
    );
    final other = factoryItem(
      id: 'item-other',
      title: 'Another',
      state: 'ready',
      updatedAt: now.subtract(const Duration(hours: 4)),
    );
    final orders = ordersOf([
      (host: 'strix', item: top),
      (host: 'strix', item: other),
      (host: 'strix', item: base),
    ]);
    final statuses = {
      for (final order in orders)
        ('strix', order.item.id): statusOf(
          id: order.item.id,
          waitingOn: 'person',
          waitingSince: now
              .subtract(const Duration(hours: 1))
              .toIso8601String(),
        ),
    };
    final group = floorListGroups(
      orders,
      statuses,
      FloorGrouping.waitingOn,
      now,
    ).singleWhere((group) => group.key == floorReadyGroupKey);

    expect(group.rows.map((row) => row.order.item.id), [
      'item-base',
      'item-top',
      'item-other',
    ]);
    expect(group.stacks, hasLength(1));
    expect(group.stacks.single.map((row) => row.order.item.id), [
      'item-base',
      'item-top',
    ]);
  });

  test('a running stack stands together wherever its rows are listed', () {
    const mergeItems = [
      FactoryStackMergeItem(itemID: 'item-base', title: 'The base', number: 16),
      FactoryStackMergeItem(itemID: 'item-top', title: 'The top', number: 17),
    ];
    FactoryCompletion stackOn(String state, {String status = 'open'}) =>
        FactoryCompletion.fromJson({
          'status': status,
          'stack': {
            'id': 'stack-1',
            'by': 'alice',
            'at': '2026-12-12T10:00:00Z',
            'strategy': 'squash',
            'items': [for (final each in mergeItems) each.toJson()],
            'revision': 1,
            'state': state,
          },
        });
    final base = factoryItem(
      id: 'item-base',
      title: 'The base',
      state: 'merged',
      completion: stackOn('merged', status: 'complete'),
      prs: [factoryPR(number: 16, state: 'merged')],
      updatedAt: now.subtract(const Duration(hours: 5)),
    );
    final top = factoryItem(
      id: 'item-top',
      title: 'The top',
      state: 'ready',
      needs: ['item-base'],
      completion: stackOn('merging'),
      prs: [factoryPR(number: 17)],
      updatedAt: now.subtract(const Duration(hours: 3)),
    );
    final orders = ordersOf([
      (host: 'strix', item: base),
      (host: 'strix', item: top),
    ]);
    final statuses = {
      ('strix', 'item-base'): statusOf(id: 'item-base', waitingOn: 'none'),
      ('strix', 'item-top'): statusOf(id: 'item-top', waitingOn: 'checks'),
    };
    final groups = floorListGroups(
      orders,
      statuses,
      FloorGrouping.waitingOn,
      now,
    );
    final stacked = groups.where((group) => group.stacks.isNotEmpty).single;
    expect(stacked.key, floorChecksGroupKey);
    expect(stacked.stacks.single.map((row) => row.order.item.id), [
      'item-base',
      'item-top',
    ]);
    expect(stacked.rows.map((row) => row.order.item.id), [
      'item-base',
      'item-top',
    ]);
    // The group counts and colours by its own rows: the merged base the box
    // brought in is neither counted in the heading nor colours it.
    expect(stacked.ownRows.map((row) => row.order.item.id), ['item-top']);
    expect(stacked.count, 1);
    // The phone's column grouping keeps the same box, and puts it under the
    // item that has not merged, not inside the folded *Merged today* group.
    final column = floorColumnGroups(groups)
        .where((group) => group.stacks.isNotEmpty)
        .single;
    expect(column.key, floorWorkingGroupKey);
    expect(column.stacks.single.map((row) => row.order.item.id), [
      'item-base',
      'item-top',
    ]);
    expect(column.ownRows.map((row) => row.order.item.id), ['item-top']);
    expect(column.count, 1);
  });

  test('a stack across two submissions stays in each programme', () {
    FactoryItem ready(String id, String title, {String? needs}) => factoryItem(
      id: id,
      title: title,
      state: 'ready',
      needs: needs == null ? const [] : [needs],
      submission: FactorySubmissionRef(
        id: id == 'item-base' ? 'sub-base' : 'sub-top',
        title: id == 'item-base' ? 'The base' : 'The top',
        position: 1,
        size: 1,
      ),
    );
    final base = ready('item-base', 'The base');
    final top = ready('item-top', 'The top', needs: 'item-base');
    final orders = ordersOf([
      (host: 'strix', item: base),
      (host: 'strix', item: top),
    ]);
    final statuses = {
      ('strix', 'item-base'): statusOf(id: 'item-base', waitingOn: 'person'),
      ('strix', 'item-top'): statusOf(id: 'item-top', waitingOn: 'person'),
    };
    final groups = floorListGroups(
      orders,
      statuses,
      FloorGrouping.programme,
      now,
    );
    expect(groups.map((group) => group.key), [
      'programme:sub-base',
      'programme:sub-top',
    ]);
    expect(groups.first.rows.single.order.item.id, 'item-base');
    expect(groups.last.rows.single.order.item.id, 'item-top');
    expect(groups.every((group) => group.stacks.isEmpty), isTrue);
  });
}

/// The `waitingOn` word an item of these fixtures would be served, from what
/// the fixture itself says. Only the grouping test needs it, and it is derived
/// from the item rather than written beside each one so the two cannot drift.
String? waitWordsOf(FactoryItem item) => switch (item.id) {
  'item-you' => 'person',
  'item-working' => 'worker',
  'item-checks' => 'checks',
  'item-queued' => 'need',
  'item-merged' => 'none',
  _ => null,
};
