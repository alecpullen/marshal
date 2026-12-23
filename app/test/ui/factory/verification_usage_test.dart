import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart' show BridgeFailure;
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/factory_usage_model.dart';
import 'package:marshal_app/src/model/work_item_model.dart' show WorkItemView;
import 'package:marshal_app/src/ui/factory/work_item_screen.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../model/support.dart';
import '../../support/fake_bridge.dart';
import '../../support/kit.dart';
import '../../support/sockets.dart';

Map<String, dynamic> _totals({
  int turns = 0,
  int synthesisCalls = 0,
  int requests = 0,
  bool requestsPartial = false,
  int promptTokens = 0,
  int completionTokens = 0,
  int reasoningTokens = 0,
  int cacheReadTokens = 0,
  int cacheWriteTokens = 0,
  bool tokensPartial = false,
  int costMicroUsd = 0,
  int unpricedTurns = 0,
  int durationMs = 0,
}) => {
  'turns': turns,
  if (synthesisCalls > 0) 'synthesisCalls': synthesisCalls,
  'requests': requests,
  if (requestsPartial) 'requestsPartial': true,
  'promptTokens': promptTokens,
  'completionTokens': completionTokens,
  'reasoningTokens': reasoningTokens,
  'cacheReadTokens': cacheReadTokens,
  'cacheWriteTokens': cacheWriteTokens,
  if (tokensPartial) 'tokensPartial': true,
  'costMicroUsd': costMicroUsd,
  if (unpricedTurns > 0) 'unpricedTurns': unpricedTurns,
  'durationMs': durationMs,
};

Map<String, dynamic> _phase(
  String phase,
  Map<String, dynamic> totals, {
  String outcome = 'answered',
}) => {
  'phase': phase,
  'totals': totals,
  'outcomes': [
    {'outcome': outcome, 'totals': totals},
  ],
};

FactoryItemUsage _usage({
  Map<String, dynamic>? totals,
  List<Map<String, dynamic>> phases = const [],
  Map<String, dynamic>? gaps,
  Map<String, dynamic>? timeline,
}) => FactoryItemUsage.fromJson({
  'itemId': 'item-1',
  'title': 'Usage item',
  'state': 'checking',
  'approvalRevision': 1,
  'window': {'since': '2026-12-01T09:00:00Z', 'until': '2026-12-12T09:00:00Z'},
  'totals': totals ?? _totals(),
  'phases': phases,
  'gaps': gaps ?? <String, dynamic>{},
  'timeline': timeline ?? {'ciWaitSeconds': 0},
});

/// The worked example the fixtures share: a priced implementation with cache
/// tokens and a sub-cent estimate, and an unpriced partial review.
FactoryUsageView _sampleView({bool stale = false}) => FactoryUsageView.of(
  _usage(
    totals: _totals(
      turns: 2,
      requests: 5,
      costMicroUsd: 1500,
      durationMs: 1700,
    ),
    phases: [
      _phase(
        'implement',
        _totals(
          turns: 1,
          requests: 3,
          promptTokens: 1000,
          completionTokens: 200,
          cacheReadTokens: 400,
          cacheWriteTokens: 100,
          costMicroUsd: 1500,
          durationMs: 1200,
        ),
      ),
      _phase(
        'review',
        _totals(
          turns: 1,
          requests: 2,
          costMicroUsd: 0,
          unpricedTurns: 1,
          tokensPartial: true,
          durationMs: 500,
        ),
        outcome: 'failed',
      ),
    ],
    gaps: const {'unpricedTurns': 1, 'missingUsageRequests': 1},
    timeline: const {
      'ciWaitSeconds': 3000,
      'prePushMillis': 1200,
      'prePushFailures': 1,
      'repairs': 3,
      'repairCauses': [
        {'kind': 'prepush_failed', 'count': 2},
        {'kind': 'requested_repair', 'count': 1},
      ],
    },
  ),
  stale: stale,
  staleAge: stale ? '4m' : null,
);

