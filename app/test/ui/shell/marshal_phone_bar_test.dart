import 'dart:convert';

import 'package:flutter/rendering.dart';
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
import 'package:marshal_app/src/ui/shell/shell.dart';

import '../../model/support.dart';
import '../../support/fake_bridge.dart';
import '../../support/fake_services.dart';
import '../../support/inference.dart';
import '../../support/marshal_screens.dart';

/// The Marshal page's phone bar (marshal-opens-on-watch W3–W6): New thread
/// starts at once, Threads opens the list with its count, and the title keeps
/// its room.
void main() {
  Thread thread({
    String id = 't-1',
    String title = 'Card pricing metrics',
    ThreadState state = ThreadState.threadIdle,
  }) => Thread(
    id: id,
    title: title,
    projectIDs: const [],
    sessionID: 's-$id',
    state: state,
    line: state == ThreadState.threadAsking ? '1 waits' : '4 merged',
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
    Size size = const Size(390, 844),
    List<Thread>? threads,
    double scale = 1,
    bool usage = false,
  }) async {
    tester.view.physicalSize = size;
    tester.view.devicePixelRatio = 1;
    tester.platformDispatcher.textScaleFactorTestValue = scale;
    addTearDown(tester.view.reset);
    addTearDown(tester.platformDispatcher.clearTextScaleFactorTestValue);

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
    final listed = threads ?? [thread()];
    fixture.bridges['local']!
      ..reply(
        'GET',
        '/api/threads',
        FakeReply(
          200,
          body: jsonEncode({
            'threads': [for (final each in listed) each.toJson()],
          }),
        ),
      )
      ..reply(
        'POST',
        '/api/threads',
        FakeReply(200, body: jsonEncode(listed.first.toJson())),
      );
    final talks = TalkDesk(store: fixture.store, clientFor: fixture.clientFor);
    addTearDown(talks.dispose);
    final inference = usage ? inferenceFixture(marshalNow) : null;
    if (inference != null) addTearDown(inference.dispose);

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Studio(
          services: fakeServices(
            store: fixture.store,
            talks: talks,
            inference: inference,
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

  testWidgets('one tap on New thread starts a thread, with no menu', (
    tester,
  ) async {
    await open(tester);

    expect(find.byType(NewButton), findsNothing);
    expect(find.text('New thread'), findsOneWidget);
    await tester.tap(find.text('New thread'));
    await settle(tester);

    expect(find.text('What should we build?'), findsOneWidget);
  });

  testWidgets('New thread keeps its words beside the usage warning at 390', (
    tester,
  ) async {
    await open(tester, usage: true);

    expect(find.text('New thread'), findsOneWidget);
  });

  testWidgets('an open thread has a plus that starts another', (tester) async {
    await open(
      tester,
      place: const Place.talk(host: 'local', id: 't-1'),
      threads: [thread()],
    );

    expect(find.text('New thread'), findsNothing);
    await tester.tap(find.byTooltip('New thread'));
    await settle(tester);

    expect(find.text('What should we build?'), findsOneWidget);
  });

  testWidgets('the threads button opens the list', (tester) async {
    await open(tester, place: const Place.marshal(host: 'local'));

    await tester.tap(find.byTooltip('Threads'));
    await settle(tester);
    expect(find.byType(TalkList), findsOneWidget);
    expect(find.text('Threads'), findsWidgets);
    expect(find.byTooltip('Back'), findsNothing);
  });

  testWidgets('the threads button counts the threads that wait', (
    tester,
  ) async {
    await open(
      tester,
      place: const Place.marshal(host: 'local'),
      threads: [thread(state: ThreadState.threadAsking)],
    );

    expect(find.byTooltip('Threads · 1 waits for you'), findsOneWidget);
  });

  testWidgets('a wide window has neither button', (tester) async {
    await open(
      tester,
      place: const Place.marshal(host: 'local'),
      size: const Size(1440, 900),
    );

    expect(find.byTooltip('Threads'), findsNothing);
    expect(find.byTooltip('New thread'), findsNothing);
  });

  testWidgets('a window with no room for the list beside the page has '
      'Threads', (tester) async {
    await open(
      tester,
      place: const Place.marshal(host: 'local'),
      size: const Size(800, 900),
    );

    expect(find.byType(MarshalPlace), findsOneWidget);
    expect(find.byType(TalkList), findsNothing);
    expect(find.byTooltip('Threads'), findsOneWidget);
  });

  testWidgets('a window with the navigation expanded has Threads when the '
      'list loses its room', (tester) async {
    await open(
      tester,
      place: const Place.marshal(host: 'local'),
      size: const Size(1200, 900),
    );
    expect(find.byType(TalkList), findsOneWidget);
    expect(find.byTooltip('Threads'), findsNothing);

    await tester.tap(find.byTooltip('Expand the navigation'));
    await settle(tester);

    expect(find.byType(MarshalPlace), findsOneWidget);
    expect(find.byType(TalkList), findsNothing);
    expect(find.byTooltip('Threads'), findsOneWidget);
  });

  testWidgets('at the width the list fits beside the page, only the list is '
      'offered', (tester) async {
    await open(
      tester,
      place: const Place.marshal(host: 'local'),
      size: const Size(1079, 900),
    );

    expect(find.byType(MarshalPlace), findsOneWidget);
    expect(find.byType(TalkList), findsOneWidget);
    expect(find.byTooltip('Threads'), findsNothing);
  });

  testWidgets("a thread's title is readable beside a usage warning at 390", (
    tester,
  ) async {
    await open(
      tester,
      place: const Place.talk(host: 'local', id: 't-1'),
      size: const Size(390, 844),
      usage: true,
    );

    final gauge = tester.widget<GaugeButton>(find.byType(GaugeButton));
    expect(gauge.iconOnly, isTrue);
    expect(find.text('Ollama Cloud 82%'), findsNothing);
    final paragraph = tester.renderObject<RenderParagraph>(
      find.text('Card pricing metrics'),
    );
    expect(paragraph.didExceedMaxLines, isFalse);
  });

  testWidgets('the usage icon still opens its panel and says its warning', (
    tester,
  ) async {
    await open(tester, usage: true);

    expect(find.byTooltip('Inference. Ollama Cloud 82%'), findsOneWidget);
    await tester.tap(find.byType(GaugeButton));
    await settle(tester);

    expect(find.text('Inference'), findsWidgets);
    expect(find.textContaining('Ollama Cloud'), findsWidgets);
  });

  testWidgets('every other phone page keeps its New menu', (tester) async {
    await open(tester, place: const Place.now());

    expect(find.byTooltip('New'), findsOneWidget);
    expect(find.byTooltip('Threads'), findsNothing);
    await tester.tap(find.byTooltip('New'));
    await settle(tester);
    expect(find.text('Talk a feature through with Marshal'), findsOneWidget);
  });

  for (final (width, scale) in const [
    (390.0, 1.0),
    (320.0, 1.0),
    (390.0, 2.0),
    (320.0, 2.0),
  ]) {
    testWidgets('the Marshal bar fits at ${width.round()} and text '
        '×$scale', (tester) async {
      await open(
        tester,
        place: const Place.marshal(host: 'local'),
        size: Size(width, 844),
        scale: scale,
        usage: true,
      );
      expect(tester.takeException(), isNull);
      expect(find.byType(MarshalPlace), findsOneWidget);
      expect(find.byType(GaugeButton), findsOneWidget);
      expect(find.byTooltip('Threads'), findsOneWidget);
      // The words give way before any control does.
      expect(
        find.text('New thread').evaluate().isNotEmpty ||
            find.byTooltip('New thread').evaluate().isNotEmpty,
        isTrue,
      );
    });
  }
}
