import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/attention.dart';
import 'package:marshal_app/src/model/inbox_model.dart' as inbox;
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/thread_ref.dart' as model;
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/ui/inbox/answerable_ask.dart' show AnswerAsk;
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/thread/thread_screen.dart';

/// An agent stopped at its budget (agent control, decision 4): its thread
/// says why its next prompt would be refused, above the field it would be
/// typed in, and the same confirmation the Inbox's card offers comes first.
void main() {
  model.ThreadRef thread() => model.ThreadRef(
    host: 'local',
    id: 'a-1',
    project: '/home/u/marshal',
    title: 'Clean up the fixtures',
    kind: model.ThreadKind.agent,
    status: model.ThreadStatus.ready,
    headline: 'Removing the fixtures nobody reads',
    lastActive: DateTime.utc(2026, 11, 17, 4, 10),
  );

  StackSnapshot snapshot() => const StackSnapshot(
    sessionID: 'a-1',
    rev: 1,
    roots: ['step:1'],
    nodes: [
      WireNode(
        id: 'step:1',
        kind: 'step',
        step: WireStep(headline: 'Mapped the fixtures', startedAt: 1000),
      ),
    ],
  );

  /// The ask the Inbox raises for that agent, as its thread reads it.
  inbox.Ask budgetAsk() => inbox.Ask(
    host: 'local',
    id: inbox.budgetAskID('a-1'),
    kind: inbox.AskKind.budgetPaused,
    thread: thread(),
    title: 'Clean up the fixtures stopped at its budget',
    body: 'Spent \$2.40 of \$2.00 per agent.',
    actions: const [
      inbox.AskAction(
        'Continue past the budget',
        primary: true,
        kind: inbox.AskActionKind.overrideBudget,
      ),
    ],
    since: DateTime.utc(2026, 11, 17, 4, 5),
    source: AskSource.fleet,
    scope: AskScope.everyone,
  );

  Future<void> pump(
    WidgetTester tester,
    List<inbox.Ask> asks,
    AnswerAsk? onAnswer,
  ) async {
    tester.view.physicalSize = const Size(1200, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: ThreadScreen(
          thread: thread(),
          store: StackStore.seeded(snapshot()),
          view: ThreadViewState(),
          asks: asks,
          onAnswer: onAnswer,
        ),
      ),
    );
    await tester.pump();
  }

  testWidgets('the thread says why its prompt would be refused', (
    tester,
  ) async {
    await pump(tester, [budgetAsk()], (_, _, {reply, answers}) {});

    expect(find.text('Spent \$2.40 of \$2.00 per agent.'), findsOneWidget);
    expect(find.text('Continue past the budget'), findsOneWidget);
  });

  testWidgets('a thread whose agent is not paused says nothing', (
    tester,
  ) async {
    await pump(tester, const [], (_, _, {reply, answers}) {});

    expect(find.textContaining('per agent'), findsNothing);
    expect(find.text('Continue past the budget'), findsNothing);
  });

  testWidgets('continuing confirms, then overrides', (tester) async {
    final answered = <String>[];
    await pump(tester, [
      budgetAsk(),
    ], (ask, action, {reply, answers}) => answered.add(action.label));

    await tester.tap(find.text('Continue past the budget'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 300));

    // The confirmation states the spend, the cap, and how long it lasts.
    expect(find.text('Spent \$2.40 of \$2.00 per agent.'), findsWidgets);
    expect(
      find.text('This agent may spend past its cap until the daemon restarts.'),
      findsOneWidget,
    );

    await tester.tap(find.widgetWithText(Btn, 'Continue past the budget').last);
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 300));

    expect(answered, ['Continue past the budget']);
  });
}
