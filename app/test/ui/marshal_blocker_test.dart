import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/marshal_blocker.dart';
import 'package:marshal_app/src/model/marshal_work.dart' show MarshalReadiness;
import 'package:marshal_app/src/model/pulls_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/marshal/blocker_detail.dart';

import '../support/kit.dart';

/// The blocker detail (supervisor design D4, plan 07-blocker task 1): shows
/// the exact blocker, its failure tail, age and reverse dependency links, and
/// offers *Open check* only against a verified source, *Discuss with Marshal*
/// and a reviewed item retry. It never labels a fix, assignment retry or item
/// retry as a CI rerun.
void main() {
  final now = DateTime.utc(2026, 11, 17, 12);
  final source = Uri.parse('https://forge.example/acme/widgets/runs/2');

  MarshalBlockerCheck checkOf({
    String name = 'unit',
    PullCheckState state = PullCheckState.failed,
    String? logTail = '--- FAIL: TestUnit (0.12s)',
    Uri? url,
  }) => MarshalBlockerCheck(
    name: name,
    state: state,
    logTail: logTail,
    source: url,
  );

  MarshalBlockerDependent dependentOf({
    required String id,
    required String title,
    String reason = 'Needs this item to finish',
    bool missing = false,
  }) => MarshalBlockerDependent(
    id: id,
    instance: 'd-a',
    projectId: 'p-a',
    title: title,
    reason: reason,
    readiness: MarshalReadiness.queued,
    waiting: 'need',
    missing: missing,
  );

  MarshalBlockerRetry retryOf() => const MarshalBlockerRetry(
    host: 'alpha',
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
    rounds: 1,
    merges: 0,
    reason: 'Retry from the Studio',
  );

  MarshalBlockerReconcile reconcileOf() => const MarshalBlockerReconcile(
    host: 'alpha',
    projectId: 'p-a',
    projectRoot: '/home/u/alpha',
    itemId: 'item-1',
    itemTitle: 'Ship the blocker detail',
    decisionId: 'decision-recovery',
    decisionKind: 'recovery',
    decisionReason: 'The seed may or may not have run',
    effectId: 'effect-1',
    effectWords: '',
    expectedVersion: 3,
  );

  MarshalBlocker blockerOf({
    MarshalBlockerState state = MarshalBlockerState.failingCheck,
    MarshalBlockerHead head = MarshalBlockerHead.current,
    MarshalBlockerCheck? check,
    bool withCheck = true,
    String? failureTail = '--- FAIL: TestUnit (0.12s)',
    String? ageWords = '10m',
    List<MarshalBlockerDependent> dependents = const [],
    MarshalBlockerRetry? retry,
    MarshalBlockerReconcile? reconcile,
    String? actionReason,
  }) => MarshalBlocker(
    itemId: 'item-1',
    instance: 'd-a',
    host: 'alpha',
    projectId: 'p-a',
    projectRoot: '/home/u/alpha',
    title: 'Ship the blocker detail',
    state: state,
    head: head,
    repo: 'acme/widgets',
    number: 559,
    recordedHeadSha: 'head-1',
    observedHeadSha: head == MarshalBlockerHead.moved ? 'head-2' : 'head-1',
    failingCheck: withCheck ? (check ?? checkOf(url: source)) : null,
    failureTail: failureTail,
    at: now.subtract(const Duration(minutes: 10)),
    ageWords: ageWords,
    dependents: dependents,
    retry: retry,
    reconcile: reconcile,
    actionReason: actionReason,
    pullHost: 'alpha',
  );

  Future<void> pumpBlocker(
    WidgetTester tester,
    MarshalBlocker blocker, {
    void Function(Uri source)? onOpenCheck,
    VoidCallback? onDiscuss,
    Future<MarshalBlockerResult> Function(MarshalBlockerRetry review)? onRetry,
    Future<MarshalBlockerResult> Function(MarshalBlockerReconcile review)?
    onReconcile,
    void Function(MarshalBlockerDependent dependent)? onOpenDependent,
    bool retrying = false,
  }) => pumpKit(
    tester,
    BlockerDetail(
      blocker: blocker,
      onOpenCheck: onOpenCheck,
      onDiscuss: onDiscuss,
      onRetry: onRetry,
      onReconcile: onReconcile,
      onOpenDependent: onOpenDependent,
      retrying: retrying,
    ),
    width: 900,
    height: 2400,
  );

  testWidgets(
    'a failed check shows status, check, tail, age and reverse dependencies',
    (tester) async {
      final opened = <Uri>[];
      var discussed = 0;
      var openedDependent = '';
      await pumpBlocker(
        tester,
        blockerOf(
          dependents: [
            dependentOf(id: 'dep-1', title: 'Update the panel'),
            dependentOf(id: 'dep-2', title: 'Run the acceptance'),
          ],
        ),
        onOpenCheck: opened.add,
        onDiscuss: () => discussed++,
        onOpenDependent: (dependent) => openedDependent = dependent.id,
      );
      await tester.pump();

      expect(find.text('Ship the blocker detail'), findsOneWidget);
      expect(find.text('Checks failing: unit'), findsOneWidget);
      expect(find.text('Failing check'), findsOneWidget);
      expect(find.text('unit'), findsOneWidget);
      expect(find.text('--- FAIL: TestUnit (0.12s)'), findsOneWidget);
      expect(find.text('10m'), findsOneWidget);
      expect(find.text('Needed by'), findsOneWidget);
      expect(find.text('Update the panel'), findsOneWidget);
      expect(find.text('Run the acceptance'), findsOneWidget);
      expect(find.textContaining('waiting on need'), findsNWidgets(2));

      await tester.tap(find.text('Open check'));
      await tester.pump();
      expect(opened, [source]);

      await tester.tap(find.text('Discuss with Marshal'));
      await tester.pump();
      expect(discussed, 1);

      await tester.tap(find.text('Update the panel'));
      await tester.pump();
      expect(openedDependent, 'dep-1');

      // Nothing here is a CI rerun, a fix dispatch or an assignment retry.
      expect(find.textContaining('Rerun'), findsNothing);
      expect(find.textContaining('Fix with a worker'), findsNothing);
    },
  );

  testWidgets('a missing log says no failure log was recorded', (tester) async {
    await pumpBlocker(
      tester,
      blockerOf(
        check: checkOf(logTail: null, url: null),
        failureTail: null,
        retry: retryOf(),
      ),
      onRetry: (_) async => const MarshalBlockerResult(
        outcome: MarshalBlockerOutcome.retried,
        words: 'Retry sent to the factory.',
      ),
    );
    await tester.pump();

    expect(
      find.text('No failure log was recorded for this check.'),
      findsOneWidget,
    );
    expect(find.text('Open check'), findsNothing);
    expect(find.text('Review retry'), findsOneWidget);
    expect(find.text('Discuss with Marshal'), findsNothing);
  });

  testWidgets('a moved head is shown apart from a current failure', (
    tester,
  ) async {
    await pumpBlocker(
      tester,
      blockerOf(
        state: MarshalBlockerState.movedHead,
        head: MarshalBlockerHead.moved,
        withCheck: false,
        failureTail: null,
      ),
    );
    await tester.pump();

    expect(
      find.text('The pull request head moved since the recorded head'),
      findsOneWidget,
    );
    expect(
      find.textContaining('This failure is not the current head'),
      findsOneWidget,
    );
    expect(find.text('Failing check'), findsNothing);
    expect(find.textContaining('Checks failing'), findsNothing);
    expect(find.text('Open check'), findsNothing);
  });

  testWidgets('an unknown head is shown with no current failure', (
    tester,
  ) async {
    await pumpBlocker(
      tester,
      blockerOf(
        state: MarshalBlockerState.unknownHead,
        head: MarshalBlockerHead.unknown,
        withCheck: false,
        failureTail: null,
      ),
    );
    await tester.pump();

    expect(
      find.text(
        'The pull request head is unknown, so a failure is not current',
      ),
      findsOneWidget,
    );
    expect(find.text('Failing check'), findsNothing);
    expect(find.textContaining('Checks failing'), findsNothing);
  });

  testWidgets('a denied action says why and offers no retry', (tester) async {
    await pumpBlocker(
      tester,
      blockerOf(
        check: checkOf(url: null),
        actionReason: 'The daemon does not offer a retry for this item.',
      ),
      onRetry: (_) async => const MarshalBlockerResult(
        outcome: MarshalBlockerOutcome.retried,
        words: 'Retry sent to the factory.',
      ),
    );
    await tester.pump();

    expect(
      find.text('The daemon does not offer a retry for this item.'),
      findsOneWidget,
    );
    expect(find.text('Review retry'), findsNothing);
    expect(find.text('Open check'), findsNothing);
  });

  testWidgets('a retry is reviewed before anything is sent', (tester) async {
    final confirmed = <MarshalBlockerRetry>[];
    await pumpBlocker(
      tester,
      blockerOf(retry: retryOf()),
      onRetry: (review) async {
        confirmed.add(review);
        return const MarshalBlockerResult(
          outcome: MarshalBlockerOutcome.retried,
          words: 'Retry sent to the factory.',
        );
      },
    );
    await tester.pump();

    expect(find.text('Review retry'), findsOneWidget);
    await tester.tap(find.text('Review retry'));
    await tester.pump();

    expect(find.text('Review the item retry'), findsOneWidget);
    expect(find.text('Host: alpha'), findsOneWidget);
    expect(find.text('Project: /home/u/alpha'), findsOneWidget);
    expect(find.text('Item: Ship the blocker detail (item-1)'), findsOneWidget);
    expect(find.text('Decision: exhausted · decision-1'), findsOneWidget);
    expect(
      find.text('Effect: effect-1 · Starts implementation round 2'),
      findsOneWidget,
    );
    expect(find.text('Nothing is sent until you confirm.'), findsOneWidget);
    expect(confirmed, isEmpty, reason: 'reviewing sends no command');

    await tester.tap(find.text('Confirm retry'));
    await tester.pump();
    await tester.pump();

    expect(confirmed, hasLength(1));
    expect(confirmed.single.decisionId, 'decision-1');
    expect(find.text('Retry sent to the factory.'), findsOneWidget);
  });

  testWidgets('a stale result says nothing was sent and clears the review', (
    tester,
  ) async {
    await pumpBlocker(
      tester,
      blockerOf(retry: retryOf()),
      onRetry: (_) async => const MarshalBlockerResult(
        outcome: MarshalBlockerOutcome.stale,
        words: 'The decision changed before you confirmed. Review it again.',
      ),
    );
    await tester.pump();
    await tester.tap(find.text('Review retry'));
    await tester.pump();
    await tester.tap(find.text('Confirm retry'));
    await tester.pump();
    await tester.pump();

    expect(find.text('Review the item retry'), findsNothing);
    expect(
      find.text('The decision changed before you confirmed. Review it again.'),
      findsOneWidget,
    );
  });

  testWidgets('a conflict keeps the review result in the bridge words', (
    tester,
  ) async {
    await pumpBlocker(
      tester,
      blockerOf(retry: retryOf()),
      onRetry: (_) async => const MarshalBlockerResult(
        outcome: MarshalBlockerOutcome.conflict,
        words: 'This changed while you were deciding.',
      ),
    );
    await tester.pump();
    await tester.tap(find.text('Review retry'));
    await tester.pump();
    await tester.tap(find.text('Confirm retry'));
    await tester.pump();
    await tester.pump();

    expect(find.text('This changed while you were deciding.'), findsOneWidget);
  });

  testWidgets('an uncertain result points at reconciliation', (tester) async {
    await pumpBlocker(
      tester,
      blockerOf(retry: retryOf(), reconcile: reconcileOf()),
      onRetry: (_) async => const MarshalBlockerResult(
        outcome: MarshalBlockerOutcome.uncertain,
        words:
            'The retry may have reached the daemon. Reconcile before retrying '
            'again.',
      ),
      onReconcile: (_) async => const MarshalBlockerResult(
        outcome: MarshalBlockerOutcome.reconciled,
        words: 'The factory read the item again.',
      ),
    );
    await tester.pump();
    await tester.tap(find.text('Review retry'));
    await tester.pump();
    await tester.tap(find.text('Confirm retry'));
    await tester.pump();
    await tester.pump();

    expect(find.textContaining('Reconcile before retrying'), findsOneWidget);
    // The recovery decision offers Check again, not another retry.
    await tester.tap(find.text('Check again').last);
    await tester.pump();
    expect(find.text('Review the reconciliation'), findsOneWidget);
    expect(find.text('Confirm check again'), findsOneWidget);
    await tester.tap(find.text('Confirm check again'));
    await tester.pump();
    await tester.pump();
    expect(find.text('The factory read the item again.'), findsOneWidget);
  });

  testWidgets('an unknown outcome decision offers Check again directly', (
    tester,
  ) async {
    await pumpBlocker(
      tester,
      blockerOf(retry: null, reconcile: reconcileOf()),
      onReconcile: (_) async => const MarshalBlockerResult(
        outcome: MarshalBlockerOutcome.reconciled,
        words: 'The factory read the item again.',
      ),
    );
    await tester.pump();
    expect(find.text('Check again'), findsOneWidget);
    expect(find.text('Review retry'), findsNothing);
    expect(find.textContaining('Rerun'), findsNothing);
  });

  testWidgets('a missing dependent stays noninteractive', (tester) async {
    var opened = 0;
    await pumpBlocker(
      tester,
      blockerOf(
        dependents: [
          dependentOf(
            id: 'dep-missing',
            title: 'Missing item',
            reason: 'Not in this scope’s work (missing graph member)',
            missing: true,
          ),
        ],
      ),
      onOpenDependent: (_) => opened++,
    );
    await tester.pump();

    expect(find.text('Missing item'), findsOneWidget);
    expect(
      find.textContaining('Not in this scope’s work (missing graph member)'),
      findsOneWidget,
    );
    await tester.tap(find.text('Missing item'), warnIfMissed: false);
    await tester.pump();
    expect(opened, 0);
  });

  testWidgets('a new blocker clears an open review and result', (tester) async {
    await pumpKit(tester, const _SwitchBlocker(), width: 900, height: 2400);
    await tester.pump();
    await tester.tap(find.text('Review retry'));
    await tester.pump();
    expect(find.text('Review the item retry'), findsOneWidget);
    await tester.tap(find.text('Switch'));
    await tester.pump();
    expect(find.text('Review the item retry'), findsNothing);
    expect(find.text('Another item'), findsNothing);
  });
}

