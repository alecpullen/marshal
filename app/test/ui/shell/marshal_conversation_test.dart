import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/composer_model.dart';
import 'package:marshal_app/src/model/inbox_model.dart';
import 'package:marshal_app/src/model/marshal_model.dart';
import 'package:marshal_app/src/model/marshal_watch_model.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/ui/kit/kit.dart' hide AskKind;
import 'package:marshal_app/src/ui/marshal/earlier_conversation.dart';
import 'package:marshal_app/src/ui/marshal/marshal_place.dart';
import 'package:marshal_app/src/ui/shell/shell.dart' show Studio;

import '../../model/support.dart'
    show FixtureHost, ModelFixture, agent, project;
import '../../support/fake_services.dart';
import '../../support/marshal_screens.dart';

/// One way in (marshal-always-on MA-4, task 4): every link reaches the host's
/// one conversation, or an earlier one read only.
void main() {
  CoordinatorTask task(String id, String title) => CoordinatorTask(
    id: id,
    sessionID: 'coord-$id',
    title: title,
    status: CoordinatorTaskStatus.coordinatorTaskOpen,
    revision: 1,
    projects: const [],
    createdAt: '2026-12-15T12:00:00Z',
    updatedAt: '2026-12-15T12:00:00Z',
  );

  Future<void> pumpAt(
    WidgetTester tester,
    Place place, {
    bool supported = true,
  }) async {
    tester.view.physicalSize = const Size(1440, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final fixture = (await tester.runAsync(
      () => ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/alpha')],
          agents: [agent(id: 'a-1', project: '/home/u/alpha')],
        ),
      ], now: marshalNow),
    ))!;
    await tester.runAsync(() => fixture.refresh());
    final inbox = InboxModel(fixture.store, client: fixture.clientFor);
    addTearDown(inbox.dispose);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Studio(
          services: fakeServices(
            store: fixture.store,
            inbox: inbox,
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
                tasks: [task('primary', 'Marshal'), task('old', 'The old one')],
              ),
              attention: (_) async => throw BridgeFailure(404, 'none'),
              create: (_) async => throw StateError('nothing creates a task'),
              watchRoutes: MarshalWatchRoutes(
                home: () async => supported
                    ? marshalHome()
                    : throw BridgeFailure(501, 'not yet'),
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
    for (var i = 0; i < 8; i++) {
      await tester.pump();
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 20)),
      );
    }
    await tester.pump();
  }

  for (final (name, place) in [
    ('the sidebar’s link', const Place.marshal()),
    ('a link to the conversation itself', const Place.marshal(id: 'primary')),
    (
      'an old draft link',
      const Place.marshalDraft('marshal-about-1', host: 'local'),
    ),
  ]) {
    testWidgets('$name opens the one conversation', (tester) async {
      await pumpAt(tester, place);
      expect(find.byType(MarshalPlace), findsOneWidget);
      expect(find.byType(EarlierConversation), findsNothing);
      expect(find.text(marshalComposerHint), findsOneWidget);
      expect(find.text('New conversation'), findsNothing);
      expect(find.text('New task'), findsNothing);
    });
  }

  testWidgets('an earlier conversation is read only, and says it never had an '
      'agent', (tester) async {
    await pumpAt(tester, const Place.marshal(host: 'local', id: 'old'));
    expect(find.byType(EarlierConversation), findsOneWidget);
    expect(
      find.text(
        'This conversation never had an agent. Ask Marshal here instead.',
      ),
      findsOneWidget,
    );
    expect(find.text(marshalComposerHint), findsNothing);

    await tester.tap(find.text('Ask Marshal'));
    await tester.pump();
    await tester.pump();
    expect(find.byType(MarshalPlace), findsOneWidget);
  });

  testWidgets('earlier conversations stay reachable on a daemon that cannot '
      'run Marshal', (tester) async {
    await pumpAt(tester, const Place.marshal(), supported: false);
    expect(find.text(marshalUnsupportedWords), findsOneWidget);
    await tester.tap(find.byTooltip('More'));
    await tester.pump();
    await tester.pump();
    await tester.tap(find.text('Earlier conversations'));
    await tester.pump();
    await tester.pump();
    await tester.tap(find.text('The old one'));
    for (var i = 0; i < 4; i++) {
      await tester.pump();
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 20)),
      );
    }
    await tester.pump();
    expect(find.byType(EarlierConversation), findsOneWidget);
  });
}
