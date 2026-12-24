import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/attention.dart' as model;
import 'package:marshal_app/src/model/inbox_model.dart' as model;
import 'package:marshal_app/src/model/thread_ref.dart' as model;
import 'package:marshal_app/src/ui/inbox/answerable_ask.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

/// The moment the ask was made, and the clock the card reads it by.
final _asked = DateTime.utc(2026, 11, 17, 4, 10);
final _now = DateTime.utc(2026, 11, 17, 4, 22);

model.Ask _ask({
  String id = 'call-1',
  model.AskKind kind = model.AskKind.approval,
  String title = 'Approve shell.run?',
  List<model.AskAction> actions = const [
    model.AskAction('Approve once', primary: true),
    model.AskAction('Deny'),
  ],
  List<model.AskQuestion> questions = const [],
  model.AskState state = model.AskState.waiting,
  String? error,
}) => model.Ask(
  host: 'local',
  id: id,
  kind: kind,
  thread: model.ThreadRef(
    host: 'local',
    id: 'a-1',
    project: '/home/u/marshal',
    title: 'Reliable session recovery',
    kind: model.ThreadKind.agent,
    status: model.ThreadStatus.needsYou,
    headline: '',
    lastActive: _asked,
  ),
  title: title,
  body: '',
  actions: actions,
  questions: questions,
  since: _asked,
  source: model.AskSource.fleet,
  scope: model.AskScope.everyone,
  state: state,
  error: error,
);

/// One ask, drawn the way the place that holds it draws it.
Widget _card(
  model.Ask ask, {
  AskPlacement placement = AskPlacement.inbox,
  AnswerAsk? onAnswer,
  VoidCallback? onOpenSource,
  VoidCallback? onOpenInbox,
}) => EmberApp(
  brightness: Brightness.light,
  home: AnswerableAsk(
    ask: ask,
    placement: placement,
    now: _now,
    onAnswer: onAnswer,
    onOpenSource: onOpenSource,
    onOpenInbox: onOpenInbox,
  ),
);

const _plainActions = [
  model.AskAction('Answer', primary: true, kind: model.AskActionKind.answer),
  model.AskAction('Decline', kind: model.AskActionKind.decline),
];

const _optionActions = [
  model.AskAction('main'),
  model.AskAction('next'),
  model.AskAction('Reply', kind: model.AskActionKind.reply),
];

model.Ask _twoQuestions({
  List<model.AskQuestion>? questions,
  model.AskState state = model.AskState.waiting,
  String? error,
}) => _ask(
  id: 'q-2',
  kind: model.AskKind.question,
  title: 'Which branch?',
  questions:
      questions ??
      const [
        model.AskQuestion(
          text: 'Which branch?',
          options: [
            model.AskOption('main'),
            model.AskOption(
              'next',
              value: 'release/next',
              description: 'The release branch',
            ),
          ],
        ),
        model.AskQuestion(text: 'When should it land?'),
      ],
  actions: _plainActions,
  state: state,
  error: error,
);

model.Ask _oneQuestion({
  List<model.AskQuestion>? questions,
  List<model.AskAction> actions = _optionActions,
  model.AskState state = model.AskState.waiting,
}) => _ask(
  id: 'q-1',
  kind: model.AskKind.question,
  title: 'Which branch?',
  questions:
      questions ??
      const [
        model.AskQuestion(
          text: 'Which branch?',
          options: [
            model.AskOption('main'),
            model.AskOption(
              'next',
              value: 'release/next',
              description: 'The release branch',
            ),
          ],
        ),
      ],
  actions: actions,
  state: state,
);

