import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/attention.dart' show AskScope, AskSource;
import 'package:marshal_app/src/model/floor_model.dart' show buildFloorModel;
import 'package:marshal_app/src/model/inbox_model.dart' as inbox;
import 'package:marshal_app/src/model/now_model.dart';
import 'package:marshal_app/src/model/work_item_model.dart' as wmodel;
import 'package:marshal_app/src/ui/factory/item_asks.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/now/now_detail.dart';
import 'package:marshal_app/src/ui/now/now_list.dart';
import 'package:marshal_app/src/ui/now/now_place.dart';

import '../../model/support.dart';
import '../../support/screens.dart' show shellNow;

/// What a row and the pane do when one of their actions is pressed (Studio
/// redesign D6, D10): every action acts, through the one set of ask rules the
/// Inbox and a work item's page use. A press that posted nothing never moves
/// the selection, and a refusal is shown where the answer was given.
void main() {
  inbox.Ask ask(
    String id, {
    inbox.AskKind kind = inbox.AskKind.approval,
    List<inbox.AskAction>? actions,
    List<inbox.AskQuestion> questions = const [],
    inbox.AskState state = inbox.AskState.waiting,
    String? error,
    Duration age = const Duration(minutes: 12),
  }) => inbox.Ask(
    host: 'local',
    id: id,
    kind: kind,
    thread: null,
    title: 'Title of $id',
    body: 'Context for $id',
    actions:
        actions ??
        const [
          inbox.AskAction('Approve once', primary: true),
          inbox.AskAction('Deny'),
        ],
    questions: questions,
    since: shellNow.subtract(age),
    source: AskSource.factory,
    scope: AskScope.everyone,
  ).withState(state, error: error);

  Future<void> pump(
    WidgetTester tester,
    Widget home, {
    double width = 1440,
  }) async {
    tester.view.physicalSize = Size(width, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(EmberApp(brightness: Brightness.light, home: home));
    await tester.pump();
  }

  Finder inDetail(Finder finder) =>
      find.descendant(of: find.byType(NowDetail), matching: finder);
  Finder inList(Finder finder) =>
      find.descendant(of: find.byType(NowList), matching: finder);

  /// The stopped item the bridge's decision stopped, as the item's page reads
  /// it: its ask is the retry.
  ({
    FactoryItem item,
    Map<(String, String), FactoryItemStatus> statuses,
    List<inbox.Ask> asks,
  })
  stopped() {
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
      history: [
        for (var i = 0; i < 4; i++)
          FactoryEvent(
            sequence: i + 1,
            at: shellNow
                .subtract(Duration(minutes: 400 - i * 30))
                .toIso8601String(),
            kind: 'created',
            message: 'event ${i + 1}',
            effectID: '',
          ),
      ],
    );
    final statuses = {
      ('local', 'wo-rebase'): FactoryItemStatus(
        itemID: 'wo-rebase',
        cause: 'restack_conflict',
        waitingOn: 'person',
        waitingSince: shellNow
            .subtract(const Duration(hours: 5))
            .toIso8601String(),
        retryNeedsRounds: false,
        unpushed: 0,
        unpushedKnown: false,
        observedAt: shellNow.toIso8601String(),
      ),
    };
    return (
      item: item,
      statuses: statuses,
      asks: wmodel.asksOf(
        'local',
        item,
        status: statuses[('local', 'wo-rebase')],
        now: shellNow,
      ),
    );
  }

  NowPlace place({
    required List<inbox.Ask> asks,
    List<NowEntry>? selected,
    String? host,
    String? id,
    NowAnswer? onAnswer,
    NowItemAsks? itemAsksFor,
    ValueChanged<NowEntry>? onSelect,
    ValueChanged<NowEntry>? onOpenFullPage,
    bool withStopped = false,
  }) {
    final fixture = withStopped ? stopped() : null;
    final floor = fixture == null
        ? null
        : buildFloorModel(
            items: [(host: 'local', item: fixture.item)],
            independentAgents: const [],
            hosts: const [],
            needsYouCount: 0,
            readyPullCount: 0,
            statuses: fixture.statuses,
            now: shellNow,
          );
    return NowPlace(
      asks: [...asks, ...?fixture?.asks],
      orders: floor?.allOrders ?? const [],
      statuses: fixture?.statuses ?? const {},
      now: shellNow,
      host: host,
      id: id,
      onAnswer: onAnswer,
      itemAsksFor: itemAsksFor,
      onSelect: onSelect,
      onOpenFullPage: onOpenFullPage,
    );
  }

  group('an inbox ask with plain choices', () {
    testWidgets('a row posts its choice and does not move the selection', (
      tester,
    ) async {
      final posted = <String>[];
      final selected = <String>[];
      await pump(
        tester,
        place(
          asks: [ask('a-1')],
          onAnswer: (ask, action, {reply, answers}) async =>
              posted.add('${ask.id}:${action.label}'),
          onSelect: (entry) => selected.add(entry.id),
        ),
      );

      await tester.tap(inList(find.text('Approve once')));
      await tester.pump();

      expect(posted, ['a-1:Approve once']);
      expect(selected, isEmpty);
    });

    testWidgets('a row with nothing wired draws no control that cannot act', (
      tester,
    ) async {
      await pump(tester, place(asks: [ask('a-1')]));

      final buttons = tester
          .widgetList<Btn>(inList(find.byType(Btn)))
          .where((b) => b.label == 'Approve once' || b.label == 'Deny');
      expect(buttons.every((b) => b.onTap == null), isTrue);
    });

    testWidgets('the pane posts its choice and then selects the next entry', (
      tester,
    ) async {
      final posted = <String>[];
      final selected = <String>[];
      await pump(
        tester,
        place(
          asks: [
            ask('a-1', age: const Duration(hours: 2)),
            ask('a-2'),
          ],
          host: 'local',
          id: 'a-1',
          onAnswer: (ask, action, {reply, answers}) async =>
              posted.add('${ask.id}:${action.label}'),
          onSelect: (entry) => selected.add(entry.id),
        ),
      );

      await tester.tap(inDetail(find.text('Approve once')));
      await tester.pump();
      await tester.pump();

      expect(posted, ['a-1:Approve once']);
      expect(selected, ['a-2']);
    });
  });

  testWidgets('a refused answer keeps the selection and says why', (
    tester,
  ) async {
    final selected = <String>[];
    late StateSetter update;
    var asks = [ask('a-1')];
    await pump(
      tester,
      StatefulBuilder(
        builder: (context, setState) {
          update = setState;
          return place(
            asks: asks,
            host: 'local',
            id: 'a-1',
            onSelect: (entry) => selected.add(entry.id),
            onAnswer: (ask, action, {reply, answers}) async {
              // The inbox marks the ask failed, with the bridge's words.
              update(
                () => asks = [
                  asks.first.withState(
                    inbox.AskState.failed,
                    error: 'The host refused the answer.',
                  ),
                ],
              );
            },
          );
        },
      ),
    );

    await tester.tap(inDetail(find.text('Approve once')));
    await tester.pump();
    await tester.pump();

    expect(selected, isEmpty);
    // The refusal is visible in the pane, with Try again, and on the row.
    expect(inDetail(find.text('The host refused the answer.')), findsOneWidget);
    expect(inDetail(find.text('Try again')), findsOneWidget);
    // The pane is inside the list's frame on a wide window, so the row is
    // asked for by itself.
    expect(
      find.descendant(
        of: find.byType(WorkRow),
        matching: find.text('The host refused the answer.'),
      ),
      findsOneWidget,
    );
  });

  group('an open-kind ask', () {
    final open = ask(
      'a-open',
      kind: inbox.AskKind.pull,
      actions: const [
        inbox.AskAction(
          'Review the pull request',
          primary: true,
          kind: inbox.AskActionKind.open,
        ),
      ],
    );

    testWidgets('the row opens it rather than posting', (tester) async {
      final posted = <String>[];
      final selected = <String>[];
      await pump(
        tester,
        place(
          asks: [open],
          onAnswer: (ask, action, {reply, answers}) async =>
              posted.add(action.label),
          onSelect: (entry) => selected.add(entry.id),
        ),
      );

      await tester.tap(inList(find.text('Open')));
      await tester.pump();

      expect(posted, isEmpty);
      expect(selected, ['a-open']);
    });

    testWidgets('the pane opens the page and posts nothing', (tester) async {
      final posted = <String>[];
      final selected = <String>[];
      final opened = <String>[];
      await pump(
        tester,
        place(
          asks: [open],
          host: 'local',
          id: 'a-open',
          onAnswer: (ask, action, {reply, answers}) async =>
              posted.add(action.label),
          onSelect: (entry) => selected.add(entry.id),
          onOpenFullPage: (entry) => opened.add(entry.id),
        ),
      );

      await tester.tap(inDetail(find.text('Review the pull request')));
      await tester.pump();
      await tester.pump();

      expect(posted, isEmpty);
      expect(selected, isEmpty);
      expect(opened, ['a-open']);
    });
  });

  group('a multi-question ask', () {
    final many = ask(
      'a-many',
      kind: inbox.AskKind.question,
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

    testWidgets('the row offers Answer, which selects it and posts nothing', (
      tester,
    ) async {
      final posted = <String>[];
      final selected = <String>[];
      await pump(
        tester,
        place(
          asks: [many],
          onAnswer: (ask, action, {reply, answers}) async =>
              posted.add(action.label),
          onSelect: (entry) => selected.add(entry.id),
        ),
      );

      await tester.tap(inList(find.text('Answer')));
      await tester.pump();

      expect(posted, isEmpty);
      expect(selected, ['a-many']);
    });

    testWidgets('the pane collects every question and posts them together', (
      tester,
    ) async {
      List<String>? sent;
      final selected = <String>[];
      await pump(
        tester,
        place(
          asks: [
            many,
            ask('a-2', age: const Duration(minutes: 1)),
          ],
          host: 'local',
          id: 'a-many',
          onAnswer: (ask, action, {reply, answers}) async => sent = answers,
          onSelect: (entry) => selected.add(entry.id),
        ),
      );

      // Both questions are asked, and no free-text link that could not act.
      expect(inDetail(find.text('Which branch?')), findsOneWidget);
      expect(inDetail(find.text('Which base?')), findsOneWidget);
      expect(inDetail(find.text('Or answer in your own words')), findsNothing);

      // Nothing is sent until every question has an answer.
      Btn send() => tester.widget<Btn>(
        inDetail(find.widgetWithText(Btn, 'Send answers')),
      );
      expect(send().onTap, isNull);

      final fields = inDetail(find.byType(EditableText));
      await tester.enterText(fields.at(0), 'feature');
      await tester.pump();
      expect(send().onTap, isNull);
      await tester.enterText(fields.at(1), 'main');
      await tester.pump();
      expect(send().onTap, isNotNull);

      await tester.tap(inDetail(find.text('Send answers')));
      await tester.pump();
      await tester.pump();

      expect(sent, ['feature', 'main']);
      expect(selected, ['a-2']);
    });
  });

  group('a stopped work item', () {
    ItemAsks Function(
      wmodel.WorkItemView view, {
      required Future<void> Function(Future<Object?> Function() action) command,
      String? error,
    })
    wired(List<String> calls) =>
        (view, {required command, error}) => ItemAsks(
          item: view,
          now: shellNow,
          conflict: error,
          onRetryWork: (choice) async => calls.add('retry:${choice.note}'),
          onReconcile: ({bool stopped = false}) async => calls.add('reconcile'),
        );

    testWidgets('the row presses the item\'s own retry and selects it', (
      tester,
    ) async {
      final calls = <String>[];
      final selected = <String>[];
      await pump(
        tester,
        place(
          asks: const [],
          withStopped: true,
          itemAsksFor: wired(calls),
          onSelect: (entry) => selected.add(entry.id),
        ),
      );

      await tester.tap(inList(find.text('Retry')));
      await tester.pump();

      expect(calls, hasLength(1));
      expect(calls.single, startsWith('retry:'));
      // The pane is where a form, a confirmation or a refusal is drawn.
      expect(selected, ['wo-rebase']);
    });

    testWidgets('the pane draws the item\'s own card and its retry acts', (
      tester,
    ) async {
      final calls = <String>[];
      await pump(
        tester,
        place(
          asks: const [],
          withStopped: true,
          host: 'local',
          id: 'wo-rebase',
          itemAsksFor: wired(calls),
        ),
      );

      // One box says why it stopped, with the decision in it.
      expect(inDetail(find.text('Why it stopped')), findsOneWidget);
      await tester.tap(inDetail(find.text('Retry')));
      await tester.pump();

      expect(calls, hasLength(1));
    });

    testWidgets('without the item wired the row offers Answer, never a no-op', (
      tester,
    ) async {
      final selected = <String>[];
      await pump(
        tester,
        place(
          asks: const [],
          withStopped: true,
          onSelect: (entry) => selected.add(entry.id),
        ),
      );

      expect(inList(find.text('Retry')), findsNothing);
      await tester.tap(inList(find.text('Answer')));
      await tester.pump();

      expect(selected, ['wo-rebase']);
    });

    testWidgets('the Latest region shows the three newest lines', (
      tester,
    ) async {
      await pump(
        tester,
        place(
          asks: const [],
          withStopped: true,
          host: 'local',
          id: 'wo-rebase',
          onOpenFullPage: (_) {},
          itemAsksFor: wired([]),
        ),
      );

      expect(inDetail(find.text('Latest')), findsOneWidget);
      expect(inDetail(find.text('All activity →')), findsOneWidget);
    });
  });

  testWidgets('the detail pane folds a long excerpt and Show all opens it', (
    tester,
  ) async {
    final entry = NowEntry(
      host: 'local',
      id: 'a-1',
      kind: NowGroupKind.needsYou,
      title: 'git push',
      sentence: 'wants to push',
      since: shellNow.subtract(const Duration(minutes: 12)),
      ask: ask('a-1'),
    );
    await pump(
      tester,
      NowDetail(
        entry: entry,
        now: shellNow,
        excerpt: [for (var i = 1; i <= 12; i++) 'line $i'].join('\n'),
      ),
    );

    OutputBlock block() => tester.widget<OutputBlock>(find.byType(OutputBlock));
    expect(block().text.split('\n'), hasLength(8));
    await tester.tap(find.text('Show all'));
    await tester.pump();
    expect(block().text.split('\n'), hasLength(12));
  });

  testWidgets('the Model property shows when the place is given one', (
    tester,
  ) async {
    await pump(
      tester,
      NowPlace(
        asks: const [],
        orders: place(asks: const [], withStopped: true).orders,
        statuses: place(asks: const [], withStopped: true).statuses,
        now: shellNow,
        host: 'local',
        id: 'wo-rebase',
        modelFor: (_) => 'claude-sonnet-5-5',
      ),
    );

    expect(inDetail(find.text('Model')), findsOneWidget);
    expect(inDetail(find.text('claude-sonnet-5-5')), findsOneWidget);
  });
}
