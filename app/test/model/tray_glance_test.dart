import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/attention.dart' show AskScope, AskSource;
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/inference_model.dart';
import 'package:marshal_app/src/model/inbox_model.dart' show Ask, AskKind;
import 'package:marshal_app/src/model/now_model.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/tray_glance.dart';

import '../support/inference.dart';
import 'support.dart';

void main() {
  final now = DateTime(2026, 12, 12, 12);

  FactoryItemStatus statusOf({
    String id = 'item-1',
    String? waitingOn,
    String cause = '',
  }) => FactoryItemStatus(
    itemID: id,
    cause: cause,
    next: '',
    nextRound: 0,
    retryNeedsRounds: false,
    unpushed: 0,
    unpushedKnown: false,
    observedAt: now.toIso8601String(),
    waitingOn: waitingOn,
    waitingSince: '',
  );

  ({String host, FactoryItem item}) order(
    String id, {
    String title = '',
    String state = 'implementing',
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

  List<FloorOrderSummary> ordersOf(
    List<({String host, FactoryItem item})> items,
  ) => buildFloorModel(
    items: items,
    independentAgents: const [],
    hosts: const [],
    needsYouCount: 0,
    readyPullCount: 0,
  ).allOrders;

  Ask askOf(
    String id, {
    String host = 'strix',
    String title = 'A question',
    String body = 'Should this go ahead? It waits for you.',
  }) => Ask(
    host: host,
    id: id,
    kind: AskKind.question,
    thread: null,
    title: title,
    body: body,
    actions: const [],
    since: now.subtract(const Duration(hours: 1)),
    source: AskSource.fleet,
    project: '/home/u/alpha',
    scope: AskScope.everyone,
  );

  List<TrayHostGlance> glanceOf({
    String name = 'strix',
    bool connected = true,
    String state = 'connected',
    List<NowGroup> groups = const [],
    List<FloorOrderSummary> orders = const [],
    Map<(String, String), FactoryItemStatus> statuses = const {},
    List<InferenceProvider> providers = const [],
    FactoryHealth? health,
  }) => trayGlances(
    hosts: [(name: name, connected: connected, state: state)],
    groups: groups,
    orders: orders,
    statuses: statuses,
    providersOn: (_) => providers,
    healthOf: (_) => health,
    now: now,
  );

  InferenceProvider provider({
    String id = 'opencode-go',
    String name = 'OpenCode Go',
    bool inUse = true,
    List<InferenceWindow> windows = const [],
    List<UsageBalance> balances = const [],
    int working = 0,
    int lanes = 0,
    DateTime? pausedUntil,
    String? error,
    DateTime? observedAt,
  }) => InferenceProvider(
    host: 'local',
    id: id,
    name: name,
    inUse: inUse,
    windows: windows,
    balances: balances,
    working: working,
    lanes: lanes,
    pausedUntil: pausedUntil,
    error: error,
    observedAt: observedAt,
  );

  test('a provider with windows names its fullest one and its turns', () {
    final line = trayProviderLine(
      provider(
        windows: const [
          InferenceWindow(label: '5 hours', used: .09),
          InferenceWindow(label: 'Week', used: .43),
          InferenceWindow(label: 'month', used: .03),
        ],
        working: 4,
      ),
      now,
    );
    expect(line.label, 'OpenCode Go: 43% of the week, 4 working');
  });

  test('an unmetered provider names its lanes and what runs slower', () {
    final full = trayProviderLine(
      provider(name: 'Openscale', lanes: 2, working: 5),
      now,
    );
    expect(full.label, 'Openscale: 2 of 2 lanes, 3 slower');

    final one = trayProviderLine(
      provider(name: 'Openscale', lanes: 2, working: 1),
      now,
    );
    expect(one.label, 'Openscale: 1 of 2 lanes');
    expect(one.label, isNot(contains('slower')));
  });

  test('a full provider says when it is back', () {
    final monday = DateTime(2026, 12, 14, 11);
    final back = trayProviderLine(
      provider(
        name: 'Ollama Cloud',
        windows: [
          InferenceWindow(
            label: 'week',
            used: 1,
            resets: monday,
            limited: true,
          ),
        ],
      ),
      now,
    );
    expect(back.label, 'Ollama Cloud: full, back Monday 11:00');
    expect(back.full, 'Ollama Cloud back Monday');

    final unknown = trayProviderLine(
      provider(
        name: 'Ollama Cloud',
        windows: const [InferenceWindow(label: 'week', used: 1, limited: true)],
      ),
      now,
    );
    expect(unknown.label, 'Ollama Cloud: full');
    expect(unknown.full, 'Ollama Cloud full');
  });

  test('a provider with no reading says what runs on it', () {
    expect(
      trayProviderLine(provider(working: 2), now).label,
      endsWith(': 2 working'),
    );
    expect(
      trayProviderLine(provider(name: 'Ollama Cloud'), now).label,
      'Ollama Cloud: nothing running',
    );
  });

  test('the details carry every window, the balance and an old reading', () {
    final observed = now.subtract(const Duration(minutes: 12));
    final line = trayProviderLine(
      provider(
        windows: [
          InferenceWindow(
            label: 'Week',
            used: .43,
            resets: DateTime(2026, 12, 14, 11),
          ),
          const InferenceWindow(label: '5 hours', used: .1),
        ],
        balances: const [
          UsageBalance(label: 'purchased', remaining: 4.2),
          UsageBalance(label: 'promo', remaining: 0),
        ],
        working: 4,
        observedAt: observed,
        error: 'rate limited',
      ),
      now,
    );
    expect(line.details, [
      'Week: 43%, resets Monday 11:00',
      '5 hours: 10%',
      'Purchased \$4.20',
      '4 working',
      'Read at ${observed.toLocal().hour.toString().padLeft(2, '0')}:'
          '${observed.toLocal().minute.toString().padLeft(2, '0')}',
      'The last read failed',
    ]);
  });

  test('when a limit resets reads as a clock, a weekday or a date', () {
    final clock = now.add(const Duration(hours: 3));
    expect(trayWhen(clock, now), 'at 15:00');
    expect(trayWhen(clock, now, bare: true), '15:00');

    final monday = DateTime(2026, 12, 14, 11);
    expect(trayWhen(monday, now), 'Monday 11:00');
    expect(trayWhen(monday, now, bare: true), 'Monday');

    final later = DateTime(2025, 12, 27, 12);
    final january = DateTime(2026, 1, 26, 11);
    expect(trayWhen(january, later), '26 January');
  });

  test(
    'what needs a person covers needs, stopped and ready, in that order',
    () {
      final items = ordersOf([
        order('item-ready', title: 'Ready work', state: 'ready'),
        order('item-stopped', title: 'Stopped work', state: 'needs_input'),
        order('item-running', title: 'Running work'),
      ]);
      final statuses = {
        ('strix', 'item-running'): statusOf(
          id: 'item-running',
          waitingOn: 'worker',
        ),
        ('strix', 'item-ready'): statusOf(
          id: 'item-ready',
          waitingOn: 'person',
        ),
        ('strix', 'item-stopped'): statusOf(
          id: 'item-stopped',
          waitingOn: 'person',
          cause: 'restack_conflict',
        ),
      };
      final groups = nowGroups(
        asks: [askOf('a-1')],
        orders: items,
        statuses: statuses,
        now: now,
      );
      final glance = glanceOf(
        groups: groups,
        orders: items,
        statuses: statuses,
      ).single;
      expect(glance.needs.map((n) => n.label), [
        'A question: Should this go ahead?',
        'Stopped work: stopped',
        'Ready work: ready to merge',
      ]);
    },
  );

  test('a long title and sentence are cut', () {
    final longTitle =
        'A very long title that keeps going well past the limit of forty eight characters';
    final longSentence =
        'This sentence is also long enough to need cutting and then some more words after it.';
    final items = ordersOf([order('item-1', title: longTitle)]);
    final groups = nowGroups(
      asks: [askOf('a-1', title: longTitle, body: longSentence)],
      orders: items,
      statuses: const {},
      now: now,
    );
    final glance = glanceOf(groups: groups, orders: items).single;
    expect(glance.needs, hasLength(1));
    final label = glance.needs.single.label;
    expect(label, startsWith(trayCut(longTitle, 48)));
    expect(label, isNot(contains(longTitle)));
  });

  test('a need opens Now on its entry', () {
    final items = ordersOf([
      order('item-stopped', title: 'Stopped work', state: 'needs_input'),
    ]);
    final statuses = {
      ('strix', 'item-stopped'): statusOf(
        id: 'item-stopped',
        waitingOn: 'person',
        cause: 'restack_conflict',
      ),
    };
    final groups = nowGroups(
      asks: [askOf('a-1')],
      orders: items,
      statuses: statuses,
      now: now,
    );
    final glance = glanceOf(
      groups: groups,
      orders: items,
      statuses: statuses,
    ).single;
    expect(glance.needs, hasLength(2));
    expect(glance.needs.first.place, const Place.now(host: 'strix', id: 'a-1'));
    expect(
      glance.needs.last.place,
      const Place.now(host: 'strix', id: 'item-stopped'),
    );
  });

  test('queued orders are waiting and running ones are working', () {
    final items = ordersOf([
      order('item-run', title: 'Running work', state: 'implementing'),
      order('item-queue', title: 'Queued work', state: 'queued'),
    ]);
    final statuses = {
      ('strix', 'item-run'): statusOf(id: 'item-run', waitingOn: 'worker'),
      ('strix', 'item-queue'): statusOf(id: 'item-queue', waitingOn: 'worker'),
    };
    final groups = nowGroups(
      asks: const [],
      orders: items,
      statuses: statuses,
      now: now,
    );
    final glance = glanceOf(
      groups: groups,
      orders: items,
      statuses: statuses,
    ).single;
    expect(glance.working, 1);
    expect(glance.waiting, 1);
  });

  test('a host with no health offers no pause', () {
    expect(glanceOf().single.paused, isNull);
    FactoryHealth healthWith(bool paused) => FactoryHealth(
      scheduler: 'running',
      lastPassAt: now.toIso8601String(),
      failures: 0,
      lastErrorAt: '',
      forgePausedTil: '',
      failingItems: 0,
      idleItems: 0,
      pause: FactoryPause(paused: paused),
    );
    expect(glanceOf(health: healthWith(false)).single.paused, isFalse);
    expect(glanceOf(health: healthWith(true)).single.paused, isTrue);
  });

  test(
    'a host that is not connected keeps its needs and drops its providers',
    () {
      final items = ordersOf([
        order('item-stopped', title: 'Stopped work', state: 'needs_input'),
      ]);
      final statuses = {
        ('strix', 'item-stopped'): statusOf(
          id: 'item-stopped',
          waitingOn: 'person',
          cause: 'restack_conflict',
        ),
      };
      final groups = nowGroups(
        asks: [askOf('a-1')],
        orders: items,
        statuses: statuses,
        now: now,
      );
      final glance = glanceOf(
        connected: false,
        state: 'unreachable',
        groups: groups,
        orders: items,
        statuses: statuses,
        providers: [provider(working: 3)],
        health: inferenceHealth(now),
      ).single;
      expect(glance.needs, hasLength(2));
      expect(glance.providers, isEmpty);
      expect(glance.working, 0);
      expect(glance.waiting, 0);
      expect(glance.paused, isNull);
    },
  );

  test('an entry on a host the app does not know is left out', () {
    final items = ordersOf([
      order('item-stopped', title: 'Stopped work', state: 'needs_input'),
    ]);
    final statuses = {
      ('strix', 'item-stopped'): statusOf(
        id: 'item-stopped',
        waitingOn: 'person',
        cause: 'restack_conflict',
      ),
    };
    final groups = nowGroups(
      asks: [askOf('a-1', host: 'elsewhere')],
      orders: items,
      statuses: statuses,
      now: now,
    );
    final glance = glanceOf(
      groups: groups,
      orders: items,
      statuses: statuses,
    ).single;
    expect(glance.needs.map((need) => need.id), ['item-stopped']);
  });
}
