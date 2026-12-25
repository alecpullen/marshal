import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/talk_desk.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../support/backlog_fixtures.dart';
import '../../support/talk_screens.dart';

/// The backlog picker over the new thread's screen: its main flows.
void main() {
  Future<void> settle(WidgetTester tester) async {
    for (var i = 0; i < 8; i++) {
      await tester.pump(const Duration(milliseconds: 300));
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 20)),
      );
    }
    await tester.pump();
  }

  late TalkDesk desk;

  Future<FakeBacklog> open(
    WidgetTester tester, {
    double width = 1440,
    double height = 900,
    FakeBacklog? backlog,
  }) async {
    final bridge = backlog ?? FakeBacklog();
    tester.view.physicalSize = Size(width, height);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    desk = talkDeskOver(bridge);
    desk.viewing('local', '/home/u/marshal');
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: newTalkScreenOver(bridge, desk: desk),
      ),
    );
    await settle(tester);
    await tester.tap(find.text('Pick from the backlog · 3'));
    await settle(tester);
    return bridge;
  }

  String box(WidgetTester tester) => tester
      .widget<EditableText>(find.byType(EditableText).first)
      .controller
      .text;

  testWidgets('choosing a file\'s notes puts them in the thread\'s box', (
    tester,
  ) async {
    await open(tester);
    await tester.tap(find.text('internal/app/tui'));
    await settle(tester);
    await tester.tap(find.text('Choose all 6'));
    await settle(tester);
    await tester.tap(find.text('Add 6 notes to the thread'));
    await settle(tester);

    expect(find.text('Backlog'), findsNothing);
    expect(box(tester), 'Fix these 6 review notes.');
    expect(
      find.text('6 notes from the backlog go with your message'),
      findsOneWidget,
    );

    await tester.tap(
      find.byTooltip('Remove “The retry timer outlives a failed dial”'),
    );
    await settle(tester);
    expect(box(tester), 'Fix these 5 review notes.');

    await tester.tap(find.text('Remove all'));
    await settle(tester);
    expect(box(tester), '');
  });

  testWidgets('the message sent carries the chosen entry and clears it', (
    tester,
  ) async {
    await open(tester);
    await tester.tap(find.byTooltip('Choose').first);
    await settle(tester);
    await tester.tap(find.text('Add 1 entry to the thread'));
    await settle(tester);
    expect(box(tester), 'Let a thread be forked from a message');
    await tester.tap(find.byTooltip('Send'));
    await settle(tester);

    // What the backlog's menu put in the box before: the title and the notes.
    expect(threadMessages(desk), [
      'Let a thread be forked from a message\n\n'
          'Start a second thread from any message, keeping what came before.',
    ]);
    expect(desk.picks.of('local\n/home/u/marshal'), isEmpty);
    expect(box(tester), '');
  });

  testWidgets('a row opens in place, and a drop is said', (tester) async {
    final bridge = await open(tester, width: 390, height: 844);
    await tester.tap(find.text('Let a thread be forked from a message'));
    await settle(tester);
    expect(
      find.text(
        'Start a second thread from any message, keeping what came '
        'before.',
      ),
      findsOneWidget,
    );
    await tester.tap(find.text('Drop'));
    await settle(tester);

    expect(bridge.requests.where((r) => r.method == 'PUT'), hasLength(1));
    expect(find.textContaining('Dropped 1.'), findsOneWidget);
    expect(find.text('Let a thread be forked from a message'), findsNothing);
  });

  testWidgets('Undo is offered after a drop and gone after it is used', (
    tester,
  ) async {
    await open(tester, width: 390, height: 844);
    await tester.tap(find.text('Let a thread be forked from a message'));
    await settle(tester);
    await tester.tap(find.text('Drop'));
    await settle(tester);

    expect(find.text('Undo'), findsOneWidget);
    await tester.tap(find.text('Undo'));
    await settle(tester);
    expect(find.text('Undo'), findsNothing);
    expect(find.textContaining('Reopened 1.'), findsOneWidget);
    expect(find.text('Let a thread be forked from a message'), findsOneWidget);
  });

  testWidgets('search and the limit are said in the sheet', (tester) async {
    await open(tester);
    await tester.enterText(find.byType(EditableText).last, 'internal');
    await settle(tester);
    expect(find.text('Review notes · 30'), findsOneWidget);
    for (var i = 0; i < 25; i++) {
      final choose = find.byTooltip('Choose');
      if (choose.evaluate().isEmpty) break;
      await tester.ensureVisible(choose.first);
      await tester.tap(choose.first);
      await tester.pump();
    }
    expect(find.text('Add 25 notes to the thread'), findsOneWidget);
    expect(find.textContaining('the most one thread takes'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });
}
