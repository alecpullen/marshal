import 'package:flutter/foundation.dart'
    show TargetPlatform, debugDefaultTargetPlatformOverride;
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/attention.dart' show AskScope, AskSource;
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/inbox_model.dart' as inbox;
import 'package:marshal_app/src/model/now_model.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/now/now_asks.dart';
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
    final inboxModel = inbox.InboxModel(
      fixture.store,
      client: fixture.clientFor,
      factory: factory,
    );
    addTearDown(inboxModel.dispose);
    final services = fakeServices(
      store: fixture.store,
      inbox: inboxModel,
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
      'Agents',
      'Marshal',
      'Automations',
      'Library',
      'marshal',
    ]) {
      expect(places, contains(place), reason: '$place is always findable');
    }
    // A place's subtitle is its path.
    final work = entries.firstWhere((entry) => entry.title == 'Work');
    expect(work.subtitle, '/work');
  });

  testWidgets('on a Mac the places show their keys', (tester) async {
    debugDefaultTargetPlatformOverride = TargetPlatform.macOS;
    try {
      final started = await start(tester);
      final context = await pumpContext(tester, started.services);

      final entries = paletteEntries(
        context,
        services: started.services,
        current: const Place.now(),
        newThread: () {},
      );

      expect(
        entries.firstWhere((entry) => entry.title == 'Now').shortcut,
        '⌘1',
      );
      expect(
        entries.firstWhere((entry) => entry.title == 'Work').shortcut,
        '⌘2',
      );
      expect(
        entries.firstWhere((entry) => entry.title == 'Pull requests').shortcut,
        '⌘3',
      );
      final commands = entries.where((entry) => entry.group == 'Commands');
      expect(commands.map((entry) => entry.shortcut), contains('⌘N'));
    } finally {
      debugDefaultTargetPlatformOverride = null;
    }
  });

  testWidgets('on Linux and Windows they show none', (tester) async {
    final started = await start(tester);
    final context = await pumpContext(tester, started.services);

    for (final platform in [TargetPlatform.linux, TargetPlatform.windows]) {
      debugDefaultTargetPlatformOverride = platform;
      try {
        final entries = paletteEntries(
          context,
          services: started.services,
          current: const Place.now(),
          newThread: () {},
        );
        final shortcuts = [
          for (final entry in entries)
            if (entry.shortcut != null) entry.shortcut,
        ];
        expect(shortcuts, isEmpty, reason: platform.name);
      } finally {
        debugDefaultTargetPlatformOverride = null;
      }
    }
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

  testWidgets('an inbox ask with more than two actions lists every action', (
    tester,
  ) async {
    final started = await start(tester);
    final context = await pumpContext(tester, started.services);
    final ask = inbox.Ask(
      host: 'local',
      id: 'draft-1',
      kind: inbox.AskKind.reviewDraft,
      thread: null,
      title: 'Pull request #7',
      body: '3 findings',
      actions: const [
        inbox.AskAction('Post', primary: true),
        inbox.AskAction('Send to the author’s agent'),
        inbox.AskAction('Discard'),
      ],
      since: now,
      source: AskSource.review,
      scope: AskScope.everyone,
    );
    final entry = NowEntry(
      host: 'local',
      id: 'draft-1',
      kind: NowGroupKind.needsYou,
      title: 'Pull request #7',
      sentence: '3 findings',
      ask: ask,
    );
    final posted = <String>[];
    final desk = NowAskDesk(onChanged: () {});
    addTearDown(desk.dispose);
    desk.configure(
      itemAsksFor: null,
      orders: const [],
      statuses: const {},
      now: now,
      onAnswer: (ask, action, {reply, answers}) async {
        posted.add(action.label);
      },
      onSelect: (_) {},
    );

    final entries = paletteEntries(
      context,
      services: started.services,
      current: const Place.now(),
      selected: entry,
      desk: desk,
    );
    final actions = entries
        .where((each) => each.group == 'Actions')
        .map((each) => each.title)
        .toList();
    expect(actions, ['Post', 'Send to the author’s agent', 'Discard']);

    entries.firstWhere((each) => each.title == 'Post').onRun();
    entries.firstWhere((each) => each.title == 'Discard').onRun();
    await tester.pump();
    expect(posted, ['Post', 'Discard']);
  });

  testWidgets('a question reply selects the row instead of posting empty', (
    tester,
  ) async {
    final started = await start(tester);
    final context = await pumpContext(tester, started.services);
    final ask = inbox.Ask(
      host: 'local',
      id: 'q-1',
      kind: inbox.AskKind.question,
      thread: null,
      title: 'Which branch?',
      body: 'The plan names both',
      actions: const [
        inbox.AskAction('main'),
        inbox.AskAction('feature'),
        inbox.AskAction('Reply', kind: inbox.AskActionKind.reply),
      ],
      questions: const [
        inbox.AskQuestion(
          text: 'Which branch?',
          options: [inbox.AskOption('main'), inbox.AskOption('feature')],
        ),
      ],
      since: now,
      source: AskSource.factory,
      scope: AskScope.everyone,
    );
    final entry = NowEntry(
      host: 'local',
      id: 'q-1',
      kind: NowGroupKind.needsYou,
      title: 'Which branch?',
      sentence: 'The plan names both',
      ask: ask,
    );
    final posted = <String>[];
    final selected = <String>[];
    final desk = NowAskDesk(onChanged: () {});
    addTearDown(desk.dispose);
    desk.configure(
      itemAsksFor: null,
      orders: const [],
      statuses: const {},
      now: now,
      onAnswer: (ask, action, {reply, answers}) async {
        posted.add(action.label);
      },
      onSelect: (entry) => selected.add(entry.id),
    );

    final entries = paletteEntries(
      context,
      services: started.services,
      current: const Place.now(),
      selected: entry,
      desk: desk,
    );
    final actions = entries
        .where((each) => each.group == 'Actions')
        .map((each) => each.title)
        .toList();
    expect(actions, ['main', 'feature', 'Reply']);

    entries.firstWhere((each) => each.title == 'Reply').onRun();
    await tester.pump();
    expect(posted, isEmpty, reason: 'a reply needs words the pane collects');
    expect(selected, ['q-1']);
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
