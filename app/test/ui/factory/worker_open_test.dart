// Opening a factory worker: the stored transcript for one that is not running,
// the live conversation for one that is, and following it between the two.
import 'dart:convert';

import 'package:flutter/foundation.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/inbox_model.dart';
import 'package:marshal_app/src/model/parked_transcript_store.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/shell/shell.dart';
import 'package:marshal_app/src/ui/thread/thread_composer.dart';
import 'package:marshal_app/src/ui/thread/transcript.dart';

import '../../model/support.dart';
import '../../support/fake_bridge.dart';
import '../../support/fake_services.dart';
import '../../support/studio_app.dart';

StackSnapshot _saved() => StackSnapshot(
  sessionID: 'sess-impl',
  rev: 1,
  roots: const [],
  nodes: const [],
);

/// A saved transcript with one thing said in it.
StackSnapshot _said() => const StackSnapshot(
  sessionID: 'sess-impl',
  rev: 2,
  roots: ['turn:1'],
  nodes: [
    WireNode(id: 'turn:1', kind: 'turn', children: ['msg:1']),
    WireNode(
      id: 'msg:1',
      kind: 'message',
      parent: 'turn:1',
      message: WireMessage(role: 'user', content: 'Follow the plan.'),
    ),
  ],
);

StackStore _emptyStore(String id) => StackStore.seeded(
  StackSnapshot(sessionID: id, rev: 0, roots: const [], nodes: const []),
);

const _waiting =
    'The automated review is running first. The reviewer starts when it is '
    'done.';

/// One item with one worker, whose step is [status] and who is [parked].
FactoryItem _item({
  bool parked = false,
  String role = 'implementer',
  String status = 'dispatched',
  bool reviewing = false,
  int version = 1,
}) => factoryItem(
  id: 'wo-impl',
  version: version,
  title: 'Follow the worker',
  state: 'implementing',
  project: '/home/u/marshal',
  workers: [
    factoryWorker(
      agentId: 'ag-impl',
      sessionId: 'sess-impl',
      role: role,
      parked: parked,
    ),
  ],
  rounds: [
    if (reviewing) factoryRound(ocrRun: factoryOcrRun(state: 'running')),
  ],
  effects: [
    factoryEffect(
      'spawn',
      id: 'effect-$role',
      status: 'completed',
      workerRole: role,
    ),
    factoryEffect(
      role == 'reviewer' ? 'review' : 'implement',
      id: 'effect-step',
      status: status,
      workerRole: role,
    ),
  ],
);

class _Studio {
  _Studio(this.fixture, this.factory);

  final ModelFixture fixture;
  final FactoryStore factory;

  /// What the transcript route answers now.
  String route = 'parked';

  /// The transcript it saved.
  StackSnapshot saved = _saved();

  /// The sessions read as live.
  final sessionReads = <String>[];

  /// Replaces what the daemon holds and reads it again.
  Future<void> becomes(WidgetTester tester, FactoryItem item) async {
    final bridge = fixture.bridges['local']!;
    bridge
      ..reply(
        'GET',
        '/api/factory/items',
        FakeReply(
          200,
          body: jsonEncode({
            'items': [factorySummaryJson(item)],
            'closedWorkerIds': <String>[],
          }),
        ),
      )
      ..reply(
        'GET',
        '/api/factory/items/${item.id}',
        FakeReply(200, body: jsonEncode({'item': item.toJson()})),
      );
    await tester.runAsync(() => factory.refresh('local'));
    await _settle(tester);
  }
}

Future<void> _settle(WidgetTester tester) async {
  for (var i = 0; i < 6; i++) {
    await tester.pump();
    await tester.runAsync(
      () => Future<void>.delayed(const Duration(milliseconds: 20)),
    );
  }
  await tester.pump();
}

Future<_Studio> _open(
  WidgetTester tester,
  FactoryItem item, {
  String route = 'parked',
  Place? place,
  Size size = const Size(1440, 900),
  StackSnapshot? saved,
  bool routed = false,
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
        factoryItems: [item],
      ),
    ], now: DateTime.utc(2026, 11, 17, 12)),
  ))!;
  await tester.runAsync(() => fixture.refresh());
  final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
  addTearDown(factory.dispose);
  await tester.runAsync(() => factory.refresh('local'));
  final inbox = InboxModel(fixture.store, client: fixture.clientFor);
  addTearDown(inbox.dispose);
  final studio = _Studio(fixture, factory)..route = route;
  if (saved != null) studio.saved = saved;

  final services = fakeServices(
    store: fixture.store,
    inbox: inbox,
    factory: factory,
    threadStore: (thread) {
      studio.sessionReads.add(thread.id);
      return _emptyStore(thread.id);
    },
    parkedTranscriptFor: (host, agentId) => ParkedTranscriptStore(
      () async => FactoryWorkerTranscript(
        agentID: agentId,
        state: studio.route,
        reason: studio.route == 'unavailable'
            ? 'the worker ran in a container'
            : null,
        stack: studio.route == 'parked' ? studio.saved : null,
        readAt: '2026-11-17T11:56:00Z',
      ),
    ),
  );
  final initial =
      place ?? const Place(PlaceKind.thread, host: 'local', id: 'wo-impl');
  await tester.pumpWidget(
    routed
        ? studioRouted(services: services, initialPlace: initial)
        : EmberApp(
            brightness: Brightness.light,
            home: Studio(services: services, initialPlace: initial),
          ),
  );
  await _settle(tester);
  return studio;
}

