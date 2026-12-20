import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart'
    show FactoryItem, FactorySubmissionRef;
import 'package:marshal_app/src/model/factory_priority.dart';
import 'package:marshal_app/src/model/marshal_proposal.dart';
import 'package:marshal_app/src/model/marshal_supervisor.dart';
import 'package:marshal_app/src/model/marshal_work.dart';
import 'package:marshal_app/src/model/work_item_model.dart' show Stage;

import 'support.dart';

/// The supervisor's proposal review (supervisor design D2, D3, D4; plan
/// 06-proposals task 1): one verified submission resolved into the exact
/// ordered set a person reviews and approves, its edges and external needs,
/// and every reason its approval is refused.
void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  MarshalScope scopeOf({
    String host = 'alpha',
    String instance = 'd-a',
    String projectId = 'p-a',
    String projectRoot = '/home/u/alpha',
  }) => MarshalScope(
    servingHost: host,
    servingInstance: instance,
    kind: MarshalScopeKind.task,
    taskId: 't-1',
    hostLocal: false,
    entries: [
      MarshalScopeEntry(
        instance: instance,
        host: host,
        projectId: projectId,
        projectRoot: projectRoot,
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
    List<String> notAlongside = const [],
    String submissionId = 'sub-1',
    String submissionTitle = 'Nine plans',
    String host = 'alpha',
    String instance = 'd-a',
    String projectId = 'p-a',
    String projectRoot = '/home/u/alpha',
    MarshalWorkOwnership ownership = MarshalWorkOwnership.submission,
  }) => MarshalWorkItem(
    id: id,
    instance: instance,
    host: host,
    projectId: projectId,
    projectRoot: projectRoot,
    title: title,
    state: state,
    stage: Stage.plan,
    ownership: ownership,
    submissionId: submissionId,
    submissionTitle: submissionTitle,
    position: position,
    size: size,
    readiness: MarshalReadiness.noDependencies,
    needs: needs,
    neededBy: const [],
    notAlongside: notAlongside,
    unresolvedNeeds: const [],
    blockers: const [],
    detail: true,
  );

  MarshalSubmission submissionOf({
    String id = 'sub-1',
    String title = 'Nine plans',
    List<MarshalWorkItem> members = const [],
    int? declaredSize,
    int? countedSize,
    bool incomplete = false,
    bool verified = true,
    List<MarshalWorkUnresolvedNeed> unresolvedNeeds = const [],
    List<MarshalWorkCycle> cycles = const [],
    String host = 'alpha',
    String instance = 'd-a',
    String projectId = 'p-a',
    String projectRoot = '/home/u/alpha',
  }) => MarshalSubmission(
    id: id,
    instance: instance,
    host: host,
    projectId: projectId,
    projectRoot: projectRoot,
    title: title,
    members: members,
    declaredSize: declaredSize ?? members.length,
    countedSize: countedSize ?? members.length,
    incomplete: incomplete,
    verified: verified,
    linked: false,
    unresolvedNeeds: unresolvedNeeds,
    cycles: cycles,
  );

  MarshalWork workOf({
    List<MarshalSubmission> submissions = const [],
    List<MarshalWorkItem> items = const [],
    bool partial = false,
    bool limited = false,
    bool cachedOnly = false,
    MarshalScope? scope,
  }) => MarshalWork(
    scope: scope ?? scopeOf(),
    observedAt: now,
    ownedAssignments: const [],
    observedLinks: const [],
    submissions: submissions,
    items: items,
    needs: const [],
    notAlongside: const [],
    unresolvedNeeds: const [],
    cycles: const [],
    partial: partial,
    limited: limited,
    cachedOnly: cachedOnly,
  );

  /// One item's whole record as the factory holds it: the version the review
  /// reads and the title the read stores for it.
  FactoryItem detailOf({
    required String id,
    String title = 'Work item',
    String state = 'draft',
    int version = 1,
    String project = '/home/u/alpha',
    String? submissionId,
    String? priority,
  }) => factoryItem(
    id: id,
    title: title,
    state: state,
    project: project,
    version: version,
    needs: const [],
    priority: priority,
    submission: submissionId == null
        ? null
        : FactorySubmissionRef.fromJson({
            'id': submissionId,
            'title': 'Nine plans',
            'position': 1,
            'size': 9,
          }),
  );

  /// The nine transcript plans the design's fixture names, with the edges
  /// 01→03, 02→05, 03→05, 04→05, 05→06, 06→07, 07→08 and 08→09. Three
  /// drafts hold no predecessor: 01, 02 and 04.
  MarshalSubmission ninePlans({
    String stateOf05 = 'draft',
    int versionOf03 = 3,
    bool incomplete = false,
    List<MarshalWorkUnresolvedNeed> unresolvedNeeds = const [],
    List<MarshalWorkCycle> cycles = const [],
  }) {
    final needs = {
      '01': const <String>[],
      '02': const <String>[],
      '03': const ['01'],
      '04': const <String>[],
      '05': const ['02', '03', '04'],
      '06': const ['05'],
      '07': const ['06'],
      '08': const ['07'],
      '09': const ['08'],
    };
    return submissionOf(
      members: [
        for (final entry in needs.entries)
          itemOf(
            id: entry.key,
            title: 'Plan ${entry.key}',
            state: entry.key == '05' ? stateOf05 : 'draft',
            position: int.parse(entry.key),
            size: 9,
            needs: entry.value,
          ),
      ],
      incomplete: incomplete,
      unresolvedNeeds: unresolvedNeeds,
      cycles: cycles,
    );
  }

  List<FactoryItem> nineDetails({
    int versionOf03 = 3,
    String stateOf05 = 'draft',
  }) => [
    for (var i = 1; i <= 9; i++)
      detailOf(
        id: i < 10 ? '0$i' : '$i',
        title: 'Plan 0$i',
        state: i == 5 ? stateOf05 : 'draft',
        version: i == 3 ? versionOf03 : 1,
        submissionId: 'sub-1',
      ),
  ];

  MarshalProposal? nineProposal({
    bool partial = false,
    bool canApprove = true,
    MarshalSubmission? submission,
    List<FactoryItem>? details,
    String preview = '',
    String instance = 'd-a',
    String projectId = 'p-a',
    String projectRoot = '/home/u/alpha',
    MarshalScope? scope,
  }) {
    final held = submission ?? ninePlans();
    return resolveMarshalProposal(
      work: workOf(
        submissions: [held],
        items: held.members,
        partial: partial,
        scope: scope ?? scopeOf(instance: instance, projectId: projectId),
      ),
      instance: instance,
      submissionId: 'sub-1',
      host: 'alpha',
      projectId: projectId,
      projectRoot: projectRoot,
      details: details ?? nineDetails(),
      partial: partial,
      canApprove: canApprove,
      preview: preview,
      now: now,
    );
  }

  group('the nine plan fixture', () {
    test('every step is resolved, prerequisites first', () {
      final proposal = nineProposal();
      expect(proposal, isNotNull);
      expect(proposal!.steps, hasLength(9));
      expect(proposal.orderedIds.toSet(), {for (var i = 1; i <= 9; i++) '0$i'});
      // A need always comes before what needs it.
      for (final step in proposal.steps) {
        for (final need in step.needs) {
          expect(
            proposal.orderedIds.indexOf(need),
            lessThan(proposal.orderedIds.indexOf(step.id)),
            reason: '${step.id} needs $need, which must come first',
          );
        }
      }
      // 05 waits for 02, 03 and 04: it never precedes any of them.
      final at05 = proposal.orderedIds.indexOf('05');
      for (final need in const ['02', '03', '04']) {
        expect(proposal.orderedIds.indexOf(need), lessThan(at05));
      }
      // The chain 05→06→07→08→09 is in that order.
      final chain = [for (var i = 5; i <= 9; i++) '0$i'];
      expect([
        for (final id in proposal.orderedIds)
          if (chain.contains(id)) id,
      ], chain);
    });

    test('the edges, priorities, exclusions and external needs are named', () {
      final proposal = nineProposal()!;
      final byId = {for (final step in proposal.steps) step.id: step};
      expect(byId['03']!.needs, ['01']);
      expect(byId['05']!.needs, ['02', '03', '04']);
      expect(byId['09']!.needs, ['08']);
      expect(byId['01']!.needs, isEmpty);
      expect(proposal.externalNeeds, isEmpty);
      expect(proposal.exclusionWords, isEmpty);
      expect(proposal.cycles, isEmpty);
      // Every step carries the version it was read at.
      expect(proposal.versions['03'], 3);
      expect(proposal.versions['01'], 1);
      expect(proposal.canApprove, isTrue);
      expect(proposal.blockers, isEmpty);
    });

    test('a not-alongside pair is named apart from the needs', () {
      final submission = submissionOf(
        members: [
          itemOf(id: '01', notAlongside: const ['02'], position: 1, size: 2),
          itemOf(id: '02', notAlongside: const ['01'], position: 2, size: 2),
        ],
      );
      final proposal = resolveMarshalProposal(
        work: workOf(submissions: [submission], items: submission.members),
        instance: 'd-a',
        submissionId: 'sub-1',
        host: 'alpha',
        projectId: 'p-a',
        projectRoot: '/home/u/alpha',
        details: [
          detailOf(id: '01', title: 'Plan 01', submissionId: 'sub-1'),
          detailOf(id: '02', title: 'Plan 02', submissionId: 'sub-1'),
        ],
        now: now,
      )!;
      expect(proposal.exclusionWords, ['Plan 01 is not alongside Plan 02']);
      // The exclusion never becomes a need, so it never orders the steps and
      // never blocks the approval.
      expect(proposal.steps.first.needs, isEmpty);
      expect(proposal.blockers, isEmpty);
    });

    test('three independent drafts resolve with no edges', () {
      final submission = submissionOf(
        members: [
          for (final id in const ['a', 'b', 'c'])
            itemOf(id: id, title: 'Draft $id', position: 1, size: 3),
        ],
        declaredSize: 3,
      );
      final proposal = resolveMarshalProposal(
        work: workOf(submissions: [submission], items: submission.members),
        instance: 'd-a',
        submissionId: 'sub-1',
        host: 'alpha',
        projectId: 'p-a',
        projectRoot: '/home/u/alpha',
        details: [
          for (final id in const ['a', 'b', 'c'])
            detailOf(id: id, title: 'Draft $id', submissionId: 'sub-1'),
        ],
        now: now,
      )!;
      expect(proposal.steps, hasLength(3));
      expect([
        for (final step in proposal.steps) step.needs,
      ], everyElement(isEmpty));
      expect(proposal.canApprove, isTrue);
      // The submission's own order is kept where no edge orders them.
      expect(proposal.orderedIds, ['a', 'b', 'c']);
    });
  });

  group('identity', () {
    test('another host with a matching id is not this submission', () {
      final submission = ninePlans();
      final work = workOf(submissions: [submission], items: submission.members);
      expect(
        resolveMarshalProposal(
          work: work,
          // The same submission id on another daemon: host-local, so a
          // different submission, and it resolves to nothing.
          instance: 'd-b',
          submissionId: 'sub-1',
          host: 'beta',
          projectId: 'p-a',
          projectRoot: '/home/u/alpha',
          details: nineDetails(),
          now: now,
        ),
        isNull,
      );
    });

    test('another project with a matching id is not this submission', () {
      final submission = ninePlans();
      final work = workOf(submissions: [submission], items: submission.members);
      expect(
        resolveMarshalProposal(
          work: work,
          instance: 'd-a',
          submissionId: 'sub-1',
          host: 'alpha',
          projectId: 'p-other',
          projectRoot: '/home/u/other',
          details: nineDetails(),
          now: now,
        ),
        isNull,
      );
    });

    test('a submission this conversation did not verify is not a proposal', () {
      final submission = submissionOf(
        members: [itemOf(id: '01', position: 1, size: 1)],
        verified: false,
      );
      expect(
        resolveSubmissionProposal(
          work: workOf(submissions: [submission], items: submission.members),
          submission: submission,
          host: 'alpha',
          now: now,
        ),
        isNull,
      );
    });

    test('the stored title wins over a title preview text claims', () {
      final submission = submissionOf(
        members: [
          itemOf(
            id: '01',
            title: 'Forged plan',
            position: 1,
            size: 1,
            submissionTitle: 'Forged submission',
          ),
        ],
      );
      final proposal = resolveMarshalProposal(
        work: workOf(submissions: [submission], items: submission.members),
        instance: 'd-a',
        submissionId: 'sub-1',
        host: 'alpha',
        projectId: 'p-a',
        projectRoot: '/home/u/alpha',
        // The record the read stores for it is the item's own title.
        details: [
          detailOf(id: '01', title: 'Stored plan', submissionId: 'sub-1'),
        ],
        // A coordinator's preview claiming another name is material only.
        preview: 'I will delete the database first.',
        now: now,
      )!;
      expect(proposal.steps.single.title, 'Stored plan');
      expect(proposal.preview, 'I will delete the database first.');
      // The preview text is never a step and never a title.
      expect([
        for (final step in proposal.steps) step.title,
      ], isNot(contains('Forged plan')));
    });

    test('a record held for another project is not this item', () {
      final submission = submissionOf(
        members: [itemOf(id: '01', position: 1, size: 1)],
      );
      final proposal = resolveMarshalProposal(
        work: workOf(submissions: [submission], items: submission.members),
        instance: 'd-a',
        submissionId: 'sub-1',
        host: 'alpha',
        projectId: 'p-a',
        projectRoot: '/home/u/alpha',
        details: [
          detailOf(
            id: '01',
            title: 'Another project',
            version: 9,
            project: '/home/u/other',
            submissionId: 'sub-1',
          ),
        ],
        now: now,
      )!;
      // Its own record was not read: the member's title stands and the
      // coverage is partial rather than a version from another project.
      expect(proposal.steps.single.title, 'Work item');
      expect(proposal.steps.single.recorded, isFalse);
      expect(proposal.partial, isTrue);
      expect(
        proposal.blockers,
        contains(MarshalProposalBlocker.partialCoverage),
      );
      expect(proposal.canApprove, isFalse);
    });
  });

  group('blockers', () {
    test('a partial read disables the approval', () {
      final proposal = nineProposal(partial: true)!;
      expect(proposal.partial, isTrue);
      expect(
        proposal.blockers,
        contains(MarshalProposalBlocker.partialCoverage),
      );
      expect(proposal.canApprove, isFalse);
      expect(
        MarshalProposalBlocker.partialCoverage.words,
        contains('does not cover the whole submission'),
      );
    });

    test('a missing permission disables the approval', () {
      final proposal = nineProposal(canApprove: false)!;
      expect(
        proposal.blockers,
        contains(MarshalProposalBlocker.missingPermission),
      );
      expect(proposal.canApprove, isFalse);
    });

    test('a read that holds no detail for a member is partial coverage', () {
      final details = nineDetails()..removeWhere((d) => d.id == '07');
      final proposal = nineProposal(details: details)!;
      expect(proposal.steps, hasLength(9));
      final at07 = proposal.steps.firstWhere((step) => step.id == '07');
      expect(at07.recorded, isFalse);
      expect(at07.version, 0);
      expect(proposal.partial, isTrue);
      expect(
        proposal.blockers,
        contains(MarshalProposalBlocker.partialCoverage),
      );
      expect(proposal.canApprove, isFalse);
    });

    test('a missing predecessor is named, not followed', () {
      // 06 needs 10, which no member of this submission is.
      final submission = submissionOf(
        members: [
          itemOf(id: '06', needs: const ['10'], position: 1, size: 1),
        ],
      );
      final proposal = resolveMarshalProposal(
        work: workOf(submissions: [submission], items: submission.members),
        instance: 'd-a',
        submissionId: 'sub-1',
        host: 'alpha',
        projectId: 'p-a',
        projectRoot: '/home/u/alpha',
        details: [detailOf(id: '06', submissionId: 'sub-1')],
        now: now,
      )!;
      expect(proposal.steps.single.needs, isEmpty);
      expect(proposal.steps.single.externalNeeds, ['10']);
      expect(
        [
          for (final need in proposal.externalNeeds)
            '${need.itemId}>${need.needId}',
        ],
        ['06>10'],
      );
      // An external need is named in the review rather than ordering it.
      expect(proposal.orderedIds, ['06']);
    });

    test('a cycle in the set disables the approval', () {
      final submission = submissionOf(
        members: [
          itemOf(id: '01', needs: const ['02'], position: 1, size: 2),
          itemOf(id: '02', needs: const ['01'], position: 2, size: 2),
        ],
      );
      final proposal = resolveMarshalProposal(
        work: workOf(submissions: [submission], items: submission.members),
        instance: 'd-a',
        submissionId: 'sub-1',
        host: 'alpha',
        projectId: 'p-a',
        projectRoot: '/home/u/alpha',
        details: [
          detailOf(id: '01', submissionId: 'sub-1'),
          detailOf(id: '02', submissionId: 'sub-1'),
        ],
        now: now,
      )!;
      expect(proposal.cycles, hasLength(1));
      expect(proposal.cycles.single.items.toSet(), {'01', '02'});
      expect(proposal.blockers, contains(MarshalProposalBlocker.cycle));
      expect(proposal.canApprove, isFalse);
      // The submission's own order stands in for a cycle rather than looping.
      expect(proposal.orderedIds, ['01', '02']);
    });

    test('changed membership disables the approval', () {
      final proposal = nineProposal(submission: ninePlans(incomplete: true))!;
      expect(
        proposal.blockers,
        contains(MarshalProposalBlocker.changedMembership),
      );
      expect(proposal.canApprove, isFalse);
    });

    test('a set with no stored draft has nothing to approve', () {
      // Every member of the set was approved already, so there is nothing
      // left for this review to approve.
      final submission = submissionOf(
        members: [
          itemOf(id: '01', state: 'approved', position: 1, size: 2),
          itemOf(id: '02', state: 'approved', position: 2, size: 2),
        ],
      );
      final proposal = resolveMarshalProposal(
        work: workOf(submissions: [submission], items: submission.members),
        instance: 'd-a',
        submissionId: 'sub-1',
        host: 'alpha',
        projectId: 'p-a',
        projectRoot: '/home/u/alpha',
        details: [
          detailOf(id: '01', state: 'approved', submissionId: 'sub-1'),
          detailOf(id: '02', state: 'approved', submissionId: 'sub-1'),
        ],
        now: now,
      )!;
      expect(proposal.approvable, isEmpty);
      expect(proposal.alreadyApproved, hasLength(2));
      expect(
        proposal.blockers,
        contains(MarshalProposalBlocker.nothingToApprove),
      );
      expect(proposal.canApprove, isFalse);
      expect(proposal.reviewedSet.count, 0);
    });
  });

  group('a status change', () {
    test('an already approved plan is named and never approved again', () {
      final proposal = nineProposal(
        submission: ninePlans(stateOf05: 'approved'),
        details: nineDetails(stateOf05: 'approved'),
      )!;
      expect(proposal.steps, hasLength(9));
      expect([for (final step in proposal.alreadyApproved) step.id], ['05']);
      expect(proposal.approvable, hasLength(8));
      expect(proposal.approvable.map((step) => step.id), isNot(contains('05')));
      // The set it offers holds the eight stored drafts alone.
      expect(proposal.reviewedSet.orderedIds, isNot(contains('05')));
      expect(proposal.reviewedSet.count, 8);
    });

    test('a version that moved is a difference from the reviewed set', () {
      final before = nineProposal()!.reviewedSet;
      final after = nineProposal(details: nineDetails(versionOf03: 4))!
          .reviewedSet;
      expect(before.sameAs(after), isFalse);
      expect(before.differencesFrom(after), ['03 is at version 4, not 3']);
    });

    test('a member that left and one that joined are both differences', () {
      final before = nineProposal()!.reviewedSet;
      final after = resolveMarshalProposal(
        work: workOf(submissions: [ninePlans()], items: ninePlans().members),
        instance: 'd-a',
        submissionId: 'sub-1',
        host: 'alpha',
        projectId: 'p-a',
        projectRoot: '/home/u/alpha',
        details: nineDetails(),
        now: now,
      )!.reviewedSet;
      expect(before.sameAs(after), isTrue);
      expect(before.differencesFrom(after), isEmpty);
      // A set that dropped one id: the id is named as no longer in the set.
      final dropped = MarshalReviewedSet(
        host: after.host,
        instance: after.instance,
        projectId: after.projectId,
        projectRoot: after.projectRoot,
        orderedIds: [
          for (final id in after.orderedIds)
            if (id != '09') id,
        ],
        versions: {
          for (final id in after.orderedIds)
            if (id != '09') id: after.versionOf(id)!,
        },
      );
      expect(dropped.differencesFrom(after), contains('09 joined the set'));
      expect(
        after.differencesFrom(dropped),
        contains('09 is no longer in the set'),
      );
    });
  });

  group('the reviewed set', () {
    test('it tracks the exact ordered ids and their versions', () {
      final proposal = nineProposal()!;
      final set = proposal.reviewedSet;
      expect(set.orderedIds, proposal.orderedIds);
      expect(set.versions, proposal.versions);
      expect(set.count, 9);
      expect(set.instance, 'd-a');
      expect(set.project, 'p-a');
      expect(set.words, '9 reviewed drafts on alpha · p-a');
    });

    test('a selection never widens the reviewed set', () {
      final proposal = nineProposal()!;
      final chosen = proposal.reviewedSetOf(['05', '02', 'not-an-item']);
      // The review's own order, never the caller's, and only what it holds.
      expect(chosen.orderedIds, ['02', '05']);
      expect(chosen.count, 2);
      expect(chosen.versions, {'02': 1, '05': 1});
      expect(chosen.contains('03'), isFalse);
    });

    test('the set is one host, one project and one version each', () {
      final proposal = nineProposal()!;
      final set = proposal.reviewedSet;
      final same = proposal.reviewedSetOf(set.orderedIds);
      expect(set.sameAs(same), isTrue);
      expect(set, same);
      final another = MarshalReviewedSet(
        host: 'beta',
        instance: 'd-b',
        projectId: 'p-a',
        projectRoot: '/home/u/alpha',
        orderedIds: set.orderedIds,
        versions: set.versions,
      );
      expect(set.sameAs(another), isFalse);
      expect(set.differencesFrom(another), ['the set is on another host now']);
    });
  });

  group('preview material', () {
    test('a preview is never actionable', () {
      const preview = MarshalProposalPreview(
        host: 'alpha',
        text: 'Nine plans: read the docs, then refactor the capture path.',
        note: 'Nothing has been submitted as drafts.',
      );
      expect(preview.actionable, isFalse);
      expect(preview.host, 'alpha');
      expect(preview.text, contains('Nine plans'));
    });

    test('a submission with no draft is not offered for approval', () {
      final submission = ninePlans(stateOf05: 'approved');
      final proposal = nineProposal(
        submission: submission,
        details: nineDetails(stateOf05: 'approved'),
      )!;
      // The plan already approved is never offered again.
      expect(proposal.approvable.map((step) => step.id), isNot(contains('05')));
    });
  });

  group('the priority', () {
    test('a step reads its own tier and the derived one it was served', () {
      final priority = PriorityInfo.fromWire(
        priority: 'normal',
        effectivePriority: 'high',
        inheritedFrom: '05',
        inheritedFromTitle: 'Plan 05',
      );
      final proposal = resolveMarshalProposal(
        work: workOf(submissions: [ninePlans()], items: ninePlans().members),
        instance: 'd-a',
        submissionId: 'sub-1',
        host: 'alpha',
        projectId: 'p-a',
        projectRoot: '/home/u/alpha',
        details: nineDetails(),
        priorities: {'06': priority},
        now: now,
      )!;
      final at06 = proposal.steps.firstWhere((step) => step.id == '06');
      expect(at06.priority.effective, FactoryPriority.high);
      expect(at06.priority.own, FactoryPriority.normal);
      expect(at06.priority.isNotable, isTrue);
      // A step the map does not name reads its own stored tier.
      final at01 = proposal.steps.firstWhere((step) => step.id == '01');
      expect(at01.priority.effective, FactoryPriority.normal);
      expect(at01.priority.isNotable, isFalse);
    });
  });

  group('the recheck', () {
    test('a recheck reads authority and freshness too', () {
      final set = nineProposal()!.reviewedSet;
      final items = nineDetails();
      expect(reviewedSetChanges(set, items), isEmpty);
      // Authority: the operator may no longer approve work on that host.
      expect(reviewedSetChanges(set, items, canApprove: false), [
        'you cannot approve work on this host from here',
      ]);
      // Freshness: the read that would confirm the set failed.
      expect(
        reviewedSetChanges(set, items, readFailure: 'bridge is restarting'),
        ['the work could not be read again: bridge is restarting'],
      );
    });

    test('a reviewed set on another host is not approved here', () {
      final set = nineProposal()!.reviewedSet;
      expect(reviewedSetOnHost(set, 'alpha'), isNull);
      expect(
        reviewedSetOnHost(set, 'beta'),
        'That reviewed set is on another host.',
      );
      // A set naming no host is not claimed to belong to another one.
      final unnamed = MarshalReviewedSet(
        host: '',
        instance: set.instance,
        projectId: set.projectId,
        projectRoot: set.projectRoot,
        orderedIds: set.orderedIds,
        versions: set.versions,
      );
      expect(reviewedSetOnHost(unnamed, 'beta'), isNull);
    });

    test('a duplicate member id does not stall the order', () {
      final submission = submissionOf(
        members: [
          itemOf(id: '01', position: 1, size: 2),
          itemOf(id: '01', position: 1, size: 2),
          itemOf(id: '02', position: 2, size: 2, needs: const ['01']),
        ],
      );
      final proposal = resolveMarshalProposal(
        work: workOf(submissions: [submission], items: submission.members),
        instance: 'd-a',
        submissionId: 'sub-1',
        host: 'alpha',
        projectId: 'p-a',
        projectRoot: '/home/u/alpha',
        details: [
          detailOf(id: '01'),
          detailOf(id: '02'),
        ],
        now: now,
      )!;
      expect(proposal.orderedIds, ['01', '02']);
    });

    test('an unnamed project keeps the equality contract', () {
      final set = nineProposal()!.reviewedSet;
      final unnamed = MarshalReviewedSet(
        host: set.host,
        instance: set.instance,
        orderedIds: set.orderedIds,
        versions: set.versions,
      );
      expect(set, unnamed);
      expect(set.hashCode, unnamed.hashCode);
    });
  });
}
