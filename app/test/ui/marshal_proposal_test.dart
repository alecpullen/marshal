import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart'
    show FactoryItem, FactorySubmissionRef;
import 'package:marshal_app/src/client/host.dart' show HostRegistry;
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/marshal_proposal.dart';
import 'package:marshal_app/src/model/marshal_supervisor.dart';
import 'package:marshal_app/src/model/marshal_work.dart';
import 'package:marshal_app/src/model/work_item_model.dart' show Stage;
import 'package:marshal_app/src/ui/kit/kit.dart' show Btn, DagCanvas;
import 'package:marshal_app/src/ui/marshal/proposal_review.dart';
import 'package:marshal_app/src/ui/marshal/work_panel.dart';

import '../model/support.dart';
import '../support/kit.dart';

/// The supervisor's proposal review widget (supervisor design D2, D3, D4;
/// plan 06-proposals task 1): the nine steps and their edges, the step's own
/// details told apart from its approval, the text order a phone reads, the
/// preview-only material kept apart from the stored drafts, and every reason
/// the approval is not offered.
void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  MarshalScope scopeOf() => MarshalScope(
    servingHost: 'alpha',
    servingInstance: 'd-a',
    kind: MarshalScopeKind.task,
    taskId: 't-1',
    hostLocal: false,
    entries: const [
      MarshalScopeEntry(
        instance: 'd-a',
        host: 'alpha',
        projectId: 'p-a',
        projectRoot: '/home/u/alpha',
      ),
    ],
    unresolved: const [],
  );

  MarshalWorkItem itemOf({
    required String id,
    String title = 'Work item',
    String state = 'draft',
    int position = 0,
    int size = 0,
    List<String> needs = const [],
    String instance = 'd-a',
    String projectId = 'p-a',
    String projectRoot = '/home/u/alpha',
    MarshalWorkOwnership ownership = MarshalWorkOwnership.submission,
  }) => MarshalWorkItem(
    id: id,
    instance: instance,
    host: 'alpha',
    projectId: projectId,
    projectRoot: projectRoot,
    title: title,
    state: state,
    stage: Stage.plan,
    ownership: ownership,
    submissionId: 'sub-1',
    submissionTitle: 'Nine plans',
    position: position,
    size: size,
    readiness: MarshalReadiness.noDependencies,
    needs: needs,
    neededBy: const [],
    notAlongside: const [],
    unresolvedNeeds: const [],
    blockers: const [],
    detail: true,
  );

  MarshalSubmission submissionOf({
    List<MarshalWorkItem> members = const [],
    bool verified = true,
    bool incomplete = false,
  }) => MarshalSubmission(
    id: 'sub-1',
    instance: 'd-a',
    host: 'alpha',
    projectId: 'p-a',
    projectRoot: '/home/u/alpha',
    title: 'Nine plans',
    members: members,
    declaredSize: members.length,
    countedSize: members.length,
    incomplete: incomplete,
    verified: verified,
    linked: false,
  );

  MarshalWork workOf(MarshalSubmission submission, {bool partial = false}) =>
      MarshalWork(
        scope: scopeOf(),
        observedAt: now,
        ownedAssignments: const [],
        observedLinks: const [],
        submissions: [submission],
        items: submission.members,
        needs: const [],
        notAlongside: const [],
        unresolvedNeeds: const [],
        cycles: const [],
        partial: partial,
        limited: false,
        cachedOnly: false,
      );

  FactoryItem detailOf(
    String id, {
    String state = 'draft',
    int version = 1,
    String? title,
  }) => factoryItem(
    id: id,
    title: title ?? 'Plan $id',
    state: state,
    project: '/home/u/alpha',
    version: version,
    submission: FactorySubmissionRef.fromJson({
      'id': 'sub-1',
      'title': 'Nine plans',
      'position': int.parse(id),
      'size': 9,
    }),
  );

  /// The nine transcript plans the design's fixture names, with the edges
  /// 01→03, 02→05, 03→05, 04→05, 05→06, 06→07, 07→08 and 08→09.
  MarshalSubmission ninePlans({
    String stateOf05 = 'draft',
    bool incomplete = false,
  }) => submissionOf(
    incomplete: incomplete,
    members: [
      for (final entry in const {
        '01': <String>[],
        '02': <String>[],
        '03': ['01'],
        '04': <String>[],
        '05': ['02', '03', '04'],
        '06': ['05'],
        '07': ['06'],
        '08': ['07'],
        '09': ['08'],
      }.entries)
        itemOf(
          id: entry.key,
          title: 'Plan ${entry.key}',
          state: entry.key == '05' ? stateOf05 : 'draft',
          position: int.parse(entry.key),
          size: 9,
          needs: entry.value,
        ),
    ],
  );

  MarshalProposal proposalOf({
    MarshalSubmission? submission,
    List<FactoryItem>? details,
    bool partial = false,
    bool canApprove = true,
    String preview = '',
  }) {
    final held = submission ?? ninePlans();
    return resolveMarshalProposal(
      work: workOf(held, partial: partial),
      instance: 'd-a',
      submissionId: 'sub-1',
      host: 'alpha',
      projectId: 'p-a',
      projectRoot: '/home/u/alpha',
      details: details ?? [for (var i = 1; i <= 9; i++) detailOf('0$i')],
      partial: partial,
      canApprove: canApprove,
      preview: preview,
      now: now,
    )!;
  }

  /// The uppercase text a [Label] draws.
  Finder labelText(String text) => find.text(text.toUpperCase());

  Btn primary(WidgetTester tester, String label) =>
      tester.widget<Btn>(find.widgetWithText(Btn, label));

  group('the review', () {
    testWidgets('the nine steps, their edges and the reviewed set are drawn', (
      tester,
    ) async {
      final proposal = proposalOf();
      await pumpKit(
        tester,
        ProposalReview(proposal: proposal, now: now, onApprove: (_) {}),
        height: 2400,
      );
      await tester.pump();

      expect(find.text('Nine plans'), findsOneWidget);
      expect(find.text('alpha · p-a · sub-1'), findsOneWidget);
      expect(find.text('9 steps · 9 waiting for approval'), findsOneWidget);
      expect(labelText('Steps'), findsOneWidget);
      // Every one of the nine steps is on the page, each with its version
      // and the edges it holds in words.
      for (var i = 1; i <= 9; i++) {
        expect(find.text('Plan 0$i'), findsWidgets, reason: 'Plan 0$i');
      }
      expect(find.textContaining('version 1 · needs Plan 01'), findsWidgets);
      expect(
        find.textContaining('version 1 · needs Plan 02, Plan 03, Plan 04'),
        findsWidgets,
      );
      // The approval is offered for the count it reviewed.
      expect(
        find.widgetWithText(Btn, 'Approve the 9 reviewed drafts'),
        findsOneWidget,
      );
      expect(primary(tester, 'Approve the 9 reviewed drafts').onTap, isNotNull);
      // The graph is the kit's canvas on a wide window.
      expect(find.byType(DagCanvas), findsOneWidget);
    });

    testWidgets('approving hands back the exact ordered reviewed set', (
      tester,
    ) async {
      final proposal = proposalOf();
      final asked = <MarshalReviewedSet>[];
      await pumpKit(
        tester,
        ProposalReview(proposal: proposal, now: now, onApprove: asked.add),
        height: 2400,
      );
      await tester.pump();
      await tester.tap(
        find.widgetWithText(Btn, 'Approve the 9 reviewed drafts'),
      );
      await tester.pump();

      expect(asked, hasLength(1));
      expect(asked.single.orderedIds, proposal.orderedIds);
      expect(asked.single.versions, proposal.versions);
      expect(asked.single.instance, 'd-a');
      expect(asked.single.project, 'p-a');
    });

    testWidgets('a step opens its details without choosing it', (tester) async {
      final proposal = proposalOf();
      final asked = <MarshalReviewedSet>[];
      await pumpKit(
        tester,
        ProposalReview(proposal: proposal, now: now, onApprove: asked.add),
        height: 2400,
      );
      await tester.pump();

      // One step is chosen away: the button names the eight left.
      await tester.tap(find.text('Selected').first);
      await tester.pump();
      expect(
        find.widgetWithText(Btn, 'Approve the 8 reviewed drafts'),
        findsOneWidget,
      );

      // Opening a step's details leaves the selection alone. The steps are
      // the submission's own order, so the seventh row is plan 07.
      await tester.tap(find.widgetWithText(Btn, 'Details').at(6));
      await tester.pump();
      expect(labelText('Needs in this set'), findsOneWidget);
      expect(find.text('Plan 06'), findsOneWidget);
      expect(find.text('Plan 08'), findsOneWidget);
      // Its own version is on the detail, and the selection it is not part of
      // is unchanged: the review still offers the same eight.
      expect(find.text('Version'), findsOneWidget);
      expect(find.text('Selected'), findsNothing);

      // Back to the review: the same eight are chosen.
      await tester.tap(find.widgetWithText(Btn, 'Back'));
      await tester.pump();
      expect(
        find.widgetWithText(Btn, 'Approve the 8 reviewed drafts'),
        findsOneWidget,
      );
      expect(asked, isEmpty);
    });

    testWidgets('a phone reads the same order as text', (tester) async {
      final proposal = proposalOf();
      await pumpKit(
        tester,
        ProposalReview(proposal: proposal, now: now, onApprove: (_) {}),
        width: 390,
        height: 2400,
      );
      await tester.pump();

      // Below the narrow breakpoint the graph is text: one step per line,
      // in the same prerequisite order.
      expect(find.byType(DagCanvas), findsNothing);
      expect(find.text('Step 1'), findsOneWidget);
      expect(find.text('Step 2'), findsOneWidget);
      double y(Finder finder) => tester.getTopLeft(finder).dy;
      expect(y(find.text('Step 1')), lessThan(y(find.text('Step 5'))));
      // The approval is still offered, for the same count.
      expect(
        find.widgetWithText(Btn, 'Approve the 9 reviewed drafts'),
        findsOneWidget,
      );
    });

    testWidgets('preview-only text is drawn apart from the stored drafts', (
      tester,
    ) async {
      final submission = submissionOf(verified: true, members: const []);
      final proposal = resolveMarshalProposal(
        work: workOf(submission),
        instance: 'd-a',
        submissionId: 'sub-1',
        host: 'alpha',
        projectId: 'p-a',
        projectRoot: '/home/u/alpha',
        preview: 'Nine plans: read the docs, then refactor the capture path.',
        now: now,
      );
      expect(proposal, isNotNull);
      await pumpKit(
        tester,
        ProposalReview(
          proposal: proposal!,
          now: now,
          preview: const MarshalProposalPreview(
            host: 'alpha',
            text: 'Nine plans: read the docs, then refactor the capture path.',
            note: 'Nothing has been submitted as drafts yet.',
          ),
          onApprove: (_) {},
        ),
        height: 1200,
      );
      await tester.pump();

      expect(labelText('Preview only'), findsOneWidget);
      expect(
        find.text('Nine plans: read the docs, then refactor the capture path.'),
        findsOneWidget,
      );
      expect(
        find.text('Nothing has been submitted as drafts yet.'),
        findsOneWidget,
      );
      // A preview is never a stored draft: nothing is offered to approve.
      expect(primary(tester, 'Approve the reviewed drafts').onTap, isNull);
      expect(find.text('Selected'), findsNothing);
    });

    testWidgets('a blocked set offers no approval and says why', (
      tester,
    ) async {
      final proposal = proposalOf(partial: true);
      await pumpKit(
        tester,
        ProposalReview(proposal: proposal, now: now, onApprove: (_) {}),
        height: 2400,
      );
      await tester.pump();

      expect(
        find.textContaining('does not cover the whole submission'),
        findsOneWidget,
      );
      expect(primary(tester, 'Approve the 9 reviewed drafts').onTap, isNull);
      expect(
        find.text('Approval is not offered for this set.'),
        findsOneWidget,
      );
    });

    testWidgets('a missing permission offers no approval', (tester) async {
      final proposal = proposalOf(canApprove: false);
      await pumpKit(
        tester,
        ProposalReview(proposal: proposal, now: now, onApprove: (_) {}),
        height: 2400,
      );
      await tester.pump();
      expect(
        find.textContaining('cannot approve work on this host'),
        findsOneWidget,
      );
      expect(primary(tester, 'Approve the 9 reviewed drafts').onTap, isNull);
    });

    testWidgets('a cycle offers no approval and names it', (tester) async {
      final submission = submissionOf(
        members: [
          itemOf(id: '01', needs: const ['02'], position: 1, size: 2),
          itemOf(id: '02', needs: const ['01'], position: 2, size: 2),
        ],
      );
      final proposal = resolveMarshalProposal(
        work: workOf(submission),
        instance: 'd-a',
        submissionId: 'sub-1',
        host: 'alpha',
        projectId: 'p-a',
        projectRoot: '/home/u/alpha',
        details: [detailOf('01'), detailOf('02')],
        now: now,
      )!;
      await pumpKit(
        tester,
        ProposalReview(proposal: proposal, now: now, onApprove: (_) {}),
        height: 1400,
      );
      await tester.pump();
      expect(find.textContaining('need each other in a cycle'), findsOneWidget);
      expect(find.textContaining('each needs the next'), findsOneWidget);
      expect(primary(tester, 'Approve the 2 reviewed drafts').onTap, isNull);
    });

    testWidgets('a mid-review change refuses the stale set', (tester) async {
      final submission = ninePlans();
      final before = resolveMarshalProposal(
        work: workOf(submission),
        instance: 'd-a',
        submissionId: 'sub-1',
        host: 'alpha',
        projectId: 'p-a',
        projectRoot: '/home/u/alpha',
        details: [for (var i = 1; i <= 9; i++) detailOf('0$i')],
        now: now,
      )!;
      // The same submission with 03 at a new version.
      final after = resolveMarshalProposal(
        work: workOf(submission),
        instance: 'd-a',
        submissionId: 'sub-1',
        host: 'alpha',
        projectId: 'p-a',
        projectRoot: '/home/u/alpha',
        details: [
          for (var i = 1; i <= 9; i++) detailOf('0$i', version: i == 3 ? 4 : 1),
        ],
        now: now,
      )!;

      final asked = <MarshalReviewedSet>[];
      var proposal = before;
      late StateSetter setOuter;
      await pumpKit(
        tester,
        StatefulBuilder(
          builder: (context, setState) {
            setOuter = setState;
            return ProposalReview(
              proposal: proposal,
              now: now,
              onApprove: asked.add,
            );
          },
        ),
        height: 2400,
      );
      await tester.pump();
      expect(primary(tester, 'Approve the 9 reviewed drafts').onTap, isNotNull);

      // The fresh read moved 03: the review refuses the set it reviewed.
      setOuter(() => proposal = after);
      await tester.pump();
      expect(find.textContaining('03 is at version 4, not 1'), findsOneWidget);
      expect(
        find.widgetWithText(Btn, 'Approve the 9 reviewed drafts'),
        findsNothing,
      );
      expect(primary(tester, 'Review the refreshed set').onTap, isNotNull);
      expect(asked, isEmpty);

      // Reviewing the refreshed set offers approval again, at the version the
      // read now holds.
      await tester.tap(find.widgetWithText(Btn, 'Review the refreshed set'));
      await tester.pump();
      expect(primary(tester, 'Approve the 9 reviewed drafts').onTap, isNotNull);
      await tester.tap(
        find.widgetWithText(Btn, 'Approve the 9 reviewed drafts'),
      );
      await tester.pump();
      expect(asked.single.versions['03'], 4);
    });

    testWidgets('an already approved plan is named and not offered again', (
      tester,
    ) async {
      final proposal = proposalOf(
        submission: ninePlans(stateOf05: 'approved'),
        details: [
          for (var i = 1; i <= 9; i++)
            detailOf('0$i', state: i == 5 ? 'approved' : 'draft'),
        ],
      );
      await pumpKit(
        tester,
        ProposalReview(proposal: proposal, now: now, onApprove: (_) {}),
        height: 2400,
      );
      await tester.pump();
      // Nothing claims the approved plan is running: the row says the state
      // the read recorded, and no worker has started.
      expect(find.text('running'), findsNothing);
      expect(find.textContaining('approved · version 1'), findsOneWidget);
      expect(find.textContaining('1 approved already'), findsOneWidget);
      // The approved plan is not offered a selection at all: the eight stored
      // drafts start chosen, and the approved row carries no choice.
      expect(find.widgetWithText(Btn, 'Selected'), findsNWidgets(8));
      expect(
        find.widgetWithText(Btn, 'Approve the 8 reviewed drafts'),
        findsOneWidget,
      );
    });
  });

  group('the Work panel', () {
    testWidgets('a verified submission offers its review', (tester) async {
      final submission = ninePlans();
      await pumpKit(
        tester,
        WorkPanel(
          work: workOf(submission),
          host: 'alpha',
          now: now,
          onApproveProposal: (_, _) {},
        ),
        height: 2400,
      );
      await tester.pump();

      final review = find.widgetWithText(Btn, 'Review the 9 steps');
      expect(review, findsOneWidget);
      await tester.tap(review);
      await tester.pump();

      // The review replaces the list, and Back returns to it.
      expect(labelText('Steps'), findsOneWidget);
      expect(find.text('Nine plans'), findsWidgets);
      await tester.tap(find.widgetWithText(Btn, 'Back'));
      await tester.pump();
      expect(find.widgetWithText(Btn, 'Review the 9 steps'), findsOneWidget);
    });

    testWidgets('another conversation’s submission offers no review', (
      tester,
    ) async {
      final submission = submissionOf(
        verified: false,
        members: [itemOf(id: '01', position: 1, size: 1)],
      );
      await pumpKit(
        tester,
        WorkPanel(
          work: workOf(submission),
          host: 'alpha',
          now: now,
          onApproveProposal: (_, _) {},
        ),
        height: 1200,
      );
      await tester.pump();
      expect(find.text('Review the 1 step'), findsNothing);
      expect(find.text('Nine plans'), findsOneWidget);
    });

    testWidgets('a panel with no approval wired offers none', (tester) async {
      final submission = ninePlans();
      await pumpKit(
        tester,
        WorkPanel(work: workOf(submission), host: 'alpha', now: now),
        height: 2400,
      );
      await tester.pump();
      await tester.tap(find.widgetWithText(Btn, 'Review the 9 steps'));
      await tester.pump();
      expect(labelText('Steps'), findsOneWidget);
      expect(primary(tester, 'Approve the 9 reviewed drafts').onTap, isNull);
      expect(
        find.text('Approval is not offered for this set.'),
        findsOneWidget,
      );
    });

    testWidgets('the review hands exactly the reviewed set to the approval', (
      tester,
    ) async {
      final submission = ninePlans();
      // The read holds every member's own record, so the review promises
      // nothing it did not read.
      final factory = _ProposalFactory(
        HostRegistry(discovery: () async => const []),
        [for (var i = 1; i <= 9; i++) detailOf('0$i')],
      );
      addTearDown(factory.dispose);
      final asked = <(MarshalProposal, MarshalReviewedSet)>[];
      await pumpKit(
        tester,
        WorkPanel(
          work: workOf(submission),
          host: 'alpha',
          now: now,
          factory: factory,
          onApproveProposal: (proposal, set) => asked.add((proposal, set)),
        ),
        height: 2400,
      );
      await tester.pump();

      await tester.tap(find.widgetWithText(Btn, 'Review the 9 steps'));
      await tester.pump();
      expect(
        find.widgetWithText(Btn, 'Approve the 9 reviewed drafts'),
        findsOneWidget,
      );
      await tester.tap(
        find.widgetWithText(Btn, 'Approve the 9 reviewed drafts'),
      );
      await tester.pump();

      // One confirmation, for the exact ordered set at the versions the read
      // held — never a wider one.
      expect(asked, hasLength(1));
      final (proposal, set) = asked.single;
      expect(proposal.submissionId, 'sub-1');
      expect(set.count, 9);
      expect(set.orderedIds, proposal.orderedIds);
      expect(set.versions, proposal.versions);
      expect(set.words, '9 reviewed drafts on alpha · p-a');
      expect(set.versionOf('03'), 1);
    });

    testWidgets('a refused permission read disables the approval', (
      tester,
    ) async {
      final submission = ninePlans();
      // The read holds every member's own record, so the set is not partial.
      final factory = _ProposalFactory(
        HostRegistry(discovery: () async => const []),
        [for (var i = 1; i <= 9; i++) detailOf('0$i')],
      );
      addTearDown(factory.dispose);
      await pumpKit(
        tester,
        WorkPanel(
          work: workOf(submission),
          host: 'alpha',
          now: now,
          factory: factory,
          // The operator's permission to approve on the host was revoked:
          // the screen reads it and offers no approval.
          canApprove: (_, _) async => false,
          onApproveProposal: (_, _) {},
        ),
        height: 2400,
      );
      await tester.pump();
      await tester.tap(find.widgetWithText(Btn, 'Review the 9 steps'));
      await tester.pumpAndSettle();
      expect(
        find.textContaining('cannot approve work on this host'),
        findsOneWidget,
      );
      expect(primary(tester, 'Approve the 9 reviewed drafts').onTap, isNull);
    });

    testWidgets('a missing permission read is not a denial', (tester) async {
      final submission = ninePlans();
      final factory = _ProposalFactory(
        HostRegistry(discovery: () async => const []),
        [for (var i = 1; i <= 9; i++) detailOf('0$i')],
      );
      addTearDown(factory.dispose);
      await pumpKit(
        tester,
        WorkPanel(
          work: workOf(submission),
          host: 'alpha',
          now: now,
          factory: factory,
          // The permission route failed: the bridge remains the authority.
          canApprove: (_, _) async => throw StateError('unreachable'),
          onApproveProposal: (_, _) {},
        ),
        height: 2400,
      );
      await tester.pump();
      await tester.tap(find.widgetWithText(Btn, 'Review the 9 steps'));
      await tester.pumpAndSettle();
      expect(
        primary(tester, 'Approve the 9 reviewed drafts').onTap,
        isNotNull,
      );
    });

    testWidgets('the coordinator’s preview is drawn as material only', (
      tester,
    ) async {
      final submission = ninePlans();
      await pumpKit(
        tester,
        WorkPanel(
          work: workOf(submission),
          host: 'alpha',
          now: now,
          preview: const MarshalProposalPreview(
            host: 'alpha',
            text: 'Nine plans: read the docs, then refactor the capture path.',
          ),
          onApproveProposal: (_, _) {},
        ),
        height: 2400,
      );
      await tester.pump();
      await tester.tap(find.widgetWithText(Btn, 'Review the 9 steps'));
      await tester.pump();
      expect(labelText('Preview only'), findsOneWidget);
      expect(
        find.text('Nine plans: read the docs, then refactor the capture path.'),
        findsOneWidget,
      );
    });
  });
}

/// A factory store that answers the whole records a review reads, so a
/// submission's proposal resolves with the versions the read holds.
class _ProposalFactory extends FactoryStore {
  _ProposalFactory(super.hosts, this.records);

  /// The whole records the store answers, as the host's list read them.
  final List<FactoryItem> records;

  @override
  List<FactoryItem> items({String? host, String? projectRoot}) => records;
}
