import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/floor_list_model.dart'
    show floorFoldedPreference, floorFoldedValue;
import 'package:marshal_app/src/model/inbox_model.dart';
import 'package:marshal_app/src/model/queue_model.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/ui/factory/work_item_screen.dart';
import 'package:marshal_app/src/ui/inbox/answerable_ask.dart';
import 'package:marshal_app/src/ui/floor/floor_list.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/shell/shell.dart';

import '../../model/support.dart';
import '../../support/fake_bridge.dart';
import '../../support/fake_services.dart';

import 'package:marshal_app/src/model/place.dart';

/// A factory worker parked on a request for the person (the queue's `ask`):
/// the Floor's list says what is asked, and the item's panel answers it the way
/// the Inbox answers an agent's request, through the same client method.
/// Lets the Studio's real round trips run: a pump advances the widget-side
/// futures and the delay gives the in-process bridge its time.
Future<void> settle(WidgetTester tester) async {
  for (var i = 0; i < 8; i++) {
    await tester.pump();
    await tester.runAsync(
      () => Future<void>.delayed(const Duration(milliseconds: 30)),
    );
  }
  await tester.pump();
}

void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  Map<String, Object?> ask({
    String kind = 'approval',
    String requestId = 'tc-9',
    String text = 'Subagent will use glm-5.3-flash. Approve?',
  }) => {
    'agentId': 'ag-rev',
    'role': 'reviewer',
    'kind': kind,
    'requestId': requestId,
    'text': text,
    'since': now.subtract(const Duration(minutes: 20)).toIso8601String(),
  };

  Future<({ModelFixture fixture, QueueModel queue})> pumpStudio(
    WidgetTester tester, {
    required Map<String, Object?> workerAsk,
  }) async {
    tester.view.physicalSize = const Size(1440, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final item = factoryItem(
      id: 'wo-rel',
      title: 'Factory reliability 2',
      state: 'reviewing',
      project: '/home/u/marshal',
      workers: [
        factoryWorker(
          agentId: 'ag-rev',
          sessionId: 'sess-rev',
          role: 'reviewer',
        ),
      ],
    );
    final fixture = (await tester.runAsync(
      () => ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/marshal')],
          factoryItems: [item],
        ),
      ], now: now),
    ))!;
    await tester.runAsync(() => fixture.refresh());
    fixture.serve('local', '/api/factory/queue', {
      'lanes': 1,
      'held': 1,
      'free': 0,
      'paused': false,
      'next': <Object?>[],
      'items': [
        {
          'itemId': 'wo-rel',
          'rank': 'a0',
          'lane': true,
          'waiting': 'person',
          'ask': workerAsk,
        },
      ],
    });
    // The item's page draws what the derived status says the worker is parked
    // on; the list's row reads the queue.
    fixture.serve('local', '/api/factory/statuses', {
      'statuses': {
        'wo-rel': {
          'itemId': 'wo-rel',
          'retryNeedsRounds': false,
          'unpushed': 0,
          'unpushedKnown': false,
          'observedAt': '2026-12-12T11:00:00Z',
          'waitingSince': '2026-12-12T11:00:00Z',
          'waitingOn': 'person',
          'asks': [workerAsk],
        },
      },
    });
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await tester.runAsync(() => factory.refresh('local'));
    final queue = QueueModel(
      fixture.registry,
      factory,
      host: 'local',
      now: fixture.clock.now,
    );
    addTearDown(queue.dispose);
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
            queueFor: (_) => queue,
            readPreference: (key) => switch (key) {
              floorFoldedPreference => floorFoldedValue(const {
                'rack': false,
                'rack:parked': false,
              }),
              _ => null,
            },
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
    await settle(tester);
    return (fixture: fixture, queue: queue);
  }

  testWidgets('the row says what the reviewer asks, and the panel answers it', (
    tester,
  ) async {
    final (:fixture, :queue) = await pumpStudio(tester, workerAsk: ask());
    fixture.bridges['local']!.reply(
      'POST',
      '/api/permissions/tc-9',
      const FakeReply(200),
    );

    // The list's row: what is asked, not the bare "Waits for you".
    expect(
      find.descendant(
        of: find.byType(FloorList),
        matching: find.text(
          'Waiting for you: Subagent will use glm-5.3-flash. Approve?',
        ),
      ),
      findsOneWidget,
    );
    expect(find.text('Waits for you'), findsNothing);

    // The panel: the reviewer's request as an ask card with its actions.
    final panel = find.byType(WorkItemScreen);
    expect(panel, findsOneWidget);
    expect(
      find.descendant(
        of: panel,
        matching: find.text('The reviewer is waiting on you'),
      ),
      findsOneWidget,
    );
    expect(find.byType(AskCard), findsOneWidget);
    expect(find.text('Approve once'), findsOneWidget);
    expect(find.text('Deny'), findsOneWidget);

    final reads = fixture.requests('local').length;
    await tester.tap(find.text('Approve once'));
    await settle(tester);

    // The Inbox's own route and body, and the queue is read again.
    final posted = fixture
        .requests('local')
        .skip(reads)
        .where((request) => request.method == 'POST')
        .single;
    expect(posted.uri, '/api/permissions/tc-9?sessionId=sess-rev');
    expect(posted.body, '{"approved":true}');
    expect(
      fixture
          .requests('local')
          .skip(reads)
          .where((request) => request.uri == '/api/factory/queue'),
      isNotEmpty,
    );
  });

  testWidgets('a worker\'s question is answered with the typed words', (
    tester,
  ) async {
    final (:fixture, queue: _) = await pumpStudio(
      tester,
      workerAsk: ask(kind: 'question', requestId: 'q-3', text: 'Which branch?'),
    );
    fixture.bridges['local']!.reply(
      'POST',
      '/api/questions/q-3',
      const FakeReply(200),
    );

    expect(find.text('Waiting for you: Which branch?'), findsOneWidget);
    expect(find.text('Question'), findsOneWidget);

    final card = find.byType(WorkerAskCard);
    await tester.tap(find.descendant(of: card, matching: find.text('Reply')));
    await tester.pump();
    await tester.enterText(
      find.descendant(of: card, matching: find.byType(EditableText)),
      ' release/next ',
    );
    await tester.tap(find.descendant(of: card, matching: find.text('Send')));
    await settle(tester);

    final posted = fixture
        .requests('local')
        .where((request) => request.method == 'POST')
        .single;
    expect(posted.uri, '/api/questions/q-3?sessionId=sess-rev');
    expect(jsonDecode(posted.body), {
      'answers': [
        {'question': 'Which branch?', 'answer': 'release/next'},
      ],
    });
  });

  testWidgets('a refused answer is said in the bridge\'s words', (
    tester,
  ) async {
    final (:fixture, queue: _) = await pumpStudio(tester, workerAsk: ask());
    fixture.bridges['local']!.reply(
      'POST',
      '/api/permissions/tc-9',
      const FakeReply(409, body: '{"error":"no parked request has that id"}'),
    );

    await tester.tap(find.text('Deny'));
    await settle(tester);

    final posted = fixture
        .requests('local')
        .where((request) => request.method == 'POST')
        .single;
    expect(posted.body, '{"approved":false}');
    expect(find.textContaining('no parked request has that id'), findsWidgets);
    expect(find.text('Try again'), findsOneWidget);
  });
}
