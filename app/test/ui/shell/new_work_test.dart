import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/talk_desk.dart';
import 'package:marshal_app/src/model/inbox_model.dart' as inbox;
import 'package:marshal_app/src/model/new_work_model.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/shell/shell.dart';

import '../../model/support.dart';
import '../../support/fake_bridge.dart';
import '../../support/fake_services.dart';

/// *New work item* opens one sheet wherever it is asked for, and every New
/// control asks which of the two things to start.
void main() {
  Future<void> open(
    WidgetTester tester, {
    Place place = const Place.now(),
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
        '/api/prompts/recent',
        const FakeReply(200, body: '{"prompts":[]}'),
      )
      ..reply('GET', '/api/recipes', const FakeReply(200, body: '[]'));
    fixture.bridges['local']!.reply(
      'GET',
      '/api/threads',
      const FakeReply(200, body: '{"threads":[]}'),
    );
    final talks = TalkDesk(store: fixture.store, clientFor: fixture.clientFor);
    addTearDown(talks.dispose);
    final inboxModel = inbox.InboxModel(
      fixture.store,
      client: fixture.clientFor,
    );
    addTearDown(inboxModel.dispose);

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Studio(
          services: fakeServices(
            store: fixture.store,
            talks: talks,
            inbox: inboxModel,
            newWorkFor: (host, root) => NewWorkModel.forProject(
              project(root),
              fixture.clientFor(host),
              host: host,
            ),
          ),
          initialPlace: place,
        ),
      ),
    );
    for (var i = 0; i < 8; i++) {
      await tester.pump();
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 30)),
      );
    }
    await tester.pump();
  }

  /// The one New control of a window, in the bar.
  Finder barNew() => find.descendant(
    of: find.byType(StudioBar),
    matching: find.byType(SplitBtn),
  );

  /// The main part of the New control, which reads [label].
  Finder main(String label) =>
      find.descendant(of: barNew(), matching: find.text(label));

  /// The arrow beside it.
  Finder arrow() => find.descendant(
    of: find.byType(SplitBtn),
    matching: find.byTooltip('What to start'),
  );

  Future<void> tap(WidgetTester tester, Finder finder) async {
    await tester.tap(finder);
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 400));
    // The page hands the bar its title, which the bar draws a frame later.
    await tester.pump();
  }

  Future<void> chord(WidgetTester tester, LogicalKeyboardKey key) async {
    await tester.sendKeyDownEvent(LogicalKeyboardKey.metaLeft);
    await tester.sendKeyEvent(key);
    await tester.sendKeyUpEvent(LogicalKeyboardKey.metaLeft);
    await tester.pump(const Duration(milliseconds: 400));
    await tester.pump();
  }

  const thread = 'What should we build?';
  const agentHeading = 'Start a coding agent';

  testWidgets('New on Now starts a thread', (tester) async {
    await open(tester);
    await tap(tester, main('New thread'));
    expect(find.text(thread), findsOneWidget);
  });

  testWidgets('New on Agents starts an agent', (tester) async {
    await open(tester, place: const Place(PlaceKind.chats));
    await tap(tester, main('New agent'));
    expect(find.text(agentHeading), findsOneWidget);
    expect(find.byType(Sheet), findsNothing);
  });

  testWidgets('the arrow offers the other start', (tester) async {
    await open(tester);
    await tap(tester, arrow());
    expect(find.text('Talk a feature through with Marshal'), findsOneWidget);
    await tap(tester, find.text('A coding agent working in a project'));
    expect(find.text(agentHeading), findsOneWidget);
  });

  testWidgets("Work's New work item opens the sheet on a phone", (
    tester,
  ) async {
    await open(
      tester,
      place: const Place.floor(),
      size: const Size(390, 844),
    );
    await tap(tester, find.byTooltip('New work item'));
    expect(find.byType(Sheet), findsOneWidget);
    expect(find.text('Work item brief'), findsOneWidget);
  });

  testWidgets("a phone's New reads New and names the full action", (
    tester,
  ) async {
    await open(tester, size: const Size(390, 844));
    expect(find.text('New'), findsOneWidget);
    expect(find.byTooltip('New thread'), findsOneWidget);
  });

  testWidgets('folding the navigation does not move New', (tester) async {
    await open(
      tester,
      place: const Place(PlaceKind.pulls),
      size: const Size(1440, 900),
    );
    expect(barNew(), findsOneWidget);
    final at = tester.getRect(barNew());
    await tap(tester, find.byTooltip('Collapse the navigation'));
    expect(tester.getRect(barNew()), at);
  });

  testWidgets('⌘N starts a thread from Now', (tester) async {
    await open(tester);
    await chord(tester, LogicalKeyboardKey.keyN);
    expect(find.text(thread), findsOneWidget);
  });

  testWidgets('⌘N starts an agent from Agents', (tester) async {
    await open(tester, place: const Place(PlaceKind.chats));
    await chord(tester, LogicalKeyboardKey.keyN);
    expect(find.text(agentHeading), findsOneWidget);
  });

  testWidgets('the palette lists both starts by name', (tester) async {
    await open(tester);
    await chord(tester, LogicalKeyboardKey.keyK);
    await tester.enterText(find.byType(EditableText).last, 'New ');
    await tester.pump(const Duration(milliseconds: 400));
    expect(find.text('Talk a feature through with Marshal'), findsOneWidget);
    expect(find.text('A coding agent working in a project'), findsOneWidget);
    expect(find.text('⌘N'), findsOneWidget);
  });
}