void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  test(
    'sub-cent estimates keep precision and unpriced spend is never free',
    () {
      expect(formatUsageMicroUSD(1), r'$0.000001');
      expect(formatUsageMicroUSD(1500), r'$0.0015');
      expect(formatUsageMicroUSD(250000), r'$0.25');
      expect(formatUsageMicroUSD(0), r'$0.00');
      expect(formatUsageDurationMs(400), '400ms');
      expect(formatUsageDurationMs(1234), '1.2s');
      expect(formatUsageDurationMs(3000000), '50m');

      final view = _sampleView();
      expect(view.kind, FactoryUsageKind.ready);
      expect(view.totalValue, r'$0.0015 · 1.7s');
      expect(view.totalDescription, '2 turns · 5 requests');

      final implement = view.rows.firstWhere((r) => r.name == 'Implementation');
      expect(implement.value, r'$0.0015 · 1.2s');
      expect(implement.description, '1 turn · 3 requests');

      final review = view.rows.firstWhere((r) => r.name == 'Review');
      expect(review.value, 'Unpriced · 500ms');
      expect(review.description, contains('partial tokens'));
      expect(review.description, contains('1 unpriced'));

      expect(view.notes.any((n) => n.contains('no known price')), isTrue);
      expect(
        view.notes.any((n) => n.contains('reported no token usage')),
        isTrue,
      );
      expect(view.rows.firstWhere((r) => r.name == 'CI wait').value, '50m');
      expect(
        view.rows.firstWhere((r) => r.name == 'Pre-push check').value,
        '1.2s · 1 failure',
      );
      expect(
        view.rows.firstWhere((r) => r.name == 'Repairs').value,
        '3 · prepush_failed ×2, requested_repair ×1',
      );
    },
  );

  test(
    'unknown request counts stay partial and old hosts answer no usage',
    () async {
      final view = FactoryUsageView.of(
        _usage(
          totals: _totals(
            turns: 1,
            requests: 0,
            requestsPartial: true,
            costMicroUsd: 500000,
            durationMs: 200,
          ),
          gaps: const {'unknownRequestTurns': 1},
        ),
      );
      expect(view.totalDescription, '1 turn · 0+ requests');
      expect(view.totalValue, r'$0.50 · 200ms');
      expect(
        view.notes.any(
          (n) => n.contains('Request counts are unknown for 1 turn'),
        ),
        isTrue,
      );

      HttpOverrides.global = null;
      final box = await socketBridge();
      final client = BridgeClient(box.transport);
      box.bridge.reply(
        'GET',
        '/api/factory/items/item-1/usage',
        const FakeReply(404, body: '404 page not found'),
      );
      expect(await client.factoryItemUsage('item-1'), isNull);
      box.bridge.reply(
        'GET',
        '/api/factory/items/item-2/usage',
        const FakeReply(404, body: '{"error":"unknown factory item"}'),
      );
      await expectLater(
        client.factoryItemUsage('item-2'),
        throwsA(isA<BridgeFailure>()),
      );
    },
  );

  test('the store reads usage on open, keeps a failure stale and an old host unavailable', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [
          factoryItem(id: 'item-1'),
          factoryItem(id: 'item-2'),
        ],
      ),
    ]);
    fixture.serve(
      'local',
      '/api/factory/items/item-1/usage',
      _usage(
        totals: _totals(
          turns: 1,
          requests: 2,
          costMicroUsd: 1500,
          durationMs: 1200,
        ),
      ).toJson(),
    );
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);

    factory.open('local', 'item-1');
    await eventually(() => factory.usageOf('local', 'item-1') != null);
    expect(factory.usageOf('local', 'item-1')!.totals.costMicroUSD, 1500);
    expect(factory.usageIsStale('local', 'item-1'), isFalse);
    expect(factory.usageReadAt('local', 'item-1'), isNotNull);

    fixture.bridges['local']!.reply(
      'GET',
      '/api/factory/items/item-1/usage',
      const FakeReply(500, body: '{"error":"usage read failed"}'),
    );
    factory.rereadUsage('local', 'item-1');
    await eventually(() => factory.usageFailure('local', 'item-1') != null);
    expect(factory.usageOf('local', 'item-1'), isNotNull);
    expect(factory.usageIsStale('local', 'item-1'), isTrue);

    fixture.bridges['local']!.reply(
      'GET',
      '/api/factory/items/item-2/usage',
      const FakeReply(404, body: '404 page not found'),
    );
    factory.open('local', 'item-2');
    await eventually(() => factory.usageIsUnavailable('local', 'item-2'));
    expect(factory.usageOf('local', 'item-2'), isNull);
  });

  Future<void> pumpScreen(
    WidgetTester tester,
    FactoryUsageView usage, {
    double width = 1000,
    double height = 2000,
  }) => pumpKit(
    tester,
    WorkItemScreen(
      item: WorkItemView.of(
        'local',
        factoryItem(id: 'item-1', state: 'implementing'),
      ),
      now: now,
      pulls: const [],
      usage: usage,
      onRetryUsage: () async {},
    ),
    width: width,
    height: height,
  );

  testWidgets('the screen renders the breakdown with explicit partial states', (
    tester,
  ) async {
    await pumpScreen(tester, _sampleView());
    expect(find.text('Cost and time'), findsOneWidget);
    expect(find.textContaining('not billed spend'), findsOneWidget);
    expect(find.text('Implementation'), findsOneWidget);
    expect(find.text(r'$0.0015 · 1.2s'), findsOneWidget);
    expect(find.text('Unpriced · 500ms'), findsOneWidget);
    expect(find.text('Partial data'), findsOneWidget);
    expect(find.textContaining('no known price'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });

  testWidgets(
    'stale usage keeps its values marked, and an old host says unavailable',
    (tester) async {
      await pumpScreen(tester, _sampleView(stale: true));
      expect(
        tester
            .widgetList<StateMessage>(find.byType(StateMessage))
            .any((m) => m.kind == StateKind.stale),
        isTrue,
      );
      expect(find.text('Implementation'), findsOneWidget);

      await pumpScreen(tester, const FactoryUsageView.unavailable());
      expect(
        tester
            .widgetList<StateMessage>(find.byType(StateMessage))
            .any((m) => m.kind == StateKind.unavailable),
        isTrue,
      );
      expect(find.textContaining('does not report item usage'), findsOneWidget);
    },
  );

  testWidgets(
    'a failed item with no measured usage is a known-zero empty state',
    (tester) async {
      final view = FactoryUsageView.of(_usage());
      expect(view.kind, FactoryUsageKind.empty);
      await pumpScreen(tester, view);
      expect(
        tester
            .widgetList<StateMessage>(find.byType(StateMessage))
            .any((m) => m.kind == StateKind.empty),
        isTrue,
      );
      expect(
        find.text('No usage has been recorded for this item yet.'),
        findsOneWidget,
      );
    },
  );

  testWidgets('the breakdown fits a narrow viewport without sideways scroll', (
    tester,
  ) async {
    await pumpScreen(tester, _sampleView(), width: 390, height: 1200);
    // A phone keeps the breakdown behind the Spend figure.
    await tester.ensureVisible(find.text(_sampleView().totalValue));
    await tester.pump();
    await tester.tap(find.text(_sampleView().totalValue));
    await tester.pump();
    expect(tester.takeException(), isNull);
    final sideways = [
      for (final state in tester.stateList<ScrollableState>(
        find.byType(Scrollable),
      ))
        if (state.position.axis == Axis.horizontal &&
            state.position.maxScrollExtent > 0)
          state.widget,
    ];
    expect(sideways, isEmpty);
    expect(find.text('Cost and time'), findsOneWidget);
  });
}
