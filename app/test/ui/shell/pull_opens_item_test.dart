import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/pulls_model.dart';
import 'package:marshal_app/src/model/pulls_store.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/shell/shell.dart';

import '../../model/support.dart';
import '../../support/fake_bridge.dart';
import '../../support/fake_services.dart';
import '../../support/pulls.dart';

/// A factory pull request has no thread: its card's link and its Review button
/// open the work item that opened it.
void main() {
  const itemID = 'item-7';

  Future<void> settle(WidgetTester tester) async {
    for (var i = 0; i < 8; i++) {
      await tester.pump();
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 30)),
      );
    }
    await tester.pump();
  }

  Future<void> open(WidgetTester tester) async {
    tester.view.physicalSize = const Size(1200, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final view = pullView(
      number: 9,
      title: 'Factory work',
      group: PullGroup.ready,
      host: 'local',
      factoryItem: itemID,
      agentID: null,
    );
    final fixture = (await tester.runAsync(() async {
      final fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/marshal')],
          agents: [agent(id: 'a-1', project: '/home/u/marshal')],
        ),
      ], now: DateTime.utc(2026, 11, 17, 12));
      await fixture.refresh();
      fixture.serve('local', '/api/pulls', {
        'pulls': [view.record.toJson()],
      });
      return fixture;
    }))!;

    final store = PullsStore(fixture.registry, fixture.store);
    addTearDown(store.dispose);
    final model = PullsModel(store, client: fixture.clientFor);
    addTearDown(model.dispose);

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Studio(
          services: fakeServices(store: fixture.store, pulls: model),
          initialPlace: const Place(PlaceKind.pulls),
        ),
      ),
    );
    await settle(tester);
  }

  Place placeOf(WidgetTester tester) =>
      tester.widget<Shell>(find.byType(Shell)).place;

  testWidgets("a factory card's link opens its work item", (tester) async {
    await open(tester);
    expect(find.text('Work item'), findsOneWidget);
    await tester.tap(find.text('Work item'));
    await settle(tester);

    final place = placeOf(tester);
    expect(place.kind, PlaceKind.floor);
    expect(place.id, itemID);
    expect(place.host, 'local');
  });

  testWidgets('Review on a ready factory card opens its work item', (
    tester,
  ) async {
    await open(tester);
    await tester.tap(find.text('Review'));
    await settle(tester);

    final place = placeOf(tester);
    expect(place.kind, PlaceKind.floor);
    expect(place.id, itemID);
    expect(place.host, 'local');
  });
}
