import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/marshal_cards.dart';
import 'package:marshal_app/src/model/marshal_supervisor.dart';
import 'package:marshal_app/src/model/marshal_work.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/model/work_item_model.dart' show Stage;
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/marshal/conversation_card.dart';
import 'package:marshal_app/src/ui/marshal/work_panel.dart';
import 'package:marshal_app/src/ui/thread/transcript.dart';

import '../support/kit.dart';
import 'thread/support.dart' show fixtureStore, transcriptFixture;

/// The conversation cards (supervisor design D1-D3, plan 08-conversation-cards
/// task 2): compact submission progress, PR/check and blocker cards drawn in
/// the shared transcript and the panel routes they open, and the optional
/// caller-supplied accessory that leaves every default caller unchanged.
void main() {
  final now = DateTime.utc(2026, 11, 17, 10);

  MarshalCard card({
    MarshalCardKind kind = MarshalCardKind.submission,
    MarshalCardEvidence evidence = MarshalCardEvidence.submissionLink,
    String nodeId = 'step:1',
    String title = 'Connect work cards',
    String state = 'approved',
    int approved = 1,
    int total = 9,
    String detail = '',
    String itemId = 'wo-1',
    String submissionId = 'sub-1',
    String pullId = '',
    String checkName = '',
    String workerSession = '',
    String workerRole = '',
    Place? source = const Place(PlaceKind.floor, id: 'wo-1', host: 'local'),
    Place? review = const Place(PlaceKind.pulls),
    bool current = true,
    DateTime? at,
  }) => MarshalCard(
    key: MarshalCardKey(
      taskId: 't-1',
      nodeId: nodeId,
      subject: '$itemId|$submissionId|$pullId|$checkName|$workerSession',
    ),
    kind: kind,
    evidence: evidence,
    title: title,
    state: state,
    approved: approved,
    total: total,
    detail: detail,
    host: 'alpha',
    instance: 'd-a',
    projectId: 'p-a',
    itemId: itemId,
    submissionId: submissionId,
    pullId: pullId,
    checkName: checkName,
    workerSession: workerSession,
    workerRole: workerRole,
    at: at ?? now.subtract(const Duration(minutes: 5)),
    source: source,
    review: review,
    current: current,
  );

  /// The transcript with the accessory wired to [cards].
  Future<void> pumpAccessory(
    WidgetTester tester, {
    required StackStore store,
    required ThreadViewState view,
    required MarshalCards cards,
    void Function(MarshalCard card)? onDiscuss,
    void Function(Place place)? onOpen,
  }) async {
    tester.view.physicalSize = const Size(900, 700);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    tester.platformDispatcher.accessibilityFeaturesTestValue =
        const FakeAccessibilityFeatures(disableAnimations: true);
    addTearDown(tester.platformDispatcher.clearAccessibilityFeaturesTestValue);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Transcript(
          store: store,
          view: view,
          now: now,
          accessory: (nodeId) {
            final at = cards.cardsAt(nodeId);
            if (at.isEmpty) return null;
            return ConversationCards(
              cards: at,
              now: now,
              onOpen: onOpen,
              onDiscuss: onDiscuss,
            );
          },
        ),
      ),
    );
    await tester.pumpAndSettle();
  }

  testWidgets('a submission card shows compact progress and its links', (
    tester,
  ) async {
    Place? source;
    Place? review;
    await pumpKit(
      tester,
      ConversationCard(
        card: card(
          source: const Place(PlaceKind.floor, id: 'wo-1', host: 'local'),
          review: const Place(PlaceKind.pulls),
        ),
        now: now,
        onOpen: (place) {
          if (place.kind == PlaceKind.floor) source = place;
          if (place.kind == PlaceKind.pulls) review = place;
        },
      ),
    );

    expect(find.text('Submission'), findsOneWidget);
    expect(find.text('Connect work cards'), findsOneWidget);
    expect(find.text('1 of 9 approved'), findsOneWidget);
    // The timestamp is the card's own observation time.
    expect(find.text('5m'), findsOneWidget);
    // Historical receipts say so; current state does not.
    expect(find.text('Earlier'), findsNothing);

    await tester.tap(find.text('Open'));
    await tester.tap(find.text('Review'));
    await tester.pump();
    expect(source, const Place(PlaceKind.floor, id: 'wo-1', host: 'local'));
    expect(review, const Place(PlaceKind.pulls));
  });

  testWidgets('a pull/check and a blocker card keep their own tone and words', (
    tester,
  ) async {
    await pumpKit(
      tester,
      Column(
        children: [
          ConversationCard(
            card: card(
              kind: MarshalCardKind.pull,
              nodeId: 'step:2',
              title: 'Fix the parser',
              checkName: 'unit',
              state: 'failing',
              approved: 0,
              total: 0,
              itemId: 'wo-2',
            ),
            now: now,
            onOpen: (_) {},
          ),
          ConversationCard(
            card: card(
              kind: MarshalCardKind.blocker,
              nodeId: 'step:3',
              title: 'Approve the drafts',
              state: 'draft',
              detail: 'you may not approve this project',
              approved: 0,
              total: 9,
              itemId: 'wo-3',
              evidence: MarshalCardEvidence.submitResult,
              current: false,
            ),
            now: now,
            onOpen: (_) {},
          ),
        ],
      ),
    );

    expect(find.text('Pull request'), findsOneWidget);
    expect(find.text('unit · failing'), findsOneWidget);
    expect(find.text('Blocked'), findsOneWidget);
    expect(find.text('you may not approve this project'), findsOneWidget);
    // A receipt is marked as earlier and never claims to be current state.
    expect(find.text('Earlier'), findsOneWidget);
    expect(find.textContaining('not what the item holds now'), findsOneWidget);
  });

  testWidgets('a worker card shows its role and session', (tester) async {
    await pumpKit(
      tester,
      ConversationCard(
        card: card(
          kind: MarshalCardKind.worker,
          nodeId: 'step:4',
          title: 'Implementer on wo-4',
          workerRole: 'implementer',
          workerSession: 'sess-1',
          state: 'implementing',
          approved: 0,
          total: 0,
          itemId: 'wo-4',
          source: const Place(PlaceKind.thread, id: 'sess-1', host: 'local'),
          review: const Place(PlaceKind.thread, id: 'sess-1', host: 'local'),
        ),
        now: now,
        onOpen: (_) {},
      ),
    );

    expect(find.text('Worker'), findsOneWidget);
    expect(find.text('implementer · implementing'), findsOneWidget);
    // Only the source link is drawn when the review is the same place.
    expect(find.text('Open'), findsOneWidget);
    expect(find.text('Review'), findsNothing);
  });

  testWidgets('Discuss adds one removable reference and sends nothing', (
    tester,
  ) async {
    var discussed = 0;
    var opened = 0;
    MarshalCard? received;
    await pumpKit(
      tester,
      ConversationCard(
        card: card(),
        now: now,
        onOpen: (_) => opened++,
        onDiscuss: (value) {
          discussed++;
          received = value;
        },
      ),
    );

    await tester.tap(find.text('Discuss'));
    await tester.pump();
    expect(discussed, 1);
    expect(received?.itemId, 'wo-1');
    // Choosing Discuss never taps Open or Review: nothing else is dispatched.
    expect(opened, 0);
    expect(find.text('Open'), findsOneWidget);
  });

  testWidgets('a card is drawn above the row its evidence names', (
    tester,
  ) async {
    final store = fixtureStore();
    final view = ThreadViewState()..density = Density.full;
    final cards = MarshalCards([
      card(nodeId: 'step:1'),
      card(
        kind: MarshalCardKind.blocker,
        nodeId: 'step:2',
        title: 'Waiting on a decision',
        detail: 'which branch should ship?',
        total: 0,
        approved: 0,
      ),
    ]);
    await pumpAccessory(tester, store: store, view: view, cards: cards);

    expect(find.text('Connect work cards'), findsOneWidget);
    expect(find.text('Waiting on a decision'), findsOneWidget);
    // A node with no evidence attached draws no card.
    expect(find.text('Blocked'), findsOneWidget);
    // The transcript's own rows are unchanged: each call still draws its own
    // row once, with no repeated tool text from the card beside it.
    expect(
      find.byType(ToolRow),
      findsNWidgets(3),
      reason: 'three steps, one tool row each',
    );
    expect(find.textContaining('Read file'), findsNothing);
    // No card is moved to a parent message: the prompt has no card above it
    // and the cards stay at their own nodes.
    final promptY = tester
        .getTopLeft(find.textContaining('Clean up the test'))
        .dy;
    final cardY = tester.getTopLeft(find.text('Connect work cards')).dy;
    expect(cardY, greaterThan(promptY));
    store.dispose();
    view.dispose();
  });

  testWidgets('folding a row keeps the card and the plain copy intact', (
    tester,
  ) async {
    final store = fixtureStore();
    final view = ThreadViewState()..density = Density.full;
    final cards = MarshalCards([card(nodeId: 'step:1')]);
    await pumpAccessory(tester, store: store, view: view, cards: cards);

    // Copying the row's text is the store's plain projection, unchanged by
    // the card that sits beside it.
    expect(store.plainText('step:1'), 'Step number 1 mapped the fixtures');
    expect(store.plainText('step:1'), isNot(contains('Connect work cards')));
    expect(find.text('Connect work cards'), findsOneWidget);

    // Folding the turn removes the row and its card together, and unfolding
    // brings both back: the card is never repeated or detached.
    view.toggleFold('turn:1');
    await tester.pumpAndSettle();
    expect(find.text('Step number 1 mapped the fixtures'), findsNothing);
    expect(find.text('Connect work cards'), findsNothing);
    view.toggleFold('turn:1');
    await tester.pumpAndSettle();
    expect(find.text('Connect work cards'), findsOneWidget);
    store.dispose();
    view.dispose();
  });

  testWidgets('a default transcript caller is left exactly as it was', (
    tester,
  ) async {
    final store = StackStore.seeded(transcriptFixture());
    final view = ThreadViewState();
    tester.view.physicalSize = const Size(900, 700);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    tester.platformDispatcher.accessibilityFeaturesTestValue =
        const FakeAccessibilityFeatures(disableAnimations: true);
    addTearDown(tester.platformDispatcher.clearAccessibilityFeaturesTestValue);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Transcript(store: store, view: view, now: now),
      ),
    );
    await tester.pumpAndSettle();

    // No accessory means no card: every row is the row it always was.
    expect(
      find.text('Clean up the test fixtures nobody uses any more.'),
      findsOneWidget,
    );
    expect(find.text('Connect work cards'), findsNothing);
    expect(find.byType(ConversationCard), findsNothing);
    store.dispose();
    view.dispose();
  });

  testWidgets('an accessory is keyed to its own node, never its parent', (
    tester,
  ) async {
    final store = fixtureStore();
    final view = ThreadViewState()..density = Density.full;
    // A card whose evidence names a child of the turn only.
    final cards = MarshalCards([card(nodeId: 'step:2')]);
    await pumpAccessory(tester, store: store, view: view, cards: cards);

    expect(find.text('Connect work cards'), findsOneWidget);
    // It sits at its own row: below step 1 and at step 2, never above the
    // prompt or at the turn.
    final promptY = tester.getTopLeft(find.textContaining('Clean up')).dy;
    final cardY = tester.getTopLeft(find.text('Connect work cards')).dy;
    final step1Y = tester
        .getTopLeft(find.text('Step number 1 mapped the fixtures'))
        .dy;
    final step2Y = tester
        .getTopLeft(find.text('Step number 2 mapped the fixtures'))
        .dy;
    expect(cardY, greaterThan(promptY));
    expect(cardY, greaterThan(step1Y));
    expect(cardY, lessThan(step2Y));
    store.dispose();
    view.dispose();
  });

  testWidgets('the Work route presents blocker and worker detail', (
    tester,
  ) async {
    final item = MarshalWorkItem(
      id: 'wo-1',
      instance: 'd-a',
      host: 'alpha',
      projectId: 'p-a',
      projectRoot: '/home/u/alpha',
      title: 'Connect work cards',
      state: 'blocked',
      stage: Stage.implement,
      ownership: MarshalWorkOwnership.single,
      readiness: MarshalReadiness.workerStarted,
      needs: const [],
      neededBy: const [],
      notAlongside: const [],
      unresolvedNeeds: const [],
      blockers: const ['check:unit'],
      worker: const MarshalWorkWorker(
        agentId: 'agent-1',
        sessionId: 'sess-1',
        role: 'implementer',
        parked: false,
        stale: false,
      ),
    );
    final work = MarshalWork(
      scope: const MarshalScope(
        servingHost: 'alpha',
        servingInstance: 'd-a',
        kind: MarshalScopeKind.task,
        taskId: 't-1',
        entries: [
          MarshalScopeEntry(
            instance: 'd-a',
            host: 'alpha',
            projectId: 'p-a',
            projectRoot: '/home/u/alpha',
          ),
        ],
        unresolved: [],
      ),
      observedAt: now,
      ownedAssignments: const [],
      observedLinks: const [],
      submissions: const [],
      items: [item],
      needs: const [],
      notAlongside: const [],
      unresolvedNeeds: const [],
      cycles: const [],
      partial: false,
      limited: false,
      cachedOnly: false,
    );

    // A caller that wires the details: the Work route presents the same
    // blocker_detail and worker_detail the panel routes draw, keyed to the
    // item and the work it was read from.
    await pumpKit(
      tester,
      WorkPanel(
        work: work,
        host: 'alpha',
        now: now,
        blockerDetail: (context, item) => const Text('Blocker detail body'),
        workerDetail: (context, item) => const Text('Worker detail body'),
      ),
      height: 2400,
    );
    await tester.pump();
    await tester.tap(find.text('Connect work cards'));
    await tester.pump();
    expect(find.text('Blocker detail body'), findsOneWidget);
    expect(find.text('Worker detail body'), findsOneWidget);

    // A default caller is unchanged: neither detail is drawn and the item's
    // own rows are drawn as they always were.
    await pumpKit(
      tester,
      WorkPanel(work: work, host: 'alpha', now: now),
      height: 2400,
    );
    await tester.pump();
    await tester.tap(find.text('Connect work cards'));
    await tester.pump();
    expect(find.text('Blocker detail body'), findsNothing);
    expect(find.text('Worker detail body'), findsNothing);
    expect(find.text('check:unit'), findsOneWidget);
  });
}
