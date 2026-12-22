import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/inbox_model.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/palette/palette_entries.dart';
import 'package:marshal_app/src/ui/scope/studio_scope.dart';

import '../../model/support.dart';
import '../../support/fake_services.dart';

/// What the command palette offers over the Studio's real store wiring (R7):
/// places, the items on Now and Work, the selected item's actions through its
/// own ask rules, and the two commands at the foot.
void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  FactoryItemStatus status(
    String id, {
    String? waitingOn,
    String? cause,
    List<String>? actions,
  }) => FactoryItemStatus(
    itemID: id,
    actions: actions,
    cause: cause,
    waitingOn: waitingOn,
    waitingSince: now.subtract(const Duration(hours: 1)).toIso8601String(),
    retryNeedsRounds: false,
    unpushed: 0,
    unpushedKnown: false,
    observedAt: now.toIso8601String(),
  );

  /// A paused item, which Work lists with Resume and Close; a ready item,
  /// which waits for a person to merge; and one waiting for checks.
  List<FactoryItem> items() => [
    factoryItem(
      id: 'wo-paused',
      title: 'Paused work',
      state: 'stopped',
      project: '/home/u/marshal',
      updatedAt: now.subtract(const Duration(hours: 2)),
    ),
    factoryItem(
      id: 'wo-ready',
      title: 'Ready to merge',
      state: 'ready',
      project: '/home/u/marshal',
      prs: [factoryPR()],
      updatedAt: now.subtract(const Duration(minutes: 30)),
    ),
    factoryItem(
      id: 'wo-checks',
      title: 'Waiting on checks',
      state: 'needs_input',
      project: '/home/u/marshal',
      decision: FactoryDecision(
        id: 'dec-ci',
        kind: 'ci_wait',
        question: '',
        reason: 'checks are still running',
        effectID: 'effect-1',
        createdAt: now.subtract(const Duration(minutes: 10)).toIso8601String(),
      ),
      updatedAt: now.subtract(const Duration(minutes: 10)),
    ),
  ];

  Map<String, FactoryItemStatus> statuses() => {
    'wo-paused': status(
      'wo-paused',
      waitingOn: 'person',
      actions: ['resume', 'close'],
    ),
    'wo-ready': status('wo-ready', waitingOn: 'person'),
    'wo-checks': status('wo-checks', waitingOn: 'person', actions: ['retry']),
  };

  Future<({ModelFixture fixture, StudioServices services})> start(
    WidgetTester tester,
  ) async {
    final fixture = (await tester.runAsync(
      () => ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/marshal')],
          factoryItems: items(),
          factoryStatuses: statuses(),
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
    final services = fakeServices(
      store: fixture.store,
      inbox: inbox,
      factory: factory,
    );
    return (fixture: fixture, services: services);
  }

  Future<BuildContext> pumpContext(
    WidgetTester tester,
    StudioServices services,
  ) async {
    late BuildContext context;
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: StudioScope(
          services: services,
          child: Builder(
            builder: (c) {
              context = c;
              return const SizedBox.shrink();
            },
          ),
        ),
      ),
    );
    return context;
  }

  testWidgets('places are always listed', (tester) async {
    final started = await start(tester);
    final context = await pumpContext(tester, started.services);

    final entries = paletteEntries(
      context,
      services: started.services,
      current: const Place.now(),
    );

    final places = entries
        .where((entry) => entry.group == 'Places')
        .map((entry) => entry.title)
        .toList();
    for (final place in const [
      'Now',
      'Work',
      'Pull requests',
      'Conversations',
      'Marshal',
      'Automations',
      'Library',
      'marshal',
    ]) {
      expect(places, contains(place), reason: '$place is always findable');
    }
    // A place's subtitle is its path, and the first three carry their keys.
    final work = entries.firstWhere((entry) => entry.title == 'Work');
    expect(work.subtitle, '/work');
    expect(work.shortcut, '⌘2');
    expect(entries.firstWhere((entry) => entry.title == 'Now').shortcut, '⌘1');
    expect(
      entries.firstWhere((entry) => entry.title == 'Pull requests').shortcut,
      '⌘3',
    );
  });

  testWidgets('settings sections are findable by name', (tester) async {
    final started = await start(tester);
    final context = await pumpContext(tester, started.services);

    final entries = paletteEntries(
      context,
      services: started.services,
      current: const Place.now(),
    );
    final models = entries.firstWhere(
      (entry) => entry.title == 'Models and routing',
    );
    expect(models.subtitle, '/settings/models');
    expect(models.group, 'Places');
    expect(
      entries.where((entry) => entry.title == 'Hosts').single.subtitle,
      '/settings/hosts',
    );
  });

  testWidgets('items carry their sentence', (tester) async {
    final started = await start(tester);
    final context = await pumpContext(tester, started.services);

    final items = paletteItemsOf(started.services);
    expect(items, isNotEmpty);
    final entry = items.firstWhere((each) => each.id == 'wo-ready');
    final entries = paletteEntries(
      context,
      services: started.services,
      current: const Place.now(),
    );
    final listed = entries.firstWhere(
      (each) => each.group == 'Items' && each.title == 'Ready to merge',
    );
    expect(listed.subtitle, contains(entry.sentence));
    expect(listed.subtitle, contains('Ready to merge'));
  });

  testWidgets('a selected item\'s actions come first', (tester) async {
    final started = await start(tester);
    final context = await pumpContext(tester, started.services);

    final selected = paletteSelectedEntry(
      started.services,
      const Place.now(host: 'local', id: 'wo-ready'),
    );
    expect(selected, isNotNull, reason: 'the ready item is on Now');
    final entries = paletteEntries(
      context,
      services: started.services,
      current: const Place(PlaceKind.now, host: 'local', id: 'wo-ready'),
      selected: selected,
    );

    expect(entries.first.group, 'Actions');
    final actions = entries.where((entry) => entry.group == 'Actions').toList();
    expect(actions.map((entry) => entry.title), contains('Complete'));
    expect(actions.map((entry) => entry.title), contains('Merge and complete'));
    expect(actions.first.subtitle, 'Ready to merge');
    // Everything else comes after the actions.
    expect(
      entries.indexWhere((entry) => entry.group == 'Items'),
      greaterThan(entries.lastIndexWhere((entry) => entry.group == 'Actions')),
    );
  });

  testWidgets('a destructive action still confirms', (tester) async {
    final started = await start(tester);
    final context = await pumpContext(tester, started.services);

    final place = Place.work(host: 'local', id: 'wo-paused');
    final selected = paletteSelectedEntry(started.services, place);
    expect(selected, isNotNull);
    final opened = <(String, String)>[];
    final entries = paletteEntries(
      context,
      services: started.services,
      current: place,
      selected: selected,
      openItem: (host, id) => opened.add((host, id)),
    );
    final actions = entries
        .where((entry) => entry.group == 'Actions')
        .map((entry) => entry.title)
        .toList();
    expect(actions, contains('Resume'));
    expect(actions, contains('Close'));

    // Close is destructive, so it runs through the controller: the pane is
    // asked to show its form and nothing is posted to the bridge.
    final close = entries.firstWhere(
      (entry) => entry.group == 'Actions' && entry.title == 'Close',
    );
    close.onRun();
    await tester.pump();
    expect(opened, isNotEmpty);
    expect(opened.every((each) => each == ('local', 'wo-paused')), isTrue);
    expect(
      started.fixture.requests('local').where((r) => r.method == 'POST'),
      isEmpty,
      reason: 'the close form confirms before anything is sent',
    );
  });
}
