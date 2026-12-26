import 'dart:async';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/factory_priority.dart';
import 'package:marshal_app/src/model/marshal_proposal.dart';
import 'package:marshal_app/src/model/queue_model.dart';
import 'package:marshal_app/src/ui/factory/approve_together_sheet.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../support/kit.dart';

/// Approving several drafts in one action (queue spec §5.3, §8): each draft's
/// step as the programme decides it, the rest of a programme that stopped
/// short, a submission grouped in its own order, and **Approve all** over that
/// group.
void main() {
  ApproveDraft draft(
    String id, {
    String? title,
    List<String> needs = const [],
    List<String> notAlongside = const [],
    ApproveSubmission? submission,
    PriorityInfo? priority,
  }) => ApproveDraft(
    id: id,
    title: title ?? 'Plan $id',
    needs: needs,
    notAlongside: notAlongside,
    submission: submission,
    priority: priority,
  );

  ApproveSubmission submitted(String id, int position, {int size = 4}) =>
      ApproveSubmission(
        id: 'sub-1',
        title: 'Reliable capture',
        position: position,
        size: size,
      );

  /// Every step approved, in the order the ids arrive.
  Stream<ProgrammeStep> allApproved(
    List<String> ids,
    List<List<String>> asked,
  ) async* {
    asked.add(ids);
    for (final id in ids) {
      yield ProgrammeStep(itemID: id, state: ProgrammeStepState.approved);
    }
  }

  testWidgets('approving together shows each item', (tester) async {
    final asked = <List<String>>[];
    await pumpKit(
      tester,
      ApproveTogetherSheet(
        drafts: [draft('wo-1'), draft('wo-2')],
        approve: (ids) => allApproved(ids, asked),
      ),
      height: 900,
    );

    await tester.tap(find.widgetWithText(Btn, 'Select').first);
    await tester.pump();
    await tester.tap(find.widgetWithText(Btn, 'Select').first);
    await tester.pump();
    await tester.tap(find.text('Approve the 2 selected'));
    await tester.pumpAndSettle();

    expect(asked.single, ['wo-1', 'wo-2']);
    // Each order's own step, not one summary of the programme.
    expect(find.text('Approved'), findsNWidgets(2));
    expect(find.text('2 of 2 approved'), findsOneWidget);
    // Once approved, neither Approve button remains clickable and approved
    // rows no longer offer Select or Edges.
    expect(
      tester
          .widget<Btn>(find.widgetWithText(Btn, 'Approve the selected'))
          .onTap,
      isNull,
    );
    expect(
      tester.widget<Btn>(find.widgetWithText(Btn, 'Approve all')).onTap,
      isNull,
    );
    expect(find.widgetWithText(Btn, 'Select'), findsNothing);
    expect(find.widgetWithText(Btn, 'Selected'), findsNothing);

    await tester.tap(find.widgetWithText(Btn, 'Approve the selected'));
    await tester.tap(find.widgetWithText(Btn, 'Approve all'));
    await tester.pumpAndSettle();
    expect(asked, hasLength(1));
  });

  testWidgets('the disabled Approve says what would enable it', (tester) async {
    await pumpKit(
      tester,
      ApproveTogetherSheet(
        drafts: [draft('wo-1')],
        approve: (ids) => allApproved(ids, []),
      ),
      height: 900,
    );
    String tip(String label) => tester
        .widget<Tip>(
          find.ancestor(of: find.text(label).first, matching: find.byType(Tip)),
        )
        .message;

    expect(tip('Approve the selected'), 'Choose at least one draft');

    await tester.tap(find.text('Approve all'));
    await tester.pumpAndSettle();
    expect(tip('Approve all'), 'Nothing is left to approve');
  });

  testWidgets('a partial approval offers the rest', (tester) async {
    final asked = <List<String>>[];
    await pumpKit(
      tester,
      ApproveTogetherSheet(
        drafts: [draft('wo-1'), draft('wo-2'), draft('wo-3')],
        approve: (ids) async* {
          asked.add(ids);
          if (asked.length == 1) {
            yield const ProgrammeStep(
              itemID: 'wo-1',
              state: ProgrammeStepState.approved,
            );
            yield const ProgrammeStep(
              itemID: 'wo-2',
              state: ProgrammeStepState.refused,
              failure: 'a cycle: wo-1 needs wo-2',
            );
            return;
          }
          for (final id in ids) {
            yield ProgrammeStep(itemID: id, state: ProgrammeStepState.approved);
          }
        },
      ),
      height: 900,
    );

    for (var picked = 0; picked < 3; picked++) {
      await tester.tap(find.widgetWithText(Btn, 'Select').first);
      await tester.pump();
    }
    await tester.tap(find.text('Approve the 3 selected'));
    await tester.pumpAndSettle();

    expect(find.text('1 of 3 approved'), findsOneWidget);
    expect(find.text('Refused: a cycle: wo-1 needs wo-2'), findsOneWidget);
    expect(
      find.text('Approval stopped: a cycle: wo-1 needs wo-2'),
      findsOneWidget,
    );
    // wo-1 was approved so it was removed from selection; wo-2 and wo-3 remain
    // selected for retry.
    expect(find.text('Approve the 2 selected'), findsOneWidget);

    // The rest is the same programme again: it replays what the bridge stored
    // and continues from the refusal.
    await tester.tap(find.text('Approve the rest'));
    await tester.pumpAndSettle();
    expect(asked.last, ['wo-1', 'wo-2', 'wo-3']);
    expect(find.text('Approved'), findsNWidgets(3));
    expect(find.text('Approve the rest'), findsNothing);
    expect(
      tester
          .widget<Btn>(find.widgetWithText(Btn, 'Approve the selected'))
          .onTap,
      isNull,
    );
    expect(
      tester.widget<Btn>(find.widgetWithText(Btn, 'Approve all')).onTap,
      isNull,
    );
  });

  testWidgets('a programme that stops at its first item shows the partial '
      'result', (tester) async {
    final asked = <List<String>>[];
    await pumpKit(
      tester,
      ApproveTogetherSheet(
        drafts: [draft('wo-1'), draft('wo-2'), draft('wo-3')],
        approve: (ids) async* {
          asked.add(ids);
          if (asked.length == 1) {
            // The first order is refused, so nothing after it was tried.
            yield const ProgrammeStep(
              itemID: 'wo-1',
              state: ProgrammeStepState.refused,
              failure: 'wo-1 needs wo-1',
            );
            return;
          }
          for (final id in ids) {
            yield ProgrammeStep(itemID: id, state: ProgrammeStepState.approved);
          }
        },
      ),
      height: 900,
    );

    for (var picked = 0; picked < 3; picked++) {
      await tester.tap(find.widgetWithText(Btn, 'Select').first);
      await tester.pump();
    }
    await tester.tap(find.text('Approve the 3 selected'));
    await tester.pumpAndSettle();

    // A programme that stopped part way is shown as partly approved, even
    // when the refusal came first and nothing was approved yet (spec §5.3).
    expect(find.text('Refused: wo-1 needs wo-1'), findsOneWidget);
    expect(find.text('0 of 3 approved'), findsOneWidget);
    expect(find.text('Approve the rest'), findsOneWidget);

    // The same programme again continues from the refusal.
    await tester.tap(find.text('Approve the rest'));
    await tester.pumpAndSettle();
    expect(asked.last, ['wo-1', 'wo-2', 'wo-3']);
    expect(find.text('Approve the rest'), findsNothing);
    expect(find.text('Approved'), findsNWidgets(3));
  });

  testWidgets('a submission is grouped in its order', (tester) async {
    await pumpKit(
      tester,
      ApproveTogetherSheet(
        drafts: [
          draft('wo-3', title: 'Third plan', submission: submitted('sub-1', 3)),
          draft('wo-1', title: 'First plan', submission: submitted('sub-1', 1)),
          draft(
            'wo-2',
            title: 'Second plan',
            submission: submitted('sub-1', 2),
          ),
          draft('wo-9', title: 'A plan on its own'),
        ],
        approve: (ids) async* {
          for (final id in ids) {
            yield ProgrammeStep(itemID: id, state: ProgrammeStepState.approved);
          }
        },
      ),
      height: 900,
    );

    // The group is the submission's title; its drafts are in its order, not
    // the order the caller happened to list them in.
    expect(find.text('Reliable capture'), findsOneWidget);
    final first = tester.getTopLeft(find.text('First plan')).dy;
    final second = tester.getTopLeft(find.text('Second plan')).dy;
    final third = tester.getTopLeft(find.text('Third plan')).dy;
    expect(first, lessThan(second));
    expect(second, lessThan(third));

    // One of the submission's four plans is missing, and the group says so.
    expect(find.text('3 of 4 plans remain'), findsOneWidget);

    // The drafts made alone are their own group without a group button; when
    // multiple groups exist the submission offers Approve group, and the sheet
    // footer offers Approve all.
    expect(find.text('Drafts'), findsOneWidget);
    expect(find.text('Approve group'), findsOneWidget);
    expect(find.text('Approve all'), findsOneWidget);
  });

  testWidgets('approve all approves in position order', (tester) async {
    final asked = <List<String>>[];
    await pumpKit(
      tester,
      ApproveTogetherSheet(
        drafts: [
          draft('wo-3', submission: submitted('sub-1', 3)),
          draft('wo-1', submission: submitted('sub-1', 1)),
          draft('wo-2', submission: submitted('sub-1', 2)),
        ],
        approve: (ids) => allApproved(ids, asked),
      ),
      height: 900,
    );

    await tester.tap(find.text('Approve all'));
    await tester.pumpAndSettle();

    expect(asked.single, ['wo-1', 'wo-2', 'wo-3']);
    expect(find.text('Approved'), findsNWidgets(3));
    expect(
      tester.widget<Btn>(find.widgetWithText(Btn, 'Approve all')).onTap,
      isNull,
    );
  });

  testWidgets('approve all works on standalone drafts without selection', (
    tester,
  ) async {
    final asked = <List<String>>[];
    await pumpKit(
      tester,
      ApproveTogetherSheet(
        drafts: [draft('wo-1'), draft('wo-2')],
        approve: (ids) => allApproved(ids, asked),
      ),
      height: 900,
    );

    expect(
      tester
          .widget<Btn>(find.widgetWithText(Btn, 'Approve the selected'))
          .onTap,
      isNull,
    );
    expect(
      tester.widget<Btn>(find.widgetWithText(Btn, 'Approve all')).onTap,
      isNotNull,
    );

    await tester.tap(find.text('Approve all'));
    await tester.pumpAndSettle();

    expect(asked.single, ['wo-1', 'wo-2']);
    expect(find.text('Approved'), findsNWidgets(2));
    expect(find.text('2 of 2 approved'), findsOneWidget);
    expect(
      tester.widget<Btn>(find.widgetWithText(Btn, 'Approve all')).onTap,
      isNull,
    );
  });

  testWidgets('partial selection approval keeps approved state and lets '
      'Approve all approve only remaining drafts', (tester) async {
    final asked = <List<String>>[];
    await pumpKit(
      tester,
      ApproveTogetherSheet(
        drafts: [draft('wo-1'), draft('wo-2'), draft('wo-3')],
        approve: (ids) => allApproved(ids, asked),
        onEditEdges: (id) async => null,
      ),
      height: 900,
    );

    await tester.tap(find.widgetWithText(Btn, 'Select').first);
    await tester.pump();
    await tester.tap(find.text('Approve the 1 selected'));
    await tester.pumpAndSettle();

    expect(asked.last, ['wo-1']);
    expect(find.text('Approved'), findsOneWidget);
    expect(find.text('1 of 1 approved'), findsOneWidget);
    // Only the two remaining drafts have Select and Edges buttons.
    expect(find.widgetWithText(Btn, 'Select'), findsNWidgets(2));
    expect(find.widgetWithText(Btn, 'Edges'), findsNWidgets(2));
    expect(
      tester
          .widget<Btn>(find.widgetWithText(Btn, 'Approve the selected'))
          .onTap,
      isNull,
    );
    expect(
      tester.widget<Btn>(find.widgetWithText(Btn, 'Approve all')).onTap,
      isNotNull,
    );

    // Approving a second selection preserves wo-1's approved receipt.
    await tester.tap(find.widgetWithText(Btn, 'Select').first);
    await tester.pump();
    await tester.tap(find.text('Approve the 1 selected'));
    await tester.pumpAndSettle();

    expect(asked.last, ['wo-2']);
    expect(find.text('Approved'), findsNWidgets(2));

    // Approve all approves only the single remaining unapproved draft.
    await tester.tap(find.text('Approve all'));
    await tester.pumpAndSettle();

    expect(asked.last, ['wo-3']);
    expect(find.text('Approved'), findsNWidgets(3));
    expect(find.widgetWithText(Btn, 'Select'), findsNothing);
    expect(find.widgetWithText(Btn, 'Edges'), findsNothing);
    expect(
      tester.widget<Btn>(find.widgetWithText(Btn, 'Approve all')).onTap,
      isNull,
    );
    expect(
      tester
          .widget<Btn>(find.widgetWithText(Btn, 'Approve the selected'))
          .onTap,
      isNull,
    );
  });

  testWidgets('Approve group approves only that submission and updates '
      'Approve all', (tester) async {
    final asked = <List<String>>[];
    await pumpKit(
      tester,
      ApproveTogetherSheet(
        drafts: [
          draft('wo-1', submission: submitted('sub-1', 1, size: 2)),
          draft('wo-2', submission: submitted('sub-1', 2, size: 2)),
          draft('wo-3'),
        ],
        approve: (ids) => allApproved(ids, asked),
      ),
      height: 900,
    );

    await tester.tap(find.text('Approve group'));
    await tester.pumpAndSettle();

    expect(asked.single, ['wo-1', 'wo-2']);
    expect(find.text('Approved'), findsNWidgets(2));
    expect(
      tester.widget<Btn>(find.widgetWithText(Btn, 'Approve group')).onTap,
      isNull,
    );
    expect(
      tester.widget<Btn>(find.widgetWithText(Btn, 'Approve all')).onTap,
      isNotNull,
    );

    await tester.tap(find.text('Approve all'));
    await tester.pumpAndSettle();

    expect(asked.last, ['wo-3']);
    expect(find.text('Approved'), findsNWidgets(3));
    expect(
      tester.widget<Btn>(find.widgetWithText(Btn, 'Approve all')).onTap,
      isNull,
    );
  });

  testWidgets('Approve all and selection controls are disabled while running', (
    tester,
  ) async {
    final controller = StreamController<ProgrammeStep>();
    addTearDown(() => unawaited(controller.close()));
    await pumpKit(
      tester,
      ApproveTogetherSheet(
        drafts: [draft('wo-1'), draft('wo-2')],
        approve: (_) => controller.stream,
        onEditEdges: (id) async => null,
      ),
      height: 900,
    );

    await tester.tap(find.text('Approve all'));
    await tester.pump();

    expect(find.text('Approving…'), findsOneWidget);
    expect(
      tester.widget<Btn>(find.widgetWithText(Btn, 'Approving…')).onTap,
      isNull,
    );
    expect(
      tester.widget<Btn>(find.widgetWithText(Btn, 'Approve all')).onTap,
      isNull,
    );
    expect(tester.widget<Btn>(find.widgetWithText(Btn, 'Close')).onTap, isNull);
    for (final btn in tester.widgetList<Btn>(
      find.widgetWithText(Btn, 'Select'),
    )) {
      expect(btn.onTap, isNull);
    }
    for (final btn in tester.widgetList<Btn>(
      find.widgetWithText(Btn, 'Edges'),
    )) {
      expect(btn.onTap, isNull);
    }

    controller.add(
      const ProgrammeStep(itemID: 'wo-1', state: ProgrammeStepState.approved),
    );
    controller.add(
      const ProgrammeStep(itemID: 'wo-2', state: ProgrammeStepState.approved),
    );
    unawaited(controller.close());
    await tester.pumpAndSettle();

    expect(find.text('Approved'), findsNWidgets(2));
    expect(
      tester.widget<Btn>(find.widgetWithText(Btn, 'Approve all')).onTap,
      isNull,
    );
    expect(
      tester.widget<Btn>(find.widgetWithText(Btn, 'Close')).onTap,
      isNotNull,
    );
  });

  testWidgets('surfaces thrown errors and allows retrying', (tester) async {
    var attempt = 0;
    await pumpKit(
      tester,
      ApproveTogetherSheet(
        drafts: [draft('wo-1'), draft('wo-2')],
        approve: (ids) async* {
          attempt++;
          if (attempt == 1) {
            yield const ProgrammeStep(
              itemID: 'wo-1',
              state: ProgrammeStepState.approved,
            );
            throw BridgeFailure(503, '{"error":"daemon is restarting"}');
          }
          for (final id in ids) {
            yield ProgrammeStep(itemID: id, state: ProgrammeStepState.approved);
          }
        },
      ),
      height: 900,
    );

    await tester.tap(find.widgetWithText(Btn, 'Select').first);
    await tester.pump();
    await tester.tap(find.widgetWithText(Btn, 'Select').first);
    await tester.pump();
    await tester.tap(find.text('Approve the 2 selected'));
    await tester.pumpAndSettle();

    expect(find.text('Approved'), findsOneWidget);
    expect(find.text('1 of 2 approved'), findsOneWidget);
    expect(find.text('daemon is restarting'), findsOneWidget);
    expect(find.text('Waiting its turn'), findsNothing);
    // Only the failed item remains selected and retryable.
    expect(find.text('Approve the 1 selected'), findsOneWidget);

    await tester.tap(find.text('Approve the 1 selected'));
    await tester.pumpAndSettle();

    expect(find.text('Approved'), findsNWidgets(2));
    expect(find.text('daemon is restarting'), findsNothing);
    expect(
      tester
          .widget<Btn>(find.widgetWithText(Btn, 'Approve the selected'))
          .onTap,
      isNull,
    );
    expect(
      tester.widget<Btn>(find.widgetWithText(Btn, 'Approve all')).onTap,
      isNull,
    );
  });

  testWidgets('surfaces error when approval stream finishes without deciding '
      'all drafts', (tester) async {
    await pumpKit(
      tester,
      ApproveTogetherSheet(
        drafts: [draft('wo-1'), draft('wo-2')],
        approve: (_) async* {},
      ),
      height: 900,
    );

    await tester.tap(find.text('Approve all'));
    await tester.pumpAndSettle();

    expect(
      find.text('Approval did not finish for all selected drafts.'),
      findsOneWidget,
    );
    expect(find.text('Waiting its turn'), findsNothing);
    expect(
      tester.widget<Btn>(find.widgetWithText(Btn, 'Approve all')).onTap,
      isNotNull,
    );
  });

  testWidgets('refusal with empty failure shows fallback message and counts '
      'only the current run', (tester) async {
    var run = 0;
    await pumpKit(
      tester,
      ApproveTogetherSheet(
        drafts: [draft('wo-1'), draft('wo-2'), draft('wo-3')],
        approve: (ids) async* {
          run++;
          if (run == 1) {
            yield const ProgrammeStep(
              itemID: 'wo-1',
              state: ProgrammeStepState.approved,
            );
            return;
          }
          yield const ProgrammeStep(
            itemID: 'wo-2',
            state: ProgrammeStepState.approved,
          );
          yield const ProgrammeStep(
            itemID: 'wo-3',
            state: ProgrammeStepState.refused,
            failure: '',
          );
        },
      ),
      height: 900,
    );

    await tester.tap(find.widgetWithText(Btn, 'Select').first);
    await tester.pump();
    await tester.tap(find.text('Approve the 1 selected'));
    await tester.pumpAndSettle();

    await tester.tap(find.text('Approve all'));
    await tester.pumpAndSettle();

    expect(find.text('1 of 2 approved'), findsOneWidget);
    expect(find.text('Refused: the bridge refused it'), findsOneWidget);
    expect(
      find.text('Approval stopped: the bridge refused it.'),
      findsOneWidget,
    );
    expect(find.text('Approve the rest'), findsOneWidget);
  });

  testWidgets('a draft\'s edges are shown and open their own sheet', (
    tester,
  ) async {
    final edited = <String>[];
    await pumpKit(
      tester,
      ApproveTogetherSheet(
        drafts: [
          draft(
            'wo-1',
            needs: const ['First plan'],
            notAlongside: const ['Second plan'],
          ),
        ],
        approve: (ids) async* {},
        onEditEdges: (id) async {
          edited.add(id);
          return draft(id, needs: const ['Second plan']);
        },
      ),
      height: 900,
    );

    expect(
      find.text('Needs First plan · Not alongside Second plan'),
      findsOneWidget,
    );

    await tester.tap(find.text('Edges'));
    await tester.pumpAndSettle();

    expect(edited, ['wo-1']);
    // The row follows what the edges sheet kept.
    expect(find.text('Needs Second plan'), findsOneWidget);
  });

  // The sheet is a route: the screen that opened it does not rebuild it, so
  // it is given the store the drafts come from and reads them again.
  group('opened as a route over a store', () {
    Future<ValueNotifier<List<ApproveDraft>>> open(
      WidgetTester tester,
      List<ApproveDraft> first, {
      required Stream<ProgrammeStep> Function(List<String>) approve,
    }) async {
      final drafts = ValueNotifier(first);
      addTearDown(drafts.dispose);
      await pumpKit(
        tester,
        Builder(
          builder: (context) => Btn(
            'Open',
            onTap: () => showApproveTogetherSheet(
              context,
              listenable: drafts,
              build: () =>
                  ApproveTogetherSheet(drafts: drafts.value, approve: approve),
            ),
          ),
        ),
        height: 900,
      );
      await tester.tap(find.text('Open'));
      await tester.pump();
      return drafts;
    }

    testWidgets('a draft that left the store leaves the list', (tester) async {
      final asked = <List<String>>[];
      final drafts = await open(tester, [
        draft('wo-1'),
        draft('wo-2'),
      ], approve: (ids) => allApproved(ids, asked));
      expect(find.text('Plan wo-2'), findsOneWidget);

      // Somebody approved wo-2 elsewhere while the sheet was open.
      drafts.value = [draft('wo-1')];
      await tester.pump();

      expect(find.text('Plan wo-2'), findsNothing);
      expect(find.text('Plan wo-1'), findsOneWidget);
      await tester.tap(find.widgetWithText(Btn, 'Select').first);
      await tester.pump();
      await tester.tap(find.text('Approve the 1 selected'));
      await tester.pumpAndSettle();
      expect(asked.single, ['wo-1'], reason: 'only what is still a draft');
    });

    testWidgets('a draft that arrived is listed', (tester) async {
      final drafts = await open(tester, [
        draft('wo-1'),
      ], approve: (ids) => allApproved(ids, []));

      drafts.value = [draft('wo-1'), draft('wo-3')];
      await tester.pump();

      expect(find.text('Plan wo-3'), findsOneWidget);
    });

    testWidgets('an order the programme approved keeps its row and its step', (
      tester,
    ) async {
      final drafts = await open(tester, [
        draft('wo-1'),
        draft('wo-2'),
      ], approve: (ids) => allApproved(ids, []));
      await tester.tap(find.widgetWithText(Btn, 'Select').first);
      await tester.pump();
      await tester.tap(find.text('Approve the 1 selected'));
      await tester.pumpAndSettle();
      expect(find.text('Approved'), findsOneWidget);

      // Approving it took it out of the drafts, as the store reports it.
      drafts.value = [draft('wo-2')];
      await tester.pump();

      expect(find.text('Plan wo-1'), findsOneWidget);
      expect(find.text('Approved'), findsOneWidget);
      expect(find.text('Plan wo-2'), findsOneWidget);
      expect(
        tester
            .widget<Btn>(find.widgetWithText(Btn, 'Approve the selected'))
            .onTap,
        isNull,
      );
      expect(
        tester.widget<Btn>(find.widgetWithText(Btn, 'Approve all')).onTap,
        isNotNull,
      );
    });
  });

  testWidgets('discarding a submission ends its own drafts, not every one', (
    tester,
  ) async {
    final discarded = <List<String>>[];
    await pumpKit(
      tester,
      ApproveTogetherSheet(
        drafts: [
          draft('wo-1', submission: submitted('sub-1', 0)),
          draft('wo-2', submission: submitted('sub-1', 1)),
          // A different submission, and a draft made alone: neither is what
          // "these drafts" names when the sheet was opened on sub-1. The
          // second submission is written out because the helper names one.
          draft(
            'wo-3',
            submission: const ApproveSubmission(
              id: 'sub-2',
              title: 'Another feature',
              position: 0,
              size: 2,
            ),
          ),
          draft('wo-4'),
        ],
        approve: (ids) => allApproved(ids, []),
        initialSubmission: 'sub-1',
        onDiscard: (ids, reason) async => discarded.add(ids),
      ),
      height: 900,
    );

    await tester.tap(find.widgetWithText(Btn, discardTogetherLabel));
    await tester.pumpAndSettle();

    // The confirmation names exactly the open group's drafts: reaching across
    // the other groups would end work the person was not looking at
    // (factory-authoring 1 §4.3). Four drafts are listed; two are sub-1's.
    expect(find.text('Discard 2 drafts?'), findsOneWidget);
    expect(find.text('Discard 4 drafts?'), findsNothing);
  });

  testWidgets('a sheet opened on no group discards only a selection', (
    tester,
  ) async {
    await pumpKit(
      tester,
      ApproveTogetherSheet(
        drafts: [draft('wo-1'), draft('wo-2')],
        approve: (ids) => allApproved(ids, []),
        onDiscard: (ids, reason) async {},
      ),
      height: 900,
    );

    // With nothing selected and no group open, "these drafts" names nothing,
    // so the action is drawn disabled rather than guessing.
    expect(
      tester.widget<Btn>(find.widgetWithText(Btn, discardTogetherLabel)).onTap,
      isNull,
    );
  });

  testWidgets('notable priorities draw a pill and normal stays silent', (
    tester,
  ) async {
    await pumpKit(
      tester,
      ApproveTogetherSheet(
        drafts: [
          draft(
            'wo-1',
            priority: const PriorityInfo(
              own: FactoryPriority.urgent,
              effective: FactoryPriority.urgent,
            ),
            submission: submitted('sub-1', 0),
          ),
          draft(
            'wo-2',
            priority: const PriorityInfo(
              own: FactoryPriority.normal,
              effective: FactoryPriority.high,
              inheritedFrom: 'wo-1',
              inheritedFromTitle: 'Plan wo-1',
            ),
            submission: submitted('sub-1', 1),
          ),
          draft(
            'wo-3',
            priority: const PriorityInfo(
              own: FactoryPriority.low,
              effective: FactoryPriority.low,
            ),
          ),
        ],
        approve: (ids) => allApproved(ids, []),
      ),
      height: 900,
    );

    expect(find.text('Urgent'), findsOneWidget);
    expect(find.text('High · inherited'), findsOneWidget);
    expect(find.text('Low'), findsOneWidget);
    expect(find.text('Normal'), findsNothing);
  });

  testWidgets('a submission can be moved to a tier in one batch', (
    tester,
  ) async {
    final calls = <(List<String>, FactoryPriority)>[];
    await pumpKit(
      tester,
      ApproveTogetherSheet(
        drafts: [
          draft('wo-1', submission: submitted('sub-1', 0)),
          draft('wo-2', submission: submitted('sub-1', 1)),
          draft('wo-3'),
        ],
        approve: (ids) => allApproved(ids, []),
        onSetSubmissionPriority: (ids, priority) async {
          calls.add((ids, priority));
          return null;
        },
      ),
      height: 900,
    );

    await tester.tap(find.widgetWithText(Btn, 'Set priority'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('High'));
    await tester.pumpAndSettle();

    // Only the submission's drafts travel, in the sheet's position order.
    expect(calls, hasLength(1));
    expect(calls.single.$1, ['wo-1', 'wo-2']);
    expect(calls.single.$2, FactoryPriority.high);
  });

  testWidgets('a priority refusal is shown under its submission', (
    tester,
  ) async {
    await pumpKit(
      tester,
      ApproveTogetherSheet(
        drafts: [
          draft('wo-1', submission: submitted('sub-1', 0)),
          draft('wo-2', submission: submitted('sub-1', 1)),
        ],
        approve: (ids) => allApproved(ids, []),
        onSetSubmissionPriority: (ids, priority) async =>
            'item wo-1 inherits urgent priority from wo-9',
      ),
      height: 900,
    );

    await tester.tap(find.widgetWithText(Btn, 'Set priority'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Low'));
    await tester.pumpAndSettle();

    expect(
      find.text('item wo-1 inherits urgent priority from wo-9'),
      findsOneWidget,
    );
    final box = tester.widget<Box>(find.byType(Box).last);
    expect(box.tone, BoxTone.failing);
  });

  testWidgets('without the callback the Set priority action is absent', (
    tester,
  ) async {
    await pumpKit(
      tester,
      ApproveTogetherSheet(
        drafts: [draft('wo-1', submission: submitted('sub-1', 0))],
        approve: (ids) => allApproved(ids, []),
      ),
      height: 900,
    );
    expect(find.widgetWithText(Btn, 'Set priority'), findsNothing);
  });

  testWidgets('a discard in flight shows as pending and disables the buttons', (
    tester,
  ) async {
    final done = Completer<void>();
    var calls = 0;
    final drafts = ValueNotifier([
      draft('wo-1', submission: submitted('sub-1', 0)),
      draft('wo-2', submission: submitted('sub-1', 1)),
    ]);
    addTearDown(drafts.dispose);
    await pumpKit(
      tester,
      Builder(
        builder: (context) => Btn(
          'Open',
          onTap: () => showApproveTogetherSheet(
            context,
            listenable: drafts,
            build: () => ApproveTogetherSheet(
              drafts: drafts.value,
              approve: (ids) => allApproved(ids, []),
              initialSubmission: 'sub-1',
              onDiscard: (ids, reason) {
                calls++;
                return done.future;
              },
            ),
          ),
        ),
      ),
      height: 900,
    );
    await tester.tap(find.text('Open'));
    await tester.pumpAndSettle();

    // The confirmation sends the empty reason, and the discard is in flight:
    // the sheet says so and offers no control until the bridge answers.
    await tester.tap(find.widgetWithText(Btn, discardTogetherLabel));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Discard 2 drafts'));
    await tester.pump();

    expect(calls, 1);
    expect(find.text('Discarding…'), findsOneWidget);
    for (final label in [
      'Approve the 2 selected',
      'Approve all',
      'Discarding…',
      'Close',
    ]) {
      final btn = find.widgetWithText(Btn, label);
      expect(btn, findsOneWidget, reason: label);
      expect(tester.widget<Btn>(btn).onTap, isNull, reason: label);
    }
    expect(
      tester.widget<Btn>(find.widgetWithText(Btn, 'Selected').first).onTap,
      isNull,
      reason: 'a row cannot be changed while the discard is in flight',
    );
    // Both approve buttons say why while the discard is in flight, since
    // neither label names it (T4, T5).
    for (final label in ['Approve the 2 selected', 'Approve all']) {
      final tip = tester.widget<Tip>(
        find.ancestor(of: find.text(label), matching: find.byType(Tip)),
      );
      expect(tip.message, 'The drafts are being discarded', reason: label);
    }

    // The bridge answers: the sheet closes.
    done.complete();
    await tester.pumpAndSettle();
    expect(find.byType(ApproveTogetherSheet), findsNothing);
  });

  // Marshal's proposal review opens this sheet confined to the exact set it
  // reviewed (plan 06-proposals task 2): the host's other drafts are not its
  // to approve, and membership, versions, authority and freshness are read
  // again before anything is sent.
  group('a reviewed set', () {
    MarshalReviewedSet reviewedOf(
      List<String> ids, {
      String host = 'alpha',
      String instance = 'd-a',
      String projectId = 'p-a',
    }) => MarshalReviewedSet(
      host: host,
      instance: instance,
      projectId: projectId,
      projectRoot: '/home/u/alpha',
      orderedIds: ids,
      versions: {for (final id in ids) id: 1},
    );

    testWidgets('it is the only set the sheet offers', (tester) async {
      final asked = <List<String>>[];
      await pumpKit(
        tester,
        ApproveTogetherSheet(
          // The host holds a draft the review never saw, listed first.
          drafts: [
            draft('wo-3'),
            draft('wo-other'),
            draft('wo-1'),
            draft('wo-2'),
          ],
          approve: (ids) => allApproved(ids, asked),
          reviewed: reviewedOf(['wo-1', 'wo-2', 'wo-3']),
          recheck: () async => const [],
        ),
        height: 1200,
      );
      await tester.pump();

      // The reviewed set is the whole list, in the review's own order.
      expect(find.text('Plan wo-1'), findsOneWidget);
      expect(find.text('Plan wo-2'), findsOneWidget);
      expect(find.text('Plan wo-3'), findsOneWidget);
      expect(find.text('Plan wo-other'), findsNothing);
      // Its exact count, host and project are named.
      expect(
        find.text(
          'Sending exactly the set you reviewed: '
          '3 reviewed drafts on alpha · p-a.',
        ),
        findsOneWidget,
      );
      expect(
        find.widgetWithText(Btn, 'Approve the 3 selected'),
        findsOneWidget,
      );
      expect(
        find.widgetWithText(Btn, 'Approve all 3 reviewed'),
        findsOneWidget,
      );
      expect(find.widgetWithText(Btn, 'Approve all'), findsNothing);

      await tester.tap(find.widgetWithText(Btn, 'Approve the 3 selected'));
      await tester.pumpAndSettle();
      expect(asked.single, ['wo-1', 'wo-2', 'wo-3']);
    });

    testWidgets('a set that changed is refused and nothing is sent', (
      tester,
    ) async {
      final asked = <List<String>>[];
      await pumpKit(
        tester,
        ApproveTogetherSheet(
          drafts: [draft('wo-1'), draft('wo-2')],
          approve: (ids) => allApproved(ids, asked),
          reviewed: reviewedOf(['wo-1', 'wo-2']),
          // The recheck reads the work again and finds wo-2 moved.
          recheck: () async => ['wo-2 is at version 4, not 1'],
        ),
        height: 1200,
      );
      await tester.pump();

      await tester.tap(find.widgetWithText(Btn, 'Approve the 2 selected'));
      await tester.pumpAndSettle();

      expect(asked, isEmpty);
      expect(
        find.textContaining('The set changed since you reviewed it'),
        findsOneWidget,
      );
      expect(
        find.textContaining('wo-2 is at version 4, not 1'),
        findsOneWidget,
      );
      // A refusal is not a run: the action is offered again, and what the
      // person reads next is the review behind this sheet.
      expect(
        tester
            .widget<Btn>(find.widgetWithText(Btn, 'Approve the 2 selected'))
            .onTap,
        isNotNull,
      );
    });

    testWidgets('a refused authority sends nothing either', (tester) async {
      final asked = <List<String>>[];
      await pumpKit(
        tester,
        ApproveTogetherSheet(
          drafts: [draft('wo-1')],
          approve: (ids) => allApproved(ids, asked),
          reviewed: reviewedOf(['wo-1']),
          recheck: () async => const [
            'You cannot approve work on this host from here.',
          ],
        ),
        height: 1200,
      );
      await tester.pump();
      await tester.tap(find.widgetWithText(Btn, 'Approve the 1 selected'));
      await tester.pumpAndSettle();

      expect(asked, isEmpty);
      expect(
        find.textContaining('cannot approve work on this host'),
        findsOneWidget,
      );
    });

    testWidgets('a membership this read no longer holds sends nothing', (
      tester,
    ) async {
      final asked = <List<String>>[];
      await pumpKit(
        tester,
        ApproveTogetherSheet(
          // wo-2 left the read while the sheet was open.
          drafts: [draft('wo-1')],
          approve: (ids) => allApproved(ids, asked),
          reviewed: reviewedOf(['wo-1', 'wo-2']),
          recheck: () async => const [],
        ),
        height: 1200,
      );
      await tester.pump();

      expect(
        find.textContaining('This read no longer holds wo-2'),
        findsOneWidget,
      );
      expect(
        tester
            .widget<Btn>(find.widgetWithText(Btn, 'Approve the 1 selected'))
            .onTap,
        isNull,
      );
      expect(asked, isEmpty);
    });

    testWidgets('a double tap sends the programme once', (tester) async {
      final asked = <List<String>>[];
      final gate = Completer<void>();
      Stream<ProgrammeStep> slow(List<String> ids) async* {
        asked.add(ids);
        await gate.future;
        for (final id in ids) {
          yield ProgrammeStep(itemID: id, state: ProgrammeStepState.approved);
        }
      }

      await pumpKit(
        tester,
        ApproveTogetherSheet(
          drafts: [draft('wo-1'), draft('wo-2')],
          approve: slow,
          reviewed: reviewedOf(['wo-1', 'wo-2']),
          recheck: () async => const [],
        ),
        height: 1200,
      );
      await tester.pump();

      await tester.tap(find.widgetWithText(Btn, 'Approve the 2 selected'));
      await tester.pump();
      // The programme is in flight: the sheet says so and offers nothing to
      // press, so a second tap sends no second programme.
      expect(find.text('Approving…'), findsOneWidget);
      expect(
        tester.widget<Btn>(find.widgetWithText(Btn, 'Approving…')).onTap,
        isNull,
      );
      await tester.tap(
        find.widgetWithText(Btn, 'Approving…'),
        warnIfMissed: false,
      );
      await tester.pump();
      expect(asked, hasLength(1));

      gate.complete();
      await tester.pumpAndSettle();
      expect(asked, hasLength(1));
      expect(find.text('2 of 2 approved'), findsOneWidget);
    });

    testWidgets('a lost answer offers no further approval until the work is '
        'read again', (tester) async {
      final asked = <List<String>>[];
      var reads = 0;
      Stream<ProgrammeStep> flaky(List<String> ids) async* {
        asked.add(ids);
        // The connection dropped: nothing says which command the bridge
        // stored, so nothing else is sent until the work is read again.
        throw BridgeFailure(503, '{"error":"bridge is restarting"}');
      }

      var listed = [draft('wo-1'), draft('wo-2')];
      late StateSetter setOuter;
      await pumpKit(
        tester,
        StatefulBuilder(
          builder: (context, setState) {
            setOuter = setState;
            return ApproveTogetherSheet(
              drafts: listed,
              approve: flaky,
              reviewed: reviewedOf(['wo-1', 'wo-2']),
              recheck: () async => const [],
              onRefresh: () => reads++,
            );
          },
        ),
        height: 1200,
      );
      await tester.pump();

      await tester.tap(find.widgetWithText(Btn, 'Approve the 2 selected'));
      await tester.pumpAndSettle();

      expect(asked, hasLength(1));
      expect(reads, 1);
      expect(find.textContaining('The answer was lost'), findsOneWidget);
      expect(
        tester
            .widget<Btn>(find.widgetWithText(Btn, 'Approve the 2 selected'))
            .onTap,
        isNull,
      );

      // The fresh read arrives and reconciles the lost answer: the sheet
      // offers approval again for the drafts that read confirmed.
      setOuter(() => listed = [draft('wo-1'), draft('wo-2')]);
      await tester.pump();
      expect(
        tester
            .widget<Btn>(find.widgetWithText(Btn, 'Approve the 2 selected'))
            .onTap,
        isNotNull,
      );
    });

    test('a reviewed set on another host is refused', () {
      final set = reviewedOf(['wo-1']);
      expect(reviewedSetOnHost(set, 'alpha'), isNull);
      expect(
        reviewedSetOnHost(set, 'beta'),
        'That reviewed set is on another host.',
      );
    });

    testWidgets('Set priority is disabled while a recheck is in flight', (
      tester,
    ) async {
      final gate = Completer<List<String>>();
      final priorityCalls = <List<String>>[];
      await pumpKit(
        tester,
        ApproveTogetherSheet(
          drafts: [draft('wo-1', submission: submitted('sub-1', 0))],
          approve: (ids) => allApproved(ids, []),
          onSetSubmissionPriority: (ids, priority) async {
            priorityCalls.add(ids);
            return null;
          },
          reviewed: reviewedOf(['wo-1']),
          recheck: () => gate.future,
        ),
        height: 1200,
      );
      await tester.pump();

      await tester.tap(find.widgetWithText(Btn, 'Approve the 1 selected'));
      await tester.pump();
      // The recheck is in flight: nothing may be sent, priority included.
      expect(find.text('Checking the set…'), findsOneWidget);
      expect(
        tester.widget<Btn>(find.widgetWithText(Btn, 'Set priority')).onTap,
        isNull,
      );
      // The label that does not name the check says why it cannot be pressed
      // (T4, T5); "Checking the set…" needs none.
      expect(
        tester
            .widget<Tip>(
              find.ancestor(
                of: find.text('Approve all 1 reviewed'),
                matching: find.byType(Tip),
              ),
            )
            .message,
        'The set is being checked',
      );
      gate.complete(const ['wo-1 is at version 4, not 1']);
      await tester.pumpAndSettle();
      expect(priorityCalls, isEmpty);
      // A refusal is not a run: the draft is still the person's to move.
      expect(
        tester.widget<Btn>(find.widgetWithText(Btn, 'Set priority')).onTap,
        isNotNull,
      );
    });

    testWidgets('Cancel closes the sheet during a recheck and sends nothing', (
      tester,
    ) async {
      final gate = Completer<List<String>>();
      final asked = <List<String>>[];
      final drafts = ValueNotifier([draft('wo-1'), draft('wo-2')]);
      addTearDown(drafts.dispose);
      await pumpKit(
        tester,
        Builder(
          builder: (context) => Btn(
            'Open',
            onTap: () => showApproveTogetherSheet(
              context,
              listenable: drafts,
              build: () => ApproveTogetherSheet(
                drafts: drafts.value,
                approve: (ids) => allApproved(ids, asked),
                reviewed: reviewedOf(['wo-1', 'wo-2']),
                recheck: () => gate.future,
              ),
            ),
          ),
        ),
        height: 1200,
      );
      await tester.tap(find.text('Open'));
      await tester.pumpAndSettle();
      await tester.tap(find.widgetWithText(Btn, 'Approve the 2 selected'));
      await tester.pump();
      expect(find.text('Checking the set…'), findsOneWidget);

      // The person closes the sheet while the recheck is still in flight.
      await tester.tap(find.widgetWithText(Btn, 'Close'));
      await tester.pumpAndSettle();
      expect(find.byType(ApproveTogetherSheet), findsNothing);

      // The recheck answers afterwards: nothing is sent and nothing is left
      // behind.
      gate.complete(const []);
      await tester.pumpAndSettle();
      expect(asked, isEmpty);
      expect(find.byType(ApproveTogetherSheet), findsNothing);
    });

    testWidgets('the Floor’s own sheet is unchanged', (tester) async {
      await pumpKit(
        tester,
        ApproveTogetherSheet(
          drafts: [draft('wo-1'), draft('wo-2')],
          approve: (ids) => allApproved(ids, []),
        ),
        height: 900,
      );
      await tester.pump();

      expect(find.widgetWithText(Btn, 'Approve all'), findsOneWidget);
      expect(
        find.textContaining('Sending exactly the set you reviewed'),
        findsNothing,
      );
    });
  });
}
