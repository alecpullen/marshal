import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/fleet_store.dart';
import 'package:marshal_app/src/model/inbox_model.dart' as inbox;
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/route_translation.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/thread/thread_screen.dart';

import '../../model/support.dart';
import '../../support/fake_bridge.dart';
import '../../support/fake_services.dart';
import '../../support/studio_app.dart';

/// The shell's half of deleting a conversation (agent control, decision 5):
/// the thread is dropped from the fleet, the person lands on the project, and
/// the shell says so. The screen's own test stops at the callback, so none of
/// it is visible there.
///
/// `forgetSession` is recorded rather than read back: the session index is the
/// bridge's own read, and what the shell must do is call the fleet.
class _RecordingStore extends FleetStore {
  _RecordingStore(super.registry, {super.now});

  final forgotten = <(String, String)>[];

  @override
  void forgetSession(String host, String sessionID) {
    forgotten.add((host, sessionID));
    super.forgetSession(host, sessionID);
  }
}

StackSnapshot _snapshot(String sessionId) => StackSnapshot(
  sessionID: sessionId,
  rev: 1,
  roots: const ['turn:1'],
  nodes: [
    const WireNode(id: 'turn:1', kind: 'turn', children: ['msg:1']),
    const WireNode(
      id: 'msg:1',
      kind: 'message',
      parent: 'turn:1',
      message: WireMessage(role: 'user', content: 'Clean up the fixtures.'),
    ),
  ],
);

void main() {
  const root = '/home/u/marshal';
  final now = DateTime.utc(2026, 11, 17, 12);

  /// Lets an answer's real round trip run: the fleet store has a live stream
  /// and a clock, so nothing settles by itself.
  Future<void> settleIo(WidgetTester tester) async {
    for (var i = 0; i < 8; i++) {
      await tester.pump();
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 30)),
      );
    }
    await tester.pump();
    // A switch of place slides for `Motion.base`; the old page is gone after it.
    await tester.pump(const Duration(milliseconds: 300));
  }

  /// Records what this build asked the page to name, as the address test does.
  List<MethodCall> recordNavigation(WidgetTester tester) {
    final calls = <MethodCall>[];
    final messenger = tester.binding.defaultBinaryMessenger;
    messenger.setMockMethodCallHandler(SystemChannels.navigation, (call) async {
      calls.add(call);
      return null;
    });
    addTearDown(
      () => messenger.setMockMethodCallHandler(SystemChannels.navigation, null),
    );
    return calls;
  }

  /// The Studio opened on one idle agent's thread, whose bridge answers the
  /// delete the screen asks for.
  Future<_RecordingStore> pumpThread(WidgetTester tester) async {
    tester.view.physicalSize = const Size(1200, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final fixture = await tester.runAsync(
      () => ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project(root)],
          agents: [
            agent(
              id: 'a-1',
              project: root,
              name: 'Clean up the fixtures',
              lastActive: now,
            ),
          ],
        ),
      ], now: now),
    );
    final bridge = fixture!.bridges['local']!;
    bridge
      ..reply(
        'GET',
        '/api/sessions/a-1/access',
        const FakeReply(
          200,
          body: '{"mode":"act","auto":false,"system":false,"revision":1}',
        ),
      )
      ..reply('DELETE', '/api/sessions/a-1', const FakeReply(200));

    final store = _RecordingStore(fixture.registry, now: () => now);
    addTearDown(store.dispose);
    await tester.runAsync(() => store.refresh('local'));

    final inboxModel = inbox.InboxModel(store, client: fixture.clientFor);
    addTearDown(inboxModel.dispose);

    await tester.pumpWidget(
      studioRouted(
        brightness: Brightness.light,
        services: fakeServices(
          store: store,
          inbox: inboxModel,
          threadStore: (thread) => StackStore.seeded(_snapshot(thread.id)),
          deleteSessionFor: (host, id) =>
              fixture.clientFor(host).deleteSession(id),
        ),
        initialPlace: const Place.floor(),
        startPage: const StartPlace(
          Place(PlaceKind.thread, host: 'local', id: 'a-1'),
        ),
      ),
    );
    await settleIo(tester);
    return store;
  }

  /// Opens the header's menu, then the delete item, then its confirmation.
  Future<void> deleteThroughTheMenu(WidgetTester tester) async {
    await tester.tap(find.byTooltip('More actions'));
    await tester.pump();
    await tester.pump();
    await tester.tap(find.text('Delete conversation'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 300));
    await tester.tap(find.widgetWithText(Btn, 'Delete conversation').last);
    await tester.pump();
  }

  testWidgets('deleting leaves the fleet, says so, and lands on the project', (
    tester,
  ) async {
    final calls = recordNavigation(tester);
    final store = await pumpThread(tester);
    calls.clear();
    expect(find.byType(ThreadScreen), findsOneWidget);

    await deleteThroughTheMenu(tester);
    await settleIo(tester);

    // The thread is dropped from the fleet, so no screen offers a
    // conversation the bridge has removed.
    expect(store.forgotten, [('local', 'a-1')]);
    // The person lands on the project, not on the conversation that is gone.
    expect(find.byType(ThreadScreen), findsNothing);
    final written = calls
        .where((call) => call.method == 'routeInformationUpdated')
        .toList();
    expect(
      written.last.arguments['uri'],
      formatPlace(const Place(PlaceKind.project, host: 'local', id: root)),
    );
    // And the shell says what happened.
    expect(find.text('Conversation deleted'), findsOneWidget);
  });
}
