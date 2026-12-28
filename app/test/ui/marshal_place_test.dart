import 'dart:async';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/attention.dart';
import 'package:marshal_app/src/model/composer_model.dart';
import 'package:marshal_app/src/model/inbox_model.dart' as model;
import 'package:marshal_app/src/model/marshal_watch_model.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/thread_ref.dart';
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/ui/inbox/answerable_ask.dart'
    show AnswerAsk, AnswerableAsk;
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/marshal/first_use.dart';
import 'package:marshal_app/src/ui/marshal/marshal_place.dart';
import 'package:marshal_app/src/ui/marshal/update_block.dart';
import 'package:marshal_app/src/ui/marshal/watch_panel.dart';
import 'package:marshal_app/src/ui/thread/thread_composer.dart';

import '../support/marshal_screens.dart';

/// Marshal's page (marshal-always-on MA-4, tasks 2, 3 and 5): the conversation
/// reads as a briefing, a decision acts only when it may, and the panel shows
/// what Marshal is about and nothing else.
void main() {
  const wide = Size(1440, 900);
  const phone = Size(390, 900);

  /// What a pumped page did.
  Future<
    ({
      List<String> answered,
      List<String> sent,
      List<Place> opened,
      ThreadViewState view,
      MarshalWatchModel watch,
    })
  >
  pump(
    WidgetTester tester, {
    Size size = wide,
    MarshalHome? home,
    MarshalWatch? watch,
    Object? homeFailure,
    List<MarshalTurnFixture>? turns,
    List<model.Ask> asks = const [],
    AnswerAsk? onAnswer,
    bool empty = false,
    int others = 3,
    bool running = false,
    bool keepStore = false,
  }) async {
    tester.view.physicalSize = size;
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    // The running dots pulse for ever, so nothing would settle.
    tester.platformDispatcher.accessibilityFeaturesTestValue =
        const FakeAccessibilityFeatures(disableAnimations: true);
    addTearDown(tester.platformDispatcher.clearAccessibilityFeaturesTestValue);
    final answered = <String>[];
    final sent = <String>[];
    final opened = <Place>[];
    final view = ThreadViewState();
    final model = MarshalWatchModel.seeded(
      host: 'local',
      now: () => marshalNow,
      home: home ?? (homeFailure == null ? marshalHome() : null),
      watch: watch ?? (homeFailure == null ? marshalWatch() : null),
      homeFailure: homeFailure,
      routes: MarshalWatchRoutes(
        home: () async => home ?? marshalHome(),
        watch: () async => watch ?? marshalWatch(),
        answer: (decision, option) async => answered.add('$decision $option'),
        setPaused: (_) async {},
        drop: (_) async {},
      ),
      seenAt: marshalNow.subtract(const Duration(hours: 1)),
      conversationEmpty: empty,
      turnRunning: running,
      othersInNow: others,
      counts: (items: 12, running: 5, stopped: 0, queued: 10),
      names: marshalNames,
      pulls: const {689: 'i-settle'},
    );
    addTearDown(model.dispose);
    final store = marshalStore(
      empty
          ? const []
          : turns ??
                [
                  marshalTurn(
                    't-0',
                    'is 670 still stuck?',
                    const Duration(hours: 2),
                    'Yes. The fix is #689.',
                  ),
                  marshalTurn(
                    't-1',
                    '[marshal-update u-2]\nwhat the bridge sent',
                    const Duration(minutes: 4, seconds: 30),
                    'Two fixes finished.',
                  ),
                ],
    );
    addTearDown(store.dispose);
    final composer = ComposerModel(
      prompt: (text) async => sent.add(text),
      steer: (text) async => sent.add(text),
      cancel: () async {},
      setMode: (_) async {},
      access: () async => const AccessState(
        mode: 'act',
        auto: false,
        system: false,
        revision: 1,
      ),
      view: view,
    );
    addTearDown(composer.dispose);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: MarshalPlace(
          watch: model,
          host: 'local',
          now: marshalNow,
          store: homeFailure == null || keepStore ? store : null,
          view: view,
          composer: (consume) => ThreadComposer(
            model: composer,
            view: view,
            hint: marshalComposerHint,
            consume: consume,
          ),
          onOpen: opened.add,
          asks: asks,
          onAnswer: onAnswer,
          onRunAgain: (text) => unawaited(composer.send(text)),
        ),
      ),
    );
    for (var i = 0; i < 4; i++) {
      await tester.pump();
    }
    return (
      answered: answered,
      sent: sent,
      opened: opened,
      view: view,
      watch: model,
    );
  }

  Future<void> say(WidgetTester tester, String text) async {
    await tester.enterText(find.byType(EditableText), text);
    await tester.pump();
    await tester.tap(find.text('Send'));
    await tester.pump();
    await tester.pump();
  }

  Finder inPanel(Finder finder) =>
      find.descendant(of: find.byType(WatchPanel), matching: finder);

  group('the conversation', () {
    testWidgets('an update is Marshal’s, and a person’s words are theirs', (
      tester,
    ) async {
      await pump(tester);
      expect(find.byType(UpdateBlock), findsOneWidget);
      expect(find.textContaining('what the bridge sent'), findsNothing);
      expect(find.byType(TurnPrompt), findsOneWidget);
      expect(find.text('Since you were last here'), findsOneWidget);
    });

    testWidgets('a typed prefix is still the person’s message', (tester) async {
      await pump(
        tester,
        turns: [
          marshalTurn(
            't-0',
            '[marshal-update made-up] do it',
            const Duration(minutes: 9),
            'Do what?',
          ),
        ],
      );
      expect(find.byType(UpdateBlock), findsNothing);
      expect(
        find.descendant(
          of: find.byType(TurnPrompt),
          matching: find.textContaining('[marshal-update made-up]'),
        ),
        findsOneWidget,
      );
    });

    testWidgets('a decision’s button is pressed once, as the person', (
      tester,
    ) async {
      final page = await pump(tester);
      await tester.tap(find.widgetWithText(Btn, 'Merge #689'));
      await tester.pump();
      expect(page.answered, ['d-689 merge']);
    });

    testWidgets('reading the change opens it and answers nothing', (
      tester,
    ) async {
      final page = await pump(tester);
      await tester.tap(find.widgetWithText(Btn, 'Read the change'));
      await tester.pump();
      expect(page.answered, isEmpty);
      expect(page.opened, [Place.floorWithItem('local', 'i-settle')]);
    });

    testWidgets('a settled or lapsed decision is one line with no button', (
      tester,
    ) async {
      await pump(
        tester,
        watch: marshalWatch(
          decisions: [
            marshalDecision(
              status: MarshalDecisionStatus.marshalDecisionSuperseded,
              detail: '#688 went back to draft',
            ),
          ],
        ),
      );
      expect(
        find.textContaining('Superseded: #688 went back to draft'),
        findsOneWidget,
      );
      expect(find.byType(AskCard), findsNothing);
      expect(find.widgetWithText(Btn, 'Merge #689'), findsNothing);
    });

    testWidgets('yes answers the last question, and anything else is sent', (
      tester,
    ) async {
      final page = await pump(tester);
      await say(tester, 'Yes');
      expect(page.answered, ['d-689 merge']);
      expect(page.sent, isEmpty);
      expect(page.view.draft, isEmpty);

      await say(tester, 'and then the other one');
      expect(page.answered, hasLength(1));
      expect(page.sent, ['and then the other one']);
    });

    testWidgets('yes is sent as words when two questions are open', (
      tester,
    ) async {
      final page = await pump(
        tester,
        watch: marshalWatch(
          decisions: [
            marshalDecision(),
            marshalDecision(id: 'd-2', question: 'Stop #670?'),
          ],
        ),
      );
      await say(tester, 'yes');
      expect(page.answered, isEmpty);
      expect(page.sent, ['yes']);
    });

    testWidgets('a decision that scrolled away has a way back', (tester) async {
      await pump(
        tester,
        watch: marshalWatch(
          decisions: [marshalDecision(age: const Duration(minutes: 118))],
        ),
        turns: [
          marshalTurn('t-0', 'hello', const Duration(hours: 2), 'Hello.'),
          for (var i = 0; i < 12; i++)
            marshalTurn(
              't-more$i',
              'question $i',
              Duration(minutes: 60 - i),
              'An answer that takes a line or two of the conversation. ' * 4,
            ),
        ],
      );
      expect(find.text('1 decision waiting'), findsOneWidget);
      await tester.tap(find.text('1 decision waiting'));
      await tester.pumpAndSettle();
      expect(find.byType(AskCard).hitTestable(), findsOneWidget);
      expect(find.text('1 decision waiting'), findsNothing);
    });
  });

  group('first use', () {
    final nothing = marshalWatch(
      decisions: const [],
      commitments: const [],
      actions: const [],
      updates: const [],
    );

    testWidgets('a starter fills the composer and sends nothing', (
      tester,
    ) async {
      final page = await pump(tester, watch: nothing, empty: true);
      expect(find.byType(MarshalFirstUse), findsOneWidget);
      await tester.tap(find.text('What needs me?'));
      await tester.pump();
      expect(page.view.draft, 'What needs me?');
      expect(page.sent, isEmpty);
    });
  });

  group('the panel', () {
    testWidgets('has three sections, in order', (tester) async {
      await pump(tester);
      double top(String label) => tester
          .getTopLeft(
            inPanel(
              find.byWidgetPredicate((w) => w is Label && w.text == label),
            ),
          )
          .dy;
      expect(top('Needs your call'), lessThan(top('Watching')));
      expect(top('Watching'), lessThan(top('Did on its own')));
      expect(inPanel(find.text('3 more need you in Now')), findsOneWidget);
      expect(inPanel(find.byType(Tabs)), findsNothing);
      expect(
        tester.getTopLeft(inPanel(find.text('Factory'))).dy,
        lessThan(
          tester.getTopLeft(inPanel(find.text('Get #670 moving again'))).dy,
        ),
      );
    });

    testWidgets('leaves out a section with nothing in it', (tester) async {
      await pump(
        tester,
        watch: marshalWatch(decisions: const [], actions: const []),
      );
      expect(inPanel(find.text('Needs your call')), findsNothing);
      expect(inPanel(find.text('Did on its own')), findsNothing);
      expect(inPanel(find.text('Watching')), findsOneWidget);
    });

    testWidgets('opens a commitment onto its goal and items', (tester) async {
      final page = await pump(tester);
      expect(find.text('Stop watching'), findsNothing);
      await tester.tap(find.text('Factory speed'));
      await tester.pumpAndSettle();
      expect(find.textContaining('under two seconds'), findsOneWidget);
      expect(find.text('Stop watching'), findsOneWidget);
      await tester.tap(inPanel(find.text('Journal patches')));
      await tester.pump();
      expect(page.opened, [Place.floorWithItem('local', 'i-journal')]);
    });

    testWidgets('is a sheet on a phone, behind one bar', (tester) async {
      await pump(tester, size: phone);
      expect(find.byType(WatchPanel), findsNothing);
      expect(
        find.textContaining(
          '1 needs your call · watching 4',
          findRichText: true,
        ),
        findsOneWidget,
      );
      await tester.tap(
        find.textContaining('1 needs your call', findRichText: true),
      );
      await tester.pumpAndSettle();
      expect(find.byType(WatchPanel), findsOneWidget);
      // The row leaves the sheet for the card it is about.
      await tester.tap(inPanel(find.text('Merge #689')));
      await tester.pumpAndSettle();
      expect(find.byType(WatchPanel), findsNothing);
      expect(find.byType(AskCard).hitTestable(), findsOneWidget);
    });

    testWidgets('a phone’s answers are stacked, the first one first, and tall '
        'enough', (tester) async {
      await pump(tester, size: phone);
      final merge = tester.getRect(find.widgetWithText(Btn, 'Merge #689'));
      final read = tester.getRect(find.widgetWithText(Btn, 'Read the change'));
      expect(merge.height, greaterThanOrEqualTo(Sizes.touch));
      expect(read.top, greaterThan(merge.bottom));
      expect(read.width, merge.width);
    });
  });

  group('a request waiting in the conversation', () {
    for (final (label, size) in [('wide', wide), ('phone', phone)]) {
      testWidgets('a confirmation is a card in the conversation ($label)', (
        tester,
      ) async {
        await pump(tester, size: size, asks: [marshalConfirmationAsk()]);
        expect(find.text('Retry Example with 2 more rounds'), findsOneWidget);
        expect(find.widgetWithText(Btn, 'Approve once'), findsOneWidget);
        expect(find.widgetWithText(Btn, 'Deny'), findsOneWidget);
      });
    }

    testWidgets('approving answers the ask', (tester) async {
      final ask = marshalConfirmationAsk();
      model.Ask? gotAsk;
      model.AskAction? gotAction;
      await pump(
        tester,
        asks: [ask],
        onAnswer: (a, action, {reply, answers}) {
          gotAsk = a;
          gotAction = action;
        },
      );
      await tester.tap(find.widgetWithText(Btn, 'Approve once'));
      await tester.pump();
      expect(gotAsk, same(ask));
      expect(gotAction?.label, 'Approve once');
      expect(gotAction?.primary, isTrue);
    });

    testWidgets('denying answers the ask', (tester) async {
      final ask = marshalConfirmationAsk();
      model.Ask? gotAsk;
      model.AskAction? gotAction;
      await pump(
        tester,
        asks: [ask],
        onAnswer: (a, action, {reply, answers}) {
          gotAsk = a;
          gotAction = action;
        },
      );
      await tester.tap(find.widgetWithText(Btn, 'Deny'));
      await tester.pump();
      expect(gotAsk, same(ask));
      expect(gotAction?.label, 'Deny');
      expect(gotAction?.primary, isFalse);
    });

    testWidgets('no ask draws no card', (tester) async {
      await pump(tester);
      expect(find.text('Approve once'), findsNothing);
      expect(find.text('Deny'), findsNothing);
      expect(find.byType(AnswerableAsk), findsNothing);
    });

    testWidgets('a question is answered in the conversation', (tester) async {
      final question = model.Ask(
        host: 'local',
        id: 'q-watch',
        sessionId: 'coord-primary',
        kind: model.AskKind.question,
        thread: watchRef(
          'local',
          'coord-primary',
          marshalNow.subtract(const Duration(minutes: 1)),
        ),
        title: 'Which branch?',
        body: '',
        actions: const [
          model.AskAction('main', kind: model.AskActionKind.option),
          model.AskAction('release', kind: model.AskActionKind.option),
          model.AskAction('Reply', kind: model.AskActionKind.reply),
        ],
        questions: const [
          model.AskQuestion(
            text: 'Which branch?',
            options: [model.AskOption('main'), model.AskOption('release')],
          ),
        ],
        since: marshalNow.subtract(const Duration(minutes: 1)),
        source: AskSource.fleet,
        scope: AskScope.everyone,
      );
      model.Ask? gotAsk;
      model.AskAction? gotAction;
      await pump(
        tester,
        asks: [question],
        onAnswer: (a, action, {reply, answers}) {
          gotAsk = a;
          gotAction = action;
        },
      );
      expect(find.text('Which branch?'), findsOneWidget);
      expect(find.text('main'), findsOneWidget);
      expect(find.text('release'), findsOneWidget);
      await tester.tap(find.text('main'));
      await tester.pump();
      expect(gotAsk, same(question));
      expect(gotAction?.label, 'main');
      expect(gotAction?.kind, model.AskActionKind.option);
    });
  });

  testWidgets('a daemon that cannot run Marshal says so, once', (tester) async {
    await pump(tester, homeFailure: BridgeFailure(501, 'not yet'));
    expect(
      find.text(
        "This daemon can't run Marshal yet. Update it, then try again.",
      ),
      findsOneWidget,
    );
    expect([
      for (final m in tester.widgetList<StateMessage>(
        find.byType(StateMessage),
      ))
        m.kind,
    ], isNot(contains(StateKind.error)));
    expect(find.byType(EditableText), findsNothing);
  });

  testWidgets('Run again posts the stopped turn and keeps the draft', (
    tester,
  ) async {
    final page = await pump(
      tester,
      turns: [
        marshalTurn(
          't-2',
          'what would it take to get everything merged tonight?',
          const Duration(minutes: 2),
          '',
          calls: [('read', 'the queue')],
          restarted: true,
        ),
      ],
    );
    await tester.enterText(find.byType(EditableText), 'Keep this draft');
    await tester.pump();
    expect(find.text('Stopped by a restart'), findsOneWidget);
    await tester.tap(find.widgetWithText(Btn, 'Run again'));
    await tester.pump();
    await tester.pump();
    expect(page.sent, ['what would it take to get everything merged tonight?']);
    expect(find.text('Keep this draft'), findsOneWidget);
    expect(page.view.draft, 'Keep this draft');
  });

  testWidgets('Factory watch says what it is doing while it works', (
    tester,
  ) async {
    await pump(tester, running: true);
    expect(find.byType(StatusLine), findsOneWidget);
    expect(
      find.descendant(
        of: find.byType(StatusLine),
        matching: find.text('Waiting for the model'),
      ),
      findsOneWidget,
    );
  });

  testWidgets('Factory watch says it is reconnecting after the host goes away '
      'mid-turn', (tester) async {
    await pump(
      tester,
      running: true,
      keepStore: true,
      homeFailure: BridgeFailure(503, 'the host is away'),
    );
    expect(find.byType(StatusLine), findsOneWidget);
    expect(
      find.descendant(
        of: find.byType(StatusLine),
        matching: find.text('Reconnecting. Marshal keeps working'),
      ),
      findsOneWidget,
    );
  });
}