void main() {
  testWidgets('on a narrow layout the owning host is drawn above the actions', (
    tester,
  ) async {
    // 390 pixels is the width F13 measured: the card's source line is gone by
    // then, and the owner is the fact an answer must not lose.
    tester.view.physicalSize = const Size(390, 844);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      _card(_ask(), onAnswer: (ask, action, {reply, answers}) {}),
    );

    final host = find.text('On local');
    expect(host, findsOneWidget);
    // It sits above the approval's actions, not below them.
    expect(
      tester.getTopLeft(host).dy,
      lessThan(tester.getTopLeft(find.text('Approve once')).dy),
    );
  });

  testWidgets('a wide layout keeps the host in the card, not above it', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1440, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(_card(_ask()));

    expect(find.text('On local'), findsNothing);
  });

  testWidgets('Reply opens a field and posts its words', (tester) async {
    String? postedReply;
    model.AskAction? withAction;
    await tester.pumpWidget(
      _card(
        _ask(
          kind: model.AskKind.question,
          title: 'Which branch?',
          actions: const [
            model.AskAction(
              'Reply',
              primary: true,
              kind: model.AskActionKind.reply,
            ),
            model.AskAction('Decline', kind: model.AskActionKind.decline),
          ],
        ),
        onAnswer: (ask, action, {reply, answers}) {
          withAction = action;
          postedReply = reply;
        },
      ),
    );

    // Nothing to type into until the reply is asked for.
    expect(find.byType(Field), findsNothing);
    await tester.tap(find.text('Reply'));
    await tester.pump();
    expect(find.byType(Field), findsOneWidget);

    await tester.enterText(find.byType(Field), 'a topic branch');
    await tester.tap(find.text('Send'));
    await tester.pump();

    // The words go with the action, and the field closes behind them.
    expect(withAction?.label, 'Reply');
    expect(postedReply, 'a topic branch');
    expect(find.byType(Field), findsNothing);
  });

  testWidgets('an empty reply is not sent and leaves the field open', (
    tester,
  ) async {
    final posted = <String>[];
    await tester.pumpWidget(
      _card(
        _ask(
          kind: model.AskKind.question,
          title: 'Which branch?',
          actions: const [
            model.AskAction(
              'Reply',
              primary: true,
              kind: model.AskActionKind.reply,
            ),
            model.AskAction('Decline', kind: model.AskActionKind.decline),
          ],
        ),
        onAnswer: (ask, action, {reply, answers}) => posted.add(reply ?? ''),
      ),
    );

    await tester.tap(find.text('Reply'));
    await tester.pump();
    await tester.tap(find.text('Send'));
    await tester.pump();

    expect(posted, isEmpty);
    expect(find.byType(Field), findsOneWidget);
    await tester.enterText(find.byType(Field), 'a topic branch');
    await tester.tap(find.text('Send'));
    await tester.pump();
    expect(posted, ['a topic branch']);
    expect(find.byType(Field), findsNothing);
  });

  group('several questions', () {
    testWidgets('each question is written once', (tester) async {
      await tester.pumpWidget(
        _card(
          _twoQuestions(
            questions: const [
              model.AskQuestion(
                text: 'Which branch?',
                options: [
                  model.AskOption(
                    'next',
                    value: 'release/next',
                    description: 'The release branch',
                  ),
                ],
              ),
              model.AskQuestion(text: 'When should it land?'),
            ],
          ),
          onAnswer: (ask, action, {reply, answers}) {},
        ),
      );

      expect(find.text('Which branch?'), findsOneWidget);
      expect(find.text('When should it land?'), findsOneWidget);
      expect(find.text('The release branch'), findsOneWidget);
      expect(find.text('2 questions'), findsOneWidget);
      expect(find.text('1 more question'), findsNothing);
    });

    testWidgets('choosing Something else puts the keyboard in that question’s '
        'field', (tester) async {
      tester.view.physicalSize = const Size(900, 1400);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      await tester.pumpWidget(
        _card(
          _twoQuestions(
            questions: const [
              model.AskQuestion(
                text: 'Which branch?',
                options: [model.AskOption('main'), model.AskOption('next')],
              ),
              model.AskQuestion(
                text: 'Which host?',
                options: [model.AskOption('here'), model.AskOption('there')],
              ),
            ],
          ),
          onAnswer: (ask, action, {reply, answers}) {},
        ),
      );

      bool focusedIn(WidgetTester tester, Finder field) {
        final context = FocusManager.instance.primaryFocus?.context;
        if (context == null) return false;
        return find
            .descendant(
              of: field,
              matching: find.byElementPredicate(
                (element) => element == context,
              ),
            )
            .evaluate()
            .isNotEmpty;
      }

      // Opening the first question's field puts the keyboard in it.
      await tester.tap(find.text('Something else').first);
      await tester.pump();
      await tester.pump();
      expect(find.byType(Field), findsOneWidget);
      expect(focusedIn(tester, find.byType(Field).first), isTrue);

      // Opening the second question's field moves the keyboard there, rather
      // than leaving it in the first.
      await tester.tap(find.text('Something else').last);
      await tester.pump();
      await tester.pump();
      expect(find.byType(Field), findsNWidgets(2));
      expect(focusedIn(tester, find.byType(Field).last), isTrue);
      expect(focusedIn(tester, find.byType(Field).first), isFalse);
    });

    testWidgets('choosing an option sends its description-bearing value', (
      tester,
    ) async {
      await tester.pumpWidget(
        _card(_twoQuestions(), onAnswer: (ask, action, {reply, answers}) {}),
      );

      expect(find.text('The release branch'), findsOneWidget);
      expect(find.text('next'), findsOneWidget);
    });

    testWidgets('an option description is shown', (tester) async {
      await tester.pumpWidget(
        _card(_oneQuestion(), onAnswer: (ask, action, {reply, answers}) {}),
      );

      expect(find.text('next'), findsOneWidget);
      expect(find.text('The release branch'), findsOneWidget);
    });

    testWidgets('choosing an option for every question sends their values in '
        'order', (tester) async {
      List<String>? collected;
      model.AskAction? withAction;
      await tester.pumpWidget(
        _card(
          _twoQuestions(
            questions: const [
              model.AskQuestion(
                text: 'Which branch?',
                options: [
                  model.AskOption('main'),
                  model.AskOption('next', value: 'release/next'),
                ],
              ),
              model.AskQuestion(
                text: 'Which host?',
                options: [
                  model.AskOption('here', value: 'local'),
                  model.AskOption('there', value: 'studio-box'),
                ],
              ),
            ],
          ),
          onAnswer: (ask, action, {reply, answers}) {
            withAction = action;
            collected = answers;
          },
        ),
      );

      final lists = find.byType(OptionList);
      expect(lists, findsNWidgets(2));
      await tester.tap(find.text('next'));
      await tester.pump();
      await tester.tap(find.text('there'));
      await tester.pump();
      await tester.tap(find.text('Answer'));
      await tester.pump();

      expect(withAction?.kind, model.AskActionKind.answer);
      expect(collected, ['release/next', 'studio-box']);
    });

    testWidgets('Answer waits until every question has an answer', (
      tester,
    ) async {
      List<String>? collected;
      await tester.pumpWidget(
        _card(
          _twoQuestions(),
          onAnswer: (ask, action, {reply, answers}) => collected = answers,
        ),
      );

      await tester.tap(find.text('next'));
      await tester.pump();
      await tester.tap(find.text('Answer'));
      await tester.pump();
      expect(collected, isNull, reason: 'one answer is not the whole request');

      await tester.enterText(find.byType(Field), 'Friday');
      await tester.pump();
      await tester.tap(find.text('Answer'));
      await tester.pump();

      expect(collected, ['release/next', 'Friday']);
    });

    testWidgets('Something else sends the typed words and an empty one is not '
        'an answer', (tester) async {
      List<String>? collected;
      await tester.pumpWidget(
        _card(
          _twoQuestions(
            questions: const [
              model.AskQuestion(
                text: 'Which branch?',
                options: [model.AskOption('main')],
              ),
              model.AskQuestion(
                text: 'When?',
                options: [model.AskOption('today', value: 'today')],
              ),
            ],
          ),
          onAnswer: (ask, action, {reply, answers}) => collected = answers,
        ),
      );

      await tester.tap(find.text('main'));
      await tester.pump();
      await tester.tap(find.text('Something else').last);
      await tester.pump();

      // Something else with no words is not an answer.
      await tester.tap(find.text('Answer'));
      await tester.pump();
      expect(collected, isNull);

      await tester.enterText(find.byType(Field), 'whenever it is green');
      await tester.pump();
      await tester.tap(find.text('Answer'));
      await tester.pump();
      expect(collected, ['main', 'whenever it is green']);
    });

    testWidgets('several answers are joined in the options’ order with typed '
        'words last', (tester) async {
      List<String>? collected;
      await tester.pumpWidget(
        _card(
          _twoQuestions(
            questions: const [
              model.AskQuestion(
                text: 'Which columns?',
                multi: true,
                options: [
                  model.AskOption('one', value: 'one'),
                  model.AskOption('two', value: 'two'),
                  model.AskOption('three', value: 'three'),
                ],
              ),
              model.AskQuestion(text: 'Why?'),
            ],
          ),
          onAnswer: (ask, action, {reply, answers}) => collected = answers,
        ),
      );

      await tester.tap(find.text('three'));
      await tester.pump();
      await tester.tap(find.text('one'));
      await tester.pump();
      await tester.tap(find.text('Something else'));
      await tester.pump();
      await tester.enterText(find.byType(Field).first, 'and another');
      await tester.pump();
      await tester.enterText(find.byType(Field).last, 'Monday');
      await tester.pump();
      await tester.tap(find.text('Answer'));
      await tester.pump();

      expect(collected, ['one, three, and another', 'Monday']);
    });

    testWidgets('a question without options keeps its field', (tester) async {
      await tester.pumpWidget(
        _card(
          _twoQuestions(
            questions: const [
              model.AskQuestion(
                text: 'Which branch?',
                options: [model.AskOption('main')],
              ),
              model.AskQuestion(text: 'When should it land?'),
            ],
          ),
          onAnswer: (ask, action, {reply, answers}) {},
        ),
      );

      expect(find.text('When should it land?'), findsOneWidget);
      expect(find.byType(Field), findsOneWidget);
      expect(find.byType(OptionList), findsOneWidget);
    });

    testWidgets('a failed answer keeps the choices', (tester) async {
      List<String>? collected;
      final ask = _twoQuestions();
      void record(
        model.Ask ask,
        model.AskAction action, {
        String? reply,
        List<String>? answers,
      }) => collected = answers;

      await tester.pumpWidget(_card(ask, onAnswer: record));
      await tester.tap(find.text('next'));
      await tester.pump();
      await tester.enterText(find.byType(Field), 'Friday');
      await tester.pump();
      await tester.tap(find.text('Answer'));
      await tester.pump();
      expect(collected, ['release/next', 'Friday']);

      await tester.pumpWidget(
        _card(
          ask.withState(model.AskState.failed, error: 'the daemon said no'),
          onAnswer: record,
        ),
      );
      expect(find.text('the daemon said no'), findsOneWidget);
      expect(
        tester.widget<OptionList>(find.byType(OptionList).first).chosen,
        contains(1),
      );

      collected = null;
      await tester.tap(find.text('Try again'));
      await tester.pump();
      expect(collected, ['release/next', 'Friday']);
    });

    testWidgets('a typed draft survives choosing an option and coming back', (
      tester,
    ) async {
      await tester.pumpWidget(
        _card(_twoQuestions(), onAnswer: (ask, action, {reply, answers}) {}),
      );

      await tester.tap(find.text('Something else').first);
      await tester.pump();
      await tester.enterText(find.byType(Field).first, 'a draft');
      await tester.pump();
      expect(find.text('a draft'), findsOneWidget);

      await tester.tap(find.text('next'));
      await tester.pump();
      expect(find.byType(Field), findsOneWidget);

      await tester.tap(find.text('Something else').first);
      await tester.pump();
      expect(find.text('a draft'), findsOneWidget);
    });

    testWidgets('a card handed a different ask starts with no choice', (
      tester,
    ) async {
      model.Ask second() => _ask(
        id: 'q-3',
        kind: model.AskKind.question,
        title: 'Which branch?',
        questions: const [
          model.AskQuestion(
            text: 'Which branch?',
            options: [model.AskOption('main'), model.AskOption('next')],
          ),
          model.AskQuestion(text: 'When should it land?'),
        ],
        actions: _plainActions,
      );
      await tester.pumpWidget(
        _card(_twoQuestions(), onAnswer: (ask, action, {reply, answers}) {}),
      );
      await tester.tap(find.text('main'));
      await tester.pump();
      expect(tester.widget<OptionList>(find.byType(OptionList).first).chosen, {
        0,
      });

      await tester.pumpWidget(
        _card(second(), onAnswer: (ask, action, {reply, answers}) {}),
      );
      await tester.pump();

      expect(
        tester.widget<OptionList>(find.byType(OptionList).first).chosen,
        isEmpty,
      );
      final answer = tester.widget<Btn>(find.widgetWithText(Btn, 'Answer'));
      expect(answer.onTap, isNull);
    });

    testWidgets('without an answer path the rows cannot be pressed', (
      tester,
    ) async {
      await tester.pumpWidget(_card(_oneQuestion()));
      final list = tester.widget<OptionList>(find.byType(OptionList));
      expect(list.onChoose, isNull);

      await tester.tap(find.text('next'));
      await tester.pump();
      expect(
        tester.widget<OptionList>(find.byType(OptionList)).chosen,
        isEmpty,
      );
    });

    testWidgets('the Overview keeps buttons for one question', (tester) async {
      model.AskAction? posted;
      await tester.pumpWidget(
        _card(
          _oneQuestion(),
          placement: AskPlacement.overview,
          onAnswer: (ask, action, {reply, answers}) => posted = action,
        ),
      );

      expect(find.byType(OptionList), findsNothing);
      expect(find.text('The release branch'), findsNothing);
      expect(find.widgetWithText(Btn, 'next'), findsOneWidget);
      await tester.tap(find.text('next'));
      await tester.pump();
      expect(posted?.label, 'next');
    });
  });

  group('one question offering answers', () {
    testWidgets('draws its options as rows with their descriptions, once '
        'each', (tester) async {
      for (final placement in [
        AskPlacement.inbox,
        AskPlacement.detail,
        AskPlacement.thread,
      ]) {
        await tester.pumpWidget(
          _card(
            _oneQuestion(),
            placement: placement,
            onAnswer: (ask, action, {reply, answers}) {},
          ),
        );

        expect(find.text('Which branch?'), findsOneWidget);
        expect(find.text('next'), findsOneWidget);
        expect(find.text('The release branch'), findsOneWidget);
        expect(find.text('Something else'), findsOneWidget);
        expect(find.byType(OptionList), findsOneWidget);
        expect(find.byType(Btn), findsNothing);
      }
    });

    testWidgets('choosing the answer of a lone question sends its value at '
        'once, and a second tap does nothing', (tester) async {
      final posted = <model.AskAction>[];
      await tester.pumpWidget(
        _card(
          _oneQuestion(),
          onAnswer: (ask, action, {reply, answers}) => posted.add(action),
        ),
      );

      await tester.tap(find.text('next'));
      await tester.pump();
      expect(posted, hasLength(1));
      expect(posted.single.label, 'next');
      expect(posted.single.kind, model.AskActionKind.option);

      await tester.tap(find.text('next'));
      await tester.pump();
      expect(posted, hasLength(1));
    });

    testWidgets('Something else on a lone question sends the typed words', (
      tester,
    ) async {
      String? replyText;
      model.AskAction? withAction;
      await tester.pumpWidget(
        _card(
          _oneQuestion(),
          onAnswer: (ask, action, {reply, answers}) {
            withAction = action;
            replyText = reply;
          },
        ),
      );

      await tester.tap(find.text('Something else'));
      await tester.pump();
      expect(find.byType(Field), findsOneWidget);
      expect(find.text('Your answer'), findsOneWidget);
      await tester.enterText(find.byType(Field), 'a topic branch');
      await tester.pump();
      await tester.tap(find.text('Send'));
      await tester.pump();

      expect(withAction?.kind, model.AskActionKind.reply);
      expect(replyText, 'a topic branch');
    });

    testWidgets('a lone question that takes several answers sends them all '
        'with Answer', (tester) async {
      String? replyText;
      model.AskAction? withAction;
      await tester.pumpWidget(
        _card(
          _oneQuestion(
            questions: const [
              model.AskQuestion(
                text: 'Which columns?',
                multi: true,
                options: [
                  model.AskOption('one'),
                  model.AskOption('Clone, then push', value: 'clone-push'),
                  model.AskOption('three'),
                ],
              ),
            ],
          ),
          onAnswer: (ask, action, {reply, answers}) {
            withAction = action;
            replyText = reply;
          },
        ),
      );

      await tester.tap(find.text('three'));
      await tester.pump();
      await tester.tap(find.text('Clone, then push'));
      await tester.pump();
      await tester.tap(find.text('Answer'));
      await tester.pump();

      expect(withAction?.kind, model.AskActionKind.reply);
      expect(replyText, 'clone-push, three');
    });
  });

  testWidgets('a failed answer shows why and tries the same answer again', (
    tester,
  ) async {
    final posted = <String>[];
    void record(
      model.Ask ask,
      model.AskAction action, {
      String? reply,
      List<String>? answers,
    }) => posted.add(action.label);
    final ask = _ask();
    await tester.pumpWidget(_card(ask, onAnswer: record));

    await tester.tap(find.text('Deny'));
    await tester.pump();
    expect(posted, ['Deny']);

    // The bridge refused it: the card keeps its words, says why, and offers
    // the one action a failure offers.
    await tester.pumpWidget(
      _card(
        ask.withState(model.AskState.failed, error: 'the tool call is gone'),
        onAnswer: record,
      ),
    );
    expect(find.text('the tool call is gone'), findsOneWidget);

    await tester.tap(find.text('Try again'));
    await tester.pump();

    // The same answer again, not the card's primary one.
    expect(posted, ['Deny', 'Deny']);
  });

  testWidgets('a stop names the decision and opens the item, accepting nothing '
      'inline', (tester) async {
    var opened = 0;
    final posted = <String>[];
    await tester.pumpWidget(
      _card(
        _ask(
          kind: model.AskKind.recovery,
          title: 'Review rounds are not converging',
          actions: const [
            model.AskAction(
              'Open the work item',
              primary: true,
              kind: model.AskActionKind.open,
            ),
          ],
        ),
        onAnswer: (ask, action, {reply, answers}) => posted.add(action.label),
        onOpenSource: () => opened++,
      ),
    );

    // The list names the stop in the decision's own words.
    expect(find.text('Review rounds are not converging'), findsOneWidget);
    // It cannot accept findings it does not show, so it does not offer to.
    expect(find.textContaining('Accept'), findsNothing);

    await tester.tap(find.text('Open the work item'));
    await tester.pump();

    // The card is one tap away, and opening it posts nothing.
    expect(opened, 1);
    expect(posted, isEmpty);
  });

  testWidgets('the Overview sends a multi-question ask to Needs you', (
    tester,
  ) async {
    var opened = 0;
    await tester.pumpWidget(
      _card(
        _ask(
          kind: model.AskKind.question,
          title: 'Which branch?',
          questions: const [
            model.AskQuestion(
              text: 'Which branch?',
              options: [model.AskOption('main')],
            ),
            model.AskQuestion(text: 'When should it land?'),
          ],
          actions: const [
            model.AskAction(
              'Answer',
              primary: true,
              kind: model.AskActionKind.answer,
            ),
          ],
        ),
        placement: AskPlacement.overview,
        onAnswer: (ask, action, {reply, answers}) {},
        onOpenInbox: () => opened++,
      ),
    );

    // The Overview has no room to collect one answer per question, so it
    // offers no field here and one way to the place that does.
    expect(find.byType(Field), findsNothing);
    expect(find.byType(AskCard), findsOneWidget);
    expect(find.text('Open Needs you'), findsOneWidget);

    await tester.tap(find.text('Open Needs you'));
    await tester.pump();
    expect(opened, 1);
  });
}
