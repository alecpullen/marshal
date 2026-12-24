import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/floor_seen_model.dart';
import 'package:marshal_app/src/model/inbox_model.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/now/now_list.dart';
import 'package:marshal_app/src/ui/shell/shell.dart';

import '../../model/support.dart';
import '../../support/fake_bridge.dart';
import '../../support/fake_services.dart';

/// Now's moved marks from the start (W3): an item changed since the last look
/// draws its mark on Now without Work having been opened, and opening the
/// item clears it.
void main() {
  final now = DateTime.utc(2026, 12, 12, 12);

  FactoryItem oldItem() => factoryItem(
    id: 'wo-1',
    title: 'Restack the capture branch',
    state: 'implementing',
    project: '/home/u/marshal',
    updatedAt: now.subtract(const Duration(minutes: 10)),
  );

  FactoryItem changedItem() => factoryItem(
    id: 'wo-1',
    title: 'Restack the capture branch',
    state: 'checking',
    project: '/home/u/marshal',
    updatedAt: now.subtract(const Duration(minutes: 3)),
  );

  FloorOrderSummary summaryOf(FactoryItem item) => buildFloorModel(
    items: [(host: 'local', item: item)],
    independentAgents: const [],
    hosts: const [],
    needsYouCount: 0,
    readyPullCount: 0,
    now: now,
  ).allOrders.single;

  /// A seen model over a store that holds the item's old snapshot, so the
  /// change since then is what moved.
  FloorSeenModel seenWithOldStamp() => FloorSeenModel(
    read: (key) => key == floorSeenKey
        ? jsonEncode({
            jsonEncode(['local', 'wo-1']): jsonEncode({
              's': snapshotOf(summaryOf(oldItem())),
              'at': now.subtract(const Duration(minutes: 10)).toIso8601String(),
            }),
          })
        : null,
    write: (key, value) {},
    now: () => now,
  );

  Future<FloorSeenModel> pumpNow(
    WidgetTester tester, {
    required FloorSeenModel seen,
  }) async {
    tester.view.physicalSize = const Size(1440, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final fixture = (await tester.runAsync(
      () => ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/marshal')],
          agents: [
            agent(id: 'a-1', project: '/home/u/marshal', name: 'The thread'),
          ],
          factoryItems: [changedItem()],
          factoryStatuses: {
            'wo-1': FactoryItemStatus(
              itemID: 'wo-1',
              waitingOn: 'worker',
              waitingSince: now
                  .subtract(const Duration(minutes: 3))
                  .toIso8601String(),
              retryNeedsRounds: false,
              unpushed: 0,
              unpushedKnown: false,
              observedAt: now.toIso8601String(),
            ),
          },
        ),
      ], now: now),
    ))!;
    await tester.runAsync(() => fixture.refresh());
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await tester.runAsync(() => factory.refresh('local'));
    final inbox = InboxModel(
      fixture.store,
      client: fixture.clientFor,
      factory: factory,
    );
    addTearDown(inbox.dispose);

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Studio(
          services: fakeServices(
            store: fixture.store,
            inbox: inbox,
            factory: factory,
            seen: seen,
          ),
          initialPlace: const Place.now(),
        ),
      ),
    );
    // Let the fixture's streams and the post-frame notice settle.
    for (var i = 0; i < 8; i++) {
      await tester.pump();
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 30)),
      );
    }
    await tester.pump();
    return seen;
  }

  Finder movedDot() => find.descendant(
    of: find.byType(NowList),
    matching: find.byWidgetPredicate(
      (widget) => widget is Tip && widget.message.startsWith('Moved'),
    ),
  );

  testWidgets('Now shows the mark before Work is opened', (tester) async {
    final seen = seenWithOldStamp();
    await pumpNow(tester, seen: seen);

    expect(seen.movedFor('local', 'wo-1'), isNotNull);
    expect(movedDot(), findsOneWidget);
  });

  testWidgets('opening the item clears it', (tester) async {
    final seen = seenWithOldStamp();
    await pumpNow(tester, seen: seen);
    expect(movedDot(), findsOneWidget);

    await tester.tap(
      find.descendant(
        of: find.byType(NowList),
        matching: find.text('Restack the capture branch'),
      ),
    );
    await tester.pump();
    await tester.pump();

    expect(seen.movedFor('local', 'wo-1'), isNull);
    expect(movedDot(), findsNothing);
  });
}
