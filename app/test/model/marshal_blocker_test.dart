import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart' show Unauthorized;
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/local_time.dart' show exactTimeLabel;
import 'package:marshal_app/src/model/marshal_blocker.dart';
import 'package:marshal_app/src/model/marshal_supervisor.dart';
import 'package:marshal_app/src/model/marshal_work.dart';
import 'package:marshal_app/src/model/pulls_model.dart';
import 'package:marshal_app/src/model/work_item_model.dart' show Stage;

import '../support/fake_bridge.dart';
import '../support/pulls.dart';
import 'support.dart';

/// The blocker detail (supervisor design D4, plan 07-blocker task 1): joins a
/// scoped work item to the whole Factory record, the pull request checks and
/// the recorded head, and never claims a current failure for a moved or unknown
/// head. A retry is reviewed, revalidated and dispatched only on the target
/// that was reviewed; an uncertain result needs reconciliation.
void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  MarshalWorkItem itemOf({
    String id = 'item-1',
    String title = 'Ship the blocker detail',
    String state = 'reviewing',
    MarshalWorkOwnership ownership = MarshalWorkOwnership.single,
    MarshalReadiness readiness = MarshalReadiness.approved,
    String? waiting,
    List<String> blockers = const [],
    MarshalWorkCompletion? completion,
  }) => MarshalWorkItem(
    id: id,
    instance: 'd-a',
    host: 'local',
    projectId: 'p-a',
    projectRoot: '/home/u/alpha',
    title: title,
    state: state,
    stage: Stage.implement,
    ownership: ownership,
    readiness: readiness,
    waiting: waiting,
    completion: completion,
    needs: const [],
    neededBy: const [],
    notAlongside: const [],
    unresolvedNeeds: const [],
    blockers: blockers,
    updatedAt: DateTime.utc(2026, 11, 17, 11, 48),
    detail: true,
  );

  MarshalWork workOf(
    List<MarshalWorkItem> items, {
    List<MarshalWorkEdge> needs = const [],
  }) => MarshalWork(
    scope: const MarshalScope(
      servingHost: 'local',
      servingInstance: 'd-a',
      kind: MarshalScopeKind.task,
      taskId: 't-1',
      hostLocal: false,
      entries: [
        MarshalScopeEntry(
          instance: 'd-a',
          host: 'local',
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
    items: items,
    needs: needs,
    notAlongside: const [],
    unresolvedNeeds: const [],
    cycles: const [],
    partial: false,
    limited: false,
    cachedOnly: false,
    readFailure: null,
    assignmentsFailure: null,
    assignmentsAt: now,
  );

  FactoryDecision decisionOf({
    String id = 'decision-1',
    String kind = 'exhausted',
    String effectID = 'effect-1',
    String reason = 'The repair rounds are used up',
  }) => FactoryDecision(
    id: id,
    kind: kind,
    question: 'Retry the checks?',
    reason: reason,
    effectID: effectID,
    createdAt: '2026-11-17T09:40:00Z',
  );

  FactoryItemStatus statusOf({
    String id = 'item-1',
    List<String>? actions = const ['retry'],
    bool retryNeedsRounds = false,
    bool? retryNeedsMerges,
    String? next = 'implement',
    int? nextRound = 2,
    String? cause = 'step_failed',
    FactoryWorkerStatus? worker,
  }) => FactoryItemStatus(
    itemID: id,
    cause: cause,
    next: next,
    nextRound: nextRound,
    retryNeedsRounds: retryNeedsRounds,
    retryNeedsMerges: retryNeedsMerges,
    worker: worker,
    unpushed: 0,
    unpushedKnown: false,
    observedAt: '2026-11-17T09:45:00Z',
    waitingSince: '2026-11-17T09:45:00Z',
    actions: actions,
  );

  FactoryItem blockedItem({
    String id = 'item-1',
    String repo = 'acme/widgets',
    int version = 3,
    FactoryDecision? decision,
    List<FactoryPR>? prs,
    DateTime? updatedAt,
  }) => factoryItem(
    id: id,
    title: 'Ship the blocker detail',
    state: 'needs_input',
    project: '/home/u/alpha',
    repo: repo,
    version: version,
    decision: decision ?? decisionOf(),
    prs:
        prs ??
        [
          FactoryPR(
            number: 559,
            url: 'https://forge.example/acme/widgets/pull/559',
            nodeID: 'node-559',
            headRef: 'factory/item-1',
            baseRef: 'main',
            headSHA: 'head-1',
            baseSHA: 'base-1',
            state: 'open',
            draft: false,
          ),
        ],
    updatedAt: updatedAt ?? DateTime.utc(2026, 11, 17, 11, 48),
  );

  Future<(ModelFixture, FactoryStore)> factoryWith({
    FactoryItem? item,
    FactoryItemStatus? status,
    Map<String, FactoryItemStatus> statuses = const {},
  }) async {
    final held = item ?? blockedItem();
    final fixture = await ModelFixture.start([
      FixtureHost(
        name: 'local',
        projects: [project('/home/u/alpha')],
        factoryItems: [held],
        factoryStatuses: {
          held.id: status ?? statusOf(id: held.id),
          ...statuses,
        },
      ),
    ]);
    await fixture.refresh();
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await factory.refresh('local');
    return (fixture, factory);
  }

  PullView failingView({
    int number = 559,
    String repo = 'acme/widgets',
    String host = 'local',
    String head = 'head-1',
    String projectRoot = '/home/u/alpha',
    List<PullCheckView> checks = const [
      PullCheckView(
        'build',
        PullCheckState.passed,
        url: 'https://forge.example/acme/widgets/runs/1',
      ),
      PullCheckView(
        'unit',
        PullCheckState.failed,
        logTail: '--- FAIL: TestUnit (0.12s)',
        url: 'https://forge.example/acme/widgets/runs/2',
      ),
    ],
    String? failureTail,
    DateTime? updatedAt,
  }) => pullView(
    number: number,
    repo: repo,
    host: host,
    head: head,
    projectRoot: projectRoot,
    group: PullGroup.failing,
    checks: checks,
    failureTail: failureTail,
    updatedAt: updatedAt ?? DateTime.utc(2026, 11, 17, 11, 50),
  );

  test(
    'a failed check shows its dependents, tail, age and verified source',
    () async {
      final (_, factory) = await factoryWith(status: statusOf());
      final blocked = itemOf();
      final first = itemOf(
        id: 'dep-1',
        title: 'Update the panel',
        readiness: MarshalReadiness.queued,
        waiting: 'need',
      );
      final second = itemOf(
        id: 'dep-2',
        title: 'Run the acceptance',
        readiness: MarshalReadiness.queued,
        waiting: 'need',
      );
      final work = workOf(
        [blocked, first, second],
        needs: const [
          MarshalWorkEdge(
            from: 'item-1',
            to: 'dep-1',
            instance: 'd-a',
            projectId: 'p-a',
          ),
          MarshalWorkEdge(
            from: 'item-1',
            to: 'dep-2',
            instance: 'd-a',
            projectId: 'p-a',
          ),
        ],
      );

      final blocker = buildMarshalBlocker(
        work: work,
        item: blocked,
        pulls: [failingView()],
        factory: factory,
        host: 'local',
        now: now,
      );

      expect(blocker.state, MarshalBlockerState.failingCheck);
      expect(blocker.head, MarshalBlockerHead.current);
      expect(blocker.currentFailure, isTrue);
      expect(blocker.failingCheck?.name, 'unit');
      expect(blocker.failureTail, '--- FAIL: TestUnit (0.12s)');
      expect(blocker.ageWords, '10m');
      expect(blocker.pullId, 'acme/widgets#559');
      expect(blocker.dependents.map((d) => d.title), [
        'Update the panel',
        'Run the acceptance',
      ]);
      expect(
        blocker.dependents.first.reason,
        'Waiting on need',
        reason: 'the reverse dependency link says why it waits',
      );
      expect(blocker.canOpenCheck, isTrue);
      expect(
        blocker.failingCheck?.source,
        Uri.parse('https://forge.example/acme/widgets/runs/2'),
      );

      expect(blocker.retry, isNotNull);
      expect(blocker.retry?.host, 'local');
      expect(blocker.retry?.projectRoot, '/home/u/alpha');
      expect(blocker.retry?.itemId, 'item-1');
      expect(blocker.retry?.decisionId, 'decision-1');
      expect(blocker.retry?.effectId, 'effect-1');
      expect(blocker.retry?.effectWords, 'Starts implementation round 2');
      expect(blocker.retry?.rounds, 0);
      expect(blocker.reconcile, isNull);
    },
  );

  test("a blocker's reason says its times as local exact times", () async {
    final (_, factory) = await factoryWith(
      item: blockedItem(
        decision: decisionOf(
          reason: 'The repair rounds are used up at 2026-12-28T00:00:00Z',
        ),
      ),
    );
    final blocked = itemOf();
    final blocker = buildMarshalBlocker(
      work: workOf([blocked]),
      item: blocked,
      pulls: [failingView()],
      factory: factory,
      host: 'local',
      now: now,
    );
    final label = exactTimeLabel(DateTime.utc(2026, 12, 28));
    expect(blocker.retry!.decisionReason, contains(label));
    expect(blocker.retry!.decisionReason, isNot(contains('T00:00:00Z')));
  });

  test('the pull request tail wins over the check tail', () async {
    final (_, factory) = await factoryWith();
    final blocked = itemOf();
    final blocker = buildMarshalBlocker(
      work: workOf([blocked]),
      item: blocked,
      pulls: [failingView(failureTail: '--- FAIL: TestPullTail (1.2s)')],
      factory: factory,
      host: 'local',
      now: now,
    );
    expect(blocker.failureTail, '--- FAIL: TestPullTail (1.2s)');
  });

  test('two repositories both holding PR 559 are two pull requests', () async {
    final (_, factory) = await factoryWith();
    final blocked = itemOf();
    final work = workOf([blocked]);
    final other = failingView(
      repo: 'acme/other',
      checks: const [
        PullCheckView('unit', PullCheckState.failed, url: null),
        PullCheckView('other-check', PullCheckState.failed, url: null),
      ],
    );
    final mine = failingView(
      checks: const [PullCheckView('unit', PullCheckState.failed, url: null)],
    );

    final blocker = buildMarshalBlocker(
      work: work,
      item: blocked,
      pulls: [other, mine],
      factory: factory,
      host: 'local',
      now: now,
    );

    expect(blocker.repo, 'acme/widgets');
    expect(blocker.number, 559);
    expect(blocker.failingCheck?.name, 'unit');
    expect(
      blocker.pullHost,
      'local',
      reason: 'the matching view carries its host',
    );

    // A pull request for the same number in another repository never matches
    // an item in this repository: its failure is not this item's.
    final borrowed = buildMarshalBlocker(
      work: work,
      item: blocked,
      pulls: [other],
      factory: factory,
      host: 'local',
      now: now,
    );
    expect(borrowed.head, MarshalBlockerHead.unknown);
    expect(borrowed.state, MarshalBlockerState.unknownHead);
    expect(borrowed.failingCheck, isNull);
    expect(borrowed.currentFailure, isFalse);
  });

  test('a missing log says none is available', () async {
    final (_, factory) = await factoryWith();
    final blocked = itemOf();
    final blocker = buildMarshalBlocker(
      work: workOf([blocked]),
      item: blocked,
      pulls: [
        failingView(
          checks: const [
            PullCheckView('unit', PullCheckState.failed, logTail: ''),
          ],
          failureTail: '',
        ),
      ],
      factory: factory,
      host: 'local',
      now: now,
    );
    expect(blocker.state, MarshalBlockerState.failingCheck);
    expect(blocker.failingCheck?.name, 'unit');
    expect(blocker.failureTail, isNull);
    expect(blocker.canOpenCheck, isFalse);
  });

  test('a force-push while open is moved, never a current failure', () async {
    final (_, factory) = await factoryWith();
    final blocked = itemOf();
    final blocker = buildMarshalBlocker(
      work: workOf([blocked]),
      item: blocked,
      pulls: [failingView(head: 'head-2')],
      factory: factory,
      host: 'local',
      now: now,
    );
    expect(blocker.head, MarshalBlockerHead.moved);
    expect(blocker.state, MarshalBlockerState.movedHead);
    expect(blocker.recordedHeadSha, 'head-1');
    expect(blocker.observedHeadSha, 'head-2');
    expect(blocker.failingCheck, isNull);
    expect(blocker.failureTail, isNull);
    expect(blocker.currentFailure, isFalse);
    expect(blocker.statusWords, isNot(contains('Checks failing')));
  });

  test('an item with no recorded pull request has an unknown head', () async {
    final (_, factory) = await factoryWith(item: blockedItem(prs: const []));
    final blocked = itemOf();
    final blocker = buildMarshalBlocker(
      work: workOf([blocked]),
      item: blocked,
      pulls: [failingView()],
      factory: factory,
      host: 'local',
      now: now,
    );
    expect(blocker.state, MarshalBlockerState.unknownHead);
    expect(blocker.failingCheck, isNull);
    expect(blocker.currentFailure, isFalse);
  });

  test('a decision replaced before confirm sends no command', () async {
    final (fixture, factory) = await factoryWith();
    final blocked = itemOf();
    final blocker = buildMarshalBlocker(
      work: workOf([blocked]),
      item: blocked,
      pulls: [failingView()],
      factory: factory,
      host: 'local',
      now: now,
    );
    final review = blocker.retry!;
    expect(review.decisionId, 'decision-1');

    // The decision was replaced while the person reviewed the retry. The
    // revalidation reads the new record and the existing retry is not sent.
    fixture.serve('local', '/api/factory/items/item-1', {
      'item': blockedItem(decision: decisionOf(id: 'decision-2')).toJson(),
    });
    final result = await confirmMarshalBlockerRetry(
      factory: factory,
      review: review,
    );

    expect(result.outcome, MarshalBlockerOutcome.stale);
    expect(result.words, contains('decision changed'));
    final posts = fixture
        .requests('local')
        .where((request) => request.method == 'POST')
        .toList();
    expect(posts, isEmpty, reason: 'no command on a stale target');
  });

  test('an item whose version moved before confirm sends nothing', () async {
    final (fixture, factory) = await factoryWith();
    final blocked = itemOf();
    final review = buildMarshalBlocker(
      work: workOf([blocked]),
      item: blocked,
      pulls: [failingView()],
      factory: factory,
      host: 'local',
      now: now,
    ).retry!;

    fixture.serve('local', '/api/factory/items/item-1', {
      'item': blockedItem(version: 4).toJson(),
    });
    final result = await confirmMarshalBlockerRetry(
      factory: factory,
      review: review,
    );

    expect(result.outcome, MarshalBlockerOutcome.stale);
    expect(
      fixture.requests('local').where((request) => request.method == 'POST'),
      isEmpty,
    );
  });

  test('a denied status offers no retry and says why', () async {
    final (_, factory) = await factoryWith(
      status: statusOf(actions: const ['stop']),
    );
    final blocked = itemOf();
    final blocker = buildMarshalBlocker(
      work: workOf([blocked]),
      item: blocked,
      pulls: [failingView()],
      factory: factory,
      host: 'local',
      now: now,
    );
    expect(blocker.retry, isNull);
    expect(blocker.reconcile, isNull);
    expect(
      blocker.actionReason,
      'The daemon does not offer a retry for this item.',
    );
  });

  test('a retry with a spent allowance notes its effect and limit', () async {
    final (_, factory) = await factoryWith(
      status: statusOf(retryNeedsRounds: true, retryNeedsMerges: true),
    );
    final blocked = itemOf();
    final blocker = buildMarshalBlocker(
      work: workOf([blocked]),
      item: blocked,
      pulls: [failingView()],
      factory: factory,
      host: 'local',
      now: now,
    );
    expect(blocker.retry?.rounds, 1);
    expect(blocker.retry?.merges, 1);
  });

  test('an unknown outcome offers reconciliation, not another retry', () async {
    final (_, factory) = await factoryWith(
      item: blockedItem(
        decision: decisionOf(
          id: 'decision-recovery',
          kind: 'recovery',
          reason: 'the seed may or may not have run',
        ),
      ),
      status: statusOf(actions: const ['reconcile']),
    );
    final blocked = itemOf();
    final blocker = buildMarshalBlocker(
      work: workOf([blocked]),
      item: blocked,
      pulls: [failingView()],
      factory: factory,
      host: 'local',
      now: now,
    );
    expect(blocker.retry, isNull);
    expect(blocker.reconcile, isNotNull);
    expect(blocker.reconcile?.decisionId, 'decision-recovery');
  });

  test('a conflict keeps the view and sends one command', () async {
    final (fixture, factory) = await factoryWith();
    final blocked = itemOf();
    final review = buildMarshalBlocker(
      work: workOf([blocked]),
      item: blocked,
      pulls: [failingView()],
      factory: factory,
      host: 'local',
      now: now,
    ).retry!;

    fixture.serve('local', '/api/factory/items/item-1', {
      'item': blockedItem().toJson(),
    });
    fixture.bridges['local']!.reply(
      'POST',
      '/api/factory/items/item-1/commands',
      const FakeReply(
        409,
        headers: {'content-type': 'application/json'},
        body: '{"error":"the item changed while you were deciding"}',
      ),
    );

    final result = await confirmMarshalBlockerRetry(
      factory: factory,
      review: review,
    );

    expect(result.outcome, MarshalBlockerOutcome.conflict);
    expect(result.words, isNotEmpty);
    expect(
      fixture
          .requests('local')
          .where((request) => request.method == 'POST')
          .length,
      1,
      reason: 'one confirmed retry, never a silent second command',
    );
  });

  test('a confirmed retry dispatches the existing retry once', () async {
    final (fixture, factory) = await factoryWith();
    final blocked = itemOf();
    final review = buildMarshalBlocker(
      work: workOf([blocked]),
      item: blocked,
      pulls: [failingView()],
      factory: factory,
      host: 'local',
      now: now,
    ).retry!;

    final after = factoryItem(
      id: 'item-1',
      title: 'Ship the blocker detail',
      state: 'implementing',
      project: '/home/u/alpha',
      repo: 'acme/widgets',
      version: 4,
    );
    fixture
      ..serve('local', '/api/factory/items/item-1', {
        'item': blockedItem().toJson(),
      })
      ..bridges['local']!.reply(
        'POST',
        '/api/factory/items/item-1/commands',
        FakeReply(
          200,
          headers: const {'content-type': 'application/json'},
          body: jsonEncode({'item': after.toJson()}),
        ),
      );

    final result = await confirmMarshalBlockerRetry(
      factory: factory,
      review: review,
    );

    expect(result.outcome, MarshalBlockerOutcome.retried);
    final posts = fixture
        .requests('local')
        .where((request) => request.method == 'POST')
        .toList();
    expect(posts, hasLength(1));
    final body = jsonDecode(posts.single.body) as Map<String, dynamic>;
    expect(body['kind'], 'retry');
    expect(body['decisionId'], 'decision-1');
    expect(body['reason'], review.reason);
    expect(body['additionalRounds'], 0);
  });

  test('a refused retry names the bridge words', () async {
    final (fixture, factory) = await factoryWith();
    final blocked = itemOf();
    final review = buildMarshalBlocker(
      work: workOf([blocked]),
      item: blocked,
      pulls: [failingView()],
      factory: factory,
      host: 'local',
      now: now,
    ).retry!;

    fixture
      ..serve('local', '/api/factory/items/item-1', {
        'item': blockedItem().toJson(),
      })
      ..bridges['local']!.reply(
        'POST',
        '/api/factory/items/item-1/commands',
        const FakeReply(
          400,
          headers: {'content-type': 'application/json'},
          body: '{"error":"that retry is not allowed now"}',
        ),
      );

    final result = await confirmMarshalBlockerRetry(
      factory: factory,
      review: review,
    );

    expect(result.outcome, MarshalBlockerOutcome.refused);
    expect(result.words, 'that retry is not allowed now');
  });

  test('an unauthorized retry is denied', () async {
    final (fixture, factory) = await factoryWith();
    final blocked = itemOf();
    final review = buildMarshalBlocker(
      work: workOf([blocked]),
      item: blocked,
      pulls: [failingView()],
      factory: factory,
      host: 'local',
      now: now,
    ).retry!;

    fixture
      ..serve('local', '/api/factory/items/item-1', {
        'item': blockedItem().toJson(),
      })
      ..bridges['local']!.reply(
        'POST',
        '/api/factory/items/item-1/commands',
        const FakeReply(
          401,
          headers: {'content-type': 'application/json'},
          body: '{"error":"the bridge refused the token"}',
        ),
      );

    final result = await confirmMarshalBlockerRetry(
      factory: factory,
      review: review,
    );

    expect(result.outcome, MarshalBlockerOutcome.denied);
  });

  test('an uncertain result requires reconciliation', () async {
    final (fixture, factory) = await factoryWith();
    final blocked = itemOf();
    final review = buildMarshalBlocker(
      work: workOf([blocked]),
      item: blocked,
      pulls: [failingView()],
      factory: factory,
      host: 'local',
      now: now,
    ).retry!;

    fixture
      ..serve('local', '/api/factory/items/item-1', {
        'item': blockedItem().toJson(),
      })
      ..bridges['local']!.reply(
        'POST',
        '/api/factory/items/item-1/commands',
        const FakeReply(
          503,
          headers: {'content-type': 'application/json'},
          body: '{"error":"the bridge is restarting"}',
        ),
      );

    final result = await confirmMarshalBlockerRetry(
      factory: factory,
      review: review,
    );

    expect(result.outcome, MarshalBlockerOutcome.uncertain);
    expect(result.needsReconciliation, isTrue);
    expect(result.words, contains('Reconcile'));
  });

  test(
    'a reconciliation re-reads and dispatches the existing command',
    () async {
      final (fixture, factory) = await factoryWith(
        item: blockedItem(
          decision: decisionOf(
            id: 'decision-recovery',
            kind: 'recovery',
            reason: 'the seed may or may not have run',
          ),
        ),
        status: statusOf(actions: const ['reconcile']),
      );
      final blocked = itemOf();
      final review = buildMarshalBlocker(
        work: workOf([blocked]),
        item: blocked,
        pulls: [failingView()],
        factory: factory,
        host: 'local',
        now: now,
      ).reconcile!;

      final after = factoryItem(
        id: 'item-1',
        title: 'Ship the blocker detail',
        state: 'implementing',
        project: '/home/u/alpha',
        repo: 'acme/widgets',
        version: 4,
      );
      fixture
        ..serve('local', '/api/factory/items/item-1', {
          'item': blockedItem(
            decision: decisionOf(
              id: 'decision-recovery',
              kind: 'recovery',
              reason: 'the seed may or may not have run',
            ),
          ).toJson(),
        })
        ..bridges['local']!.reply(
          'POST',
          '/api/factory/items/item-1/commands',
          FakeReply(
            200,
            headers: const {'content-type': 'application/json'},
            body: jsonEncode({'item': after.toJson()}),
          ),
        );

      final result = await reconcileMarshalBlockerOutcome(
        factory: factory,
        review: review,
      );

      expect(result.outcome, MarshalBlockerOutcome.reconciled);
      final posts = fixture
          .requests('local')
          .where((request) => request.method == 'POST')
          .toList();
      expect(posts, hasLength(1));
      final body = jsonDecode(posts.single.body) as Map<String, dynamic>;
      expect(body['kind'], 'recover');
    },
  );

  test(
    'a reconciliation whose decision was replaced sends no command',
    () async {
      final (fixture, factory) = await factoryWith(
        item: blockedItem(
          decision: decisionOf(
            id: 'decision-recovery',
            kind: 'recovery',
            reason: 'the seed may or may not have run',
          ),
        ),
        status: statusOf(actions: const ['reconcile']),
      );
      final blocked = itemOf();
      final review = buildMarshalBlocker(
        work: workOf([blocked]),
        item: blocked,
        pulls: [failingView()],
        factory: factory,
        host: 'local',
        now: now,
      ).reconcile!;
      expect(review.decisionId, 'decision-recovery');

      fixture.serve('local', '/api/factory/items/item-1', {
        'item': blockedItem(
          decision: decisionOf(id: 'decision-2', kind: 'recovery'),
        ).toJson(),
      });
      final replaced = await reconcileMarshalBlockerOutcome(
        factory: factory,
        review: review,
      );
      expect(replaced.outcome, MarshalBlockerOutcome.stale);
      expect(replaced.words, contains('decision changed'));

      fixture.serve('local', '/api/factory/items/item-1', {
        'item': blockedItem(
          decision: decisionOf(
            id: 'decision-recovery',
            kind: 'recovery',
            effectID: 'effect-2',
          ),
        ).toJson(),
      });
      final effect = await reconcileMarshalBlockerOutcome(
        factory: factory,
        review: review,
      );
      expect(effect.outcome, MarshalBlockerOutcome.stale);
      expect(effect.words, contains('decision changed'));
      expect(
        fixture.requests('local').where((request) => request.method == 'POST'),
        isEmpty,
        reason: 'no command on a stale target',
      );
    },
  );

  test('a reconciliation on a moved version sends nothing', () async {
    final (fixture, factory) = await factoryWith(
      item: blockedItem(
        decision: decisionOf(
          id: 'decision-recovery',
          kind: 'recovery',
          reason: 'the seed may or may not have run',
        ),
      ),
      status: statusOf(actions: const ['reconcile']),
    );
    final blocked = itemOf();
    final review = buildMarshalBlocker(
      work: workOf([blocked]),
      item: blocked,
      pulls: [failingView()],
      factory: factory,
      host: 'local',
      now: now,
    ).reconcile!;

    fixture.serve('local', '/api/factory/items/item-1', {
      'item': blockedItem(
        version: 4,
        decision: decisionOf(
          id: 'decision-recovery',
          kind: 'recovery',
          reason: 'the seed may or may not have run',
        ),
      ).toJson(),
    });
    final result = await reconcileMarshalBlockerOutcome(
      factory: factory,
      review: review,
    );
    expect(result.outcome, MarshalBlockerOutcome.stale);
    expect(result.words, contains('item changed'));
    expect(
      fixture.requests('local').where((request) => request.method == 'POST'),
      isEmpty,
      reason: 'no command on a moved version',
    );
  });

  test('a reconciliation the daemon no longer offers sends nothing', () async {
    final (fixture, factory) = await factoryWith(
      item: blockedItem(
        decision: decisionOf(
          id: 'decision-recovery',
          kind: 'recovery',
          reason: 'the seed may or may not have run',
        ),
      ),
      status: statusOf(actions: const ['reconcile']),
    );
    final blocked = itemOf();
    final review = buildMarshalBlocker(
      work: workOf([blocked]),
      item: blocked,
      pulls: [failingView()],
      factory: factory,
      host: 'local',
      now: now,
    ).reconcile!;

    fixture.serve('local', '/api/factory/statuses', {
      'statuses': {
        'item-1': statusOf(actions: const ['stop']).toJson(),
      },
    });
    await factory.refresh('local');
    final result = await reconcileMarshalBlockerOutcome(
      factory: factory,
      review: review,
    );
    expect(result.outcome, MarshalBlockerOutcome.stale);
    expect(result.words, contains('no longer offers'));
    expect(
      fixture.requests('local').where((request) => request.method == 'POST'),
      isEmpty,
      reason: 'no command when the daemon no longer offers it',
    );
  });

  test('a command on an unauthorized read is denied', () async {
    final fixture = await ModelFixture.start([
      FixtureHost(name: 'local', projects: [project('/home/u/alpha')]),
    ]);
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    final blocked = itemOf();
    final review = MarshalBlockerRetry(
      host: 'local',
      projectId: 'p-a',
      projectRoot: '/home/u/alpha',
      itemId: 'item-1',
      itemTitle: 'Ship the blocker detail',
      decisionId: 'decision-1',
      decisionKind: 'exhausted',
      decisionReason: 'The repair rounds are used up',
      effectId: 'effect-1',
      effectWords: 'Starts implementation round 2',
      expectedVersion: 3,
      rounds: 0,
      merges: 0,
      reason: 'Retry from the Studio',
    );
    fixture.bridges['local']!.reply(
      'GET',
      '/api/factory/items/item-1',
      const FakeReply(
        401,
        headers: {'content-type': 'application/json'},
        body: '{"error":"the bridge refused the token"}',
      ),
    );

    final result = await confirmMarshalBlockerRetry(
      factory: factory,
      review: review,
    );

    expect(result.outcome, MarshalBlockerOutcome.denied);
    expect(
      fixture.requests('local').where((request) => request.method == 'POST'),
      isEmpty,
    );
    // The read path raises the same Unauthorized a caller sees elsewhere.
    await expectLater(
      factory.read('local', 'item-1'),
      throwsA(isA<Unauthorized>()),
    );
    // Keep the variable used: the blocked item names the id the test ships.
    expect(blocked.id, 'item-1');
  });
}
