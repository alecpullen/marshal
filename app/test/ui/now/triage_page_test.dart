import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/attention.dart' show AskScope, AskSource;
import 'package:marshal_app/src/model/floor_model.dart'
    show FloorOrderSummary, buildFloorModel;
import 'package:marshal_app/src/model/inbox_model.dart' as inbox;
import 'package:marshal_app/src/model/now_model.dart';
import 'package:marshal_app/src/model/thread_ref.dart'
    show ThreadKind, ThreadRef, ThreadStatus;
import 'package:marshal_app/src/ui/factory/item_asks.dart';
import 'package:marshal_app/src/ui/kit/kit.dart' hide ThreadKind;
import 'package:marshal_app/src/ui/now/now_detail.dart';
import 'package:marshal_app/src/ui/now/now_place.dart';

import '../../model/support.dart';
import '../../support/screens.dart' show shellNow;

/// The triage deck's page (Studio R6, T1–T8): one card at a time on a phone,
/// with its answers in thumb reach.
void main() {
  ThreadRef threadOf(String id, {String title = 'Work item'}) => ThreadRef(
    host: 'local',
    id: id,
    project: '/home/u/alpha',
    title: title,
    kind: ThreadKind.workItem,
    status: ThreadStatus.needsYou,
    headline: '',
    lastActive: shellNow,
  );

  inbox.Ask askOf(
    String id, {
    String? title,
    String body = '',
    List<inbox.AskAction> actions = const [],
    List<inbox.AskQuestion> questions = const [],
    inbox.AskState state = inbox.AskState.waiting,
    String? error,
    ThreadRef? thread,
    Duration age = const Duration(minutes: 10),
  }) => inbox.Ask(
    host: 'local',
    id: id,
    kind: inbox.AskKind.question,
    thread: thread,
    title: title ?? 'Title of $id',
    body: body,
    actions: actions,
    questions: questions,
    since: shellNow.subtract(age),
    source: AskSource.factory,
    scope: AskScope.everyone,
    state: state,
    error: error,
  );

  inbox.Ask choiceAsk(
    String id, {
    String? title,
    inbox.AskState state = inbox.AskState.waiting,
    String? error,
    ThreadRef? thread,
  }) => askOf(
    id,
    title: title ?? 'Which branch should $id land on?',
    actions: const [
      inbox.AskAction('main', primary: true, kind: inbox.AskActionKind.option),
      inbox.AskAction('release', kind: inbox.AskActionKind.option),
      inbox.AskAction('Answer in words', kind: inbox.AskActionKind.reply),
    ],
    questions: const [
      inbox.AskQuestion(
        text: 'Which branch?',
        options: [inbox.AskOption('main'), inbox.AskOption('release')],
      ),
    ],
    state: state,
    error: error,
    thread: thread,
  );

  Future<void> pump(
    WidgetTester tester,
    Widget home, {
    double width = 390,
    double height = 844,
  }) async {
    tester.view.physicalSize = Size(width, height);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(EmberApp(brightness: Brightness.light, home: home));
    await tester.pump();
  }

  Widget place({
    required List<inbox.Ask> asks,
    List<FloorOrderSummary> orders = const [],
    Map<(String, String), FactoryItemStatus> statuses = const {},
    String? host,
    String? id,
    bool triage = false,
    VoidCallback? onTriage,
    ValueChanged<NowEntry>? onOpenFullPage,
    void Function(String host, String itemID)? onOpenItem,
    Widget? Function(String host, String itemID)? itemPageFor,
    NowAnswer? onAnswer,
    ValueChanged<NowEntry>? onSelect,
    NowItemAsks? itemAsksFor,
    VoidCallback? onClose,
  }) => NowPlace(
    asks: asks,
    orders: orders,
    statuses: statuses,
    now: shellNow,
    host: host,
    id: id,
    triage: triage,
    onTriage: onTriage,
    onSelect: onSelect,
    onAnswer: onAnswer,
    itemAsksFor: itemAsksFor,
    onOpenFullPage: onOpenFullPage,
    onOpenItem: onOpenItem,
    itemPageFor: itemPageFor,
    onClose: onClose,
  );

  testWidgets('the answers are in the lower half', (tester) async {
    await pump(tester, place(asks: [choiceAsk('q-1')], triage: true));
    final main = tester.getRect(
      find.ancestor(of: find.text('main'), matching: find.byType(Btn)),
    );
    expect(main.top, greaterThan(844 / 2));
    expect(find.text('Skip for now'), findsOneWidget);
  });

  testWidgets('skip for now shows the next card', (tester) async {
    await pump(
      tester,
      place(asks: [choiceAsk('q-1'), choiceAsk('q-2')], triage: true),
    );
    expect(find.text('Which branch should q-1 land on?'), findsOneWidget);
    await tester.tap(find.text('Skip for now'));
    await tester.pumpAndSettle();
    expect(find.text('Which branch should q-2 land on?'), findsOneWidget);
  });

  testWidgets('a swipe shows the next card and answers nothing', (
    tester,
  ) async {
    final posted = <String>[];
    await pump(
      tester,
      place(
        asks: [choiceAsk('q-1'), choiceAsk('q-2')],
        triage: true,
        onAnswer: (ask, action, {reply, answers}) async =>
            posted.add('${ask.id}:${action.label}'),
      ),
    );
    await tester.fling(find.byType(TriageCard), const Offset(-250, 0), 800);
    await tester.pumpAndSettle();
    expect(find.text('Which branch should q-2 land on?'), findsOneWidget);
    expect(posted, isEmpty);
  });

  testWidgets('full item and Back return to the same card', (tester) async {
    late StateSetter update;
    var full = false;
    await pump(
      tester,
      StatefulBuilder(
        builder: (context, setState) {
          update = setState;
          return Stack(
            children: [
              Offstage(
                offstage: full,
                child: place(
                  asks: [
                    choiceAsk('q-1', thread: threadOf('wo-1')),
                    choiceAsk('q-2', thread: threadOf('wo-2')),
                    choiceAsk('q-3', thread: threadOf('wo-3')),
                  ],
                  host: full ? null : 'local',
                  id: full ? null : 'q-2',
                  triage: true,
                  onOpenFullPage: (_) => setState(() => full = true),
                ),
              ),
              if (full)
                Align(
                  alignment: Alignment.topLeft,
                  child: Btn(
                    'Back from full',
                    onTap: () {
                      update(() => full = false);
                    },
                  ),
                ),
            ],
          );
        },
      ),
    );
    await tester.pumpAndSettle();
    expect(find.text('Which branch should q-2 land on?'), findsOneWidget);
    await tester.fling(find.byType(TriageCard), const Offset(-250, 0), 800);
    await tester.pumpAndSettle();
    expect(find.text('Which branch should q-3 land on?'), findsOneWidget);

    await tester.tap(find.text('Full item'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Back from full'));
    await tester.pumpAndSettle();
    expect(find.text('Which branch should q-3 land on?'), findsOneWidget);
  });

  testWidgets('a confirmation opens over the deck', (tester) async {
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
    final status = FactoryItemStatus(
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
    );
    final statuses = {('local', 'wo-rebase'): status};
    final floor = buildFloorModel(
      items: [(host: 'local', item: item)],
      independentAgents: const [],
      hosts: const [],
      needsYouCount: 0,
      readyPullCount: 0,
      statuses: statuses,
      now: shellNow,
    );
    await pump(
      tester,
      place(
        asks: const [],
        orders: floor.allOrders,
        statuses: statuses,
        triage: true,
        itemAsksFor: (view, {required command, error}) => ItemAsks(
          item: view,
          now: shellNow,
          conflict: error,
          onRetryWork: (choice) async => calls.add('retry:${choice.note}'),
          onReconcile: ({bool stopped = false}) async => calls.add('reconcile'),
        ),
      ),
    );
    await tester.tap(find.text('Retry'));
    await tester.pumpAndSettle();
    expect(calls, hasLength(1));
    expect(find.byType(Sheet), findsOneWidget);
  });

  testWidgets('an answered card stays, sending, until the stream drops it', (
    tester,
  ) async {
    late StateSetter update;
    var asks = [choiceAsk('q-1'), choiceAsk('q-2')];
    await pump(
      tester,
      StatefulBuilder(
        builder: (context, setState) {
          update = setState;
          return place(
            asks: asks,
            triage: true,
            onAnswer: (ask, action, {reply, answers}) async {
              setState(
                () => asks = [
                  asks.first.withState(inbox.AskState.sending),
                  asks[1],
                ],
              );
            },
          );
        },
      ),
    );
    await tester.tap(find.text('main'));
    await tester.pumpAndSettle();
    expect(find.text('Which branch should q-1 land on?'), findsOneWidget);
    expect(find.textContaining('sending'), findsOneWidget);

    update(() => asks = [asks[1]]);
    await tester.pumpAndSettle();
    expect(find.text('Which branch should q-2 land on?'), findsOneWidget);
  });

  testWidgets('a refusal is said on the card', (tester) async {
    late StateSetter update;
    var asks = [choiceAsk('q-1'), choiceAsk('q-2')];
    await pump(
      tester,
      StatefulBuilder(
        builder: (context, setState) {
          update = setState;
          return place(
            asks: asks,
            triage: true,
            onAnswer: (ask, action, {reply, answers}) async {
              setState(
                () => asks = [
                  ask.withState(
                    inbox.AskState.failed,
                    error: 'The host refused the answer.',
                  ),
                  asks[1],
                ],
              );
            },
          );
        },
      ),
    );
    await tester.tap(find.text('main'));
    await tester.pumpAndSettle();
    expect(find.text('Which branch should q-1 land on?'), findsOneWidget);
    expect(find.text('The host refused the answer.'), findsOneWidget);
    expect(update, isNotNull);
  });

  testWidgets('all clear at the end', (tester) async {
    late StateSetter update;
    var asks = [choiceAsk('q-1')];
    await pump(
      tester,
      StatefulBuilder(
        builder: (context, setState) {
          update = setState;
          return place(
            asks: asks,
            triage: true,
            onAnswer: (ask, action, {reply, answers}) async {
              setState(() => asks = []);
            },
          );
        },
      ),
    );
    await tester.tap(find.text('main'));
    await tester.pumpAndSettle();
    expect(find.text('All clear'), findsOneWidget);
    expect(find.text('Back to Now'), findsOneWidget);
    expect(update, isNotNull);
  });

  testWidgets('go through N opens the deck at the first card and does not '
      'fold the group', (tester) async {
    final ask = choiceAsk('q-1', title: 'First question');
    final second = choiceAsk('q-2', title: 'Second question');
    late StateSetter update;
    var triage = false;
    await pump(
      tester,
      StatefulBuilder(
        builder: (context, setState) {
          update = setState;
          return place(
            asks: [ask, second],
            triage: triage,
            onTriage: () => setState(() => triage = true),
          );
        },
      ),
    );
    expect(find.text('Go through 2'), findsOneWidget);
    await tester.tap(find.text('Go through 2'));
    await tester.pumpAndSettle();
    expect(triage, isTrue);
    expect(find.text('First question'), findsOneWidget);
    // The list's row is still built (only offstage), so the group did not fold.
    expect(find.text(second.title, skipOffstage: false), findsWidgets);
    expect(update, isNotNull);
  });

  testWidgets('a link to a held item opens its page', (tester) async {
    final json = factoryItem(
      id: 'wo-held',
      title: 'Held item',
      state: 'ready',
      updatedAt: shellNow.subtract(const Duration(hours: 2)),
    ).toJson();
    json['hold'] = {
      'id': 'hold-1',
      'state': 'in_force',
      'owner': {'kind': 'person', 'name': 'sam'},
      'reason': 'finishing by hand',
      'since': shellNow
          .subtract(const Duration(hours: 5))
          .toUtc()
          .toIso8601String(),
      'until': shellNow.add(const Duration(hours: 3)).toUtc().toIso8601String(),
      'head': '1a2b3c4d5e',
    };
    final item = FactoryItem.fromJson(json);
    final status = FactoryItemStatus(
      itemID: 'wo-held',
      cause: '',
      waitingOn: '',
      waitingSince: '',
      retryNeedsRounds: false,
      unpushed: 0,
      unpushedKnown: false,
      observedAt: shellNow.toIso8601String(),
    );
    final statuses = {('local', 'wo-held'): status};
    final floor = buildFloorModel(
      items: [(host: 'local', item: item)],
      independentAgents: const [],
      hosts: const [],
      needsYouCount: 0,
      readyPullCount: 1,
      statuses: statuses,
      now: shellNow,
    );
    final opened = <(String, String)>[];
    await pump(
      tester,
      place(
        asks: const [],
        orders: floor.allOrders,
        statuses: statuses,
        host: 'local',
        id: 'wo-held',
        triage: true,
        itemPageFor: (host, id) =>
            id == 'wo-held' ? const SizedBox.shrink() : null,
        onOpenItem: (host, id) => opened.add((host, id)),
      ),
    );
    await tester.pumpAndSettle();
    expect(opened, [('local', 'wo-held')]);
  });

  testWidgets('at 1440 a triage link selects the row', (tester) async {
    final ask = askOf(
      'q-1',
      title: 'A triage question',
      thread: threadOf('wo-1'),
    );
    await pump(
      tester,
      place(asks: [ask], host: 'local', id: 'wo-1', triage: true),
      width: 1440,
      height: 900,
    );
    await tester.pumpAndSettle();
    expect(find.byType(NowDetail), findsOneWidget);
    expect(find.text('A triage question'), findsWidgets);
  });
}
