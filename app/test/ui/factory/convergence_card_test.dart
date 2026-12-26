import 'dart:async';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart' hide CheckState;
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/work_item_model.dart';
import 'package:marshal_app/src/model/model_choices.dart';
import 'package:marshal_app/src/ui/factory/convergence_card.dart';
import 'package:marshal_app/src/ui/factory/recovery_form.dart';
import 'package:marshal_app/src/ui/factory/work_item_screen.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../model/support.dart';
import '../../support/kit.dart';

/// The card a stopped item shows (design C5, plan 4 task 2): the decision's
/// headline, the trend of the rounds and the open findings, with the three
/// answers it offers — accept and mark ready, more rounds, and stop.
void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  /// One stop decision of [kind], as the bridge records it.
  FactoryDecision stopDecision(String kind) => FactoryDecision.fromJson({
    'id': 'decision-1',
    'kind': kind,
    'question': '',
    'reason': 'the rounds stopped falling',
    'effectId': 'effect-1',
    'createdAt': '2026-11-17T09:40:00Z',
  });

  /// An item stopped on known findings, its one round reviewed under the
  /// current approval and its checks passed unless the caller says otherwise.
  FactoryItem stoppedItem({
    String kind = 'not_converging',
    List<ReviewFinding>? findings,
    List<FactoryRound>? rounds,
  }) => factoryItem(
    state: 'needs_input',
    approvals: [factoryApproval()],
    decision: stopDecision(kind),
    rounds:
        rounds ??
        [
          factoryRound(
            review: factoryReview(
              findings:
                  findings ??
                  [factoryFinding(severity: 'should-fix', title: 'a finding')],
            ),
            ci: factoryCI(checks: [factoryCheck()]),
          ),
        ],
  );

  Future<void> pump(
    WidgetTester tester,
    FactoryItem subject, {
    Future<void> Function(String reason)? onAccept,
    Future<void> Function(RecoveryChoice choice)? onRetryWork,
    Future<void> Function()? onStop,
  }) => pumpKit(
    tester,
    WorkItemScreen(
      item: WorkItemView.of('local', subject),
      now: now,
      models: [
        ModelChoice(ref: 'local/deep', provider: 'local', model: 'deep'),
      ],
      onAccept: onAccept,
      onRetryWork: onRetryWork,
      onStop: onStop,
    ),
    width: 1000,
    height: 2200,
  );

  /// The acceptance the header offers, not the one its sheet draws (D11: the
  /// first two of the item's decision actions are in the header).
  Finder cardAccept() => find.widgetWithText(Btn, acceptLabel);

  /// The acceptance the open sheet draws.
  Finder sheetAccept() => find.descendant(
    of: find.byType(Sheet),
    matching: find.widgetWithText(Btn, acceptLabel),
  );

  /// The reason field the open sheet draws: the card behind it has fields of
  /// its own (the retry's rounds and note), so the sheet's are found by scope.
  Finder sheetReason() => find.descendant(
    of: find.byType(Sheet),
    matching: find.byType(EditableText),
  );

  /// Opens the acceptance's sheet and types [reason] into it.
  Future<void> openAccept(WidgetTester tester, {String? reason}) async {
    await tester.tap(cardAccept());
    await tester.pumpAndSettle();
    if (reason != null) {
      await tester.enterText(sheetReason(), reason);
      await tester.pump();
    }
  }

  testWidgets('the headline, the trend and the open findings are shown', (
    tester,
  ) async {
    await pump(
      tester,
      stoppedItem(
        rounds: [
          factoryRound(
            number: 1,
            review: factoryReview(
              number: 1,
              findings: [
                factoryFinding(severity: 'should-fix', title: 'first'),
                factoryFinding(severity: 'should-fix', title: 'second'),
              ],
            ),
            ci: factoryCI(checks: [factoryCheck()]),
          ),
          factoryRound(
            number: 2,
            review: factoryReview(
              number: 2,
              findings: [
                factoryFinding(severity: 'should-fix', title: 'third'),
              ],
            ),
            ci: factoryCI(checks: [factoryCheck()]),
          ),
          factoryRound(
            number: 3,
            review: factoryReview(number: 3, findings: const []),
            ci: factoryCI(checks: [factoryCheck()]),
          ),
        ],
      ),
    );

    // The card names the situation, not just that the work stopped.
    expect(find.text(notConvergingHeadline), findsOneWidget);
    // Numbers that line up are mono, and the trend is one line (§3, C5).
    expect(
      find.text('Should-fix and blocking per review: 2 → 1 → 0'),
      findsOneWidget,
    );
    // The latest round's findings are the open ones.
    expect(find.text(noOpenFindings), findsOneWidget);
  });

  testWidgets('nits past the third are behind one disclosure', (tester) async {
    await pump(
      tester,
      stoppedItem(
        findings: [
          factoryFinding(severity: 'blocking', title: 'the blocker'),
          factoryFinding(severity: 'should-fix', title: 'a should-fix'),
          factoryFinding(severity: 'nit', title: 'a nit'),
          factoryFinding(severity: 'nit', title: 'another nit'),
          factoryFinding(severity: 'nit', title: 'one more nit'),
          factoryFinding(severity: 'nit', title: 'a fourth nit'),
          factoryFinding(severity: 'nit', title: 'a fifth nit'),
        ],
      ),
    );

    // Blocking and should-fix first, and the nits past the third folded away.
    expect(find.text('the blocker'), findsOneWidget);
    expect(find.text('a should-fix'), findsOneWidget);
    expect(find.text('one more nit'), findsOneWidget);
    expect(find.text('a fourth nit'), findsNothing);
    expect(find.text('Show 2 more nits'), findsOneWidget);

    await tester.tap(find.text('Show 2 more nits'));
    await tester.pump();
    expect(find.text('a fifth nit'), findsOneWidget);
    expect(find.text('Show fewer nits'), findsOneWidget);
  });

  // Whatever their number, the findings a repair has to answer stay in view: a
  // person deciding readiness must be able to read them (design C5).
  testWidgets('every blocking and should-fix finding stays in view', (
    tester,
  ) async {
    await pump(
      tester,
      stoppedItem(
        findings: [
          for (var n = 1; n <= 5; n++)
            factoryFinding(severity: 'should-fix', title: 'should-fix $n'),
        ],
      ),
    );
    for (var n = 1; n <= 5; n++) {
      expect(find.text('should-fix $n'), findsOneWidget);
    }
    expect(find.textContaining('Show '), findsNothing);
  });

  testWidgets('accept is offered with a should-fix and passed checks', (
    tester,
  ) async {
    await pump(tester, stoppedItem(), onAccept: (_) async {});

    final accept = tester.widget<Btn>(cardAccept());
    expect(accept.onTap, isNotNull, reason: 'the bridge would take it');
    expect(
      accept.primary,
      isTrue,
      reason: 'it is the answer a stop on known findings leads with',
    );
  });

  testWidgets('accept is disabled, with its reason, for each blocker', (
    tester,
  ) async {
    final blocked = <(FactoryItem, String)>[
      (
        stoppedItem(
          findings: [
            factoryFinding(severity: 'blocking', title: 'the blocker'),
          ],
        ),
        blockingFindingOpen,
      ),
      (
        stoppedItem(
          rounds: [
            // A complete review that carries nothing blocking, on a round
            // that recorded no CI at all.
            factoryRound(
              review: factoryReview(
                findings: [factoryFinding(severity: 'should-fix')],
              ),
            ),
          ],
        ),
        checksNotPassed,
      ),
      (stoppedItem(rounds: [factoryRound()]), latestRoundNotReviewed),
    ];

    for (final (subject, reason) in blocked) {
      var accepts = 0;
      await pump(tester, subject, onAccept: (_) async => accepts++);

      final accept = tester.widget<Btn>(cardAccept());
      expect(accept.onTap, isNull, reason: 'drawn disabled, not offered');
      expect(
        accept.primary,
        isFalse,
        reason: 'only an acceptance the bridge would take is primary',
      );
      expect(
        hasTip(
          tester,
          find.descendant(of: cardAccept(), matching: find.text(acceptLabel)),
          reason,
        ),
        isTrue,
        reason: 'a disabled acceptance says why it cannot be sent',
      );

      await tester.tap(cardAccept());
      await tester.pump();
      expect(find.text(acceptSheetTitle), findsNothing);
      expect(accepts, 0, reason: 'no command the bridge would refuse is sent');
    }
  });

  testWidgets('the reason sheet refuses a blank reason', (tester) async {
    final accepts = <String>[];
    await pump(
      tester,
      stoppedItem(),
      onAccept: (reason) async => accepts.add(reason),
    );

    await openAccept(tester);
    expect(find.text(acceptSheetTitle), findsOneWidget);
    expect(
      find.text(acceptListsOnPullRequest),
      findsOneWidget,
      reason: 'the sheet says what the acceptance does with the findings',
    );

    // Nothing typed: the acceptance is drawn disabled and says why.
    expect(tester.widget<Btn>(sheetAccept()).onTap, isNull);
    expect(
      hasTip(
        tester,
        find.descendant(of: sheetAccept(), matching: find.text(acceptLabel)),
        acceptReasonRequired,
      ),
      isTrue,
    );

    // Whitespace is not a reason either.
    await tester.enterText(sheetReason(), '   ');
    await tester.pump();
    expect(tester.widget<Btn>(sheetAccept()).onTap, isNull);
    expect(accepts, isEmpty);

    await tester.enterText(sheetReason(), 'ship the known finding');
    await tester.pump();
    await tester.tap(sheetAccept());
    await tester.pumpAndSettle();
    expect(accepts, ['ship the known finding']);
  });

  testWidgets('an acceptance posts once while it is in flight', (tester) async {
    final gate = Completer<void>();
    var accepts = 0;
    await pump(
      tester,
      stoppedItem(),
      onAccept: (_) {
        accepts++;
        return gate.future;
      },
    );

    await openAccept(tester, reason: 'ship it');
    await tester.tap(sheetAccept());
    await tester.pump();
    expect(accepts, 1);

    // Acknowledged at once (§7): the card shows the send and offers no second
    // tap of the same answer.
    expect(find.text('Sending…'), findsOneWidget);
    expect(tester.widget<Btn>(cardAccept()).onTap, isNull);
    await tester.tap(cardAccept(), warnIfMissed: false);
    await tester.pump();
    expect(accepts, 1, reason: 'one tap is one command');

    gate.complete();
    await tester.pumpAndSettle();
  });

  testWidgets('a refused acceptance says why and keeps the reason typed', (
    tester,
  ) async {
    const refusal = 'A blocking finding is open';
    final accepts = <String>[];
    await pump(
      tester,
      stoppedItem(),
      onAccept: (reason) async {
        accepts.add(reason);
        throw BridgeFailure(409, refusal);
      },
    );

    await openAccept(tester, reason: 'ship the known finding');
    await tester.tap(sheetAccept());
    await tester.pumpAndSettle();

    // The bridge's own words, in the one way an error is shown (§7).
    expect(find.byType(StateMessage), findsOneWidget);
    expect(find.text(refusal), findsOneWidget);
    expect(accepts, ['ship the known finding']);

    // Deciding again costs no retyping: the reason typed is offered back.
    await openAccept(tester);
    expect(
      tester.widget<EditableText>(sheetReason()).controller.text,
      'ship the known finding',
    );
  });

  testWidgets('more rounds and stop are the answers they already were', (
    tester,
  ) async {
    final choices = <RecoveryChoice>[];
    var stops = 0;
    await pump(
      tester,
      stoppedItem(),
      onAccept: (_) async {},
      onRetryWork: (choice) async => choices.add(choice),
      onStop: () async => stops++,
    );

    // More rounds is the retry's own control, with the retry's own fields.
    expect(find.text(retryLabel), findsOneWidget);
    expect(find.byType(RecoveryForm), findsOneWidget);
    await tester.tap(find.text(retryLabel));
    await tester.pump();
    expect(choices, hasLength(1));
    expect(choices.single.rounds, 1);
    expect(choices.single.note, 'Continue');

    // Stop is the same destructive action, and it confirms first (§9).
    await tester.tap(find.text(stopLabel));
    await tester.pump();
    await tester.pump();
    expect(find.text('Stop the work?'), findsOneWidget);
    expect(stops, 0);
    await tester.tap(find.widgetWithText(Btn, 'Stop the work'));
    await tester.pump();
    await tester.pump();
    expect(stops, 1);
  });

  testWidgets('a host that cannot accept draws no acceptance', (tester) async {
    await pump(tester, stoppedItem());

    expect(cardAccept(), findsNothing);
    expect(find.text(retryLabel), findsOneWidget);
    expect(find.text(stopLabel), findsOneWidget);
  });
}
