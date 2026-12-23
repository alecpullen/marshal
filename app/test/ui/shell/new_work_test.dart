import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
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

  /// The `New` of one holder: a desktop page has the sidebar's beside its own.
  Finder newIn(Type holder) =>
      find.descendant(of: find.byType(holder), matching: find.byTooltip('New'));

  Future<void> tap(WidgetTester tester, Finder finder) async {
    await tester.tap(finder);
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 400));
  }

  void expectWorkItemSheet() {
    expect(find.byType(Sheet), findsOneWidget);
    expect(find.text('Work item brief'), findsOneWidget);
    expect(find.text('Review plan'), findsOneWidget);
    expect(find.text('New conversation'), findsNothing);
  }

  testWidgets("Now's New work item opens the sheet on a desktop", (
    tester,
  ) async {
    await open(tester);
    await tap(tester, find.text('New work item'));
    expectWorkItemSheet();
  });

  testWidgets("Now's New work item opens the sheet on a phone", (tester) async {
    await open(tester, size: const Size(390, 844));
    await tap(tester, find.byTooltip('New work item'));
    expectWorkItemSheet();
  });

  testWidgets("the New menu's New work item opens the sheet", (tester) async {
    await open(tester, place: const Place(PlaceKind.chats));
    await tap(tester, newIn(ListHeader));
    expect(find.text('Start an agent and talk to it'), findsOneWidget);
    expect(find.text('Hand a plan to the factory'), findsOneWidget);
    await tap(tester, find.text('Hand a plan to the factory'));
    expectWorkItemSheet();
  });

  testWidgets("the New menu's New conversation opens the composer page", (
    tester,
  ) async {
    await open(tester, place: const Place(PlaceKind.chats));
    await tap(tester, newIn(ListHeader));
    await tap(tester, find.text('New conversation'));
    expect(find.byType(Sheet), findsNothing);
    expect(find.text('New conversation'), findsOneWidget);
    expect(find.text('Review plan'), findsNothing);
  });

  testWidgets("the sidebar's plus offers the same menu", (tester) async {
    await open(tester, place: const Place(PlaceKind.pulls));
    await tap(tester, newIn(NavPanel));
    expect(find.text('Hand a plan to the factory'), findsOneWidget);
  });

  testWidgets('a wide page has one New, in the sidebar', (tester) async {
    await open(
      tester,
      place: const Place(PlaceKind.pulls),
      size: const Size(1440, 900),
    );
    expect(find.byTooltip('New'), findsOneWidget);
    expect(
      find.descendant(of: find.byType(TopBar), matching: find.byTooltip('New')),
      findsNothing,
      reason: 'a wide window keeps its New in the sidebar',
    );
  });

  testWidgets('a phone page keeps the bar\'s New', (tester) async {
    await open(
      tester,
      place: const Place(PlaceKind.pulls),
      size: const Size(390, 844),
    );
    expect(
      find.descendant(of: find.byType(TopBar), matching: find.byTooltip('New')),
      findsOneWidget,
    );
  });

  testWidgets('Settings keeps the bar\'s New', (tester) async {
    await open(
      tester,
      place: const Place(PlaceKind.settings),
      size: const Size(1440, 900),
    );
    expect(
      find.descendant(of: find.byType(TopBar), matching: find.byTooltip('New')),
      findsOneWidget,
      reason: "Settings' sidebar has no New of its own",
    );
  });

  testWidgets('the sidebar has a New at its title row and in the rail', (
    tester,
  ) async {
    await open(tester, size: const Size(1440, 900));
    final plus = newIn(NavPanel);
    expect(plus, findsOneWidget);
    expect(
      tester.getCenter(plus).dy,
      moreOrLessEquals(
        tester.getCenter(find.text('Marshal').first).dy,
        epsilon: 2,
      ),
    );
    await tap(tester, plus);
    expect(find.text('Start an agent and talk to it'), findsOneWidget);
    expect(find.text('Hand a plan to the factory'), findsOneWidget);
    await tester.sendKeyEvent(LogicalKeyboardKey.escape);
    await tester.pump();

    await tap(tester, find.byTooltip('Collapse the navigation'));
    expect(plus, findsOneWidget);
    final mark = tester.getRect(find.byTooltip('Expand the navigation'));
    expect(tester.getRect(plus).top, greaterThanOrEqualTo(mark.bottom));
    expect(
      tester.getCenter(plus).dx,
      moreOrLessEquals(mark.center.dx, epsilon: 1),
    );
    await tap(tester, plus);
    expect(find.text('Hand a plan to the factory'), findsOneWidget);
  });

  testWidgets('the phone Chats New opens the menu', (tester) async {
    await open(
      tester,
      place: const Place(PlaceKind.chats),
      size: const Size(390, 844),
    );
    await tap(tester, find.byTooltip('New'));
    expect(find.text('Start an agent and talk to it'), findsOneWidget);
    expect(find.text('Hand a plan to the factory'), findsOneWidget);
  });

  testWidgets('⌘N goes straight to a new conversation', (tester) async {
    await open(tester);
    await tester.sendKeyDownEvent(LogicalKeyboardKey.metaLeft);
    await tester.sendKeyEvent(LogicalKeyboardKey.keyN);
    await tester.sendKeyUpEvent(LogicalKeyboardKey.metaLeft);
    await tester.pump(const Duration(milliseconds: 400));
    expect(find.text('Hand a plan to the factory'), findsNothing);
    expect(find.byType(Sheet), findsNothing);
    expect(find.text('New conversation'), findsOneWidget);
  });

  testWidgets('the palette has both entries', (tester) async {
    await open(tester);
    await tester.sendKeyDownEvent(LogicalKeyboardKey.metaLeft);
    await tester.sendKeyEvent(LogicalKeyboardKey.keyK);
    await tester.sendKeyUpEvent(LogicalKeyboardKey.metaLeft);
    await tester.pump(const Duration(milliseconds: 400));
    await tester.enterText(find.byType(EditableText).last, 'New ');
    await tester.pump(const Duration(milliseconds: 400));
    expect(find.text('New conversation'), findsOneWidget);
    expect(find.text('⌘N'), findsOneWidget);
    await tap(tester, find.text('Hand a plan to the factory'));
    expectWorkItemSheet();
  });
}