class _SwitchBlocker extends StatefulWidget {
  const _SwitchBlocker();

  @override
  State<_SwitchBlocker> createState() => _SwitchBlockerState();
}

class _SwitchBlockerState extends State<_SwitchBlocker> {
  bool _switched = false;

  @override
  Widget build(BuildContext context) => SizedBox(
    height: 1200,
    child: Column(
      children: [
        Btn('Switch', onTap: () => setState(() => _switched = true)),
        if (!_switched)
          Expanded(
            child: BlockerDetail(
              blocker: _firstBlocker(),
              onRetry: (_) async => const MarshalBlockerResult(
                outcome: MarshalBlockerOutcome.retried,
                words: 'Retry sent to the factory.',
              ),
            ),
          )
        else
          Expanded(
            child: BlockerDetail(
              blocker: _secondBlocker(),
              onRetry: (_) async => const MarshalBlockerResult(
                outcome: MarshalBlockerOutcome.retried,
                words: 'Retry sent to the factory.',
              ),
            ),
          ),
      ],
    ),
  );

  static MarshalBlocker _blocker(MarshalBlockerRetry retry) => MarshalBlocker(
    itemId: retry.itemId,
    instance: 'd-a',
    host: 'alpha',
    projectId: 'p-a',
    projectRoot: '/home/u/alpha',
    title: 'Ship the blocker detail',
    state: MarshalBlockerState.failingCheck,
    head: MarshalBlockerHead.current,
    repo: 'acme/widgets',
    number: 559,
    recordedHeadSha: 'head-1',
    observedHeadSha: 'head-1',
    failingCheck: const MarshalBlockerCheck(
      name: 'unit',
      state: PullCheckState.failed,
    ),
    failureTail: '--- FAIL: TestUnit (0.12s)',
    ageWords: '10m',
    retry: retry,
  );

  static MarshalBlocker _firstBlocker() => _blocker(
    const MarshalBlockerRetry(
      host: 'alpha',
      projectId: 'p-a',
      projectRoot: '/home/u/alpha',
      itemId: 'item-1',
      itemTitle: 'Ship the blocker detail',
      decisionId: 'decision-1',
      decisionKind: 'exhausted',
      decisionReason: 'The repair rounds are used up',
      effectId: 'effect-1',
      effectWords: '',
      expectedVersion: 3,
      rounds: 0,
      merges: 0,
      reason: 'Retry from the Studio',
    ),
  );

  static MarshalBlocker _secondBlocker() => _blocker(
    const MarshalBlockerRetry(
      host: 'alpha',
      projectId: 'p-a',
      projectRoot: '/home/u/alpha',
      itemId: 'item-2',
      itemTitle: 'Another item',
      decisionId: 'decision-9',
      decisionKind: 'exhausted',
      decisionReason: 'The repair rounds are used up',
      effectId: 'effect-2',
      effectWords: '',
      expectedVersion: 7,
      rounds: 0,
      merges: 0,
      reason: 'Retry from the Studio',
    ),
  );
}
