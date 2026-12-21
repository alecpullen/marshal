import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/marshal_cards.dart';
import 'package:marshal_app/src/model/marshal_reference.dart';
import 'package:marshal_app/src/model/marshal_supervisor.dart';
import 'package:marshal_app/src/model/marshal_work.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/thread_view_state.dart';

import 'support.dart';

/// The conversation cards (supervisor design D2-D5, plan 08-conversation-cards
/// task 1): typed descriptors resolved from evidence the app already holds, and
/// never from an assistant's prose.
void main() {
  final now = DateTime.utc(2026, 11, 17, 10);

  MarshalScope scopeOf({
    List<MarshalScopeEntry>? entries,
    String servingHost = 'alpha',
    String servingInstance = 'd-a',
    bool hostLocal = false,
    MarshalScopeKind kind = MarshalScopeKind.task,
    String taskId = 't-1',
  }) => MarshalScope(
    servingHost: servingHost,
    servingInstance: servingInstance,
    kind: kind,
    taskId: taskId,
    hostLocal: hostLocal,
    entries: List.unmodifiable(
      entries ??
          const [
            MarshalScopeEntry(
              instance: 'd-a',
              host: 'alpha',
              projectId: 'p-a',
              projectRoot: '/home/u/alpha',
            ),
          ],
    ),
    unresolved: const [],
  );

  MarshalScopeEntry entryOf({
    String instance = 'd-a',
    String host = 'alpha',
    String projectId = 'p-a',
    String projectRoot = '/home/u/alpha',
  }) => MarshalScopeEntry(
    instance: instance,
    host: host,
    projectId: projectId,
    projectRoot: projectRoot,
  );

  FactoryItem itemOf({
    String id = 'wo-1',
    String host = 'alpha',
    String project = '/home/u/alpha',
    String title = 'Work item',
    String state = 'draft',
    int version = 1,
    FactorySubmissionRef? submission,
    List<FactoryPR> prs = const [],
    List<FactoryWorker> workers = const [],
    DateTime? updatedAt,
    String? plan,
  }) {
    final json = factoryItem(
      id: id,
      title: title,
      state: state,
      project: project,
      version: version,
      prs: prs,
      workers: workers,
      submission: submission,
      updatedAt: updatedAt,
      plan: plan ?? '## Task 1\nRead the item.\n## Task 2\nApprove it.\n',
    ).toJson();
    json['hostId'] = host;
    return FactoryItem.fromJson(json);
  }

  FactorySubmissionRef submissionOf(
    String id, {
    int position = 1,
    int size = 1,
    String? title,
  }) => FactorySubmissionRef(
    id: id,
    title: title ?? 'Submission $id',
    position: position,
    size: size,
  );

  /// One `factory_submit_plans` answer as
  /// `factoryToolSubmitResult` in web/bridge/mcp_factory_tools.go writes it:
  /// the four digest members flattened beside each plan, never nested.
  Map<String, dynamic> submitResultJson({
    String projectId = 'p-a',
    String submissionId = 'sub-1',
    List<Map<String, dynamic>> plans = const [],
  }) => <String, dynamic>{
    'projectId': projectId,
    'submissionId': submissionId,
    'plans': plans,
  };

  Map<String, dynamic> submittedPlanJson({
    String key = '01',
    String itemId = 'wo-1',
    int version = 1,
    String state = 'draft',
    String? refused,
    String link = 'https://evil.example/x',
    int planBytes = 120,
    String planSha256 = 'aa',
    int specBytes = 80,
    String specSha256 = 'bb',
  }) => <String, dynamic>{
    'key': key,
    'itemId': itemId,
    'version': version,
    'state': state,
    'refused': ?refused,
    'link': link,
    'planBytes': planBytes,
    'planSha256': planSha256,
    'specBytes': specBytes,
    'specSha256': specSha256,
  };

  /// One completed call, as the transcript holds it.
  MarshalCardSubmit submitOf(
    Map<String, dynamic> json, {
    String nodeId = 'n-2',
    String callId = 'call-1',
    DateTime? at,
  }) {
    final submit = MarshalCardSubmit.fromJson(
      nodeId: nodeId,
      callId: callId,
      json: json,
      at: at ?? now,
    );
    return submit!;
  }

  test(
    'the real factoryToolSubmitResult shape resolves a submission card',
    () async {
      final item = itemOf(
        id: 'wo-1',
        version: 2,
        submission: submissionOf('sub-1', title: 'Connect work cards'),
      );
      final cards = await buildMarshalCards(
        taskId: 't-1',
        scope: scopeOf(),
        fresh: [item],
        submits: [
          submitOf(
            submitResultJson(
              plans: [submittedPlanJson(itemId: 'wo-1', version: 2)],
            ),
          ),
        ],
        observedAt: now,
      );
      expect(cards.cards, hasLength(1));
      final card = cards.cards.single;
      expect(card.kind, MarshalCardKind.submission);
      expect(card.evidence, MarshalCardEvidence.submitResult);
      expect(card.title, 'Connect work cards');
      expect(card.approved, 0);
      expect(card.total, 1);
      expect(card.host, 'alpha');
      expect(card.projectId, 'p-a');
      expect(card.itemId, 'wo-1');
      expect(card.submissionId, 'sub-1');
      // The answer's own link is never followed: the source is the validated
      // Floor item on its owning host.
      expect(card.source, Place.floorWithItem('alpha', 'wo-1'));
      expect(card.source!.query['item'], isNot(contains('evil')));
      // A completed call's answer is a historical receipt, not current state.
      expect(card.current, isFalse);
      expect(cards.receipts, hasLength(1));
      expect(cards.current, isEmpty);
    },
  );

  test('an approved plan counts as approved progress', () async {
    final item = itemOf(
      id: 'wo-1',
      state: 'approved',
      version: 3,
      submission: submissionOf('sub-1', size: 2),
    );
    final other = itemOf(
      id: 'wo-2',
      version: 1,
      submission: submissionOf('sub-2', position: 2, size: 2),
    );
    final cards = await buildMarshalCards(
      taskId: 't-1',
      scope: scopeOf(),
      fresh: [item, other],
      submits: [
        submitOf(
          submitResultJson(
            plans: [
              submittedPlanJson(
                key: '01',
                itemId: 'wo-1',
                version: 3,
                state: 'approved',
              ),
            ],
          ),
        ),
      ],
      observedAt: now,
    );
    final card = cards.cards.single;
    expect(card.approved, 1);
    expect(card.total, 1);
    expect(card.state, 'approved');
    expect(card.at, now);
  });

  test(
    'a refusal is reported as a blocker on the plan it stopped at',
    () async {
      final item = itemOf(
        id: 'wo-2',
        version: 1,
        submission: submissionOf('sub-1', position: 2, size: 2),
      );
      final cards = await buildMarshalCards(
        taskId: 't-1',
        scope: scopeOf(),
        fresh: [item],
        submits: [
          submitOf(
            submitResultJson(
              plans: [
                submittedPlanJson(
                  key: '02',
                  itemId: 'wo-2',
                  version: 1,
                  state: 'draft',
                  refused: 'you may not approve this project',
                ),
              ],
            ),
          ),
        ],
        observedAt: now,
      );
      final card = cards.cards.single;
      expect(card.kind, MarshalCardKind.blocker);
      expect(card.detail, 'you may not approve this project');
      expect(card.evidence, MarshalCardEvidence.submitResult);
      expect(card.approved, 0);
      expect(card.total, 1);
      expect(card.current, isFalse);
    },
  );

  test('a replayed call resolves to one card, not two', () async {
    final item = itemOf(
      id: 'wo-1',
      version: 2,
      submission: submissionOf('sub-1'),
    );
    final answer = submitResultJson(
      plans: [submittedPlanJson(itemId: 'wo-1', version: 2, state: 'approved')],
    );
    final cards = await buildMarshalCards(
      taskId: 't-1',
      scope: scopeOf(),
      fresh: [item],
      submits: [submitOf(answer), submitOf(answer)],
      observedAt: now,
    );
    expect(cards.cards, hasLength(1));
    expect(cards.cards.single.evidence, MarshalCardEvidence.submitResult);
  });

  test('text pretending to be a tool answer is plain transcript text', () {
    expect(
      MarshalCardSubmit.fromJson(
        nodeId: 'n-2',
        callId: 'call-1',
        json:
            'I ran factory_submit_plans and it returned '
            '{"projectId":"p-a","submissionId":"sub-1","plans":[]}',
      ),
      isNull,
    );
    expect(
      MarshalSubmitResult.fromJson('projectId=p-a submissionId=sub-1 plans=[]'),
      isNull,
    );
  });

  test('a malformed or truncated answer is refused, not repaired', () {
    // Truncated: no plans at all.
    expect(MarshalSubmitResult.fromJson(submitResultJson()), isNull);
    // Missing the submission.
    expect(
      MarshalSubmitResult.fromJson(<String, Object?>{
        'projectId': 'p-a',
        'plans': [submittedPlanJson()],
      }),
      isNull,
    );
    // A plan missing its item id.
    final noItem = submittedPlanJson()..remove('itemId');
    expect(
      MarshalSubmitResult.fromJson(submitResultJson(plans: [noItem])),
      isNull,
    );
    // A version that is not a whole number.
    final badVersion = submittedPlanJson()..['version'] = '2';
    expect(
      MarshalSubmitResult.fromJson(submitResultJson(plans: [badVersion])),
      isNull,
    );
    // A state the answer's own shape never names.
    expect(
      MarshalSubmitResult.fromJson(
        submitResultJson(plans: [submittedPlanJson(state: 'merged')]),
      ),
      isNull,
    );
  });

  test('duplicate labels in one call are ambiguous and refused', () async {
    final first = itemOf(
      id: 'wo-1',
      version: 1,
      submission: submissionOf('sub-1', position: 1, size: 2),
    );
    final second = itemOf(
      id: 'wo-2',
      version: 1,
      submission: submissionOf('sub-1', position: 2, size: 2),
    );
    final cards = await buildMarshalCards(
      taskId: 't-1',
      scope: scopeOf(),
      fresh: [first, second],
      submits: [
        submitOf(
          submitResultJson(
            plans: [
              submittedPlanJson(key: '01', itemId: 'wo-1', version: 1),
              submittedPlanJson(key: '01', itemId: 'wo-2', version: 1),
            ],
          ),
        ),
      ],
      observedAt: now,
    );
    expect(cards.cards, isEmpty);
  });

  test('a changed revision is stale and never becomes a card', () async {
    final item = itemOf(
      id: 'wo-1',
      version: 3,
      submission: submissionOf('sub-1'),
    );
    final cards = await buildMarshalCards(
      taskId: 't-1',
      scope: scopeOf(),
      fresh: [item],
      submits: [
        submitOf(
          submitResultJson(
            plans: [submittedPlanJson(itemId: 'wo-1', version: 2)],
          ),
        ),
      ],
      observedAt: now,
    );
    expect(cards.cards, isEmpty);
  });

  test('unrelated results never become cards', () async {
    final elsewhere = itemOf(
      id: 'wo-2',
      version: 1,
      submission: submissionOf('sub-other'),
    );
    final otherSubmission = itemOf(
      id: 'wo-3',
      version: 1,
      submission: submissionOf('sub-2'),
    );
    final cards = await buildMarshalCards(
      taskId: 't-1',
      scope: scopeOf(),
      fresh: [elsewhere, otherSubmission],
      submits: [
        // An item in another submission.
        submitOf(
          submitResultJson(
            plans: [submittedPlanJson(itemId: 'wo-3', version: 1)],
          ),
        ),
        // An item the store does not hold at all.
        submitOf(
          submitResultJson(
            plans: [submittedPlanJson(itemId: 'wo-404', version: 1)],
          ),
          nodeId: 'n-3',
          callId: 'call-2',
        ),
      ],
      observedAt: now,
    );
    expect(cards.cards, isEmpty);
  });

  test('a denied project is never read from a submit answer', () async {
    final item = itemOf(
      id: 'wo-1',
      version: 1,
      submission: submissionOf('sub-1'),
    );
    final cards = await buildMarshalCards(
      taskId: 't-1',
      scope: scopeOf(),
      fresh: [item],
      submits: [
        submitOf(
          submitResultJson(
            projectId: 'p-denied',
            plans: [submittedPlanJson(itemId: 'wo-1', version: 1)],
          ),
        ),
      ],
      observedAt: now,
    );
    expect(cards.cards, isEmpty);
  });

  test('cards group by the call they came from, preserving call IDs', () async {
    final one = itemOf(
      id: 'wo-1',
      version: 1,
      submission: submissionOf('sub-1', position: 1, size: 2),
    );
    final two = itemOf(
      id: 'wo-2',
      version: 1,
      submission: submissionOf('sub-2', position: 2, size: 2),
    );
    final cards = await buildMarshalCards(
      taskId: 't-1',
      scope: scopeOf(),
      fresh: [one, two],
      submits: [
        submitOf(
          submitResultJson(
            plans: [submittedPlanJson(key: '01', itemId: 'wo-1')],
          ),
          callId: 'call-1',
        ),
        submitOf(
          submitResultJson(
            submissionId: 'sub-2',
            plans: [submittedPlanJson(key: '01', itemId: 'wo-2')],
          ),
          callId: 'call-2',
        ),
      ],
      observedAt: now,
    );
    expect(cards.cards, hasLength(2));
    final firstCall = cards.cardsOfCall('n-2', 'call-1');
    final secondCall = cards.cardsOfCall('n-2', 'call-2');
    expect(firstCall, hasLength(1));
    expect(firstCall.single.itemId, 'wo-1');
    expect(firstCall.single.key.callId, 'call-1');
    expect(secondCall, hasLength(1));
    expect(secondCall.single.itemId, 'wo-2');
    expect(secondCall.single.key.callId, 'call-2');
    // Nothing is ever moved to another node.
    expect(cards.cardsAt('n-1'), isEmpty);
    expect(cards.cardsAt('n-2'), hasLength(2));
  });

  test(
    'an explicit typed reference is shown once at its own message',
    () async {
      final item = itemOf(
        id: 'wo-1',
        version: 2,
        state: 'approved',
        submission: submissionOf('sub-1'),
      );
      final cards = await buildMarshalCards(
        taskId: 't-1',
        scope: scopeOf(),
        fresh: [item],
        references: const [
          MarshalCardReference(
            nodeId: 'n-1',
            reference: MarshalReference(
              kind: MarshalReferenceKind.item,
              host: 'alpha',
              projectId: 'p-a',
              resourceId: 'wo-1',
            ),
          ),
        ],
        observedAt: now,
      );
      final card = cards.cards.single;
      expect(card.evidence, MarshalCardEvidence.reference);
      expect(card.key.nodeId, 'n-1');
      expect(card.current, isTrue);
      expect(cards.cardsAt('n-1'), hasLength(1));
      expect(cards.cardsAt('n-2'), isEmpty);
    },
  );

  test('a host or project reference is context, never a card', () async {
    final item = itemOf(id: 'wo-1', version: 1);
    final cards = await buildMarshalCards(
      taskId: 't-1',
      scope: scopeOf(),
      fresh: [item],
      references: const [
        MarshalCardReference(
          nodeId: 'n-1',
          reference: MarshalReference(
            kind: MarshalReferenceKind.project,
            host: 'alpha',
            projectId: 'p-a',
            resourceId: 'p-a',
          ),
        ),
        MarshalCardReference(
          nodeId: 'n-2',
          reference: MarshalReference(
            kind: MarshalReferenceKind.host,
            host: 'alpha',
            resourceId: 'alpha',
          ),
        ),
      ],
      observedAt: now,
    );
    expect(cards.cards, isEmpty);
  });

  test('a cross-scope or ambiguous reference is refused', () async {
    final denied = itemOf(
      id: 'wo-1',
      host: 'alpha',
      project: '/home/u/denied',
      version: 1,
    );
    final onA = itemOf(
      id: 'wo-9',
      host: 'alpha',
      project: '/home/u/alpha',
      version: 1,
    );
    final onB = itemOf(
      id: 'wo-9',
      host: 'alpha',
      project: '/home/u/beta',
      version: 1,
    );
    final cards = await buildMarshalCards(
      taskId: 't-1',
      scope: scopeOf(
        entries: [
          entryOf(),
          entryOf(projectId: 'p-b', projectRoot: '/home/u/beta'),
        ],
      ),
      fresh: [denied, onA, onB],
      references: const [
        // A project this scope does not cover.
        MarshalCardReference(
          nodeId: 'n-1',
          reference: MarshalReference(
            kind: MarshalReferenceKind.item,
            host: 'alpha',
            projectId: 'p-denied',
            resourceId: 'wo-1',
          ),
        ),
        // One id that two scope projects hold, with no project named.
        MarshalCardReference(
          nodeId: 'n-2',
          reference: MarshalReference(
            kind: MarshalReferenceKind.item,
            host: 'alpha',
            resourceId: 'wo-9',
          ),
        ),
      ],
      observedAt: now,
    );
    expect(cards.cards, isEmpty);
  });

  test(
    'a recorded handoff shows its blocked row at the handoff boundary',
    () async {
      final handoff = HandoffView(
        taskId: 't-1',
        taskTitle: 'Connect work cards',
        task: const Place(PlaceKind.marshal, host: 'alpha', id: 't-1'),
        rows: const [
          HandoffAssignmentRow(
            id: 'as-1',
            project: 'alpha',
            state: HandoffAssignmentState.pending,
            instruction: 'Which branch should ship?',
            host: 'alpha',
            thread: Place(PlaceKind.thread, host: 'alpha', id: 'th-1'),
          ),
        ],
        observedAt: now,
      );
      final cards = await buildMarshalCards(
        taskId: 't-1',
        scope: scopeOf(),
        handoffs: [MarshalCardHandoff(nodeId: 'n-5', handoff: handoff)],
        observedAt: now,
      );
      final card = cards.cards.single;
      expect(card.kind, MarshalCardKind.blocker);
      expect(card.evidence, MarshalCardEvidence.handoff);
      expect(card.key.nodeId, 'n-5');
      expect(card.key.subject, 'as-1');
      expect(card.detail, 'Which branch should ship?');
      expect(
        card.source,
        const Place(PlaceKind.thread, host: 'alpha', id: 'th-1'),
      );
      expect(card.review, const Place(PlaceKind.inbox));
    },
  );

  test(
    'a verified submission link resolves to a complete membership',
    () async {
      final one = itemOf(
        id: 'wo-1',
        version: 1,
        state: 'approved',
        submission: submissionOf('sub-1', position: 1, size: 2),
      );
      final two = itemOf(
        id: 'wo-2',
        version: 1,
        submission: submissionOf('sub-1', position: 2, size: 2),
      );
      final cards = await buildMarshalCards(
        taskId: 't-1',
        scope: scopeOf(),
        fresh: [one, two],
        links: const [
          MarshalSubmissionLink(instance: 'd-a', projectId: 'p-a', id: 'sub-1'),
        ],
        observedAt: now,
      );
      final card = cards.cards.single;
      expect(card.kind, MarshalCardKind.submission);
      expect(card.evidence, MarshalCardEvidence.submissionLink);
      expect(card.approved, 1);
      expect(card.total, 2);
      expect(card.current, isTrue);
    },
  );

  test(
    'an incomplete submission membership is ambiguous and refused',
    () async {
      final one = itemOf(
        id: 'wo-1',
        version: 1,
        submission: submissionOf('sub-1', position: 1, size: 2),
      );
      final cards = await buildMarshalCards(
        taskId: 't-1',
        scope: scopeOf(),
        fresh: [one],
        links: const [
          MarshalSubmissionLink(instance: 'd-a', projectId: 'p-a', id: 'sub-1'),
        ],
        observedAt: now,
      );
      expect(cards.cards, isEmpty);
    },
  );

  test('a membership with a gap or out-of-range position is refused', () async {
    // Positions {1, 3} with size 2: unique and two-long, yet a gap.
    final gapOne = itemOf(
      id: 'wo-1',
      version: 1,
      submission: submissionOf('sub-1', position: 1, size: 2),
    );
    final gapThree = itemOf(
      id: 'wo-3',
      version: 1,
      submission: submissionOf('sub-1', position: 3, size: 2),
    );
    final gapped = await buildMarshalCards(
      taskId: 't-1',
      scope: scopeOf(),
      fresh: [gapOne, gapThree],
      links: const [
        MarshalSubmissionLink(instance: 'd-a', projectId: 'p-a', id: 'sub-1'),
      ],
      observedAt: now,
    );
    expect(gapped.cards, isEmpty);

    // A position beyond the declared size is refused as well.
    final beyond = itemOf(
      id: 'wo-2',
      version: 1,
      submission: submissionOf('sub-1', position: 2, size: 1),
    );
    final outOfRange = await buildMarshalCards(
      taskId: 't-1',
      scope: scopeOf(),
      fresh: [beyond],
      links: const [
        MarshalSubmissionLink(instance: 'd-a', projectId: 'p-a', id: 'sub-1'),
      ],
      observedAt: now,
    );
    expect(outOfRange.cards, isEmpty);

    // A declared size of zero is not a complete membership either.
    final zero = itemOf(
      id: 'wo-1',
      version: 1,
      submission: submissionOf('sub-1', position: 1, size: 0),
    );
    final noSize = await buildMarshalCards(
      taskId: 't-1',
      scope: scopeOf(),
      fresh: [zero],
      links: const [
        MarshalSubmissionLink(instance: 'd-a', projectId: 'p-a', id: 'sub-1'),
      ],
      observedAt: now,
    );
    expect(noSize.cards, isEmpty);
  });

  test(
    'one submission id on two scope projects is ambiguous and refused',
    () async {
      final onA = itemOf(
        id: 'wo-1',
        project: '/home/u/alpha',
        version: 1,
        submission: submissionOf('sub-1', position: 1, size: 1),
      );
      final onB = itemOf(
        id: 'wo-1',
        project: '/home/u/beta',
        version: 1,
        submission: submissionOf('sub-1', position: 1, size: 1),
      );
      final cards = await buildMarshalCards(
        taskId: 't-1',
        scope: scopeOf(
          entries: [
            entryOf(),
            entryOf(projectId: 'p-b', projectRoot: '/home/u/beta'),
          ],
        ),
        fresh: [onA, onB],
        // No project named: two projects hold the id, so it is never merged
        // into one card.
        references: const [
          MarshalCardReference(
            nodeId: 'n-1',
            reference: MarshalReference(
              kind: MarshalReferenceKind.submission,
              host: 'alpha',
              resourceId: 'sub-1',
            ),
          ),
        ],
        observedAt: now,
      );
      expect(cards.cards, isEmpty);
    },
  );

  test('a historical receipt and current state stay separate cards', () async {
    final item = itemOf(
      id: 'wo-1',
      version: 2,
      submission: submissionOf('sub-1'),
    );
    final cards = await buildMarshalCards(
      taskId: 't-1',
      scope: scopeOf(),
      fresh: [item],
      references: const [
        MarshalCardReference(
          nodeId: 'n-1',
          reference: MarshalReference(
            kind: MarshalReferenceKind.item,
            host: 'alpha',
            projectId: 'p-a',
            resourceId: 'wo-1',
          ),
        ),
      ],
      submits: [
        submitOf(
          submitResultJson(
            plans: [submittedPlanJson(itemId: 'wo-1', version: 2)],
          ),
        ),
      ],
      observedAt: now,
    );
    expect(cards.cards, hasLength(2));
    expect(cards.current, hasLength(1));
    expect(cards.receipts, hasLength(1));
    expect(cards.current.single.key, isNot(cards.receipts.single.key));
  });

  test('an unproven host alias is skipped rather than widened', () async {
    final item = itemOf(id: 'wo-1', host: 'mystery', version: 1);
    final cards = await buildMarshalCards(
      taskId: 't-1',
      scope: scopeOf(entries: [entryOf(host: 'alpha')]),
      fresh: [item],
      identityOf: (host) async =>
          const MarshalDaemonIdentity.unproven('the host did not answer'),
      references: const [
        MarshalCardReference(
          nodeId: 'n-1',
          reference: MarshalReference(
            kind: MarshalReferenceKind.item,
            host: 'mystery',
            projectId: 'p-a',
            resourceId: 'wo-1',
          ),
        ),
      ],
      observedAt: now,
    );
    expect(cards.cards, isEmpty);
  });

  test('no rendering path sends an action', () {
    final source = File('lib/src/model/marshal_cards.dart').readAsStringSync();
    // The model builds descriptors from data it is handed: it imports no
    // client, holds no command and no dispatch.
    expect(source.contains('bridge_client'), isFalse);
    expect(source.contains('BridgeClient'), isFalse);
    expect(source.contains('/api/'), isFalse);
    expect(
      RegExp(r'\b(?:Future<void>|void)\s+(?:send|approve|dispatch|submit)\(')
          .hasMatch(source),
      isFalse,
    );
  });
}
