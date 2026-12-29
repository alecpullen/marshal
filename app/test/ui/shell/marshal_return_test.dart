import 'dart:convert';

import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/composer_model.dart';
import 'package:marshal_app/src/model/marshal_model.dart';
import 'package:marshal_app/src/model/marshal_return.dart';
import 'package:marshal_app/src/model/marshal_watch_model.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/talk_desk.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/marshal/marshal_place.dart';
import 'package:marshal_app/src/ui/marshal/talk_list.dart';
import 'package:marshal_app/src/ui/marshal/talk_page.dart';
import 'package:marshal_app/src/ui/scope/studio_scope.dart';
import 'package:marshal_app/src/ui/shell/shell.dart';

import '../../model/support.dart';
import '../../support/fake_bridge.dart';
import '../../support/fake_services.dart';
import '../../support/marshal_screens.dart';
import '../../support/studio_app.dart' show studioRouted;

/// The Marshal page opens on what the person was doing (marshal-page P1 to P4).
void main() {
  Thread thread(
    String id, {
    ThreadState state = ThreadState.threadIdle,
    Duration activeAgo = const Duration(hours: 2),
  }) => Thread(
    id: id,
    title: 'Thread $id',
    projectIDs: const [],
    sessionID: 's-$id',
    state: state,
    line: '4 merged',
    revision: 1,
    createdAt: marshalNow
        .subtract(const Duration(hours: 3))
        .toUtc()
        .toIso8601String(),
    activeAt: marshalNow.subtract(activeAgo).toUtc().toIso8601String(),
  );

  String last({
    String? host = 'local',
    String? id = 't-1',
    bool fresh = true,
  }) => jsonEncode({
    'host': ?host,
    'thread': ?id,
    'new': id == null,
    'at': marshalNow
        .subtract(
          fresh ? const Duration(minutes: 5) : const Duration(minutes: 31),
        )
        .toUtc()
        .toIso8601String(),
  });

  Future<({ModelFixture fixture, TalkDesk talks})> start(
    WidgetTester tester, {
    required Map<String, String> stored,
    List<Thread>? threads,
  }) async {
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
    final list = threads ?? [thread('t-1')];
    fixture.bridges['local']!
      ..reply(
        'GET',
        '/api/threads',
        FakeReply(
          200,
          body: jsonEncode({
            'threads': [for (final each in list) each.toJson()],
          }),
        ),
      )
      ..reply(
        'POST',
        '/api/threads',
        FakeReply(200, body: jsonEncode(list.first.toJson())),
      );
    final talks = TalkDesk(
      store: fixture.store,
      clientFor: fixture.clientFor,
      readPreference: (key) => stored[key],
      writePreference: (key, value) => stored[key] = value,
    );
    addTearDown(talks.dispose);
    return (fixture: fixture, talks: talks);
  }

  Future<void> settle(WidgetTester tester) async {
    for (var i = 0; i < 8; i++) {
      await tester.pump();
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 30)),
      );
    }
    await tester.pump();
  }

  StudioServices services(ModelFixture fixture, TalkDesk talks) => fakeServices(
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
      tasks: () async => CoordinatorTaskList(tasks: const []),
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
  );

  Future<({ModelFixture fixture, TalkDesk talks})> open(
    WidgetTester tester, {
    required Map<String, String> stored,
    Place place = const Place.marshal(),
    Size size = const Size(1440, 900),
    List<Thread>? threads,
  }) async {
    tester.view.physicalSize = size;
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final (:fixture, :talks) = await start(
      tester,
      stored: stored,
      threads: threads,
    );
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Studio(services: services(fixture, talks), initialPlace: place),
      ),
    );
    await settle(tester);
    return (fixture: fixture, talks: talks);
  }

  String? shownThread(WidgetTester tester) {
    final page = find.byType(TalkPage);
    return page.evaluate().isEmpty ? null : tester.widget<TalkPage>(page).id;
  }

  for (final size in const [Size(390, 844), Size(1440, 900)]) {
    testWidgets('coming back within the time opens the thread at '
        '${size.width.round()}', (tester) async {
      await open(tester, stored: {marshalLastKey: last()}, size: size);

      expect(shownThread(tester), 't-1');
      expect(find.byType(NewTalkPage), findsNothing);
      expect(find.byType(MarshalPlace), findsNothing);
    });
  }

  testWidgets('the list address with a query opens what the page opens on', (
    tester,
  ) async {
    await open(
      tester,
      stored: {marshalLastKey: last()},
      place: const Place.threads().withQuery(const {'w': 'docked'}),
    );

    expect(shownThread(tester), 't-1');
    expect(find.byType(MarshalPlace), findsNothing);
  });

  testWidgets('coming back later opens a new thread', (tester) async {
    await open(tester, stored: {marshalLastKey: last(fresh: false)});

    expect(find.byType(NewTalkPage), findsOneWidget);
    expect(shownThread(tester), isNull);
  });

  testWidgets('a thread that works opens after an hour', (tester) async {
    await open(
      tester,
      stored: {marshalLastKey: last(fresh: false)},
      threads: [thread('t-1', state: ThreadState.threadWorking)],
    );

    expect(shownThread(tester), 't-1');
  });

  testWidgets('a link to another thread wins', (tester) async {
    await open(
      tester,
      stored: {marshalLastKey: last()},
      place: const Place.talk(host: 'local', id: 't-2'),
      threads: [thread('t-1'), thread('t-2')],
    );

    expect(shownThread(tester), 't-2');
  });

  testWidgets('the page stays put while the clock passes 30 minutes', (
    tester,
  ) async {
    final (:fixture, talks: _) = await open(
      tester,
      stored: {marshalLastKey: last()},
    );
    expect(shownThread(tester), 't-1');

    // The clock moves past the window while the page stays open, and the
    // minute ticks: the page is still the same thread.
    fixture.clock.advance(const Duration(minutes: 31));
    await tester.pump(const Duration(minutes: 31));
    await settle(tester);

    expect(shownThread(tester), 't-1');
    expect(find.byType(NewTalkPage), findsNothing);
  });

  testWidgets('a hidden window stops stamping the page', (tester) async {
    final stored = <String, String>{marshalLastKey: last()};
    final (:fixture, talks: _) = await open(tester, stored: stored);
    expect(shownThread(tester), 't-1');

    tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.hidden);
    await tester.pump();
    final hiddenAt = stored[marshalLastKey];

    // A fleet or thread update rebuilds the Studio while hidden: the page is
    // still not being seen, so nothing restamps it.
    fixture.store.notifyListeners();
    await settle(tester);
    expect(stored[marshalLastKey], hiddenAt);

    // Hours hidden: the minute tick must not keep rewriting the stamp.
    fixture.clock.advance(const Duration(minutes: 31));
    await tester.pump(const Duration(minutes: 31));
    await settle(tester);
    expect(stored[marshalLastKey], hiddenAt);

    // Coming back stamps the page again and starts the tick again.
    tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.inactive);
    tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.resumed);
    await tester.pump();
    await settle(tester);
    expect(stored[marshalLastKey], isNot(hiddenAt));
  });

  testWidgets('text typed for a new thread is still there', (tester) async {
    await open(
      tester,
      stored: {
        marshalLastKey: last(fresh: false),
        'talk-draft': 'Export the report to CSV.',
      },
      size: const Size(390, 844),
    );

    expect(find.byType(NewTalkPage), findsOneWidget);
    final field = tester.widget<EditableText>(find.byType(EditableText).first);
    expect(field.controller.text, 'Export the report to CSV.');
  });

  testWidgets('Back in the browser does not land on the bare place', (
    tester,
  ) async {
    final written = <(String, bool)>[];
    final messenger =
        TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;
    messenger.setMockMethodCallHandler(SystemChannels.navigation, (call) async {
      if (call.method == 'routeInformationUpdated') {
        final args = call.arguments;
        if (args is Map && args['uri'] is String) {
          written.add((args['uri'] as String, args['replace'] == true));
        }
      }
      return null;
    });
    addTearDown(
      () => messenger.setMockMethodCallHandler(SystemChannels.navigation, null),
    );
    tester.view.physicalSize = const Size(1440, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final stored = <String, String>{marshalLastKey: last()};
    final (:fixture, :talks) = await start(tester, stored: stored);
    await tester.pumpWidget(
      studioRouted(
        services: services(fixture, talks),
        initialPlace: const Place.marshal(),
      ),
    );
    await settle(tester);

    expect(shownThread(tester), 't-1');
    final lastWritten = written.last;
    expect(lastWritten.$1, '/marshal/thread/local/t-1');
    expect(lastWritten.$2, isTrue, reason: 'replaced, not pushed');
    expect(find.byType(TalkList), findsOneWidget);
  });
}
