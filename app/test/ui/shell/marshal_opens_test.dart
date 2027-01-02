import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/composer_model.dart';
import 'package:marshal_app/src/model/marshal_model.dart';
import 'package:marshal_app/src/model/marshal_watch_model.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/talk_desk.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/marshal/marshal_place.dart';
import 'package:marshal_app/src/ui/marshal/talk_list.dart';
import 'package:marshal_app/src/ui/marshal/talk_page.dart';
import 'package:marshal_app/src/ui/marshal/watch_card.dart';
import 'package:marshal_app/src/ui/shell/shell.dart';

import '../../model/support.dart';
import '../../support/fake_bridge.dart';
import '../../support/fake_services.dart';
import '../../support/marshal_screens.dart';

/// The Marshal page opens on Factory watch (marshal-opens-on-watch W1, W2,
/// W7): at every width the bare place shows it, and the list has an address.
void main() {
  const thread = Thread(
    id: 't-1',
    title: 'Card pricing metrics',
    projectIDs: [],
    sessionID: 's-1',
    state: ThreadState.threadIdle,
    line: '4 merged',
    revision: 1,
    createdAt: '2026-11-17T11:00:00Z',
    activeAt: '2026-11-17T11:00:00Z',
  );

  Future<void> settle(WidgetTester tester) async {
    for (var i = 0; i < 8; i++) {
      await tester.pump();
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 30)),
      );
    }
    await tester.pump();
  }

  Future<void> open(
    WidgetTester tester, {
    Place place = const Place.marshal(),
    Size size = const Size(1440, 900),
  }) async {
    tester.view.physicalSize = size;
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final fixture = (await tester.runAsync(
      () => ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/marshal')],
          agents: [agent(id: 'a-1', project: '/home/u/marshal')],
        ),
      ], now: marshalNow),
    ))!;
    await tester.runAsync(() => fixture.refresh());
    fixture.bridges['local']!
      ..reply(
        'GET',
        '/api/threads',
        FakeReply(
          200,
          body: jsonEncode({
            'threads': [thread.toJson()],
          }),
        ),
      )
      ..reply(
        'POST',
        '/api/threads',
        FakeReply(200, body: jsonEncode(thread.toJson())),
      );
    final talks = TalkDesk(store: fixture.store, clientFor: fixture.clientFor);
    addTearDown(talks.dispose);

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Studio(
          services: fakeServices(
            store: fixture.store,
            talks: talks,
            threadStore: (thread) => StackStore.seeded(
              StackSnapshot(
                sessionID: thread.id,
                rev: 0,
                roots: const [],
                nodes: const [],
              ),
            ),
            composerFor: (thread, view) => ComposerModel.fixture(view: view),
            marshalFor: (host) => MarshalModel(
              host: host,
              tasks: () async => CoordinatorTaskList(
                tasks: [
                  CoordinatorTask(
                    id: 'primary',
                    sessionID: 'coord-primary',
                    title: 'Marshal',
                    status: CoordinatorTaskStatus.coordinatorTaskOpen,
                    revision: 1,
                    projects: const [],
                    createdAt: '2026-12-15T12:00:00Z',
                    updatedAt: '2026-12-15T12:00:00Z',
                  ),
                ],
              ),
              attention: (_) async => throw BridgeFailure(404, 'none'),
              create: (_) async => throw StateError('nothing creates a task'),
              watchRoutes: MarshalWatchRoutes(
                home: () async => marshalHome(),
                watch: () async => marshalWatch(),
                answer: (_, _) async {},
                setPaused: (_) async {},
                drop: (_) async {},
              ),
              now: () => marshalNow,
            ),
          ),
          initialPlace: place,
        ),
      ),
    );
    await settle(tester);
  }

  String? shownThread(WidgetTester tester) {
    final page = find.byType(TalkPage);
    return page.evaluate().isEmpty ? null : tester.widget<TalkPage>(page).id;
  }

  for (final width in [390.0, 800.0, 1440.0]) {
    testWidgets('factory watch opens at ${width.round()}', (tester) async {
      await open(
        tester,
        place: const Place.marshal(host: 'local'),
        size: Size(width, 900),
      );

      expect(find.byType(MarshalPlace), findsOneWidget);
      expect(shownThread(tester), isNull);
    });
  }

  testWidgets('the bare place opens a new thread when nothing was left '
      'behind', (tester) async {
    for (final size in const [Size(390, 844), Size(1440, 900)]) {
      await open(tester, size: size);

      expect(find.byType(NewTalkPage), findsOneWidget);
      expect(find.byType(MarshalPlace), findsNothing);
      expect(shownThread(tester), isNull);
    }
  });

  testWidgets('a wide window lists the threads beside it, with factory watch '
      'selected', (tester) async {
    await open(
      tester,
      place: const Place.marshal(host: 'local'),
      size: const Size(1440, 900),
    );

    expect(find.byType(MarshalPlace), findsOneWidget);
    expect(find.byType(TalkList), findsOneWidget);
    final row = tester.widget<WatchCard>(
      find.ancestor(
        of: find.text('Factory watch'),
        matching: find.byType(WatchCard),
      ),
    );
    expect(row.selected, isTrue);
  });

  testWidgets('the Marshal crumb goes to the list, which opens the thread the '
      'person was on', (tester) async {
    await open(
      tester,
      place: const Place.talk(host: 'local', id: 't-1'),
      size: const Size(1440, 900),
    );
    expect(shownThread(tester), 't-1');

    await tester.tap(find.byTooltip('Marshal').first);
    await settle(tester);

    expect(find.byType(TalkList), findsOneWidget);
    expect(shownThread(tester), 't-1');
  });

  testWidgets("a phone's marshal tab comes back to the thread it was left on, "
      'and a second press opens the list', (tester) async {
    await open(
      tester,
      place: const Place.talk(host: 'local', id: 't-1'),
      size: const Size(390, 844),
    );
    expect(shownThread(tester), 't-1');

    Finder tab(String name) => find.descendant(
      of: find.byType(TabBarBottom),
      matching: find.text(name),
    );
    await tester.tap(tab('Now'));
    await settle(tester);
    await tester.tap(tab('Marshal'));
    await settle(tester);
    expect(shownThread(tester), 't-1');

    await tester.tap(tab('Marshal'));
    await settle(tester);
    expect(find.byType(TalkList), findsOneWidget);
    expect(shownThread(tester), isNull);
  });

  testWidgets('the threads address opens the list on a phone and what the '
      'page opens on at a desktop', (tester) async {
    await open(
      tester,
      place: const Place.threads(),
      size: const Size(390, 844),
    );
    expect(find.byType(TalkList), findsOneWidget);
    expect(find.byType(NewTalkPage), findsNothing);
    expect(find.text('Threads'), findsWidgets);

    await open(
      tester,
      place: const Place.threads(),
      size: const Size(1440, 900),
    );
    expect(find.byType(TalkList), findsOneWidget);
    expect(find.byType(NewTalkPage), findsOneWidget);
  });

  testWidgets('a link to a thread opens the thread', (tester) async {
    await open(
      tester,
      place: const Place.talk(host: 'local', id: 't-1'),
      size: const Size(390, 844),
    );
    expect(shownThread(tester), 't-1');
  });

  testWidgets("a phone's marshal page has the tab bar, and Back goes to the "
      'list', (tester) async {
    await open(tester, size: const Size(390, 844));
    expect(find.byType(TabBarBottom), findsOneWidget);
    expect(find.byType(NewTalkPage), findsOneWidget);

    await tester.tap(find.byTooltip('Back'));
    await settle(tester);
    expect(find.byType(TalkList), findsOneWidget);
  });
}
