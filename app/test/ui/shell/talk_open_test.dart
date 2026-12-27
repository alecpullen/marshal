import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/talk_desk.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/marshal/talk_list.dart';
import 'package:marshal_app/src/ui/marshal/talk_page.dart';
import 'package:marshal_app/src/ui/shell/shell.dart';

import '../../model/support.dart';
import '../../support/fake_bridge.dart';
import '../../support/fake_services.dart';
import '../../support/talk_screens.dart';

/// Where the Studio goes for a thread with Marshal.
void main() {
  const thread = Thread(
    id: 't-1',
    title: 'Export to CSV',
    projectIDs: [],
    sessionID: 's-1',
    state: ThreadState.threadIdle,
    line: 'Waiting for you',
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
    required Place place,
    required List<Thread> threads,
    WatchAsk? watch,
    Size size = const Size(1200, 900),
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
      ], now: DateTime.utc(2026, 11, 17, 12)),
    ))!;
    await tester.runAsync(() => fixture.refresh());
    fixture.bridges['local']!
      ..reply(
        'GET',
        '/api/threads',
        FakeReply(
          200,
          body: jsonEncode({
            'threads': [for (final each in threads) each.toJson()],
            if (watch != null) 'watch': watch.toJson(),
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
          services: fakeServices(store: fixture.store, talks: talks),
          initialPlace: place,
        ),
      ),
    );
    await settle(tester);
  }

  String? shown(WidgetTester tester) {
    final page = find.byType(TalkPage);
    return page.evaluate().isEmpty ? null : tester.widget<TalkPage>(page).id;
  }

  /// The place the Studio is showing.
  Place placeOf(WidgetTester tester) =>
      tester.widget<Shell>(find.byType(Shell)).place;

  testWidgets('the first message opens the thread it made', (tester) async {
    await open(tester, place: const Place.talk(), threads: const []);
    await tester.enterText(find.byType(EditableText).first, 'Export to CSV');
    await tester.pump();
    await tester.tap(find.byTooltip('Send'));
    await settle(tester);

    expect(shown(tester), 't-1');
  });

  testWidgets('the address of a thread\'s agent opens the thread', (
    tester,
  ) async {
    await open(
      tester,
      place: const Place(PlaceKind.thread, host: 'local', id: 's-1'),
      threads: const [thread],
    );

    expect(shown(tester), 't-1');
  });

  testWidgets('opening Factory watch\'s ask opens Marshal', (tester) async {
    await open(
      tester,
      place: const Place(PlaceKind.thread, host: 'local', id: 'watch-session'),
      threads: const [],
      watch: const WatchAsk(
        sessionID: 'watch-session',
        pending: PendingRequest(
          kind: PendingKind.pendingApproval,
          id: 'tc-watch',
          sessionID: 'watch-session',
          params: {
            'toolName': 'mcp.marshal-studio.factory_act',
            'reason': 'Retry *Example* with 2 more rounds',
          },
        ),
      ),
    );

    expect(placeOf(tester), const Place.marshal(host: 'local'));
  });

  testWidgets('a phone opens the Marshal page on Factory watch', (
    tester,
  ) async {
    await open(
      tester,
      place: const Place(PlaceKind.marshal),
      threads: const [thread],
      size: const Size(390, 844),
    );

    expect(find.byType(TalkList), findsNothing);
    expect(shown(tester), isNull);
  });

  testWidgets('the backlog start counts only what is still open', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1200, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: newTalkScreen()),
    );
    await settle(tester);
    // Any project has no backlog of its own.
    if (find.text('Any project').evaluate().isNotEmpty) {
      await tester.tap(find.text('Any project'));
      await settle(tester);
      await tester.tap(find.text('marshal').last);
      await settle(tester);
    }

    expect(find.text('Pick from the backlog · 1'), findsOneWidget);
  });
}
