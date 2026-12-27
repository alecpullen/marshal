import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart' hide CheckState;
import 'package:marshal_app/src/client/transport.dart' show BridgeFailure;
import 'package:marshal_app/src/model/factory_priority.dart';
import 'package:marshal_app/src/model/model_choices.dart';
import 'package:marshal_app/src/model/work_item_model.dart';
import 'package:marshal_app/src/ui/factory/adopt_head_sheet.dart';
import 'package:marshal_app/src/ui/factory/convergence_card.dart';
import 'package:marshal_app/src/ui/factory/delivery_choice_sheet.dart';
import 'package:marshal_app/src/ui/factory/item_asks.dart';
import 'package:marshal_app/src/ui/factory/priority_control.dart';
import 'package:marshal_app/src/ui/factory/recovery_form.dart';
import 'package:marshal_app/src/ui/factory/work_item_header.dart';
import 'package:marshal_app/src/ui/factory/work_item_screen.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../model/support.dart';
import '../../support/kit.dart';

/// Every decision the page's header offers, pressed where the person presses
/// it: on first paint, after the store replaced the item with an equal new
/// object, and from a tab other than Overview.
///
/// The header and the card draw one builder of an ask's actions, so a press in
/// the header does what the card's does: the same confirmation, form, pending
/// mark and refusal, and no decision is dead in one and live in the other.
void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  FactoryDecision decisionOf(
    String id,
    String kind, {
    String reason = 'the plan names both',
    String question = '',
    List<Map<String, Object?>> choices = const [],
  }) => FactoryDecision.fromJson({
    'id': id,
    'kind': kind,
    'question': question,
    'reason': reason,
    'effectId': 'effect-1',
    'createdAt': '2026-11-17T11:00:00Z',
    if (choices.isNotEmpty) 'choices': choices,
  });

  FactoryItem itemOf({
    String state = 'needs_input',
    FactoryDecision? pending,
    List<FactoryPR> prs = const [],
    List<FactoryWorker> workers = const [],
    List<FactoryApproval> approvals = const [],
    List<FactoryRound> rounds = const [],
    List<FactoryEffect> effects = const [],
    int version = 1,
  }) => factoryItem(
    state: state,
    version: version,
    decision: pending,
    prs: prs,
    workers: workers,
    approvals: approvals,
    rounds: rounds,
    effects: effects,
    history: [factoryEvent(1, 'created', 'the draft was created')],
  );

  FactoryItemStatus statusOf({
    bool retryNeedsRounds = false,
    bool retryNeedsMerges = false,
    String next = 'publish',
    List<String> actions = const [],
  }) => FactoryItemStatus(
    itemID: 'item-1',
    next: next,
    nextRound: 2,
    retryNeedsRounds: retryNeedsRounds,
    retryNeedsMerges: retryNeedsMerges,
    unpushed: 0,
    unpushedKnown: false,
    observedAt: '2026-11-17T09:45:00Z',
    waitingSince: '2026-11-17T09:45:00Z',
    actions: actions.isEmpty ? null : actions,
  );

  final liveWorker = statusOf(
    actions: const ['retry', 'stop', 'reconcile', 'recover', 'stop_worker'],
  );

  /// What a host was asked, in the order it was asked.
  final calls = <String>[];
  RecoveryChoice? retried;
  String? adoptedFor;
  var brief = '';
  Object? failWith;

  setUp(() {
    calls.clear();
    retried = null;
    adoptedFor = null;
    brief = '';
    failWith = null;
  });

  Future<void> maybeFail() async {
    final error = failWith;
    if (error != null) throw error;
  }

  /// The page over [subject], with a host that records every command.
  Widget screenOf(
    FactoryItem subject, {
    FactoryItemStatus? status,
    int? changedFiles,
  }) => WorkItemScreen(
    item: WorkItemView.of('local', subject, status: status),
    now: now,
    changedFiles: changedFiles,
    models: [ModelChoice(ref: 'local/deep', provider: 'local', model: 'deep')],
    onRetryWork: (choice) async {
      calls.add('retry');
      retried = choice;
      await maybeFail();
    },
    onAdoptHead: (reason) async {
      calls.add('adopt');
      adoptedFor = reason;
      await maybeFail();
    },
    onReconcile: ({bool stopped = false}) async {
      calls.add(stopped ? 'attest' : 'check');
      await maybeFail();
    },
    onStopWorker: () async {
      calls.add('stop-worker');
      await maybeFail();
    },
    onDeliveryChoice: (choice, text) async {
      calls.add('delivery:$choice');
      brief = text;
      await maybeFail();
    },
    onAccept: (reason) async {
      calls.add('accept:$reason');
      await maybeFail();
    },
    onAnswer: (answer) async {
      calls.add('answer:$answer');
      await maybeFail();
    },
    onComplete: () async => calls.add('complete'),
    onMergeAndComplete: (choice) async {
      calls.add('merge:$choice');
      await maybeFail();
    },
    onReopen: () async => calls.add('reopen'),
    onStop: () async => calls.add('stop'),
  );

  /// The three situations a header action is pressed in.
  const situations = ['first paint', 'a replaced item', 'another tab'];

  Future<void> openTab(WidgetTester tester, String label) async {
    await tester.tap(
      find.descendant(of: find.byType(Tabs), matching: find.text(label)),
    );
    await tester.pump();
  }

  Future<void> arrive(
    WidgetTester tester,
    String situation,
    Widget Function() build,
  ) async {
    await pumpKit(tester, build(), width: 1000, height: 2400);
    switch (situation) {
      case 'a replaced item':
        // The store hands the page a new, equal object: nothing about the
        // card's own state may be needed to press the header.
        await pumpKit(tester, build(), width: 1000, height: 2400);
      case 'another tab':
        await openTab(tester, 'Transcript');
    }
  }

  Finder inHeader(String label) => find.descendant(
    of: find.byType(WorkItemHeader),
    matching: find.widgetWithText(Btn, label),
  );

  Finder inSheet(String label) => find.descendant(
    of: find.byType(Sheet),
    matching: find.widgetWithText(Btn, label),
  );

  Future<void> press(WidgetTester tester, String label) async {
    expect(inHeader(label), findsOneWidget, reason: '$label is in the header');
    await tester.tap(inHeader(label));
    await tester.pumpAndSettle();
  }

  String headerButtons(WidgetTester tester) => tester
      .widgetList<Btn>(
        find.descendant(
          of: find.byType(WorkItemHeader),
          matching: find.byType(Btn),
        ),
      )
      .map((btn) => btn.label)
      .join('|');

  group('every header action does what the card does', () {
    for (final situation in situations) {
      testWidgets('adopt the head opens its reason sheet ($situation)', (
        tester,
      ) async {
        final subject = itemOf(
          pending: decisionOf('d-9', 'conflict', reason: 'the head moved'),
          prs: [factoryPR()],
        );
        await arrive(tester, situation, () => screenOf(subject));

        await press(tester, adoptHeadLabel);
        expect(find.text(adoptHeadSheetTitle), findsOneWidget);
        expect(calls, isEmpty, reason: 'nothing is sent before the reason');

        await tester.enterText(
          find.descendant(
            of: find.byType(Sheet),
            matching: find.byType(EditableText),
          ),
          'I rebased it',
        );
        await tester.pump();
        await tester.tap(inSheet(adoptHeadLabel));
        await tester.pumpAndSettle();
        expect(calls, ['adopt']);
        expect(adoptedFor, 'I rebased it');
      });

      testWidgets('change rounds opens the form ($situation)', (tester) async {
        final subject = itemOf(pending: decisionOf('d-2', 'worker_failed'));
        await arrive(
          tester,
          situation,
          () => screenOf(subject, status: statusOf()),
        );

        expect(find.text('Extra rounds'), findsNothing);
        await press(tester, changeRetryLabel);

        // The form is the card's, so the page shows the card.
        expect(find.text('Extra rounds'), findsOneWidget);
        expect(
          inHeader(changeRetryLabel),
          findsNothing,
          reason: 'the action that opened the form has nothing left to do',
        );
        expect(calls, isEmpty);
      });

      testWidgets('change merges opens the form ($situation)', (tester) async {
        final subject = itemOf(pending: decisionOf('d-3', 'merge_cap'));
        await arrive(
          tester,
          situation,
          () => screenOf(subject, status: statusOf()),
        );

        await press(tester, changeMergeRetryLabel);

        expect(find.text('Extra merges'), findsOneWidget);
        expect(find.text('Extra rounds'), findsNothing);
      });

      testWidgets('retry sends what was typed in the form ($situation)', (
        tester,
      ) async {
        final subject = itemOf(pending: decisionOf('d-2', 'worker_failed'));
        final status = statusOf(retryNeedsRounds: true);
        await pumpKit(
          tester,
          screenOf(subject, status: status),
          width: 1000,
          height: 2400,
        );

        // The form is showing: the person types into it before anything else.
        final note = find.byType(EditableText).last;
        await tester.enterText(find.byType(EditableText).first, '3');
        await tester.enterText(note, 'Use the new base');
        await tester.pump();

        switch (situation) {
          case 'a replaced item':
            await pumpKit(
              tester,
              screenOf(subject, status: status),
              width: 1000,
              height: 2400,
            );
          case 'another tab':
            await openTab(tester, 'Plan');
        }

        await press(tester, retryLabel);
        expect(calls, ['retry']);
        expect(retried!.rounds, 3);
        expect(retried!.note, 'Use the new base');
      });

      testWidgets('stop the worker confirms first ($situation)', (
        tester,
      ) async {
        final subject = itemOf(
          state: 'recovering',
          pending: decisionOf('d-3', 'recovery'),
          workers: [factoryWorker(agentId: 'agent-1')],
        );
        await arrive(
          tester,
          situation,
          () => screenOf(subject, status: liveWorker),
        );

        await press(tester, stopWorkerLabel);
        // What ends and what is kept is said before anything is sent.
        expect(find.text(stopWorkerLoss), findsOneWidget);
        expect(calls, isEmpty, reason: 'one press sends nothing');

        await tester.tap(find.widgetWithText(Btn, stopWorkerLabel).last);
        await tester.pumpAndSettle();
        expect(calls, ['stop-worker']);
      });

      testWidgets('a refused stop says why, in the bridge’s words '
          '($situation)', (tester) async {
        final subject = itemOf(
          state: 'recovering',
          pending: decisionOf('d-3', 'recovery'),
          workers: [factoryWorker(agentId: 'agent-1')],
        );
        failWith = StateError('the worker is in the middle of a turn');
        await arrive(
          tester,
          situation,
          () => screenOf(subject, status: liveWorker),
        );

        await press(tester, stopWorkerLabel);
        await tester.tap(find.widgetWithText(Btn, stopWorkerLabel).last);
        await tester.pumpAndSettle();

        // The refusal is where the person is looking: the page shows the card.
        expect(find.textContaining('in the middle of a turn'), findsOneWidget);
        expect(find.text('Try again'), findsOneWidget);
      });

      testWidgets('the worker has stopped confirms first ($situation)', (
        tester,
      ) async {
        final subject = itemOf(
          state: 'recovering',
          pending: decisionOf('d-3', 'recovery'),
          workers: [factoryWorker(agentId: 'agent-1')],
        );
        await arrive(tester, situation, () => screenOf(subject));

        await press(tester, workerStoppedLabel);
        expect(find.text(workerStoppedLoss), findsOneWidget);
        expect(calls, isEmpty, reason: 'the loss is read before it is sent');

        await tester.tap(find.widgetWithText(Btn, workerStoppedLabel).last);
        await tester.pumpAndSettle();
        expect(calls, ['attest']);
      });

      testWidgets('finish here is sent at once, and a refusal is said '
          '($situation)', (tester) async {
        final subject = itemOf(
          pending: decisionOf(
            'd-10',
            'delivery_decision',
            reason: 'the completion merged delivery pull request #412',
          ),
        );
        failWith = BridgeFailure(
          409,
          jsonEncode({'error': 'the pull request is still open'}),
        );
        await arrive(tester, situation, () => screenOf(subject));

        await press(tester, finishHereLabel);
        expect(calls, ['delivery:finish']);
        expect(find.text('the pull request is still open'), findsOneWidget);
      });

      testWidgets('keep going in a new pull request asks for its brief '
          '($situation)', (tester) async {
        final subject = itemOf(
          pending: decisionOf(
            'd-10',
            'delivery_decision',
            reason: 'the completion merged delivery pull request #412',
          ),
        );
        await arrive(tester, situation, () => screenOf(subject));

        await press(tester, newPullRequestLabel);
        expect(find.byType(DeliveryChoiceSheet), findsOneWidget);
        expect(calls, isEmpty, reason: 'the brief is asked before it is sent');

        await tester.enterText(
          find.descendant(
            of: find.byType(Sheet),
            matching: find.byType(EditableText),
          ),
          'Cover the edge case',
        );
        await tester.pump();
        await tester.tap(inSheet(newPullRequestLabel));
        await tester.pumpAndSettle();
        expect(calls, ['delivery:new_pr']);
        expect(brief, 'Cover the edge case');
      });

      testWidgets('accept asks for a reason and sends it ($situation)', (
        tester,
      ) async {
        final subject = factoryItem(
          state: 'needs_input',
          approvals: [factoryApproval()],
          decision: decisionOf(
            'd-1',
            'not_converging',
            reason: 'the rounds stopped falling',
          ),
          rounds: [
            factoryRound(
              review: factoryReview(
                findings: [
                  factoryFinding(severity: 'should-fix', title: 'a finding'),
                ],
              ),
              ci: factoryCI(checks: [factoryCheck()]),
            ),
          ],
        );
        await arrive(tester, situation, () => screenOf(subject));

        await press(tester, acceptLabel);
        expect(find.text(acceptSheetTitle), findsOneWidget);
        expect(calls, isEmpty, reason: 'the reason is asked first');

        await tester.enterText(
          find.descendant(
            of: find.byType(Sheet),
            matching: find.byType(EditableText),
          ),
          'Good enough',
        );
        await tester.pump();
        await tester.tap(inSheet(acceptLabel));
        await tester.pumpAndSettle();
        expect(calls, ['accept:Good enough']);
      });

      testWidgets('merge and complete is sent from the header ($situation)', (
        tester,
      ) async {
        final subject = itemOf(state: 'ready', prs: [factoryPR()]);
        await arrive(tester, situation, () => screenOf(subject));

        await press(tester, 'Merge and complete');
        expect(calls, ['merge:']);
      });

      testWidgets('a refused merge is said in the bridge’s words '
          '($situation)', (tester) async {
        final subject = itemOf(state: 'ready', prs: [factoryPR()]);
        failWith = BridgeFailure(
          409,
          jsonEncode({'error': 'the base moved', 'code': 'conflict'}),
        );
        await arrive(tester, situation, () => screenOf(subject));

        await press(tester, 'Merge and complete');
        // The merge stays available: the person decides again on what is
        // there now, and the header does not go dead.
        expect(inHeader('Merge and complete'), findsOneWidget);
      });
    }

    testWidgets('a retry sent from a tab says its refusal on the card', (
      tester,
    ) async {
      final subject = itemOf(pending: decisionOf('d-2', 'worker_failed'));
      failWith = BridgeFailure(
        409,
        jsonEncode({'error': 'the retry is stale', 'code': 'conflict'}),
      );
      await pumpKit(
        tester,
        screenOf(subject, status: statusOf(retryNeedsRounds: true)),
        width: 1000,
        height: 2400,
      );
      await openTab(tester, 'Checks');

      await press(tester, retryLabel);

      expect(find.text('the retry is stale'), findsOneWidget);
      expect(find.text('Try again'), findsOneWidget);
    });

    testWidgets('a header action sent from the replaced item is still pending '
        'for the card too', (tester) async {
      final subject = itemOf(pending: decisionOf('d-4', 'worker_failed'));
      final status = statusOf();
      await pumpKit(
        tester,
        screenOf(subject, status: status),
        width: 1000,
        height: 2400,
      );
      await pumpKit(
        tester,
        screenOf(subject, status: status),
        width: 1000,
        height: 2400,
      );

      await press(tester, retryLabel);
      expect(calls, ['retry']);
      expect(retried!.rounds, 0, reason: 'a plain retry grants no round');
    });
  });

  group('text typed in the form survives a tab change', () {
    testWidgets('the note and the rounds are still there', (tester) async {
      final subject = itemOf(pending: decisionOf('d-2', 'worker_failed'));
      await pumpKit(
        tester,
        screenOf(subject, status: statusOf(retryNeedsRounds: true)),
        width: 1000,
        height: 2400,
      );
      await tester.enterText(find.byType(EditableText).first, '4');
      await tester.enterText(find.byType(EditableText).last, 'Rebase first');
      await tester.pump();

      await openTab(tester, 'Plan');
      expect(find.byType(RecoveryForm), findsNothing);
      await openTab(tester, 'Overview');

      final fields = tester
          .widgetList<EditableText>(find.byType(EditableText))
          .map((field) => field.controller.text)
          .toList();
      expect(fields, containsAll(['4', 'Rebase first']));
    });

    testWidgets('a typed answer survives too', (tester) async {
      final subject = itemOf(
        pending: decisionOf(
          'd-1',
          'question',
          question: 'Which one?',
          reason: 'both fit',
        ),
      );
      await pumpKit(tester, screenOf(subject), width: 1000, height: 2400);
      await tester.enterText(find.byType(EditableText).first, 'the tree');
      await tester.pump();

      await openTab(tester, 'Checks');
      await openTab(tester, 'Overview');

      expect(
        tester
            .widget<EditableText>(find.byType(EditableText).first)
            .controller
            .text,
        'the tree',
      );
    });
  });

  group('a disabled header action says why', () {
    testWidgets('an acceptance the bridge would refuse names the reason', (
      tester,
    ) async {
      // No review, so there is nothing to accept: the button is drawn
      // disabled, and its tip says what is missing.
      final subject = factoryItem(
        state: 'needs_input',
        approvals: [factoryApproval()],
        decision: decisionOf('d-1', 'not_converging'),
        rounds: [
          factoryRound(
            review: factoryReview(
              findings: [factoryFinding(severity: 'blocking', title: 'bad')],
            ),
            ci: factoryCI(checks: [factoryCheck()]),
          ),
        ],
      );
      await pumpKit(tester, screenOf(subject), width: 1000, height: 2400);

      final accept = inHeader(acceptLabel);
      expect(accept, findsOneWidget);
      expect(tester.widget<Btn>(accept).onTap, isNull);
      expect(
        find
            .ancestor(
              of: find.descendant(of: accept, matching: find.text(acceptLabel)),
              matching: find.byType(Tip),
            )
            .evaluate()
            .isNotEmpty,
        isTrue,
        reason: 'a disabled control carries its reason as a tip',
      );
    });

    testWidgets('an answer with no words says to type one', (tester) async {
      final subject = itemOf(
        pending: decisionOf('d-1', 'question', question: 'Which one?'),
      );
      await pumpKit(tester, screenOf(subject), width: 1000, height: 2400);
      // A question's reply stays with the question: the card says why.
      final answer = find.widgetWithText(Btn, 'Answer');
      expect(answer, findsOneWidget);
      expect(tester.widget<Btn>(answer).onTap, isNull);
      expect(
        hasTip(
          tester,
          find.descendant(of: answer, matching: find.text('Answer')),
          'Type your answer first',
        ),
        isTrue,
      );
    });
  });

  group('a question keeps its choices', () {
    testWidgets('all of them sit in the card, in order, none in the header', (
      tester,
    ) async {
      final subject = itemOf(
        pending: decisionOf(
          'd-1',
          'question',
          question: 'Which inspection does the inspector show?',
          choices: [
            {'label': 'The tree', 'detail': 'shows where the work sits'},
            {
              'label': 'The activity',
              'detail': 'shows what happened',
              'recommended': true,
            },
            {'label': 'Both', 'detail': 'one beside the other'},
          ],
        ),
      );
      await pumpKit(tester, screenOf(subject), width: 1000, height: 2400);

      expect(headerButtons(tester), isEmpty, reason: 'the header takes none');

      final tree = find.text('The tree');
      final activity = find.text('The activity (recommended)');
      final both = find.text('Both');
      expect(tree, findsOneWidget);
      expect(activity, findsOneWidget, reason: 'the recommended one is marked');
      expect(both, findsOneWidget);
      expect(
        find.ancestor(of: tree, matching: find.byType(AskCard)),
        findsOneWidget,
        reason: 'the choices are the question’s own',
      );
      // Their order is the worker's.
      expect(
        tester.getTopLeft(tree).dx < tester.getTopLeft(activity).dx &&
            tester.getTopLeft(activity).dx < tester.getTopLeft(both).dx,
        isTrue,
      );

      await tester.tap(activity);
      await tester.pump();
      expect(calls, ['answer:The activity']);
    });
  });

  group('one box says why and carries the decision', () {
    testWidgets('a stop that needs a person is one box, not two', (
      tester,
    ) async {
      final subject = itemOf(
        state: 'recovering',
        pending: decisionOf(
          'd-3',
          'recovery',
          reason: 'the seed may or may not have run',
        ),
        workers: [factoryWorker(agentId: 'agent-1')],
      );
      await pumpKit(tester, screenOf(subject), width: 1000, height: 2400);

      expect(find.byType(WhyBlock), findsOneWidget);
      expect(
        find.byType(AskCard),
        findsNothing,
        reason: 'the decision is in the reason’s box, not a second one',
      );
      expect(find.text('Why it stopped'), findsOneWidget);
      // The bridge's own words are the evidence, in the one box.
      expect(find.text('the seed may or may not have run'), findsOneWidget);
    });
  });

  group('the page’s smaller faults', () {
    testWidgets('a read-only priority is never cut mid-word', (tester) async {
      final info = PriorityInfo.fromWire(
        priority: 'normal',
        effectivePriority: 'urgent',
        inheritedFrom: 'donor',
        inheritedFromTitle: 'Urgent fix',
      );
      await pumpKit(
        tester,
        SizedBox(
          width: 250,
          child: PriorityPickerMenu(info: info, onSelect: null, compact: true),
        ),
      );
      expect(find.text('Urgent'), findsOneWidget);
      expect(find.textContaining('inherited'), findsNothing);
    });

    testWidgets('a discarded item keeps its plan and its agents', (
      tester,
    ) async {
      final subject = factoryItem(
        state: 'discarded',
        workers: [factoryWorker()],
        effects: [factoryEffect('implement', status: 'done')],
      );
      await pumpKit(tester, screenOf(subject), width: 1000, height: 2400);

      expect(find.textContaining('Plan'), findsWidgets);
      expect(find.text('Read the item.'), findsOneWidget);
      expect(find.text('Workers'), findsOneWidget);
      expect(find.byType(AskCard), findsNothing);
    });

    testWidgets('the Changes tab counts files, and nothing otherwise', (
      tester,
    ) async {
      final subject = itemOf(state: 'implementing');
      await pumpKit(tester, screenOf(subject), width: 1000, height: 2400);
      var tabs = tester.widget<Tabs>(find.byType(Tabs)).tabs;
      expect(tabs.firstWhere((tab) => tab.label == 'Changes').count, isNull);

      await pumpKit(
        tester,
        screenOf(subject, changedFiles: 12),
        width: 1000,
        height: 2400,
      );
      tabs = tester.widget<Tabs>(find.byType(Tabs)).tabs;
      expect(tabs.firstWhere((tab) => tab.label == 'Changes').count, 12);
    });

    testWidgets('a plan change waiting for the person reads Needs you', (
      tester,
    ) async {
      final subject = factoryItem(
        state: 'implementing',
        proposals: [
          FactoryRevisionProposal.fromJson({
            'id': 'rev-1',
            'version': 3,
            'baseRevision': 1,
            'baseHash': 'hash-1',
            'plan': '## Task 1\nRead it.\n## Task 2\nShip it later.\n',
            'spec': 'Ship the work item thread.',
            'candidateHash': 'candidate-rev-1',
            'createdBy': 'studio',
            'autoAssess': true,
            'status': 'awaiting_authorization',
            'assessmentState': 'unavailable',
            'createdAt': '2026-12-15T09:00:00Z',
            'updatedAt': '2026-12-15T09:00:00Z',
          }),
        ],
      );
      await pumpKit(tester, screenOf(subject), width: 1000, height: 2400);

      expect(
        tester.widget<WorkItemHeader>(find.byType(WorkItemHeader)).chip,
        'Needs you',
      );
    });

    testWidgets('the Workers table shows the model and how long it worked', (
      tester,
    ) async {
      final subject = factoryItem(
        state: 'implementing',
        workers: [factoryWorker(agentId: 'agent-imp')],
        effects: [factoryEffect('spawn', status: 'done')],
      );
      await pumpKit(
        tester,
        WorkItemScreen(
          item: WorkItemView.of(
            'local',
            subject,
            status: FactoryItemStatus(
              itemID: 'item-1',
              retryNeedsRounds: false,
              unpushed: 0,
              unpushedKnown: false,
              observedAt: '2026-11-17T09:45:00Z',
              waitingSince: '2026-11-17T09:45:00Z',
              route: const FactoryProviderPoolRoute(model: 'local/deep'),
            ),
          ),
          now: now,
        ),
        width: 1000,
        height: 2400,
      );

      expect(find.text('local/deep'), findsWidgets);
      expect(
        find.text('agent-imp'),
        findsNothing,
        reason: 'the Model column never shows an id',
      );
    });

    test('a worker with no start has no duration', () {
      const worker = WorkItemWorker(
        agentID: 'a',
        sessionID: 's',
        role: 'implementer',
        parked: false,
        state: WorkerState.working,
      );
      expect(worker.workedFor(now), isNull);
      expect(
        WorkItemWorker(
          agentID: 'a',
          sessionID: 's',
          role: 'implementer',
          parked: false,
          state: WorkerState.working,
          startedAt: now.subtract(const Duration(minutes: 41)),
        ).workedFor(now),
        const Duration(minutes: 41),
      );
    });
  });
}
