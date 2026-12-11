import 'package:flutter/foundation.dart';
import 'package:flutter_test/flutter_test.dart';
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
  }) => ApproveDraft(
    id: id,
    title: title ?? 'Plan $id',
    needs: needs,
    notAlongside: notAlongside,
    submission: submission,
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

    // The rest is the same programme again: it replays what the bridge stored
    // and continues from the refusal.
    await tester.tap(find.text('Approve the rest'));
    await tester.pumpAndSettle();
    expect(asked.last, ['wo-1', 'wo-2', 'wo-3']);
    expect(find.text('Approved'), findsNWidgets(3));
    expect(find.text('Approve the rest'), findsNothing);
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
    expect(find.text('RELIABLE CAPTURE'), findsOneWidget);
    final first = tester.getTopLeft(find.text('First plan')).dy;
    final second = tester.getTopLeft(find.text('Second plan')).dy;
    final third = tester.getTopLeft(find.text('Third plan')).dy;
    expect(first, lessThan(second));
    expect(second, lessThan(third));

    // One of the submission's four plans is missing, and the group says so.
    expect(find.text('3 of 4 plans remain'), findsOneWidget);

    // The drafts made alone are their own group, without an Approve all.
    expect(find.text('DRAFTS'), findsOneWidget);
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
    });
  });
}
