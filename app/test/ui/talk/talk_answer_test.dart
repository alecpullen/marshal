import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/inbox_model.dart' as inbox;
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/talk_desk.dart';
import 'package:marshal_app/src/model/threads_model.dart';
import 'package:marshal_app/src/ui/inbox/answerable_ask.dart' show AnswerAsk;
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/kit/press.dart';
import 'package:marshal_app/src/ui/marshal/talk_list.dart';

import '../../support/kit.dart';
import '../../support/talk_screens.dart';

class _Answered {
  _Answered(this.ask, this.action, {this.reply, this.answers});

  final inbox.Ask ask;
  final inbox.AskAction action;
  final String? reply;
  final List<String>? answers;
}

Future<List<Place>> pumpList(
  WidgetTester tester, {
  required TalkDesk desk,
  List<inbox.Ask> asks = const [],
  AnswerAsk? onAnswer,
  String? initialOpen,
}) async {
  final opened = <Place>[];
  await pumpKit(
    tester,
    SizedBox(
      width: 1440 - 32,
      height: 900 - 32,
      child: SplitFrame(
        list: TalkList(
          desk: desk,
          place: const Place.talk(),
          now: talkNow,
          watchHost: 'local',
          asks: asks,
          onAnswer: onAnswer,
          initialOpen: initialOpen,
          onOpen: opened.add,
        ),
        page: const SizedBox.shrink(),
      ),
    ),
    width: 1440,
    height: 900,
  );
  await tester.pump();
  return opened;
}

TalkEntry _row(Thread thread, {String host = 'local'}) =>
    (host: host, thread: thread);

/// A row's own arrow: "Answer here" closed, "Close" open.
Finder _arrow({bool open = false}) => find.byWidgetPredicate(
  (widget) =>
      widget is Press &&
      widget.semanticLabel == (open ? 'Close' : 'Answer here'),
);

