import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/marshal_watch_model.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/marshal/talk_list.dart';
import 'package:marshal_app/src/ui/marshal/watch_card.dart';

import '../../support/kit.dart';
import '../../support/talk_screens.dart';

void main() {
  Future<List<Place>> pumpList(
    WidgetTester tester, {
    required TalkWatchBox box,
    WatchAsk? ask,
    List<Thread>? threads,
    double width = 1440,
    double height = 900,
    Map<String, String>? preferences,
  }) async {
    final opened = <Place>[];
    final desk = TalkWatchDesk(
      box: box,
      ask: ask,
      threads: threads,
      preferences: preferences,
    );
    await pumpKit(
      tester,
      SizedBox(
        width: width - 32,
        height: height - 32,
        child: SplitFrame(
          list: TalkList(
            desk: desk,
            place: const Place.talk(),
            now: talkNow,
            watchHost: 'local',
            watchedItems: 13,
            onOpen: opened.add,
          ),
          page: const SizedBox.shrink(),
        ),
      ),
      width: width,
      height: height,
    );
    await tester.pump();
    return opened;
  }

  group('closed', () {
    testWidgets('shows the newest update of the last hour and the question', (
      tester,
    ) async {
      final box = TalkWatchBox(
        question: talkQuestion(),
        updates: [
          talkUpdateLine(
            const Duration(minutes: 4),
            'Search filters are ready.',
          ),
          talkUpdateLine(const Duration(minutes: 20), 'An older update.'),
        ],
      );
      await pumpList(tester, box: box);
      final time = MarshalWatchModel.clock(
        talkNow.subtract(const Duration(minutes: 4)),
        talkNow,
      );
      expect(find.textContaining('Search filters are ready.'), findsOneWidget);
      expect(find.textContaining(time), findsOneWidget);
      expect(find.text('Which of two items should go first?'), findsOneWidget);
      final style = styleOf(tester, 'Which of two items should go first?');
      expect(style.color, tokens().warn);
    });

    testWidgets('falls back to what Factory watch is doing', (tester) async {
      final box = TalkWatchBox(
        updates: [talkUpdateLine(const Duration(hours: 2), 'Old news.')],
      );
      await pumpList(tester, box: box);
      expect(find.textContaining('Watching 13 items'), findsOneWidget);
      expect(find.textContaining('Old news.'), findsNothing);
    });

    testWidgets('a watchAsk reads Needs your permission', (tester) async {
      final box = TalkWatchBox();
      await pumpList(
        tester,
        box: box,
        ask: const WatchAsk(
          sessionID: 'coord-watch',
          pending: PendingRequest(kind: PendingKind.pendingApproval, id: 'p-1'),
        ),
      );
      expect(find.text('Needs your permission'), findsOneWidget);
    });
  });

  testWidgets('open shows the question, updates, message and field in order', (
    tester,
  ) async {
    final box = TalkWatchBox(
      open: true,
      question: talkQuestion(),
      updates: talkWatchUpdates,
      sent: 'Do the search filters first',
      reply: 'Understood. I will do that and tell you when it is done.',
    );
    await pumpList(tester, box: box);
    expect(find.text('Which of two items should go first?'), findsOneWidget);
    expect(find.textContaining('Both change the same page'), findsOneWidget);
    expect(
      find.descendant(
        of: find.byType(WatchCard),
        matching: find.byType(Hairline),
      ),
      findsOneWidget,
    );
    final first = tester.widget<Btn>(
      find.widgetWithText(Btn, 'Search filters first'),
    );
    final second = tester.widget<Btn>(
      find.widgetWithText(Btn, 'Order page first'),
    );
    expect(first.expand, isTrue);
    expect(second.expand, isTrue);
    expect(
      tester.getRect(find.text('Search filters first')).top,
      lessThan(tester.getRect(find.text('Order page first')).top),
    );
    for (final update in talkWatchUpdates) {
      expect(find.text(update.text), findsOneWidget);
    }
    final time = MarshalWatchModel.clock(
      talkNow.subtract(const Duration(minutes: 4)),
      talkNow,
    );
    expect(styleOf(tester, time).fontSize, tokens().monoSmall.fontSize);
    expect(find.text('Do the search filters first'), findsOneWidget);
    expect(find.textContaining('Understood.'), findsOneWidget);
    expect(find.text('Ask, or say what to do'), findsOneWidget);
    expect(find.widgetWithText(Btn, 'Send'), findsOneWidget);
  });

  testWidgets('open with nothing at all says Nothing new yet', (tester) async {
    await pumpList(tester, box: TalkWatchBox(open: true));
    expect(find.text('Nothing new yet.'), findsOneWidget);
  });

  testWidgets('an answer is sent and a sending button reads Sending…', (
    tester,
  ) async {
    final box = TalkWatchBox(open: true, question: talkQuestion());
    await pumpList(tester, box: box);
    await tester.tap(find.text('Search filters first'));
    await tester.pump();
    expect(box.answers, ['search']);

    box.setQuestion(talkQuestion(sending: 'search'));
    await tester.pump();
    final sending = tester.widget<Btn>(find.widgetWithText(Btn, 'Sending…'));
    expect(sending.onTap, isNull);
    final other = tester.widget<Btn>(
      find.widgetWithText(Btn, 'Order page first'),
    );
    expect(other.onTap, isNull);
    await tester.tap(find.text('Sending…'), warnIfMissed: false);
    await tester.pump();
    expect(box.answers, ['search']);
  });

  testWidgets('a refusal is drawn under the answers in err', (tester) async {
    final box = TalkWatchBox(
      open: true,
      question: talkQuestion(refusal: 'The bridge refused the answer.'),
    );
    await pumpList(tester, box: box);
    expect(find.text('The bridge refused the answer.'), findsOneWidget);
    expect(
      styleOf(tester, 'The bridge refused the answer.').color,
      tokens().err,
    );
  });

  testWidgets('an option that opens an item opens it and leaves the question', (
    tester,
  ) async {
    final box = TalkWatchBox(
      open: true,
      question: talkQuestion(
        options: const [
          MarshalOptionView(id: 'search', label: 'Search filters first'),
          MarshalOptionView(
            id: 'read',
            label: 'Read the change',
            opensItem: 'i-1',
          ),
        ],
      ),
    );
    final opened = await pumpList(tester, box: box);
    await tester.tap(find.text('Read the change'));
    await tester.pump();
    expect(opened, [Place.work(host: 'local', id: 'i-1')]);
    expect(box.answers, isEmpty);
    expect(find.text('Which of two items should go first?'), findsOneWidget);
  });

  testWidgets('a watchAsk offers Open, which opens the conversation', (
    tester,
  ) async {
    final box = TalkWatchBox(open: true);
    final opened = await pumpList(
      tester,
      box: box,
      ask: const WatchAsk(
        sessionID: 'coord-watch',
        pending: PendingRequest(kind: PendingKind.pendingApproval, id: 'p-1'),
      ),
    );
    expect(find.text('Needs your permission'), findsOneWidget);
    await tester.tap(find.widgetWithText(Btn, 'Open'));
    await tester.pump();
    expect(opened, [const Place.marshal(host: 'local')]);
  });

  testWidgets(
    'Enter sends, Shift+Enter makes a new line, and the field grows',
    (tester) async {
      final box = TalkWatchBox(open: true);
      await pumpList(tester, box: box);
      final editable = find.byType(EditableText);
      expect(tester.widget<EditableText>(editable).maxLines, isNull);
      expect(tester.widget<EditableText>(editable).minLines, 1);

      await tester.tap(editable);
      await tester.pump();
      await tester.enterText(editable, 'Search filters first');
      await tester.pump();
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.pump();
      expect(box.sends, 1);

      await tester.sendKeyDownEvent(LogicalKeyboardKey.shiftLeft);
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.sendKeyUpEvent(LogicalKeyboardKey.shiftLeft);
      await tester.pump();
      expect(box.sends, 1);
      expect(
        tester.widget<EditableText>(editable).controller.text,
        'Search filters first',
      );
    },
  );

  testWidgets('while the host does not answer the box keeps what it has', (
    tester,
  ) async {
    final watch = talkWatchModel(
      homeFailure: BridgeFailure(503, 'unavailable'),
      watch: talkWatch(),
    );
    final box = TalkWatchBox(
      watch: watch,
      open: true,
      question: talkQuestion(),
      updates: talkWatchUpdates,
      sent: 'Sent message',
    );
    await pumpList(tester, box: box);
    final blocked = watch.blocked!;
    expect(blocked, isNotEmpty);
    expect(find.text('Which of two items should go first?'), findsOneWidget);
    expect(find.text(talkWatchUpdates.first.text), findsOneWidget);
    expect(find.text('Sent message'), findsOneWidget);
    expect(tester.widget<Field>(find.byType(Field)).enabled, isFalse);
    expect(
      tester
          .widget<Btn>(find.widgetWithText(Btn, 'Search filters first'))
          .onTap,
      isNull,
    );
    expect(tester.widget<Btn>(find.widgetWithText(Btn, 'Send')).onTap, isNull);
    expect(find.text(blocked), findsOneWidget);
  });

  testWidgets('the list keeps its scroll position when the box opens', (
    tester,
  ) async {
    final threads = [
      for (var i = 0; i < 24; i++)
        talkThread('t-$i', 'Thread $i', ThreadState.threadIdle, 'Waiting'),
    ];
    final box = TalkWatchBox(
      question: talkQuestion(),
      updates: talkWatchUpdates,
    );
    await pumpList(tester, box: box, threads: threads, width: 390, height: 600);
    final scrollable = find.byType(Scrollable).first;
    final state = tester.state<ScrollableState>(scrollable);
    await tester.drag(scrollable, const Offset(0, -220));
    await tester.pumpAndSettle();
    final before = state.position.pixels;
    expect(before, greaterThan(0));

    box.toggle();
    await tester.pumpAndSettle();
    expect(box.open, isTrue);
    expect(state.position.pixels, before);
  });
}
