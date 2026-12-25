import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/thread_ref.dart';
import 'package:marshal_app/src/ui/kit/kit.dart' hide ThreadKind;
import 'package:marshal_app/src/ui/places/work_item_place.dart';
import 'package:marshal_app/src/ui/scope/studio_scope.dart';

import '../../model/support.dart';
import '../../support/fake_services.dart';
import '../../support/inference.dart';
import '../../support/kit.dart';

final _now = DateTime.utc(2026, 12, 26, 10);

/// An item on the host, whose draft runs on [pool] and, when [pinnedRoute] is
/// given, on that one route.
FactoryItem _item({String? pool, Map<String, dynamic>? pinnedRoute}) {
  final json = factoryItem(
    id: 'item-1',
    title: 'Work item thread',
    state: 'implementing',
    priority: 'high',
  ).toJson();
  final draft = Map<String, dynamic>.from(json['draft'] as Map);
  draft['config'] = {
    ...(draft['config'] as Map<String, dynamic>),
    'implementerPool': pool,
    'implementerRouting': pinnedRoute,
  };
  json['draft'] = draft;
  return FactoryItem.fromJson(json);
}

/// Pumps the item's page on the host and returns what it reports when its
/// "Change the order" entry is pressed.
Future<void> _pumpPage(
  WidgetTester tester,
  FactoryItem item, {
  VoidCallback? onOpenOrder,
}) async {
  final fixture = await tester.runAsync(
    () => ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [item],
      ),
    ]),
  );
  final factory = FactoryStore(fixture!.registry, now: fixture.clock.now);
  addTearDown(factory.dispose);
  await tester.runAsync(() => factory.refresh('local'));

  final services = fakeServices(inference: inferenceFixture(_now));
  final thread = ThreadRef(
    host: 'local',
    id: 'item-1',
    project: '/home/u/alpha',
    title: 'Work item thread',
    kind: ThreadKind.agent,
    status: ThreadStatus.idle,
    headline: '',
    lastActive: _now,
  );
  await pumpKit(
    tester,
    StudioScope(
      services: services,
      child: WorkItemPlace(
        thread: thread,
        factory: factory,
        now: _now,
        onOpenOrder: onOpenOrder,
      ),
    ),
    width: 1440,
    height: 900,
  );
  await tester.pumpAndSettle();
  for (
    var i = 0;
    i < 40 && find.widgetWithText(Btn, 'High').evaluate().isEmpty;
    i++
  ) {
    await tester.runAsync(
      () => Future<void>.delayed(const Duration(milliseconds: 25)),
    );
    await tester.pump();
  }
}

void main() {
  testWidgets(
    'an item on a pool offers its order, and it opens the Order tab',
    (tester) async {
      var opened = false;
      await _pumpPage(
        tester,
        _item(pool: 'factory'),
        onOpenOrder: () => opened = true,
      );
      await tester.tap(find.widgetWithText(Btn, 'High').first);
      await tester.pumpAndSettle();
      expect(find.text('Change the order'), findsOneWidget);
      expect(find.textContaining(', then '), findsWidgets);
      await tester.tap(find.text('Change the order'));
      await tester.pumpAndSettle();
      expect(opened, isTrue);
    },
  );

  testWidgets('a pinned item keeps the plain menu, with no order', (
    tester,
  ) async {
    await _pumpPage(
      tester,
      _item(
        pool: 'factory',
        pinnedRoute: {'model': 'openscale.so/deepseek-v4.1-flash'},
      ),
      // Passed, so the absence below is because the item is pinned, not
      // because no handler was given.
      onOpenOrder: () {},
    );
    await tester.tap(find.widgetWithText(Btn, 'High').first);
    await tester.pumpAndSettle();
    expect(find.text('Change the order'), findsNothing);
    expect(find.textContaining(', then '), findsNothing);
    expect(
      find.text('Claude agent, then Ollama Cloud, then Openscale'),
      findsNothing,
    );
  });
}
