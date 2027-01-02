import 'dart:async';
import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart' hide CheckState;
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/merge_target.dart';
import 'package:marshal_app/src/model/pulls_model.dart';
import 'package:marshal_app/src/model/stack_merge.dart';
import 'package:marshal_app/src/model/revision_model.dart';
import 'package:marshal_app/src/model/work_item_model.dart';
import 'package:marshal_app/src/model/model_choices.dart';
import 'package:marshal_app/src/ui/factory/adopt_head_sheet.dart';
import 'package:marshal_app/src/ui/factory/delivery_choice_sheet.dart';
import 'package:marshal_app/src/ui/factory/item_asks.dart';
import 'package:marshal_app/src/ui/factory/merge_run_sheet.dart';
import 'package:marshal_app/src/ui/factory/pulls_tab.dart';
import 'package:marshal_app/src/ui/factory/recovery_form.dart';
import 'package:marshal_app/src/ui/factory/revision_sheet.dart';
import 'package:marshal_app/src/ui/factory/work_item_screen.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../model/support.dart';
import '../../support/fake_bridge.dart';
import '../../support/kit.dart';
import '../../support/pulls.dart';

/// A work item's asks and commands (F6 decision 5): each ask posts its own
/// kind, a recovery carries its routing and rounds, stop confirms, and a
/// conflict leaves the action available. The review and completion behaviour
/// it must keep is covered at the end: every linked pull request, a check that
/// cannot be read, the states a completion is offered in, and the revision
/// sheet's unsent text.
void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  FactoryDecision decision() => FactoryDecision.fromJson({
    'id': 'decision-1',
    'kind': 'question',
    'question': 'Which inspection does the inspector show?',
    'reason': 'the plan names both',
    'effectId': 'effect-1',
    'createdAt': '2026-11-17T11:00:00Z',
  });

  /// A question that offers choices, one of them recommended: what the card
  /// draws as option buttons before the free reply (factory-question-choices
  /// C1, C6).
  FactoryDecision choosing() => FactoryDecision.fromJson({
    'id': 'decision-1',
    'kind': 'question',
    'question': 'Which inspection does the inspector show?',
    'reason': 'the plan names both',
    'effectId': 'effect-1',
    'createdAt': '2026-11-17T11:00:00Z',
    'choices': [
      {'label': 'The tree', 'detail': 'shows where the work sits'},
      {
        'label': 'The activity',
        'detail': 'shows what happened',
        'recommended': true,
      },
    ],
  });

  /// A completion the factory judged and found wanting, as it reports one.
  FactoryCompletion failedCompletion() => FactoryCompletion.fromJson({
    'status': 'failed',
    'links': [],
    'records': [],
    'stopState': 'failed',
  });

  /// A completion that already finished the work.
  FactoryCompletion completeCompletion() => FactoryCompletion.fromJson({
    'status': 'complete',
    'links': [],
    'records': [],
  });

  FactoryItem item({
    String state = 'implementing',
    int version = 1,
    FactoryDecision? pending,
    FactoryCompletion? completion,
    List<FactoryPR> prs = const [],
    List<FactoryWorker> workers = const [],
    List<FactoryEffect> effects = const [],
  }) => factoryItem(
    state: state,
    version: version,
    decision: pending,
    completion: completion,
    prs: prs,
    workers: workers,
    effects: effects,
    history: [factoryEvent(1, 'created', 'the draft was created')],
  );

  /// The fixture: one host whose item answers every command with itself.
  Future<({ModelFixture fixture, FactoryStore store})> start(
    FactoryItem subject,
  ) async {
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [subject],
      ),
    ]);
    final store = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(store.dispose);
    await store.refresh('local');
    fixture.bridges['local']!.reply(
      'POST',
      '/api/factory/items/${subject.id}/commands',
      FakeReply(
        200,
        headers: const {'content-type': 'application/json'},
        body: jsonEncode({'item': subject.toJson()}),
      ),
    );
    return (fixture: fixture, store: store);
  }

  /// The body of the last command [host]'s bridge received.
  Map<String, dynamic> lastCommand(ModelFixture fixture) {
    final post = fixture
        .requests('local')
        .lastWhere((request) => request.method == 'POST');
    return jsonDecode(post.body) as Map<String, dynamic>;
  }

  test('each ask posts its own command kind and fields', () async {
    // A run is active while a worker is in a turn: an implement step is
    // dispatched. The merge names that as the choice the bridge demands
    // (factory reliability, finding 3).
    final subject = item(
      prs: [factoryPR()],
      workers: [factoryWorker()],
      effects: [factoryEffect('implement')],
    );
    final started = await start(subject);
    final store = started.store;

    await store.approve('local', subject.id);
    expect(lastCommand(started.fixture)['kind'], 'approve');

    await store.answerDecision(
      'local',
      subject.id,
      decisionID: 'decision-1',
      answer: 'the rounds',
    );
    var body = lastCommand(started.fixture);
    expect(body['kind'], 'answer');
    expect(body['decisionId'], 'decision-1');
    expect(body['answer'], 'the rounds');

    await store.complete('local', subject.id);
    expect(lastCommand(started.fixture)['kind'], 'complete');

    await store.reopen('local', subject.id);
    expect(lastCommand(started.fixture)['kind'], 'reopen');

    await store.stopItem('local', subject.id);
    expect(lastCommand(started.fixture)['kind'], 'stop');

    await store.mergeAndComplete(
      'local',
      subject.id,
      runChoice: mergeRunContinue,
    );
    body = lastCommand(started.fixture);
    expect(body['kind'], 'merge_and_complete');
    final completion = body['completion'] as Map<String, dynamic>;
    final merged = (completion['prs'] as List).single as Map<String, dynamic>;
    expect(
      merged['nodeId'],
      'node-412',
      reason: 'the merge names the reviewed pull request\u2019s real node id',
    );
    expect(merged['headSha'], 'head-412');
    expect(merged['baseRef'], 'main');
    expect(merged['repoId'], 'repo-1');
    expect(completion['completeAfter'], isTrue);
    expect(
      completion['runChoice'],
      'continue',
      reason: 'the item\u2019s run is active, so the bridge demands a choice',
    );
  });

  test('a merge of an active run names no choice until the person picks one '
      'and posts nothing', () async {
    final subject = item(
      state: 'ready',
      prs: [factoryPR()],
      workers: [factoryWorker()],
      effects: [factoryEffect('implement')],
    );
    final started = await start(subject);

    expect(
      () => started.store.mergeAndComplete('local', subject.id),
      throwsA(isA<StateError>()),
      reason: 'the run is working, and nothing was said about it',
    );
    expect(
      started.fixture.requests('local').where((r) => r.method == 'POST'),
      isEmpty,
      reason:
          'the bridge answers an undecided run with 409, so nothing is sent',
    );
  });

  test('a merge with no run in flight names no run choice', () async {
    // The December 14 shape: the reviewed item's workers are parked and its
    // only open steps are park and set_ready, so the merge is not asked to
    // decide about a run and sends no choice (factory reliability, finding 3).
    final subject = item(
      state: 'ready',
      prs: [factoryPR()],
      workers: [factoryWorker(parked: true)],
      effects: [
        factoryEffect('park', status: 'prepared'),
        factoryEffect('set_ready', status: 'prepared'),
      ],
    );
    final started = await start(subject);

    await started.store.mergeAndComplete('local', subject.id);

    final completion =
        lastCommand(started.fixture)['completion'] as Map<String, dynamic>;
    expect(
      completion.containsKey('runChoice'),
      isFalse,
      reason: 'no run is in a turn, so there is nothing to decide about',
    );
  });

  test('a merge of a Forgejo pull request sends its forge id', () async {
    final subject = item(
      state: 'ready',
      prs: [factoryPR(nodeID: '', forgeID: '847')],
    );
    final started = await start(subject);

    await started.store.mergeAndComplete('local', subject.id);

    final completion =
        lastCommand(started.fixture)['completion'] as Map<String, dynamic>;
    final merged = (completion['prs'] as List).single as Map<String, dynamic>;
    expect(merged['forgeId'], '847');
    expect(merged['nodeId'], '');
  });

  test('a merge with no reviewed pull request posts nothing', () async {
    final subject = item(state: 'ready');
    final started = await start(subject);

    expect(
      () => started.store.mergeAndComplete('local', subject.id),
      throwsA(isA<StateError>()),
      reason: 'the item holds no reviewed identity to merge',
    );
    expect(
      started.fixture.requests('local').where((r) => r.method == 'POST'),
      isEmpty,
      reason: 'a merge the bridge would refuse is never sent',
    );
  });

  test('a retry names the decision and sends no null route', () async {
    final subject = item(state: 'needs_input', pending: decision());
    final started = await start(subject);

    await started.store.retry(
      'local',
      subject.id,
      reason: 'Continue',
      rounds: 2,
    );

    final body = lastCommand(started.fixture);
    expect(body['kind'], 'retry');
    expect(
      body['decisionId'],
      'decision-1',
      reason: 'the retry answers the failure the item recorded',
    );
    expect(body['reason'], 'Continue');
    expect(body['additionalRounds'], 2);
    // The generated command always writes both routes, and the bridge reads a
    // null one as invalid: a command that names no route sends neither key.
    expect(body.containsKey('implementerRouting'), isFalse);
    expect(body.containsKey('reviewerRouting'), isFalse);
  });

  test('a retry with a profile sends it for the implementer', () async {
    final subject = item(state: 'needs_input', pending: decision());
    final started = await start(subject);

    await started.store.retry(
      'local',
      subject.id,
      reason: 'Continue',
      rounds: 1,
      implementerRoute: const RouteSpec(model: 'local/deep'),
    );

    final body = lastCommand(started.fixture);
    expect(body['implementerRouting'], {'model': 'local/deep'});
    expect(
      body.containsKey('reviewerRouting'),
      isFalse,
      reason: 'only the implementer is routed elsewhere',
    );
  });

  test('a retry without a decision is never sent', () async {
    final subject = item(state: 'needs_input');
    final started = await start(subject);

    expect(
      () => started.store.retry(
        'local',
        subject.id,
        reason: 'Continue',
        rounds: 1,
      ),
      throwsA(isA<StateError>()),
      reason: 'an item with no decision has no failure to retry',
    );
    expect(
      started.fixture.requests('local').where((r) => r.method == 'POST'),
      isEmpty,
      reason: 'a retry the bridge would refuse is never sent',
    );
  });

  test('reconcile sends recover', () async {
    final subject = item(state: 'recovering');
    final started = await start(subject);

    await started.store.reconcile('local', subject.id);

    final body = lastCommand(started.fixture);
    expect(body['kind'], 'recover');
    expect(
      body['confirmPreviousWorkerStopped'],
      isFalse,
      reason: 'nothing was attested about the worker',
    );
  });

  test('stopping the worker names the decision it answers', () async {
    final subject = item(
      state: 'recovering',
      workers: [factoryWorker(agentId: 'agent-1')],
    );
    final started = await start(subject);

    await started.store.stopWorker('local', subject.id, 'decision-3');

    final body = lastCommand(started.fixture);
    expect(body['kind'], 'stop_worker');
    expect(body['decisionId'], 'decision-3');
    expect(body['reason'], isNotEmpty);
  });

  test('an attestation names the worker', () async {
    final subject = item(
      state: 'recovering',
      workers: [factoryWorker(agentId: 'agent-1')],
    );
    final started = await start(subject);

    await started.store.reconcile(
      'local',
      subject.id,
      stoppedWorker: 'agent-1',
    );

    final body = lastCommand(started.fixture);
    expect(body['kind'], 'recover');
    expect(body['confirmPreviousWorkerStopped'], isTrue);
    // The bridge reads the worker out of the reason, and refuses an
    // attestation that does not name it.
    expect(body['reason'], 'The worker agent-1 has stopped');
  });

  testWidgets('a draft is reviewed before it is approved', (tester) async {
    var approved = 0;
    await pumpKit(
      tester,
      WorkItemScreen(
        item: WorkItemView.of('local', item(state: 'draft')),
        now: now,
        onReview: () => approved++,
      ),
      width: 1000,
      height: 2000,
    );
    await tester.tap(find.text('Review'));
    await tester.pump();
    expect(approved, 1);
  });

  testWidgets('a decision takes the person\u2019s answer', (tester) async {
    String? answered;
    await pumpKit(
      tester,
      WorkItemScreen(
        item: WorkItemView.of('local', item(pending: decision())),
        now: now,
        onAnswer: (answer) async => answered = answer,
      ),
      width: 1000,
      height: 2000,
    );
    await tester.enterText(find.byType(EditableText), 'the rounds');
    await tester.pump();
    await tester.tap(find.text('Answer'));
    await tester.pump();
    expect(answered, 'the rounds');
  });

  testWidgets('tapping a choice answers with its label', (tester) async {
    String? answered;
    await pumpKit(
      tester,
      WorkItemScreen(
        item: WorkItemView.of('local', item(pending: choosing())),
        now: now,
        onAnswer: (answer) async => answered = answer,
      ),
      width: 1000,
      height: 2000,
    );

    // The recommended one, so the answer must be its label without the suffix
    // the button is drawn with (factory-question-choices C6).
    await tester.tap(find.text('The activity (recommended)'));
    await tester.pump();
    expect(answered, 'The activity');
  });

  testWidgets('typing still answers beside the choices', (tester) async {
    String? answered;
    await pumpKit(
      tester,
      WorkItemScreen(
        item: WorkItemView.of('local', item(pending: choosing())),
        now: now,
        onAnswer: (answer) async => answered = answer,
      ),
      width: 1000,
      height: 2000,
    );

    // The reply is not disabled by the choices being there, and it sends what
    // was typed rather than a label (C4: free text stays available).
    await tester.enterText(find.byType(EditableText), 'the rounds');
    await tester.pump();
    await tester.tap(find.text('Answer'));
    await tester.pump();
    expect(answered, 'the rounds');
  });

  testWidgets('a question shows the worker\u2019s question and its reason', (
    tester,
  ) async {
    await pumpKit(
      tester,
      ItemAsks(
        item: WorkItemView.of('local', item(pending: decision())),
        now: now,
      ),
      width: 900,
      height: 1600,
    );

    final card = tester.widget<AskCard>(find.byType(AskCard));
    expect(card.title, 'Which inspection does the inspector show?');
    expect(card.body, 'the plan names both');
    expect(find.text('Which inspection does the inspector show?'), findsOne);
    expect(find.text('the plan names both'), findsOne);
  });

  testWidgets('a question journalled before the reason had a field still '
      'shows its question', (tester) async {
    // An older journal kept the worker's question in the reason and left the
    // question empty.
    final legacy = FactoryDecision.fromJson({
      'id': 'decision-1',
      'kind': 'question',
      'question': '',
      'reason': 'Which inspection does the inspector show?',
      'effectId': 'effect-1',
      'createdAt': '2026-11-17T11:00:00Z',
    });
    await pumpKit(
      tester,
      ItemAsks(
        item: WorkItemView.of('local', item(pending: legacy)),
        now: now,
      ),
      width: 900,
      height: 1600,
    );

    expect(find.text('Which inspection does the inspector show?'), findsOne);
    expect(find.byType(Field), findsOneWidget);
  });

  testWidgets('the answer field sits inside its ask card, above its actions', (
    tester,
  ) async {
    await pumpKit(
      tester,
      ItemAsks(
        item: WorkItemView.of('local', item(pending: decision())),
        now: now,
      ),
      width: 900,
      height: 1600,
    );

    // The field that answers the question sits inside the card's own border
    // and ahead of the button it enables (§5): a field drawn under the card
    // asks for an answer outside the room the question was given.
    expect(
      find.descendant(of: find.byType(AskCard), matching: find.byType(Field)),
      findsOneWidget,
    );
    expect(
      tester.getTopLeft(find.byType(Field)).dy,
      lessThan(tester.getTopLeft(find.widgetWithText(Btn, 'Answer')).dy),
      reason: 'the answer field comes before the action it enables',
    );
  });

  testWidgets('a decision\u2019s answer is disabled until there are words', (
    tester,
  ) async {
    String? answered;
    await pumpKit(
      tester,
      WorkItemScreen(
        item: WorkItemView.of('local', item(pending: decision())),
        now: now,
        onAnswer: (answer) async => answered = answer,
      ),
      width: 1000,
      height: 2000,
    );

    // An empty answer is not worth a round trip, so the control says so
    // instead of taking a tap that would post nothing.
    final answer = tester.widget<Btn>(find.widgetWithText(Btn, 'Answer'));
    expect(answer.onTap, isNull, reason: 'drawn disabled with nothing to send');

    await tester.tap(find.text('Answer'));
    await tester.pump();
    expect(answered, isNull);

    await tester.enterText(find.byType(EditableText), 'the rounds');
    await tester.pump();
    await tester.tap(find.text('Answer'));
    await tester.pump();
    expect(answered, 'the rounds');
  });

  /// A decision that records a failure: what the Studio retries (factory
  /// decision 7).
  FactoryDecision failure() => FactoryDecision.fromJson({
    'id': 'decision-2',
    'kind': 'worker_failed',
    'question': '',
    'reason': 'the implementer ran out of rounds',
    'effectId': 'effect-1',
    'createdAt': '2026-11-17T11:00:00Z',
  });

  /// A decision whose outcome nobody knows: what the Studio reconciles.
  FactoryDecision unknownOutcome() => FactoryDecision.fromJson({
    'id': 'decision-3',
    'kind': 'recovery',
    'question': '',
    'reason': 'the seed may or may not have run',
    'effectId': 'effect-1',
    'createdAt': '2026-11-17T11:00:00Z',
  });

  testWidgets('a retry sends its profile, rounds and note', (tester) async {
    RecoveryChoice? chosen;
    await pumpKit(
      tester,
      ItemAsks(
        item: WorkItemView.of(
          'local',
          item(state: 'needs_input', pending: failure()),
        ),
        now: now,
        models: [
          ModelChoice(ref: 'local/deep', provider: 'local', model: 'deep'),
          ModelChoice(ref: 'local/fast', provider: 'local', model: 'fast'),
        ],
        onRetryWork: (choice) async => chosen = choice,
      ),
      width: 900,
      height: 1800,
    );

    // The profile is chosen from what the host serves.
    await tester.tap(find.text(keepModelLabel));
    await tester.pumpAndSettle();
    await tester.tap(find.text('local/deep').last);
    await tester.pumpAndSettle();

    // The rounds and the note are the person's own.
    await tester.enterText(find.byType(EditableText).first, '2');
    await tester.enterText(
      find.byType(EditableText).at(1),
      'Try the smaller fix',
    );
    await tester.pump();

    await tester.tap(find.text(retryLabel));
    await tester.pump();

    expect(chosen, isNotNull);
    expect(chosen!.route.model, 'local/deep');
    expect(chosen!.rounds, 2);
    expect(chosen!.note, 'Try the smaller fix');
  });

  testWidgets('a retry offers thinking only once it has a model', (
    tester,
  ) async {
    // A level with no model is a route the bridge refuses, since it names
    // neither a model nor a profile: keeping the item's own model keeps its
    // thinking too.
    RecoveryChoice? chosen;
    await pumpKit(
      tester,
      ItemAsks(
        item: WorkItemView.of(
          'local',
          item(state: 'needs_input', pending: failure()),
        ),
        now: now,
        models: [
          ModelChoice(
            ref: 'local/deep',
            provider: 'local',
            model: 'deep',
            thinkingLevels: ['low', 'high'],
          ),
          ModelChoice(ref: 'local/fast', provider: 'local', model: 'fast'),
        ],
        onRetryWork: (choice) async => chosen = choice,
      ),
      width: 900,
      height: 1800,
    );

    expect(
      tester.widget<Btn>(find.widgetWithText(Btn, keepThinkingLabel)).onTap,
      isNull,
      reason: 'no model of the person\'s own, so no level to choose',
    );

    // Choosing a model opens the levels...
    await tester.tap(find.text(keepModelLabel));
    await tester.pumpAndSettle();
    await tester.tap(find.text('local/deep').last);
    await tester.pumpAndSettle();
    expect(
      tester.widget<Btn>(find.widgetWithText(Btn, keepThinkingLabel)).onTap,
      isNotNull,
    );

    await tester.tap(find.text(keepThinkingLabel));
    await tester.pumpAndSettle();
    await tester.tap(find.text('high').last);
    await tester.pumpAndSettle();
    expect(find.widgetWithText(Btn, 'high'), findsOneWidget);

    // ...and a different model clears the level it belonged to.
    await tester.tap(find.text('local/deep'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('local/fast').last);
    await tester.pumpAndSettle();
    expect(
      find.widgetWithText(Btn, keepThinkingLabel),
      findsOneWidget,
      reason: 'the level went with the model it was chosen for',
    );

    await tester.tap(find.text(retryLabel));
    await tester.pump();

    expect(chosen, isNotNull);
    expect(chosen!.route, const RouteSpec(model: 'local/fast'));
  });

  testWidgets('a retry needs at least one round', (tester) async {
    var retries = 0;
    await pumpKit(
      tester,
      ItemAsks(
        item: WorkItemView.of(
          'local',
          item(state: 'needs_input', pending: failure()),
        ),
        now: now,
        onRetryWork: (_) async => retries++,
      ),
      width: 900,
      height: 1800,
    );

    await tester.enterText(find.byType(EditableText).first, '0');
    await tester.pump();

    // A retry with no round is drawn disabled, and says which field is wrong.
    final retry = tester.widget<Btn>(find.widgetWithText(Btn, retryLabel));
    expect(retry.onTap, isNull, reason: 'a retry with no round is not offered');
    expect(
      hasTip(
        tester,
        find.descendant(
          of: find.widgetWithText(Btn, retryLabel),
          matching: find.text(retryLabel),
        ),
        needsRoundsNote,
      ),
      isTrue,
      reason: 'a disabled retry says why it cannot be sent',
    );

    await tester.tap(find.text(retryLabel));
    await tester.pump();
    expect(retries, 0, reason: 'a retry the bridge would refuse is never sent');
  });

  /// One item status as a card test writes one: what a stop card reads.
  FactoryItemStatus itemStatus({
    String cause = '',
    String next = '',
    int nextRound = 0,
    bool retryNeedsRounds = false,
  }) => FactoryItemStatus(
    itemID: 'item-1',
    cause: cause,
    next: next,
    nextRound: nextRound,
    retryNeedsRounds: retryNeedsRounds,
    unpushed: 0,
    unpushedKnown: false,
    observedAt: '2026-11-17T09:45:00Z',
    waitingSince: '2026-11-17T09:45:00Z',
  );

  testWidgets('retry sends at once with no rounds', (tester) async {
    RecoveryChoice? chosen;
    await pumpKit(
      tester,
      ItemAsks(
        item: WorkItemView.of(
          'local',
          item(state: 'needs_input', pending: failure()),
          status: itemStatus(next: 'publish'),
        ),
        now: now,
        onRetryWork: (choice) async => chosen = choice,
      ),
      width: 900,
      height: 1800,
    );

    expect(
      find.text('Extra rounds'),
      findsNothing,
      reason: 'a retry that is not about rounds asks for nothing',
    );

    await tester.tap(find.text(retryLabel));
    await tester.pump();

    expect(chosen, isNotNull);
    expect(chosen!.rounds, 0);
    expect(chosen!.note, retryNote);
  });

  testWidgets('an exhausted card shows the form', (tester) async {
    RecoveryChoice? chosen;
    await pumpKit(
      tester,
      ItemAsks(
        item: WorkItemView.of(
          'local',
          item(state: 'needs_input', pending: failure()),
          status: itemStatus(
            retryNeedsRounds: true,
            next: 'implement',
            nextRound: 2,
          ),
        ),
        now: now,
        onRetryWork: (choice) async => chosen = choice,
      ),
      width: 900,
      height: 1800,
    );

    expect(
      find.text('Extra rounds'),
      findsOneWidget,
      reason: 'the rounds are spent, so the form is the one path',
    );

    await tester.tap(find.text(retryLabel));
    await tester.pump();

    expect(
      chosen!.rounds,
      1,
      reason: 'the form\u2019s own value is what the retry sends',
    );
  });

  testWidgets('change rounds or profile opens the form', (tester) async {
    await pumpKit(
      tester,
      ItemAsks(
        item: WorkItemView.of(
          'local',
          item(state: 'needs_input', pending: failure()),
          status: itemStatus(next: 'publish'),
        ),
        now: now,
        onRetryWork: (_) async {},
      ),
      width: 900,
      height: 1800,
    );

    expect(find.text('Extra rounds'), findsNothing);
    expect(find.text(changeRetryLabel), findsOneWidget);

    await tester.tap(find.text(changeRetryLabel));
    await tester.pump();

    expect(find.text('Extra rounds'), findsOneWidget);
    expect(
      find.text(changeRetryLabel),
      findsNothing,
      reason: 'the action that opened the form has nothing left to do',
    );
  });

  testWidgets('the form closes when the item moves', (tester) async {
    // The form was opened for the card the person was looking at. Once the
    // item has moved, its new status decides whether rounds are needed
    // (factory-legibility D4), so the form does not outlive the version that
    // asked for it.
    Widget card(int version) => ItemAsks(
      item: WorkItemView.of(
        'local',
        item(state: 'needs_input', version: version, pending: failure()),
        status: itemStatus(next: 'publish'),
      ),
      now: now,
      onRetryWork: (_) async {},
    );

    await pumpKit(tester, card(1), width: 900, height: 1800);
    await tester.tap(find.text(changeRetryLabel));
    await tester.pump();
    expect(find.text('Extra rounds'), findsOneWidget);

    await pumpKit(tester, card(2), width: 900, height: 1800);

    expect(
      find.text('Extra rounds'),
      findsNothing,
      reason: 'the moved item\u2019s status says no rounds are needed',
    );
    expect(
      find.text(changeRetryLabel),
      findsOneWidget,
      reason: 'the action that opens the form is offered again',
    );
  });

  testWidgets('the next step note is drawn', (tester) async {
    await pumpKit(
      tester,
      ItemAsks(
        item: WorkItemView.of(
          'local',
          item(state: 'needs_input', pending: failure()),
          status: itemStatus(next: 'publish'),
        ),
        now: now,
        onRetryWork: (_) async {},
      ),
      width: 900,
      height: 1800,
    );

    expect(
      hasTip(
        tester,
        find.descendant(
          of: find.widgetWithText(Btn, retryLabel),
          matching: find.text(retryLabel),
        ),
        'Pushes the kept work, then waits for checks',
      ),
      isTrue,
      reason: 'the button says what the retry continues into (D3)',
    );
  });

  testWidgets('an outcome is drawn under the actions', (tester) async {
    await pumpKit(
      tester,
      ItemAsks(
        item: WorkItemView.of(
          'local',
          item(state: 'needs_input', pending: failure()),
          status: itemStatus(next: 'publish'),
        ),
        now: now,
        outcome: commandChangedNothing,
        onRetryWork: (_) async {},
      ),
      width: 900,
      height: 1800,
    );

    expect(
      find.text(commandChangedNothing),
      findsOneWidget,
      reason: 'a command that changed nothing says so (D5)',
    );
  });

  testWidgets('an attestation confirms first', (tester) async {
    final reconciles = <bool>[];
    await pumpKit(
      tester,
      ItemAsks(
        item: WorkItemView.of(
          'local',
          item(
            state: 'recovering',
            pending: unknownOutcome(),
            workers: [factoryWorker(agentId: 'agent-1')],
          ),
        ),
        now: now,
        onReconcile: ({bool stopped = false}) async => reconciles.add(stopped),
      ),
      width: 900,
      height: 1800,
    );

    // Checking again reads what happened; it asserts nothing about the worker.
    await tester.tap(find.text(checkAgainLabel));
    await tester.pump();
    expect(reconciles, [false]);

    // Attesting to a stopped worker asks first, and says what it costs.
    await tester.tap(find.text(workerStoppedLabel));
    await tester.pump();
    expect(find.text(workerStoppedLoss), findsOneWidget);
    expect(reconciles, [
      false,
    ], reason: 'nothing is sent before the person says');

    await tester.tap(find.widgetWithText(Btn, workerStoppedLabel).last);
    await tester.pump();
    expect(reconciles, [false, true]);
  });

  FactoryItemStatus liveWorkerStatus() => FactoryItemStatus(
    itemID: 'item-1',
    retryNeedsRounds: false,
    unpushed: 0,
    unpushedKnown: false,
    observedAt: '2026-11-17T09:45:00Z',
    waitingSince: '2026-11-17T09:45:00Z',
    actions: const ['retry', 'stop', 'reconcile', 'recover', 'stop_worker'],
  );

  testWidgets('a live worker is stopped after the confirmation', (
    tester,
  ) async {
    var stops = 0;
    var reconciles = 0;
    await pumpKit(
      tester,
      ItemAsks(
        item: WorkItemView.of(
          'local',
          item(
            state: 'recovering',
            pending: unknownOutcome(),
            workers: [factoryWorker(agentId: 'agent-1')],
          ),
          status: liveWorkerStatus(),
        ),
        now: now,
        onReconcile: ({bool stopped = false}) async => reconciles++,
        onStopWorker: () async => stops++,
      ),
      width: 900,
      height: 1800,
    );

    // The attestation the bridge would refuse is not on the card.
    expect(find.text(workerStoppedLabel), findsNothing);

    await tester.tap(find.text(stopWorkerLabel));
    await tester.pump();
    // What ends and what is kept is said before anything is sent.
    expect(find.text(stopWorkerLoss), findsOneWidget);
    expect(stops, 0, reason: 'nothing is sent before the person says');

    await tester.tap(find.widgetWithText(Btn, stopWorkerLabel).last);
    await tester.pump();
    expect(stops, 1);
    expect(reconciles, 0, reason: 'the stop is its own command');
  });

  testWidgets('keeping the worker running sends nothing', (tester) async {
    var stops = 0;
    await pumpKit(
      tester,
      ItemAsks(
        item: WorkItemView.of(
          'local',
          item(
            state: 'recovering',
            pending: unknownOutcome(),
            workers: [factoryWorker(agentId: 'agent-1')],
          ),
          status: liveWorkerStatus(),
        ),
        now: now,
        onStopWorker: () async => stops++,
      ),
      width: 900,
      height: 1800,
    );

    await tester.tap(find.text(stopWorkerLabel));
    await tester.pump();
    await tester.tap(find.text('Keep it'));
    await tester.pump();
    expect(find.text(stopWorkerLoss), findsNothing);
    expect(stops, 0);
  });

  testWidgets('a worker the bridge would not stop says why', (tester) async {
    await pumpKit(
      tester,
      ItemAsks(
        item: WorkItemView.of(
          'local',
          item(
            state: 'recovering',
            pending: unknownOutcome(),
            workers: [factoryWorker(agentId: 'agent-1')],
          ),
          status: liveWorkerStatus(),
        ),
        now: now,
        onStopWorker: () async =>
            throw StateError('the worker is in the middle of a turn'),
      ),
      width: 900,
      height: 1800,
    );

    await tester.tap(find.text(stopWorkerLabel));
    await tester.pump();
    await tester.tap(find.widgetWithText(Btn, stopWorkerLabel).last);
    await tester.pumpAndSettle();
    // The bridge's refusal is shown in its own words, with the choice offered
    // again, and nothing claims the worker stopped.
    expect(find.textContaining('in the middle of a turn'), findsOneWidget);
    expect(find.text('Try again'), findsOneWidget);
  });

  testWidgets('a host that cannot stop a worker draws no such action', (
    tester,
  ) async {
    await pumpKit(
      tester,
      ItemAsks(
        item: WorkItemView.of(
          'local',
          item(
            state: 'recovering',
            pending: unknownOutcome(),
            workers: [factoryWorker(agentId: 'agent-1')],
          ),
          status: liveWorkerStatus(),
        ),
        now: now,
      ),
      width: 900,
      height: 1800,
    );

    expect(find.text(stopWorkerLabel), findsNothing);
    expect(find.text(checkAgainLabel), findsOneWidget);
  });

  testWidgets('a failure is never offered an answer', (tester) async {
    await pumpKit(
      tester,
      WorkItemScreen(
        item: WorkItemView.of(
          'local',
          item(state: 'needs_input', pending: failure()),
        ),
        now: now,
        onAnswer: (_) async {},
      ),
      width: 1000,
      height: 2000,
    );

    // The bridge answers only a question, so a failure has no answer control
    // and no field to type one into (finding 17).
    expect(find.text('Answer'), findsNothing);
    expect(find.text('Your answer'), findsNothing);
    expect(find.text(retryLabel), findsOneWidget);
  });

  testWidgets('a completion offers complete, merge and reopen', (tester) async {
    final calls = <String>[];
    await pumpKit(
      tester,
      WorkItemScreen(
        item: WorkItemView.of(
          'local',
          item(state: 'ready', prs: [factoryPR()]),
        ),
        now: now,
        onComplete: () async => calls.add('complete'),
        onMergeAndComplete: (runChoice) async => calls.add('merge'),
        onReopen: () async => calls.add('reopen'),
      ),
      width: 1000,
      height: 2000,
    );
    expect(find.text('Complete'), findsOneWidget);
    expect(find.text('Merge and complete'), findsOneWidget);
    expect(find.text('Reopen'), findsOneWidget);
    await tester.tap(find.text('Merge and complete'));
    await tester.pump();
    expect(calls, ['merge']);
  });

  testWidgets('a Forgejo pull request enables Merge and complete and sends '
      'the forge id', (tester) async {
    var merges = 0;
    await pumpKit(
      tester,
      WorkItemScreen(
        item: WorkItemView.of(
          'local',
          item(
            state: 'ready',
            prs: [factoryPR(nodeID: '', forgeID: '847')],
          ),
        ),
        now: now,
        onComplete: () async {},
        onMergeAndComplete: (_) async => merges++,
        onReopen: () async {},
      ),
      width: 1000,
      height: 2000,
    );

    final merge = tester.widget<Btn>(
      find.widgetWithText(Btn, 'Merge and complete'),
    );
    expect(merge.onTap, isNotNull, reason: 'a forge id is a reviewed identity');
    await tester.tap(find.text('Merge and complete'));
    await tester.pump();
    expect(merges, 1);
  });

  testWidgets('a merge of an active run asks, stopping first, and sends the '
      'answer the person picked', (tester) async {
    final choices = <String>[];
    await pumpKit(
      tester,
      WorkItemScreen(
        item: WorkItemView.of(
          'local',
          item(
            state: 'ready',
            prs: [factoryPR()],
            workers: [factoryWorker()],
            effects: [factoryEffect('implement')],
          ),
        ),
        now: now,
        onComplete: () async {},
        onMergeAndComplete: (runChoice) async => choices.add(runChoice),
        onReopen: () async {},
      ),
      width: 1000,
      height: 2000,
    );

    await tester.tap(find.text('Merge and complete'));
    await tester.pumpAndSettle();

    // The item's run is in a turn, so the merge asks what happens to it rather
    // than deciding (factory reliability, finding 3).
    expect(find.text(mergeRunSheetTitle), findsOneWidget);
    expect(choices, isEmpty, reason: 'nothing is sent before the answer');
    expect(
      tester.widget<Btn>(find.widgetWithText(Btn, mergeRunStopLabel)).primary,
      isTrue,
      reason: 'stopping is offered first',
    );

    await tester.tap(find.text(mergeRunStopLabel));
    await tester.pumpAndSettle();
    expect(choices, [mergeRunStop]);
  });

  testWidgets('keeping the run going sends continue', (tester) async {
    final choices = <String>[];
    await pumpKit(
      tester,
      WorkItemScreen(
        item: WorkItemView.of(
          'local',
          item(
            state: 'ready',
            prs: [factoryPR()],
            workers: [factoryWorker()],
            effects: [factoryEffect('implement')],
          ),
        ),
        now: now,
        onComplete: () async {},
        onMergeAndComplete: (runChoice) async => choices.add(runChoice),
        onReopen: () async {},
      ),
      width: 1000,
      height: 2000,
    );

    await tester.tap(find.text('Merge and complete'));
    await tester.pumpAndSettle();
    await tester.tap(find.text(mergeRunKeepGoingLabel));
    await tester.pumpAndSettle();

    expect(choices, [mergeRunContinue]);
  });

  testWidgets('closing the merge confirmation sends nothing', (tester) async {
    final choices = <String>[];
    await pumpKit(
      tester,
      WorkItemScreen(
        item: WorkItemView.of(
          'local',
          item(
            state: 'ready',
            prs: [factoryPR()],
            workers: [factoryWorker()],
            effects: [factoryEffect('implement')],
          ),
        ),
        now: now,
        onComplete: () async {},
        onMergeAndComplete: (runChoice) async => choices.add(runChoice),
        onReopen: () async {},
      ),
      width: 1000,
      height: 2000,
    );

    await tester.tap(find.text('Merge and complete'));
    await tester.pumpAndSettle();
    // The sheet is dismissed the way a person dismisses it: a tap outside it.
    await tester.tapAt(const Offset(4, 4));
    await tester.pumpAndSettle();

    expect(choices, isEmpty, reason: 'a merge nobody answered is not sent');
    expect(find.text(mergeRunSheetTitle), findsNothing);
  });

  testWidgets('a merge with no run in flight asks nothing', (tester) async {
    // The December 14 shape: workers parked, and only park and set_ready open.
    final choices = <String>[];
    await pumpKit(
      tester,
      WorkItemScreen(
        item: WorkItemView.of(
          'local',
          item(
            state: 'ready',
            prs: [factoryPR()],
            workers: [factoryWorker(parked: true)],
            effects: [
              factoryEffect('park', status: 'prepared'),
              factoryEffect('set_ready', status: 'prepared'),
            ],
          ),
        ),
        now: now,
        onComplete: () async {},
        onMergeAndComplete: (runChoice) async => choices.add(runChoice),
        onReopen: () async {},
      ),
      width: 1000,
      height: 2000,
    );

    await tester.tap(find.text('Merge and complete'));
    await tester.pumpAndSettle();

    expect(find.text(mergeRunSheetTitle), findsNothing);
    expect(choices, ['']);
  });

  testWidgets('a merge with no reviewed pull request is disabled, with the '
      'reason, and takes no action', (tester) async {
    var merges = 0;
    await pumpKit(
      tester,
      WorkItemScreen(
        item: WorkItemView.of('local', item(state: 'ready')),
        now: now,
        onComplete: () async {},
        onMergeAndComplete: (_) async => merges++,
        onReopen: () async {},
      ),
      width: 1000,
      height: 2000,
    );

    final merge = tester.widget<Btn>(
      find.widgetWithText(Btn, 'Merge and complete'),
    );
    expect(merge.onTap, isNull, reason: 'drawn disabled, not offered');
    expect(
      hasTip(
        tester,
        find.descendant(
          of: find.widgetWithText(Btn, 'Merge and complete'),
          matching: find.text('Merge and complete'),
        ),
        noMergeTargetNote,
      ),
      isTrue,
      reason: 'a disabled merge says why it cannot be sent',
    );

    await tester.tap(find.text('Merge and complete'));
    await tester.pump();
    expect(merges, 0, reason: 'no command the bridge would refuse is sent');
  });

  testWidgets('stop confirms before it stops', (tester) async {
    var stopped = 0;
    await pumpKit(
      tester,
      WorkItemScreen(
        item: WorkItemView.of('local', item()),
        now: now,
        onStop: () async => stopped++,
      ),
      width: 1000,
      height: 2000,
    );

    await tester.tap(find.byTooltip('More actions'));
    await tester.pump();
    await tester.pump();
    await tester.tap(find.text('Stop the work'));
    await tester.pump();
    await tester.pump();
    // The sheet asks first, and says what is lost.
    expect(find.text('Stop the work?'), findsOneWidget);
    expect(stopped, 0);

    await tester.tap(find.widgetWithText(Btn, 'Stop the work'));
    await tester.pump();
    await tester.pump();
    expect(stopped, 1);
  });

  testWidgets('a conflict keeps the action available', (tester) async {
    var approved = 0;
    await pumpKit(
      tester,
      WorkItemScreen(
        item: WorkItemView.of('local', item(state: 'draft')),
        now: now,
        conflict: FactoryStore.conflictWords,
        onReview: () => approved++,
      ),
      width: 1000,
      height: 2000,
    );
    expect(find.text(FactoryStore.conflictWords), findsOneWidget);
    await tester.tap(find.text('Review'));
    await tester.pump();
    expect(approved, 1, reason: 'the action is still there to take');
  });

  /// A decision the bridge raises when the pull request's head moved outside
  /// the factory's journal: the ownership conflict a hand rebase leaves
  /// (web/bridge/factory_adopt_head.go).
  FactoryDecision ownershipConflict() => FactoryDecision.fromJson({
    'id': 'decision-9',
    'kind': 'conflict',
    'question': '',
    'reason':
        'PR identity, branch, base, or remote head changed outside factory '
        'ownership',
    'effectId': 'effect-1',
    'createdAt': '2026-11-17T11:00:00Z',
  });

  /// The adoption the card offers, not the one its sheet draws.
  Finder cardAdopt() => find.descendant(
    of: find.byType(AskCard),
    matching: find.widgetWithText(Btn, adoptHeadLabel),
  );

  /// The adoption the open sheet draws.
  Finder sheetAdopt() => find.descendant(
    of: find.byType(Sheet),
    matching: find.widgetWithText(Btn, adoptHeadLabel),
  );

  /// The reason field the open sheet draws: the card behind it has the retry's
  /// fields too, so the sheet's is found by scope.
  Finder sheetReason() => find.descendant(
    of: find.byType(Sheet),
    matching: find.byType(EditableText),
  );

  /// The item stopped on an ownership conflict, its pull request recorded.
  FactoryItem conflicted() => item(
    state: 'needs_input',
    pending: ownershipConflict(),
    prs: [factoryPR()],
  );

  test(
    'an adoption answers the conflict with the reason and the version',
    () async {
      final subject = conflicted();
      final started = await start(subject);

      await started.store.adoptHead(
        'local',
        subject.id,
        'decision-9',
        'I rebased the branch by hand',
      );

      final body = lastCommand(started.fixture);
      expect(body['kind'], 'adopt_head');
      expect(
        body['decisionId'],
        'decision-9',
        reason: 'the adoption answers the conflict the item is stopped on',
      );
      expect(body['reason'], 'I rebased the branch by hand');
      expect(
        body['expectedVersion'],
        subject.version,
        reason: 'the command names the version the person decided against',
      );
    },
  );

  testWidgets('an ownership conflict offers adopting the head beside retrying, '
      'and no other decision does', (tester) async {
    Future<void> show(FactoryDecision pending) => pumpKit(
      tester,
      ItemAsks(
        item: WorkItemView.of(
          'local',
          item(state: 'needs_input', pending: pending, prs: [factoryPR()]),
        ),
        now: now,
        onAdoptHead: (_) async {},
        onRetryWork: (_) async {},
      ),
      width: 900,
      height: 1800,
    );

    await show(ownershipConflict());
    expect(find.text(adoptHeadLabel), findsOneWidget);
    expect(find.text(retryLabel), findsOneWidget);
    expect(
      tester.widget<Btn>(cardAdopt()).primary,
      isFalse,
      reason: 'the retry stays the card\u2019s one primary answer',
    );

    await show(failure());
    expect(
      find.text(adoptHeadLabel),
      findsNothing,
      reason: 'an adoption answers an ownership conflict, not a failure',
    );
  });

  testWidgets('an adoption cannot be sent with no reason', (tester) async {
    final reasons = <String>[];
    await pumpKit(
      tester,
      ItemAsks(
        item: WorkItemView.of('local', conflicted()),
        now: now,
        onAdoptHead: (reason) async => reasons.add(reason),
      ),
      width: 900,
      height: 1800,
    );

    await tester.tap(cardAdopt());
    await tester.pumpAndSettle();
    expect(find.text(adoptHeadSheetTitle), findsOneWidget);
    expect(
      find.text(adoptHeadExplains),
      findsOneWidget,
      reason: 'the sheet says what the adoption does with the head',
    );

    // Nothing typed: the adoption is drawn disabled, and says why (§7).
    expect(tester.widget<Btn>(sheetAdopt()).onTap, isNull);
    expect(
      hasTip(
        tester,
        find.descendant(of: sheetAdopt(), matching: find.text(adoptHeadLabel)),
        adoptHeadReasonRequired,
      ),
      isTrue,
    );

    // Whitespace is not a reason either.
    await tester.enterText(sheetReason(), '   ');
    await tester.pump();
    expect(tester.widget<Btn>(sheetAdopt()).onTap, isNull);
    await tester.tap(sheetAdopt(), warnIfMissed: false);
    await tester.pump();
    expect(reasons, isEmpty);

    await tester.enterText(sheetReason(), 'I rebased it by hand');
    await tester.pump();
    await tester.tap(sheetAdopt());
    await tester.pumpAndSettle();
    expect(reasons, ['I rebased it by hand']);
  });

  testWidgets('a refused adoption says why and keeps the reason typed', (
    tester,
  ) async {
    const refusal = 'pull request #412 is closed, so it has no head to adopt';
    final reasons = <String>[];
    await pumpKit(
      tester,
      ItemAsks(
        item: WorkItemView.of('local', conflicted()),
        now: now,
        onAdoptHead: (reason) async {
          reasons.add(reason);
          throw BridgeFailure(
            409,
            jsonEncode({'error': refusal, 'code': 'conflict'}),
          );
        },
      ),
      width: 900,
      height: 1800,
    );

    await tester.tap(cardAdopt());
    await tester.pumpAndSettle();
    await tester.enterText(sheetReason(), 'I rebased it by hand');
    await tester.pump();
    await tester.tap(sheetAdopt());
    await tester.pumpAndSettle();

    // The bridge's own words, in the one way an error is shown (§7).
    expect(find.text(refusal), findsOneWidget);
    expect(reasons, ['I rebased it by hand']);

    // Deciding again costs no retyping: the reason typed is offered back.
    await tester.tap(cardAdopt());
    await tester.pumpAndSettle();
    expect(
      tester.widget<EditableText>(sheetReason()).controller.text,
      'I rebased it by hand',
    );
  });

  /// A delivery decision: the completion merged the delivery pull request,
  /// and the person says what the continued run does next
  /// (web/bridge/factory_controller.go).
  FactoryDecision deliveryDecision() => FactoryDecision.fromJson({
    'id': 'decision-10',
    'kind': 'delivery_decision',
    'question': '',
    'reason': 'the completion merged delivery pull request #412',
    'effectId': 'effect-1',
    'createdAt': '2026-11-17T11:00:00Z',
  });

  test(
    'a delivery choice posts its decision, its choice and its brief',
    () async {
      final subject = item(state: 'needs_input', pending: deliveryDecision());
      final started = await start(subject);

      await started.store.deliveryChoice(
        'local',
        subject.id,
        'decision-10',
        'new_pr',
        brief: 'Add the docs',
      );
      var body = lastCommand(started.fixture);
      expect(body['kind'], 'delivery_choice');
      expect(
        body['decisionId'],
        'decision-10',
        reason: 'the choice answers the decision the item is stopped on',
      );
      expect(body['delivery'], {'choice': 'new_pr', 'brief': 'Add the docs'});
      expect(
        body['expectedVersion'],
        subject.version,
        reason: 'the command names the version the person decided against',
      );

      // A choice with no brief sends no brief field: the wire's brief is optional.
      await started.store.deliveryChoice(
        'local',
        subject.id,
        'decision-10',
        'finish',
      );
      body = lastCommand(started.fixture);
      expect(body['delivery'], {'choice': 'finish'});
    },
  );

  testWidgets(
    'a delivery choice is finished at once, and the other two ask for a brief',
    (tester) async {
      final sent = <(String, String)>[];
      await pumpKit(
        tester,
        ItemAsks(
          item: WorkItemView.of(
            'local',
            item(state: 'needs_input', pending: deliveryDecision()),
          ),
          now: now,
          onDeliveryChoice: (choice, brief) async => sent.add((choice, brief)),
        ),
        width: 900,
        height: 1800,
      );

      // Finish is the card's one primary: it changes nothing on the forge, so
      // it is sent at once with no brief.
      expect(find.text(finishHereLabel), findsOneWidget);
      expect(
        tester.widget<Btn>(find.widgetWithText(Btn, finishHereLabel)).primary,
        isTrue,
      );
      await tester.tap(find.text(finishHereLabel));
      await tester.pumpAndSettle();
      expect(sent, [('finish', '')]);

      // The other two choices open the sheet for their brief, and send
      // nothing until it does.
      await tester.tap(find.text(newPullRequestLabel));
      await tester.pumpAndSettle();
      expect(find.byType(DeliveryChoiceSheet), findsOneWidget);
      expect(
        find.text(deliverySheetTitle(newPullRequestLabel)),
        findsOneWidget,
      );
      expect(sent, hasLength(1));
    },
  );

  testWidgets(
    'a merged delivery reads as waiting on you, with its three answers',
    (tester) async {
      await pumpKit(
        tester,
        WorkItemScreen(
          item: WorkItemView.of(
            'local',
            item(
              state: 'needs_input',
              pending: deliveryDecision(),
              prs: [factoryPR(state: 'merged')],
            ),
          ),
          now: now,
          onDeliveryChoice: (choice, brief) async {},
        ),
        width: 900,
        height: 1800,
      );

      // The delivery pull request merged, so the item waits on the person. It
      // must not read as implementing, which says the run is going on by
      // itself (factory reliability, finding 3).
      expect(find.textContaining('Merged'), findsWidgets);
      expect(find.textContaining('Implementing'), findsNothing);
      // And the card is the delivery choice's own, with its three answers: a
      // question, not a stop.
      expect(find.text(deliveryAskTitle), findsOneWidget);
      for (final label in const [
        finishHereLabel,
        newPullRequestLabel,
        handOverLabel,
      ]) {
        expect(find.text(label), findsOneWidget);
      }
    },
  );

  testWidgets(
    'a host that cannot answer a delivery choice draws none of them',
    (tester) async {
      await pumpKit(
        tester,
        ItemAsks(
          item: WorkItemView.of(
            'local',
            item(state: 'needs_input', pending: deliveryDecision()),
          ),
          now: now,
        ),
        width: 900,
        height: 1800,
      );

      expect(find.text(finishHereLabel), findsNothing);
      expect(find.text(newPullRequestLabel), findsNothing);
      expect(find.text(handOverLabel), findsNothing);
      expect(
        find.text('the completion merged delivery pull request #412'),
        findsOneWidget,
        reason: 'the bridge\u2019s own sentence is still the card\u2019s body',
      );
    },
  );

  testWidgets(
    'a refused finish says the bridge\u2019s reason and is offered again',
    (tester) async {
      const refusal = 'the delivery pull request is still open';
      await pumpKit(
        tester,
        ItemAsks(
          item: WorkItemView.of(
            'local',
            item(state: 'needs_input', pending: deliveryDecision()),
          ),
          now: now,
          onDeliveryChoice: (choice, brief) async => throw BridgeFailure(
            409,
            jsonEncode({'error': refusal, 'code': 'conflict'}),
          ),
        ),
        width: 900,
        height: 1800,
      );

      await tester.tap(find.text(finishHereLabel));
      await tester.pumpAndSettle();

      // The bridge's own words beneath the card, and the choice still there
      // to take again (§7), as a refused adoption is.
      expect(find.text(refusal), findsOneWidget);
      expect(find.text(finishHereLabel), findsOneWidget);
    },
  );

  testWidgets('a refusal that lands after the sheet closed is still said', (
    tester,
  ) async {
    const refusal = 'the target branch\u2019s head could not be read';
    final answer = Completer<void>();
    await pumpKit(
      tester,
      ItemAsks(
        item: WorkItemView.of(
          'local',
          item(state: 'needs_input', pending: deliveryDecision()),
        ),
        now: now,
        onDeliveryChoice: (choice, brief) => answer.future,
      ),
      width: 900,
      height: 1800,
    );

    await tester.tap(find.text(newPullRequestLabel));
    await tester.pumpAndSettle();
    await tester.tap(
      find.descendant(
        of: find.byType(DeliveryChoiceSheet),
        matching: find.text(newPullRequestLabel),
      ),
    );
    await tester.pump();
    // The card or the sheet, or both, says the choice is in flight.
    expect(find.text('Sending\u2026'), findsWidgets);

    // The person closes the sheet while the bridge is still thinking.
    await tester.tapAt(const Offset(4, 4));
    await tester.pumpAndSettle();
    expect(find.byType(DeliveryChoiceSheet), findsNothing);

    answer.completeError(
      BridgeFailure(409, jsonEncode({'error': refusal, 'code': 'conflict'})),
    );
    await tester.pumpAndSettle();

    // Said on the card, in the bridge's words, with the choice offered
    // again (§7): a refusal that shows nowhere reads as a choice taken.
    expect(find.text(refusal), findsOneWidget);
    expect(find.text(newPullRequestLabel), findsOneWidget);
    expect(find.text('Sending\u2026'), findsNothing);
  });

  /// The thread of [subject] — the fixture item unless one is named — with
  /// [pulls], its Changes tab open, where the pull request cards are listed.
  Future<void> openPulls(
    WidgetTester tester, {
    FactoryItem? subject,
    List<PullView> pulls = const [],
  }) async {
    await pumpKit(
      tester,
      WorkItemScreen(
        item: WorkItemView.of('local', subject ?? item()),
        now: now,
        pulls: pulls,
      ),
      width: 1000,
      height: 2200,
    );
    await tester.tap(
      find.descendant(of: find.byType(Tabs), matching: find.text('Changes')),
    );
    await tester.pump();
  }

  /// A host with one control that opens the revision sheet, so the sheet is a
  /// route above it rather than the root: its dismissal is a real pop.
  Widget revisionHost(RevisionModel model) => Builder(
    builder: (context) =>
        Btn('Open', onTap: () => showRevisionSheet(context, model)),
  );

  testWidgets('every linked pull request is listed', (tester) async {
    await openPulls(
      tester,
      pulls: [
        pullView(number: 412, factoryItem: 'item-1'),
        pullView(number: 413, factoryItem: 'item-1'),
      ],
    );

    // The first is summarised on the thread as well as listed in its tab;
    // the second is not dropped.
    expect(find.text('#412'), findsWidgets);
    expect(find.text('#413'), findsOneWidget);
    expect(
      find.descendant(of: find.byType(PullsTab), matching: find.byType(PrCard)),
      findsNWidgets(2),
      reason: 'the tab lists every linked pull request the item holds',
    );
  });

  testWidgets('checks that cannot be read are never drawn as passing', (
    tester,
  ) async {
    await openPulls(
      tester,
      pulls: [pullView(group: PullGroup.unavailable, factoryItem: 'item-1')],
    );

    final card = tester.widget<PrCard>(find.byType(PrCard).last);
    expect(card.pull.state, PrState.unavailable);
    expect(
      card.pull.checkSummary,
      contains('Checks unavailable'),
      reason: 'an unreadable check is its own state, never a pass',
    );
  });

  testWidgets('a stopped item with a failed completion offers no completion '
      'action', (tester) async {
    await pumpKit(
      tester,
      WorkItemScreen(
        item: WorkItemView.of(
          'local',
          item(state: 'stopped', completion: failedCompletion()),
        ),
        now: now,
      ),
      width: 1000,
      height: 2200,
    );

    expect(find.text('Complete'), findsNothing);
    expect(find.text('Merge and complete'), findsNothing);
    expect(find.text('Reopen'), findsNothing);
  });

  testWidgets('a failed completion stays available on a ready item', (
    tester,
  ) async {
    await pumpKit(
      tester,
      WorkItemScreen(
        item: WorkItemView.of(
          'local',
          item(state: 'ready', completion: failedCompletion()),
        ),
        now: now,
      ),
      width: 1000,
      height: 2200,
    );

    expect(find.text('Complete'), findsOneWidget);
    expect(find.text('Merge and complete'), findsOneWidget);
  });

  testWidgets('a stopped merge batch says the merge failed and why, on the '
      'work item', (tester) async {
    final stopped = FactoryCompletion.fromJson({
      'status': 'open',
      'links': [],
      'records': [],
      'batch': {
        'id': 'batch-1',
        'requestId': 'req-1',
        'state': 'stopped',
        'completeAfter': true,
        'steps': [
          {
            'repoId': 'repo-1',
            'number': 271,
            'nodeId': 'node-271',
            'headSha': 'head',
            'baseRef': 'main',
            'strategy': 'squash',
            'state': 'failed',
            'result':
                'forge API returned 405: Pull Request has merge conflicts',
          },
        ],
      },
    });
    await pumpKit(
      tester,
      WorkItemScreen(
        item: WorkItemView.of(
          'local',
          item(state: 'ready', completion: stopped),
        ),
        now: now,
      ),
      width: 1000,
      height: 2200,
    );

    expect(find.text(mergeFailedAskTitle), findsOneWidget);
    expect(find.text('The work is ready to finish'), findsNothing);
    expect(
      find.textContaining('Pull Request has merge conflicts'),
      findsOneWidget,
      reason: 'the reason is the bridge\'s, shown where the person pressed',
    );
  });

  testWidgets('a completed item does not ask again', (tester) async {
    await pumpKit(
      tester,
      WorkItemScreen(
        item: WorkItemView.of(
          'local',
          item(state: 'ready', completion: completeCompletion()),
        ),
        now: now,
      ),
      width: 1000,
      height: 2200,
    );

    expect(find.text('Complete'), findsNothing);
    expect(find.text('Merge and complete'), findsNothing);
    expect(find.text('Completed'), findsOneWidget);
  });

  testWidgets('an active merge batch disables completion actions and says '
      'Merging', (tester) async {
    var calls = 0;
    final active = FactoryCompletion.fromJson({
      'status': 'open',
      'links': [],
      'records': [],
      'batch': {
        'id': 'batch-1',
        'requestId': 'req-1',
        'state': 'active',
        'completeAfter': true,
        'steps': [
          {
            'repoId': 'repo-1',
            'number': 271,
            'nodeId': 'node-271',
            'headSha': 'head',
            'baseRef': 'main',
            'strategy': 'squash',
            'state': 'dispatched',
          },
        ],
      },
    });
    await pumpKit(
      tester,
      WorkItemScreen(
        item: WorkItemView.of(
          'local',
          item(
            state: 'ready',
            completion: active,
            prs: [factoryPR(number: 271)],
          ),
        ),
        now: now,
        onComplete: () async => calls++,
        onMergeAndComplete: (_) async => calls++,
        onReopen: () async => calls++,
      ),
      width: 1000,
      height: 2200,
    );

    expect(find.text(mergeActiveAskTitle), findsOneWidget);
    expect(find.text('Merging #271 and completing (squash)…'), findsOneWidget);
    expect(find.text('Merging…'), findsOneWidget);
    for (final label in const ['Complete', 'Merge and complete', 'Reopen']) {
      expect(find.text(label), findsNothing, reason: '$label gives way');
    }
    expect(calls, 0);
  });

  testWidgets('a completed merge acknowledges the merge on ready and closed '
      'work items', (tester) async {
    final completed = FactoryCompletion.fromJson({
      'status': 'complete',
      'links': [],
      'records': [],
      'batch': {
        'id': 'batch-1',
        'requestId': 'req-1',
        'state': 'complete',
        'completeAfter': true,
        'steps': [
          {
            'repoId': 'repo-1',
            'number': 271,
            'nodeId': 'node-271',
            'headSha': 'head',
            'baseRef': 'main',
            'strategy': 'squash',
            'state': 'confirmed',
            'result': 'merged',
          },
        ],
      },
    });

    await pumpKit(
      tester,
      WorkItemScreen(
        item: WorkItemView.of(
          'local',
          item(
            state: 'ready',
            completion: completed,
            prs: [factoryPR(number: 271, state: 'merged')],
          ),
        ),
        now: now,
      ),
      width: 1000,
      height: 2200,
    );

    expect(find.text('Merge and complete'), findsNothing);
    expect(find.text('Merged #271 and completed'), findsOneWidget);
    expect(
      find.text('The merge succeeded; closing the work item.'),
      findsOneWidget,
    );

    await pumpKit(
      tester,
      WorkItemScreen(
        item: WorkItemView.of(
          'local',
          item(
            state: 'closed',
            completion: completed,
            prs: [factoryPR(number: 271, state: 'merged')],
          ),
        ),
        now: now,
        conflict: 'It was merged and closed.',
      ),
      width: 1000,
      height: 2200,
    );

    expect(find.text('Merged #271 and completed'), findsOneWidget);
    expect(
      find.text('The pull request merged and this work item is closed.'),
      findsOneWidget,
    );
    expect(
      find.text('It was merged and closed.'),
      findsOneWidget,
      reason: 'conflict text stays visible even after asks clear',
    );
  });

  testWidgets('a merged pull request does not complete the item by itself', (
    tester,
  ) async {
    await pumpKit(
      tester,
      WorkItemScreen(
        item: WorkItemView.of(
          'local',
          item(
            state: 'ready',
            prs: [factoryPR(state: 'merged')],
          ),
        ),
        now: now,
      ),
      width: 1000,
      height: 2200,
    );

    // Nothing is inferred from the forge's state: the person still decides.
    expect(find.text('Complete'), findsOneWidget);
    expect(
      find.text('Merge and complete'),
      findsOneWidget,
      reason: 'a merged pull request is not a completion the app infers',
    );
  });

  testWidgets('leaving an unsent proposal asks first, in the sheet', (
    tester,
  ) async {
    final model = RevisionModel(
      approved: '## Task 1\nRead the item.\n',
      spec: 'Ship.',
      baseRevision: 1,
      baseHash: 'hash-1',
      submit: (plan) async {},
    );
    addTearDown(model.dispose);
    await pumpKit(tester, revisionHost(model), width: 900, height: 1600);

    await tester.tap(find.text('Open'));
    await tester.pumpAndSettle();

    const typed = '## Task 1\nRead the item first.\n';
    await tester.enterText(find.byType(EditableText), typed);
    await tester.pump();

    // The sheet's own close is the most common exit, and it asks too.
    await tester.tap(find.byTooltip('Close'));
    await tester.pump();
    expect(
      find.textContaining('Your proposal has not been sent.'),
      findsOneWidget,
    );
    await tester.tap(find.text('Keep writing'));
    await tester.pump();
    expect(
      tester.widget<EditableText>(find.byType(EditableText)).controller.text,
      typed,
      reason: 'closing the sheet costs nothing that was typed',
    );

    // Cancel is another way out, and it asks before the text is lost.
    await tester.tap(find.text('Cancel'));
    await tester.pump();
    expect(
      find.textContaining('Your proposal has not been sent.'),
      findsOneWidget,
    );
    expect(
      find.byType(EditableText),
      findsNothing,
      reason: 'the question replaces the editor, in the same sheet',
    );

    await tester.tap(find.text('Keep writing'));
    await tester.pump();
    expect(
      tester.widget<EditableText>(find.byType(EditableText)).controller.text,
      typed,
      reason: 'the question costs nothing that was typed',
    );

    await tester.tap(find.text('Cancel'));
    await tester.pump();
    await tester.tap(find.text('Discard the proposal'));
    await tester.pumpAndSettle();
    expect(find.byType(RevisionSheet), findsNothing);
    expect(find.text('Open'), findsOneWidget);
  });

  testWidgets('a revision being written survives a refresh behind the sheet', (
    tester,
  ) async {
    final model = RevisionModel(
      approved: '## Task 1\nRead the item.\n',
      spec: 'Ship.',
      baseRevision: 1,
      baseHash: 'hash-1',
      submit: (plan) async {},
    );
    addTearDown(model.dispose);
    await pumpKit(tester, revisionHost(model), width: 900, height: 1600);
    await tester.tap(find.text('Open'));
    await tester.pumpAndSettle();

    const typed = '## Task 1\nRead the item first.\n';
    await tester.enterText(find.byType(EditableText), typed);
    await tester.pump();

    // The host refreshes underneath the open sheet, as a poll does.
    await pumpKit(tester, revisionHost(model), width: 900, height: 1600);
    await tester.pump();
    expect(
      tester.widget<EditableText>(find.byType(EditableText)).controller.text,
      typed,
      reason: 'a poll behind the sheet does not lose the proposal',
    );
  });

  testWidgets('a sending proposal cannot be dismissed', (tester) async {
    final gate = Completer<void>();
    final model = RevisionModel(
      approved: '## Task 1\nRead the item.\n',
      spec: 'Ship.',
      baseRevision: 1,
      baseHash: 'hash-1',
      submit: (plan) => gate.future,
    );
    addTearDown(model.dispose);
    await pumpKit(tester, revisionHost(model), width: 900, height: 1600);

    await tester.tap(find.text('Open'));
    await tester.pumpAndSettle();
    await tester.enterText(
      find.byType(EditableText),
      '## Task 1\nRead the item first.\n',
    );
    await tester.pump();
    await tester.tap(find.text('Send the proposal'));
    await tester.pump();
    expect(find.text('Sending…'), findsOneWidget);

    // A send in flight is not a loss, and it is not interrupted.
    await tester.tap(find.byTooltip('Close'));
    await tester.pump();
    expect(find.byType(RevisionSheet), findsOneWidget);

    gate.complete();
    await tester.pumpAndSettle();
    expect(find.byType(RevisionSheet), findsNothing);
  });

  // A paused item (factory pause and close D1, D3): the bridge clears the
  // decision when it stops the item and admits resume and close alone, so
  // the card offers exactly those two.
  FactoryItemStatus pausedStatus() => FactoryItemStatus(
    itemID: 'item-1',
    retryNeedsRounds: false,
    unpushed: 0,
    unpushedKnown: false,
    observedAt: '2026-11-17T09:45:00Z',
    waitingSince: '2026-11-17T09:45:00Z',
    actions: const ['resume', 'close'],
  );

  testWidgets('a paused item offers Resume and Close, and Resume sends '
      'resume', (tester) async {
    var resumed = 0;
    await pumpKit(
      tester,
      ItemAsks(
        item: WorkItemView.of(
          'local',
          item(state: 'stopped'),
          status: pausedStatus(),
        ),
        now: now,
        onResume: () async => resumed++,
        onClose: (reason, closePR) async {},
      ),
      width: 900,
      height: 1800,
    );

    expect(find.text(resumeLabel), findsOneWidget);
    expect(find.text(closeLabel), findsOneWidget);
    await tester.tap(find.text(resumeLabel));
    await tester.pump();
    expect(resumed, 1, reason: 'Resume is one click and sends resume');
  });

  testWidgets('a host that cannot resume or close draws neither action', (
    tester,
  ) async {
    await pumpKit(
      tester,
      ItemAsks(
        item: WorkItemView.of(
          'local',
          item(state: 'stopped'),
          status: pausedStatus(),
        ),
        now: now,
      ),
      width: 900,
      height: 1800,
    );

    expect(find.text(resumeLabel), findsNothing);
    expect(find.text(closeLabel), findsNothing);
  });

  testWidgets('Close asks for a reason and whether to close the pull '
      'request', (tester) async {
    String? reason;
    bool? closePR;
    await pumpKit(
      tester,
      ItemAsks(
        item: WorkItemView.of(
          'local',
          item(state: 'stopped'),
          status: pausedStatus(),
        ),
        now: now,
        onResume: () async {},
        onClose: (r, pr) async {
          reason = r;
          closePR = pr;
        },
      ),
      width: 900,
      height: 1800,
    );

    await tester.tap(find.text(closeLabel));
    await tester.pump();
    // The form is drawn in place, as the retry's is.
    expect(find.text(closeWorkTitle), findsOneWidget);
    // The primary sends nothing until there is a reason.
    await tester.tap(find.widgetWithText(Btn, closeLabel));
    await tester.pump();
    expect(reason, isNull);

    await tester.enterText(find.byType(EditableText), 'Superseded by #12');
    await tester.pump();
    await tester.tap(find.text(closePRLabel));
    await tester.pump();
    expect(find.text(closePRSelectedLabel), findsOneWidget);

    await tester.tap(find.widgetWithText(Btn, closeLabel));
    await tester.pump();
    expect(reason, 'Superseded by #12');
    expect(closePR, isTrue);
  });

  testWidgets('a summary item with no proposals keeps its waiting-change ask', (
    tester,
  ) async {
    final summary = factoryItem(
      id: 'item-1',
      state: 'implementing',
      history: [factoryEvent(1, 'created', 'the draft was created')],
    );
    final status = FactoryItemStatus(
      itemID: 'item-1',
      retryNeedsRounds: false,
      unpushed: 0,
      unpushedKnown: false,
      observedAt: '2026-11-17T12:00:00Z',
      waitingSince: '2026-11-17T11:00:00Z',
      pendingRevision: FactoryPendingPlanChange.fromJson({
        'id': 'rev-plan-change',
        'version': 3,
        'baseRevision': 1,
        'baseHash': 'hash-1',
        'candidateHash': 'candidate-rev-plan-change',
        'createdBy': 'thread:t-1',
        'createdAt': '2026-11-17T11:00:00Z',
        'status': 'awaiting_authorization',
      }),
    );
    final view = WorkItemView.of('local', summary, status: status, now: now);
    expect(view.planChange, isNull, reason: 'a summary carries no proposals');
    await pumpKit(
      tester,
      ItemAsks(item: view, now: now, drawsPlanChange: true),
      width: 900,
      height: 1200,
    );

    // No card to draw, so the generic ask stays rather than the change going
    // unseen (spec G2).
    expect(find.text('Plan change proposed'), findsOneWidget);
  });

  testWidgets('re-proposing a stale change keeps its reason', (tester) async {
    final subject = FactoryItem.fromJson({
      ...item().toJson(),
      'proposals': [
        {
          'id': 'rev-plan-change',
          'version': 3,
          'baseRevision': 1,
          'baseHash': 'hash-1',
          'plan': '## Task 1\nRead it.\n',
          'spec': 'A spec.',
          'candidateHash': 'candidate-rev',
          'createdBy': 'thread:t-1',
          'autoAssess': false,
          'status': 'proposed',
          'assessmentState': 'not_requested',
          'reason': 'The first plan missed the cache.',
          'createdAt': '2026-11-17T11:00:00Z',
          'updatedAt': '2026-11-17T11:00:00Z',
        },
      ],
    });
    final started = (await tester.runAsync(() => start(subject)))!;
    final view = WorkItemView.of('local', subject, now: now);
    await pumpKit(tester, const SizedBox.shrink(), width: 400, height: 400);
    final context = tester.element(find.byType(SizedBox).last);
    await tester.runAsync(() async {
      final asks = nowItemAsks(
        started.store,
        view,
        context: context,
        now: now,
        command: (action) async {
          await action();
        },
      );
      await asks.onReproposePlanChange!();
    });

    final body = lastCommand(started.fixture);
    final revision = body['revision'] as Map<String, dynamic>;
    expect(revision['reason'], 'The first plan missed the cache.');
  });

  testWidgets('a refused close says why and keeps the reason', (tester) async {
    await pumpKit(
      tester,
      ItemAsks(
        item: WorkItemView.of(
          'local',
          item(state: 'stopped'),
          status: pausedStatus(),
        ),
        now: now,
        onResume: () async {},
        onClose: (reason, closePR) async =>
            throw StateError('the item moved on while you were deciding'),
      ),
      width: 900,
      height: 1800,
    );

    await tester.tap(find.text(closeLabel));
    await tester.pump();
    await tester.enterText(find.byType(EditableText), 'Superseded');
    await tester.pump();
    await tester.tap(find.widgetWithText(Btn, closeLabel));
    await tester.pumpAndSettle();

    // The bridge's refusal is in its own words, and the reason stays in the
    // field so deciding again costs no retyping.
    expect(
      find.textContaining('moved on while you were deciding'),
      findsOneWidget,
    );
    expect(
      tester.widget<EditableText>(find.byType(EditableText)).controller.text,
      'Superseded',
    );
  });

  FactoryStack stackOn(List<String> needs) => FactoryStack.fromJson({
    'baseBranch': 'marshal/factory/${needs.first.substring(0, 8)}',
    'kind': 'need',
    'state': 'stacked',
    'needs': [
      for (final id in needs)
        {'itemId': id, 'headSha': 'head-$id', 'merged': false},
    ],
  });

  FactoryItem stackItem(
    String id,
    String title, {
    String state = 'ready',
    List<String> needs = const [],
    int number = 16,
  }) => factoryItem(
    id: id,
    title: title,
    state: state,
    needs: needs,
    stack: needs.isEmpty ? null : stackOn(needs),
    prs: [
      factoryPR(
        number: number,
        baseRef: needs.isEmpty ? 'main' : 'marshal/factory/8daf8119',
      ),
    ],
  );

  StackMergeModel stackMergeModel(String id) => StackMergeModel(
    itemID: id,
    initialPreview: const FactoryStackPreview(rows: []),
    preview: (_) async => const FactoryStackPreview(rows: []),
    merge: (_) async => const FactoryStackMergeAnswer(id: 'stack-1', items: []),
  );

  Future<void> pumpStack(
    WidgetTester tester,
    FactoryItem top,
    List<FactoryItem> items,
  ) => pumpKit(
    tester,
    ItemAsks(
      item: WorkItemView.of('local', top, items: items),
      now: now,
      onOpenItem: (_) {},
      stackMergeFor: stackMergeModel,
    ),
    width: 900,
    height: 1600,
  );

  testWidgets('a ready stack\u2019s card names the other item without its ID', (
    tester,
  ) async {
    const baseID = 'bbbbbbbb0b1c2d3e4f5061728394a5b';
    final base = stackItem(baseID, 'Search remembers its filters');
    final top = stackItem(
      'aaaaaaaa0b1c2d3e4f5061728394a5b',
      'Filters can be shared',
      needs: [baseID],
      number: 17,
    );
    await pumpStack(tester, top, [base, top]);

    expect(
      find.text(
        'It is built on \u201cSearch remembers its filters\u201d, which has '
        'not merged yet',
      ),
      findsOneWidget,
    );
    expect(
      find.text('That one is ready too. Merge stack merges them in order.'),
      findsOneWidget,
    );
    expect(find.textContaining('bbbbbbbb'), findsNothing);
  });

  testWidgets('its Merge stack button is in the card, and it lists no rows', (
    tester,
  ) async {
    const baseID = 'bbbbbbbb0b1c2d3e4f5061728394a5b';
    final base = stackItem(baseID, 'Search remembers its filters');
    final top = stackItem(
      'aaaaaaaa0b1c2d3e4f5061728394a5b',
      'Filters can be shared',
      needs: [baseID],
      number: 17,
    );
    await pumpStack(tester, top, [base, top]);

    expect(find.widgetWithText(Btn, 'Merge stack (2)'), findsOneWidget);
    expect(find.byType(RowItem), findsNothing);
    expect(find.text('Its merge comes before this work'), findsNothing);
  });

  testWidgets('two needs are named together, in the plural', (tester) async {
    const baseID = 'bbbbbbbb0b1c2d3e4f5061728394a5b';
    const secondID = 'cccccccc0b1c2d3e4f5061728394a5b';
    final base = stackItem(baseID, 'Search remembers its filters', number: 16);
    final second = stackItem(secondID, 'The second base', number: 17);
    final top = stackItem(
      'aaaaaaaa0b1c2d3e4f5061728394a5b',
      'Filters can be shared',
      needs: [baseID, secondID],
      number: 18,
    );
    await pumpStack(tester, top, [base, second, top]);

    expect(
      find.text(
        'It is built on \u201cSearch remembers its filters\u201d and \u201cThe '
        'second base\u201d, which have not merged yet',
      ),
      findsOneWidget,
    );
    expect(
      find.text('Those are ready too. Merge stack merges them in order.'),
      findsOneWidget,
    );
    expect(find.widgetWithText(Btn, 'Merge stack (3)'), findsOneWidget);
  });

  testWidgets('an item whose need is not ready keeps the longer card', (
    tester,
  ) async {
    const baseID = 'bbbbbbbb0b1c2d3e4f5061728394a5b';
    final base = stackItem(
      baseID,
      'Search remembers its filters',
      state: 'implementing',
    );
    final top = stackItem(
      'aaaaaaaa0b1c2d3e4f5061728394a5b',
      'Filters can be shared',
      needs: [baseID],
      number: 17,
    );
    await pumpStack(tester, top, [base, top]);

    expect(find.textContaining('It is built on'), findsNothing);
    expect(
      find.textContaining('The work is ready and merges after'),
      findsOneWidget,
    );
    expect(find.text('Its merge comes before this work'), findsOneWidget);
  });

  testWidgets('a running stack draws its progress card in place of the '
      'completion ask', (tester) async {
    const progress = StackProgress(
      id: 'stack-1',
      rows: [
        (
          itemID: 'item-base',
          title: 'The base',
          number: 16,
          state: FactoryStackMergeState.factoryStackMergeMerged,
          line: 'Merged.',
        ),
        (
          itemID: 'item-top',
          title: 'The top',
          number: 17,
          state: FactoryStackMergeState.factoryStackMergeMerging,
          line: 'Waiting for checks on #17.',
        ),
      ],
      merged: 1,
      state: StackProgressState.running,
      line: 'Merged 1 of 2. Waiting for checks on #17.',
    );
    await pumpKit(
      tester,
      ItemAsks(
        item: WorkItemView.of('local', item(state: 'ready')),
        now: now,
        stackProgress: progress,
        onOpenItem: (_) {},
        onStopStack: (_) async {},
      ),
      width: 900,
      height: 1600,
    );

    // The card speaks for the completion ask (M9): the ask's own title is not
    // drawn beside it, and the running stack offers *Stop after this one*.
    expect(find.text(progress.heading), findsOneWidget);
    expect(find.text(progress.sentence), findsOneWidget);
    expect(find.text('Stop after this one'), findsOneWidget);
    expect(find.text('The work is ready to finish'), findsNothing);
  });
}
