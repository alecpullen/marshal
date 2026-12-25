import 'package:marshal_app/src/model/floor_list_model.dart'
    show floorFoldedPreference, floorFoldedValue;
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/inbox_model.dart' as inbox;
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/shell/shell.dart';

import '../../model/support.dart';
import '../../support/fake_services.dart';

import 'package:marshal_app/src/model/place.dart';

/// The Floor's popup transcript modal is a route, outside the Studio's
/// subtree. It reads the worker again when the fleet or the factory changes:
/// a modal opened on a running worker stops saying so when the work finishes.
/// The running dot of the modal's own status line, which stays still.
final _runningDot = find.byWidgetPredicate(
  (widget) =>
      widget is Dot &&
      widget.status == Status.running &&
      widget.tooltip == Status.running.word &&
      !widget.pulse,
);

void main() {
  Future<(ModelFixture, FactoryStore)> pumpFloor(WidgetTester tester) async {
    tester.view.physicalSize = const Size(1440, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final item = factoryItem(
      id: 'wo-impl',
      title: 'Factory floor live modal',
      state: 'implementing',
      project: '/home/u/marshal',
      workers: [
        factoryWorker(
          agentId: 'ag-impl',
          sessionId: 'sess-impl',
          role: 'implementer',
        ),
      ],
    );
    final started = await tester.runAsync(
      () => ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/marshal')],
          agents: [agent(id: 'a-1', project: '/home/u/marshal')],
          factoryItems: [item],
        ),
      ], now: DateTime.utc(2026, 11, 17, 12)),
    );
    final fixture = started!;
    await tester.runAsync(() => fixture.refresh());
    final factoryStore = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factoryStore.dispose);
    await tester.runAsync(() => factoryStore.refresh('local'));
    final inboxModel = inbox.InboxModel(
      fixture.store,
      client: fixture.clientFor,
    );
    addTearDown(inboxModel.dispose);

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Studio(
          services: fakeServices(
            store: fixture.store,
            inbox: inboxModel,
            factory: factoryStore,
            readPreference: (key) => key == floorFoldedPreference
                ? floorFoldedValue(const {
                    'workers': false,
                    'rack': false,
                    'rack:parked': false,
                  })
                : null,
            threadStore: (thread) => StackStore.seeded(
              StackSnapshot(
                sessionID: thread.id,
                rev: 0,
                roots: const [],
                nodes: const [],
              ),
            ),
          ),
          initialPlace: const Place.floor(),
        ),
      ),
    );
    for (var i = 0; i < 6; i++) {
      await tester.pump();
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 20)),
      );
    }
    await tester.pump();
    return (fixture, factoryStore);
  }

  testWidgets('a modal opened on a running worker stops saying it runs', (
    tester,
  ) async {
    final (fixture, factory) = await pumpFloor(tester);

    await tester.tap(
      find.descendant(
        of: find.byType(WorkerRack),
        matching: find.text('Implementer'),
      ),
    );
    await tester.pump();
    final modal = find.byType(Sheet);
    expect(modal, findsOneWidget);
    expect(find.descendant(of: modal, matching: _runningDot), findsOneWidget);

    // The work finished: the item left the implementing stage.
    final finished = factoryItem(
      id: 'wo-impl',
      title: 'Factory floor live modal',
      state: 'ready',
      version: 2,
      project: '/home/u/marshal',
      workers: [
        factoryWorker(
          agentId: 'ag-impl',
          sessionId: 'sess-impl',
          role: 'implementer',
        ),
      ],
    );
    // The floor holds the order open beside the modal, so its whole record is
    // read again as well as the list.
    fixture.serve('local', '/api/factory/items', {
      'items': [factorySummaryJson(finished)],
    });
    fixture.serve('local', '/api/factory/items/wo-impl', {
      'item': finished.toJson(),
    });
    await tester.runAsync(() => factory.refresh('local'));
    await tester.runAsync(
      () => eventually(() => factory.byId('local', 'wo-impl')?.version == 2),
    );
    await tester.pump();
    await tester.pump();

    expect(find.byType(Sheet), findsOneWidget);
    expect(
      find.descendant(of: modal, matching: _runningDot),
      findsNothing,
      reason: 'the modal read the worker again',
    );
  });
}