Future<void> _openWorker(WidgetTester tester, String role) async {
  final row = find.text(role).last;
  await tester.ensureVisible(row);
  await tester.pump();
  await tester.tap(row);
  await _settle(tester);
}

void main() {
  for (final size in const [Size(1440, 900), Size(390, 844)]) {
    testWidgets('a parked worker opens its saved transcript and reads no '
        'session (${size.width.toInt()} wide)', (tester) async {
      final studio = await _open(tester, _item(parked: true), size: size);
      await _openWorker(tester, 'The implementer');

      expect(find.textContaining('saved nothing'), findsNothing);
      expect(find.textContaining('parked before'), findsOneWidget);
      expect(studio.sessionReads, isEmpty);
      expect(find.byType(ThreadComposer), findsNothing);
      expect(find.text('Start an agent'), findsNothing);
      expect(find.text('Back to activity'), findsOneWidget);
    });
  }

  testWidgets('a running worker opens its live conversation', (tester) async {
    final studio = await _open(tester, _item(), route: 'live');
    await _openWorker(tester, 'The implementer');

    expect(studio.sessionReads, ['sess-impl']);
    expect(find.text('Starting'), findsOneWidget);
    expect(find.text('Start an agent'), findsNothing);
  });

  testWidgets('a worker that parks while open is followed, and back again', (
    tester,
  ) async {
    final studio = await _open(tester, _item(), route: 'live');
    await _openWorker(tester, 'The implementer');
    expect(find.text('Starting'), findsOneWidget);

    studio.route = 'parked';
    await studio.becomes(tester, _item(parked: true, version: 2));
    expect(find.text('Starting'), findsNothing);
    expect(find.textContaining('parked before'), findsOneWidget);

    studio.route = 'live';
    await studio.becomes(tester, _item(version: 3));
    expect(find.text('Starting'), findsOneWidget);
    expect(find.textContaining('parked before'), findsNothing);
  });

  testWidgets('a reviewer waiting on the automated review says so', (
    tester,
  ) async {
    await _open(
      tester,
      _item(role: 'reviewer', reviewing: true),
      route: 'live',
    );
    await _openWorker(tester, 'The reviewer');

    expect(find.text(_waiting), findsOneWidget);
    expect(find.text('Start an agent'), findsNothing);
  });

  testWidgets('a transcript that cannot be read shows why', (tester) async {
    final studio = await _open(
      tester,
      _item(parked: true),
      route: 'unavailable',
    );
    await _openWorker(tester, 'The implementer');

    expect(
      find.textContaining('the worker ran in a container'),
      findsOneWidget,
    );
    expect(studio.sessionReads, isEmpty);
  });

  testWidgets('a parked worker\u2019s own address opens its saved transcript', (
    tester,
  ) async {
    final studio = await _open(
      tester,
      _item(parked: true),
      place: const Place(PlaceKind.thread, host: 'local', id: 'sess-impl'),
    );

    expect(find.textContaining('parked before'), findsOneWidget);
    expect(studio.sessionReads, isEmpty);
  });

  testWidgets('the Transcript tab shows a running worker\u2019s conversation', (
    tester,
  ) async {
    final studio = await _open(tester, _item(), route: 'live');
    await tester.tap(find.text('Transcript'));
    await _settle(tester);

    expect(studio.sessionReads, ['sess-impl']);
    expect(find.text('Starting'), findsOneWidget);
  });

  testWidgets('a parked transcript with words is drawn in the Transcript tab', (
    tester,
  ) async {
    await _open(tester, _item(parked: true), saved: _said());
    await tester.tap(find.text('Transcript'));
    await _settle(tester);

    expect(tester.takeException(), isNull);
    // The factory's own card stands where the worker's prompt was.
    expect(find.textContaining('Carry out the approved plan'), findsWidgets);
    expect(find.byType(Transcript), findsOneWidget);
  });

  testWidgets('a running worker on a phone has one way back', (tester) async {
    await _open(tester, _item(), route: 'live', size: const Size(390, 844));
    await _openWorker(tester, 'The implementer');

    expect(find.text('Back to activity'), findsNothing);
    expect(find.byTooltip('Back'), findsOneWidget);
    await tester.tap(find.byTooltip('Back'));
    await _settle(tester);
    expect(find.text('The implementer'), findsOneWidget);
    expect(find.text('Starting'), findsNothing);
  });

  testWidgets('the browser\u2019s Back closes an open worker and stays on '
      'the item', (tester) async {
    await _open(tester, _item(parked: true), routed: true);
    await _openWorker(tester, 'The implementer');
    expect(find.textContaining('parked before'), findsOneWidget);
    final router = GoRouter.of(tester.element(find.byType(Studio)));
    String address() => router.routeInformationProvider.value.uri.toString();
    expect(address(), '/work/local/wo-impl?worker=ag-impl');

    // What a browser sends when its Back returns to the address before.
    await router.routeInformationProvider.didPushRouteInformation(
      RouteInformation(uri: Uri.parse('/work/local/wo-impl')),
    );
    await _settle(tester);
    expect(find.textContaining('parked before'), findsNothing);
    expect(find.text('The implementer'), findsOneWidget);
  });

  testWidgets('Android\u2019s Back closes an open worker', (tester) async {
    debugDefaultTargetPlatformOverride = TargetPlatform.android;
    try {
      await _open(tester, _item(parked: true));
      await _openWorker(tester, 'The implementer');
      await tester.binding.handlePopRoute();
      await _settle(tester);
      expect(find.textContaining('parked before'), findsNothing);
      expect(find.text('The implementer'), findsOneWidget);
    } finally {
      debugDefaultTargetPlatformOverride = null;
    }
  });
}