void main() {
  testWidgets('a choice is sent to the ask it belongs to', (tester) async {
    final ask = talkListQuestionAsk();
    final sent = <_Answered>[];
    final desk = TalkAnswerDesk(rows: [_row(talkAskingThread())]);
    await pumpList(
      tester,
      desk: desk,
      asks: [ask],
      onAnswer: (a, action, {reply, answers}) =>
          sent.add(_Answered(a, action, reply: reply, answers: answers)),
    );
    await tester.tap(_arrow());
    await tester.pump();
    expect(find.text('Yes, all of them'), findsOneWidget);
    expect(find.text('Only when the person asks for it'), findsOneWidget);

    await tester.tap(find.text('Yes, all of them'));
    expect(sent, hasLength(1));
    expect(sent.single.ask, same(ask));
    expect(sent.single.action.kind, inbox.AskActionKind.option);
    expect(sent.single.action.label, 'Yes, all of them');
    expect(sent.single.reply, isNull);
  });

  testWidgets('an answer in the person\'s own words is sent as a reply', (
    tester,
  ) async {
    final ask = talkListQuestionAsk();
    final sent = <_Answered>[];
    final desk = TalkAnswerDesk(rows: [_row(talkAskingThread())]);
    await pumpList(
      tester,
      desk: desk,
      asks: [ask],
      initialOpen: 'local/t-1',
      onAnswer: (a, action, {reply, answers}) =>
          sent.add(_Answered(a, action, reply: reply, answers: answers)),
    );
    await tester.enterText(find.byType(EditableText).first, 'Only my laptop');
    await tester.pump();
    await tester.tap(find.widgetWithText(Btn, 'Send'));
    expect(sent, hasLength(1));
    expect(sent.single.ask, same(ask));
    expect(sent.single.action.kind, inbox.AskActionKind.reply);
    expect(sent.single.reply, 'Only my laptop');
  });

  testWidgets('a failed answer says why and keeps the choices', (tester) async {
    final ask = talkListQuestionAsk(
      state: inbox.AskState.failed,
      error: 'The answer did not reach Marshal.',
    );
    final desk = TalkAnswerDesk(rows: [_row(talkAskingThread())]);
    await pumpList(
      tester,
      desk: desk,
      asks: [ask],
      initialOpen: 'local/t-1',
      onAnswer: (_, _, {reply, answers}) {},
    );
    expect(find.text('The answer did not reach Marshal.'), findsOneWidget);
    expect(
      styleOf(tester, 'The answer did not reach Marshal.').color,
      tokens().err,
    );
    expect(find.text('Yes, all of them'), findsOneWidget);
    expect(find.text('Only when the person asks for it'), findsOneWidget);
    expect(find.widgetWithText(Btn, 'Send'), findsOneWidget);
  });

  testWidgets('a sending answer disables the choices and names the chosen', (
    tester,
  ) async {
    final ask = talkListQuestionAsk(state: inbox.AskState.sending);
    final desk = TalkAnswerDesk(rows: [_row(talkAskingThread())]);
    await pumpList(
      tester,
      desk: desk,
      asks: [ask],
      initialOpen: 'local/t-1',
      onAnswer: (_, _, {reply, answers}) {},
    );
    expect(find.text('Yes, all of them'), findsOneWidget);
    expect(find.text('Only when the person asks for it'), findsOneWidget);
    final button = tester.widget<Btn>(
      find.widgetWithText(Btn, 'Yes, all of them'),
    );
    expect(button.onTap, isNull);
  });

  testWidgets('Send again sends the failed message again', (tester) async {
    final desk = TalkAnswerDesk(rows: [_row(talkListFailedThread())]);
    await pumpList(tester, desk: desk, initialOpen: 'local/t-2');
    expect(
      find.textContaining('Use the names from the printed set.'),
      findsOneWidget,
    );
    await tester.tap(find.widgetWithText(Btn, 'Send again'));
    await tester.pump();
    expect(desk.resends, 1);
    expect(find.text('Open the thread'), findsOneWidget);
  });

  testWidgets('a refused Send again says why under the buttons', (
    tester,
  ) async {
    final desk = TalkAnswerDesk(
      rows: [_row(talkListFailedThread())],
      resendWords: 'Threads are not available on this host.',
    );
    await pumpList(tester, desk: desk, initialOpen: 'local/t-2');
    await tester.tap(find.widgetWithText(Btn, 'Send again'));
    await tester.pump();
    expect(desk.resends, 1);
    expect(
      find.text('Threads are not available on this host.'),
      findsOneWidget,
    );
    expect(
      styleOf(tester, 'Threads are not available on this host.').color,
      tokens().err,
    );
  });

  testWidgets('Read the plans opens the thread and approves nothing', (
    tester,
  ) async {
    final sent = <_Answered>[];
    final desk = TalkAnswerDesk(rows: [_row(talkListPlansThread())]);
    final opened = await pumpList(
      tester,
      desk: desk,
      initialOpen: 'local/t-3',
      onAnswer: (a, action, {reply, answers}) =>
          sent.add(_Answered(a, action, reply: reply, answers: answers)),
    );
    expect(find.widgetWithText(Btn, 'Send again'), findsNothing);
    await tester.tap(find.widgetWithText(Btn, 'Read the plans'));
    expect(opened, [Place.talk(host: 'local', id: 't-3')]);
    expect(sent, isEmpty);
    expect(desk.resends, 0);
  });

  testWidgets('a question that takes several choices opens the thread', (
    tester,
  ) async {
    final sent = <_Answered>[];
    final desk = TalkAnswerDesk(rows: [_row(talkAskingThread())]);
    final opened = await pumpList(
      tester,
      desk: desk,
      asks: [talkListQuestionAsk(multi: true)],
      onAnswer: (a, action, {reply, answers}) =>
          sent.add(_Answered(a, action, reply: reply, answers: answers)),
    );
    await tester.tap(_arrow());
    await tester.pump();
    expect(find.text('Yes, all of them'), findsNothing);
    await tester.tap(find.widgetWithText(Btn, 'Open the thread'));
    expect(opened, [Place.talk(host: 'local', id: 't-1')]);
    expect(sent, isEmpty);
  });

  testWidgets('a refusal clears when another message fails', (tester) async {
    final threads = <TalkEntry>[_row(talkListFailedThread())];
    late StateSetter rebuild;
    final desk = TalkAnswerDesk(
      rows: threads,
      resendWords: 'Threads are not available on this host.',
    );
    final opened = <Place>[];
    await pumpKit(
      tester,
      StatefulBuilder(
        builder: (context, setState) {
          rebuild = setState;
          return SizedBox(
            width: 1440 - 32,
            height: 900 - 32,
            child: SplitFrame(
              list: TalkList(
                desk: desk,
                place: const Place.talk(),
                now: talkNow,
                watchHost: 'local',
                initialOpen: 'local/t-2',
                onOpen: opened.add,
              ),
              page: const SizedBox.shrink(),
            ),
          );
        },
      ),
      width: 1440,
      height: 900,
    );
    await tester.pump();
    await tester.tap(find.widgetWithText(Btn, 'Send again'));
    await tester.pump();
    expect(
      find.text('Threads are not available on this host.'),
      findsOneWidget,
    );

    rebuild(
      () => threads[0] = _row(
        talkListFailedThread(text: 'Use the names from the second set.'),
      ),
    );
    await tester.pump();
    expect(find.text('Threads are not available on this host.'), findsNothing);
    expect(
      find.textContaining('Use the names from the second set.'),
      findsOneWidget,
    );
  });

  testWidgets('one row is open at a time', (tester) async {
    final desk = TalkAnswerDesk(
      rows: [
        _row(talkAskingThread()),
        _row(talkListPlansThread(id: 't-3', session: 's-3')),
      ],
    );
    await pumpList(
      tester,
      desk: desk,
      asks: [talkListQuestionAsk()],
      onAnswer: (_, _, {reply, answers}) {},
    );
    await tester.tap(_arrow().first);
    await tester.pump();
    expect(find.text('Yes, all of them'), findsOneWidget);
    expect(find.text('Read the plans'), findsNothing);

    await tester.tap(_arrow().first);
    await tester.pump();
    expect(find.text('Yes, all of them'), findsNothing);
    expect(find.text('Read the plans'), findsOneWidget);
  });

  testWidgets('a row closes when its ask is answered elsewhere', (
    tester,
  ) async {
    var asks = [talkListQuestionAsk()];
    late StateSetter rebuild;
    final desk = TalkAnswerDesk(rows: [_row(talkAskingThread())]);
    await pumpKit(
      tester,
      StatefulBuilder(
        builder: (context, setState) {
          rebuild = setState;
          return SizedBox(
            width: 1440 - 32,
            height: 900 - 32,
            child: SplitFrame(
              list: TalkList(
                desk: desk,
                place: const Place.talk(),
                now: talkNow,
                watchHost: 'local',
                asks: asks,
                onAnswer: (_, _, {reply, answers}) {},
                onOpen: (_) {},
              ),
              page: const SizedBox.shrink(),
            ),
          );
        },
      ),
      width: 1440,
      height: 900,
    );
    await tester.pump();
    await tester.tap(_arrow());
    await tester.pump();
    expect(find.text('Yes, all of them'), findsOneWidget);

    rebuild(() => asks = const []);
    await tester.pump();
    expect(find.text('Yes, all of them'), findsNothing);
    expect(_arrow(open: true), findsNothing);
    expect(_arrow(), findsNothing);
  });

  testWidgets('two hosts with the same thread id answer their own asks', (
    tester,
  ) async {
    final sent = <_Answered>[];
    final localAsk = talkListQuestionAsk(
      host: 'local',
      id: 'q-local',
      question: 'Local question?',
      options: const ['Local yes'],
    );
    final otherAsk = talkListQuestionAsk(
      host: 'other',
      id: 'q-other',
      question: 'Other question?',
      options: const ['Other yes'],
    );
    final desk = TalkAnswerDesk(
      rows: [
        _row(
          talkAskingThread(id: 't-1', session: 's-1'),
          host: 'local',
        ),
        _row(
          talkAskingThread(id: 't-1', session: 's-1'),
          host: 'other',
        ),
      ],
      store: TalkTwoHostStore(),
    );
    await pumpList(
      tester,
      desk: desk,
      asks: [localAsk, otherAsk],
      onAnswer: (a, action, {reply, answers}) =>
          sent.add(_Answered(a, action, reply: reply, answers: answers)),
    );
    expect(_arrow(), findsNWidgets(2));

    await tester.tap(_arrow().first);
    await tester.pump();
    expect(find.text('Local yes'), findsOneWidget);
    expect(find.text('Other yes'), findsNothing);

    await tester.tap(find.widgetWithText(Btn, 'Local yes'));
    expect(sent, hasLength(1));
    expect(sent.single.ask, same(localAsk));
    expect(sent.single.ask.host, 'local');

    // Closing it and opening the other host's row shows that host's question.
    await tester.tap(_arrow(open: true));
    await tester.pump();
    await tester.tap(_arrow().last);
    await tester.pump();
    expect(find.text('Other yes'), findsOneWidget);
    expect(find.text('Local yes'), findsNothing);
  });
}
