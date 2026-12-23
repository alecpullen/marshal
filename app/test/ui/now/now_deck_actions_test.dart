import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/attention.dart' show AskScope, AskSource;
import 'package:marshal_app/src/model/floor_model.dart'
    show FloorOrderSummary, buildFloorModel;
import 'package:marshal_app/src/model/inbox_model.dart' as inbox;
import 'package:marshal_app/src/model/now_model.dart';
import 'package:marshal_app/src/ui/factory/item_asks.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/now/now_asks.dart';

import '../../model/support.dart';
import '../../support/screens.dart' show shellNow;

/// What a deck card offers (Studio R6, T5): the desk's actions for a card,
/// with the same answer paths the list and the pane use.
void main() {
  inbox.Ask ask(
    String id, {
    inbox.AskKind kind = inbox.AskKind.question,
    List<inbox.AskAction> actions = const [],
    List<inbox.AskQuestion> questions = const [],
    inbox.AskState state = inbox.AskState.waiting,
    String? error,
  }) => inbox.Ask(
    host: 'local',
    id: id,
    kind: kind,
    thread: null,
    title: 'Title of $id',
    body: 'Context for $id',
    actions: actions,
    questions: questions,
    since: shellNow.subtract(const Duration(minutes: 12)),
    source: AskSource.factory,
    scope: AskScope.everyone,
  ).withState(state, error: error);

  NowEntry entryFor(
    inbox.Ask? ask, {
    NowGroupKind kind = NowGroupKind.needsYou,
  }) => NowEntry(
    host: 'local',
    id: ask?.id ?? 'entry-1',
    kind: kind,
    title: 'Title',
    sentence: 'Sentence',
    ask: ask,
  );

  Future<void> pump(WidgetTester tester, Widget home) async {
    tester.view.physicalSize = const Size(390, 844);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(EmberApp(brightness: Brightness.light, home: home));
    await tester.pump();
  }

  testWidgets("a question's choices post through the ask's own answer", (
    tester,
  ) async {
    final posted = <String>[];
    final desk = NowAskDesk(onChanged: () {});
    addTearDown(desk.dispose);
    final a = ask(
      'q-1',
      actions: const [
        inbox.AskAction('release', kind: inbox.AskActionKind.option),
        inbox.AskAction(
          'main',
          primary: true,
          kind: inbox.AskActionKind.option,
        ),
      ],
      questions: const [
        inbox.AskQuestion(
          text: 'Which branch?',
          options: [inbox.AskOption('main'), inbox.AskOption('release')],
        ),
      ],
    );
    late BuildContext context;
    await pump(
      tester,
      Builder(
        builder: (c) {
          context = c;
          return const SizedBox();
        },
      ),
    );
    desk.configure(
      itemAsksFor: null,
      orders: const [],
      statuses: const {},
      asks: [a],
      now: shellNow,
      onAnswer: (ask, action, {reply, answers}) async =>
          posted.add('${ask.id}:${action.label}'),
    );

    final actions = desk.deckActions(context, entryFor(a));
    expect(actions.choices.map((c) => c.label), ['main', 'release']);
    expect(actions.words, isNull);
    actions.choices.first.onTap!();
    await tester.pump();
    expect(posted, ['q-1:main']);
  });

  testWidgets('answer in words opens the field and posts what was typed', (
    tester,
  ) async {
    String? sentReply;
    final desk = NowAskDesk(onChanged: () {});
    addTearDown(desk.dispose);
    final a = ask(
      'q-1',
      actions: const [
        inbox.AskAction('main', kind: inbox.AskActionKind.option),
        inbox.AskAction('Answer in words', kind: inbox.AskActionKind.reply),
      ],
      questions: const [inbox.AskQuestion(text: 'Which branch?', options: [])],
    );
    late BuildContext context;
    await pump(
      tester,
      Builder(
        builder: (c) {
          context = c;
          return const SizedBox();
        },
      ),
    );
    desk.configure(
      itemAsksFor: null,
      orders: const [],
      statuses: const {},
      asks: [a],
      now: shellNow,
      phone: context,
      onAnswer: (ask, action, {reply, answers}) async => sentReply = reply,
    );

    final actions = desk.deckActions(context, entryFor(a));
    expect(actions.choices.map((c) => c.label), ['main']);
    expect(actions.words, isNotNull);
    actions.words!();
    await tester.pumpAndSettle();

    expect(find.text('Your answer'), findsOneWidget);
    await tester.enterText(find.byType(EditableText), 'use feature branch');
    await tester.tap(find.text('Send'));
    await tester.pumpAndSettle();
    expect(sentReply, 'use feature branch');
  });

  testWidgets('a refused reply keeps the sheet and the words', (tester) async {
    final desk = NowAskDesk(onChanged: () {});
    addTearDown(desk.dispose);
    final a = ask(
      'q-1',
      actions: const [
        inbox.AskAction('main', kind: inbox.AskActionKind.option),
        inbox.AskAction('Answer in words', kind: inbox.AskActionKind.reply),
      ],
      questions: const [inbox.AskQuestion(text: 'Which branch?', options: [])],
    );
    var asks = [a];
    final replies = <String?>[];
    late BuildContext context;
    await pump(
      tester,
      StatefulBuilder(
        builder: (c, setState) {
          context = c;
          desk.configure(
            itemAsksFor: null,
            orders: const [],
            statuses: const {},
            asks: asks,
            now: shellNow,
            phone: c,
            onAnswer: (ask, action, {reply, answers}) async {
              replies.add(reply);
              setState(
                () => asks = [
                  ask.withState(
                    inbox.AskState.failed,
                    error: 'The host refused the answer.',
                  ),
                ],
              );
            },
          );
          return const SizedBox();
        },
      ),
    );

    final actions = desk.deckActions(context, entryFor(a));
    expect(actions.words, isNotNull);
    actions.words!();
    await tester.pumpAndSettle();

    await tester.enterText(find.byType(EditableText), 'use feature branch');
    await tester.tap(find.text('Send'));
    await tester.pump();
    await tester.pumpAndSettle();

    // The sheet stays with the bridge's reason, and Try again posts the words
    // that were typed.
    expect(find.text('The host refused the answer.'), findsOneWidget);
    await tester.tap(find.text('Try again'));
    await tester.pump();
    await tester.pumpAndSettle();
    expect(replies, ['use feature branch', 'use feature branch']);
    expect(find.text('The host refused the answer.'), findsOneWidget);
  });

  testWidgets('a several-question ask offers Answer alone', (tester) async {
    final desk = NowAskDesk(onChanged: () {});
    addTearDown(desk.dispose);
    final a = ask(
      'q-many',
      actions: const [
        inbox.AskAction(
          'Send answers',
          primary: true,
          kind: inbox.AskActionKind.answer,
        ),
        inbox.AskAction('Decline', kind: inbox.AskActionKind.decline),
      ],
      questions: const [
        inbox.AskQuestion(text: 'Which branch?', options: []),
        inbox.AskQuestion(text: 'Which base?', options: []),
      ],
    );
    late BuildContext context;
    await pump(
      tester,
      Builder(
        builder: (c) {
          context = c;
          return const SizedBox();
        },
      ),
    );
    desk.configure(
      itemAsksFor: null,
      orders: const [],
      statuses: const {},
      asks: [a],
      now: shellNow,
      phone: context,
    );

    final actions = desk.deckActions(context, entryFor(a));
    expect(actions.choices.map((c) => c.label), ['Answer']);
    expect(actions.choices.single.primary, isTrue);
    expect(actions.words, isNull);
  });

  group('a work item card', () {
    ({
      NowEntry entry,
      List<FactoryItem> items,
      List<FloorOrderSummary> orders,
      Map<(String, String), FactoryItemStatus> statuses,
    })
    fixture(FactoryItem item, {String? cause}) {
      final status = FactoryItemStatus(
        itemID: item.id,
        cause: cause ?? '',
        waitingOn: 'person',
        waitingSince: shellNow
            .subtract(const Duration(hours: 5))
            .toIso8601String(),
        retryNeedsRounds: false,
        unpushed: 0,
        unpushedKnown: false,
        observedAt: shellNow.toIso8601String(),
      );
      final statuses = {('local', item.id): status};
      final floor = buildFloorModel(
        items: [(host: 'local', item: item)],
        independentAgents: const [],
        hosts: const [],
        needsYouCount: 0,
        readyPullCount: 0,
        statuses: statuses,
        now: shellNow,
      );
      final order = floor.allOrders.single;
      final entry = nowEntryOfOrder(
        order,
        kind: (cause ?? '').isEmpty
            ? NowGroupKind.needsYou
            : NowGroupKind.stopped,
        sentence: 'sentence',
      );
      return (
        entry: entry,
        items: [item],
        orders: floor.allOrders,
        statuses: statuses,
      );
    }

    testWidgets("a stopped item's card offers its retry, primary first", (
      tester,
    ) async {
      final calls = <String>[];
      final item = factoryItem(
        id: 'wo-rebase',
        title: 'Restack after the rebase',
        state: 'needs_input',
        updatedAt: shellNow.subtract(const Duration(hours: 5)),
        decision: FactoryDecision(
          id: 'dec-1',
          kind: 'restack_conflict',
          question: '',
          reason: 'main moved 3 commits since the plan was approved',
          effectID: 'effect-1',
          createdAt: shellNow
              .subtract(const Duration(hours: 5))
              .toIso8601String(),
        ),
      );
      final f = fixture(item, cause: 'restack_conflict');
      final desk = NowAskDesk(onChanged: () {});
      addTearDown(desk.dispose);
      late BuildContext context;
      await pump(
        tester,
        Builder(
          builder: (c) {
            context = c;
            return const SizedBox();
          },
        ),
      );
      desk.configure(
        itemAsksFor: (view, {required command, error}) => ItemAsks(
          item: view,
          now: shellNow,
          conflict: error,
          onRetryWork: (choice) async => calls.add('retry:${choice.note}'),
          onReconcile: ({bool stopped = false}) async => calls.add('reconcile'),
        ),
        orders: f.orders,
        statuses: f.statuses,
        asks: const [],
        now: shellNow,
      );

      final actions = desk.deckActions(context, f.entry);
      expect(actions.choices, isNotEmpty);
      expect(actions.choices.first.primary, isTrue);
      expect(actions.choices.first.label, 'Retry');
      expect(actions.words, isNull);
      actions.choices.first.onTap!();
      await tester.pump();
      expect(calls, hasLength(1));
    });

    testWidgets('five actions become three and More choices', (tester) async {
      final item = factoryItem(
        id: 'wo-q',
        title: 'Choose a base',
        state: 'needs_input',
        updatedAt: shellNow.subtract(const Duration(hours: 2)),
        decision: FactoryDecision(
          id: 'dec-q',
          kind: 'question',
          question: 'Which base?',
          reason: '',
          effectID: 'effect-q',
          createdAt: shellNow
              .subtract(const Duration(hours: 2))
              .toIso8601String(),
          choices: const [
            FactoryChoice(label: 'main'),
            FactoryChoice(label: 'release'),
            FactoryChoice(label: 'feature'),
            FactoryChoice(label: 'old'),
            FactoryChoice(label: 'other'),
          ],
        ),
      );
      final f = fixture(item);
      final opened = <String>[];
      final desk = NowAskDesk(onChanged: () {});
      addTearDown(desk.dispose);
      late BuildContext context;
      await pump(
        tester,
        Builder(
          builder: (c) {
            context = c;
            return const SizedBox();
          },
        ),
      );
      desk.configure(
        itemAsksFor: (view, {required command, error}) =>
            ItemAsks(item: view, now: shellNow, conflict: error),
        orders: f.orders,
        statuses: f.statuses,
        asks: const [],
        now: shellNow,
        onOpenFullPage: (entry) => opened.add(entry.id),
      );

      final actions = desk.deckActions(context, f.entry);
      expect(actions.choices, hasLength(4));
      expect(actions.choices.last.label, 'More choices');
      expect(actions.words, isNull);
      actions.choices.last.onTap!();
      await tester.pump();
      expect(opened, ['wo-q']);
    });
  });

  testWidgets('a held item offers nothing', (tester) async {
    final desk = NowAskDesk(onChanged: () {});
    addTearDown(desk.dispose);
    final a = ask(
      'q-1',
      actions: const [
        inbox.AskAction('main', kind: inbox.AskActionKind.option),
      ],
    );
    late BuildContext context;
    await pump(
      tester,
      Builder(
        builder: (c) {
          context = c;
          return const SizedBox();
        },
      ),
    );
    desk.configure(
      itemAsksFor: null,
      orders: const [],
      statuses: const {},
      asks: [a],
      now: shellNow,
      phone: context,
    );

    final actions = desk.deckActions(
      context,
      entryFor(a, kind: NowGroupKind.held),
    );
    expect(actions.choices, isEmpty);
    expect(actions.words, isNull);
  });
}
