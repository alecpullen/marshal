import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart' show BridgeFailure;
import 'package:marshal_app/src/model/work_item_model.dart';
import 'package:marshal_app/src/ui/factory/item_asks.dart';
import 'package:marshal_app/src/ui/factory/recovery_form.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../model/support.dart';
import '../../support/kit.dart';

/// A stop told plainly (factory decision cards): the decision's card says what
/// happened, its cause beside the wait, what the factory already tried, the
/// recommended action first and primary, the alternatives after it, and the raw
/// reason behind the notice's Details.
void main() {
  final now = DateTime.utc(2026, 12, 21, 12);
  const reason =
      'synthesizer reported an incomplete turn: no space left on device';

  FactoryItem subject() => factoryItem(
    state: 'needs_input',
    decision: FactoryDecision.fromJson({
      'id': 'decision-1',
      'kind': 'worker_failed',
      'question': '',
      'reason': reason,
      'effectId': 'effect-1',
      'createdAt': '2026-12-21T09:00:00Z',
    }),
    history: [factoryEvent(1, 'worker_failed', reason)],
  );

  FactoryExplain explain({
    String what = 'The worker’s turn ended without finishing.',
    String cause = 'environment',
    List<String>? tried = const ['retried after a stall'],
    String? recommendKind = 'retry',
    String recommendLabel = 'Retry',
    String recommendReason = 'Clean /tmp, then retry.',
    List<FactoryExplainAction> alternatives = const [
      FactoryExplainAction(
        kind: 'stop',
        label: 'Pause',
        consequence: 'ends the item; its branch stays',
      ),
    ],
    String? waiting,
    String detail = reason,
  }) => FactoryExplain(
    what: what,
    cause: cause,
    tried: tried,
    recommend: waiting != null || recommendKind == null
        ? null
        : FactoryExplainAction(
            kind: recommendKind,
            label: recommendLabel,
            consequence: 'starts the work again from where it stopped',
            reason: recommendReason,
          ),
    alternatives: waiting != null ? null : alternatives,
    detail: detail,
    waiting: waiting,
  );

  FactoryItemStatus status({
    FactoryExplain? explain,
    bool retryNeedsRounds = false,
    String cause = '',
  }) => FactoryItemStatus(
    itemID: 'item-1',
    cause: cause.isEmpty ? null : cause,
    retryNeedsRounds: retryNeedsRounds,
    unpushed: 0,
    unpushedKnown: false,
    observedAt: '2026-12-21T09:05:00Z',
    waitingSince: '2026-12-21T09:05:00Z',
    actions: const ['retry', 'stop'],
    explain: explain,
  );

  Future<void> pump(
    WidgetTester tester,
    FactoryItem item,
    FactoryItemStatus status, {
    void Function(RecoveryChoice choice)? retried,
    VoidCallback? stopped,
    Future<void> Function(RecoveryChoice choice)? retryWork,
    Future<void> Function()? stopWorker,
  }) => pumpKit(
    tester,
    ItemAsks(
      item: WorkItemView.of('local', item, status: status, now: now),
      now: now,
      onRetryWork: retryWork ?? (choice) async => retried?.call(choice),
      onStop: () async => stopped?.call(),
      onStopWorker: stopWorker,
    ),
    width: 1000,
    height: 2000,
  );

  testWidgets('explain card shows what, cause and recommended action first', (
    tester,
  ) async {
    await pump(tester, subject(), status(explain: explain()));
    expect(
      find.text('The worker’s turn ended without finishing.'),
      findsOneWidget,
    );
    expect(
      find.text('Already tried:\n• retried after a stall'),
      findsOneWidget,
    );
    expect(find.text('environment'), findsOneWidget);
    // The recommended action leads, and it is the one primary action.
    final buttons = tester.widgetList<Btn>(find.byType(Btn)).toList();
    final labels = [for (final button in buttons) button.label];
    expect(labels, ['Retry', 'Pause']);
    expect(buttons.first.primary, isTrue);
    expect(buttons.last.primary, isFalse);
    // Every alternative carries its consequence as its tooltip.
    expect(
      hasTip(
        tester,
        find.widgetWithText(Btn, 'Pause'),
        'ends the item; its branch stays',
      ),
      isTrue,
    );
  });

  testWidgets('the recommended retry carries the stop’s brief', (tester) async {
    RecoveryChoice? retried;
    await pump(
      tester,
      subject(),
      status(explain: explain()),
      retried: (choice) => retried = choice,
    );
    await tester.tap(find.widgetWithText(Btn, 'Retry'));
    await tester.pumpAndSettle();
    expect(retried, isNotNull);
    expect(retried!.note, 'Clean /tmp, then retry.');
  });

  testWidgets('waiting card has no primary action', (tester) async {
    var stopped = 0;
    await pump(
      tester,
      subject(),
      status(
        explain: explain(
          what: 'Two of the work this item builds on conflict.',
          cause: 'conflict',
          tried: null,
          recommendKind: null,
          alternatives: const [],
          waiting: 'waiting for Parser rewrite (implementing)',
        ),
      ),
      stopped: () => stopped++,
    );
    expect(
      find.text('Two of the work this item builds on conflict.'),
      findsOneWidget,
    );
    expect(
      find.text('waiting for Parser rewrite (implementing)'),
      findsOneWidget,
    );
    expect(find.text('conflict'), findsOneWidget);
    final buttons = tester.widgetList<Btn>(find.byType(Btn)).toList();
    expect(
      buttons.where((button) => button.primary),
      isEmpty,
      reason: 'the factory settles the stop itself, so nothing is primary',
    );
    expect([for (final button in buttons) button.label], ['Pause']);
    await tester.tap(find.widgetWithText(Btn, 'Pause'));
    await tester.pumpAndSettle();
    expect(stopped, 1);
  });

  testWidgets('raw reason is not visible until details are opened', (
    tester,
  ) async {
    await pump(tester, subject(), status(explain: explain()));
    expect(find.textContaining('no space left on device'), findsNothing);
    await tester.tap(find.text('Details'));
    await tester.pumpAndSettle();
    expect(find.textContaining('no space left on device'), findsOneWidget);
  });

  testWidgets('an item without an explain keeps the rendering it had', (
    tester,
  ) async {
    await pump(tester, subject(), status());
    expect(find.text(failedAskTitle), findsOneWidget);
    // The raw reason is still the card's own body, as it always was.
    expect(find.textContaining('no space left on device'), findsOneWidget);
  });

  testWidgets('an alternative the Studio cannot dispatch is not drawn', (
    tester,
  ) async {
    await pump(
      tester,
      subject(),
      status(
        explain: explain(
          alternatives: const [
            FactoryExplainAction(
              kind: 'set_route',
              label: 'Change the model',
              consequence: 'changes the model for the next step',
            ),
            FactoryExplainAction(
              kind: 'hold',
              label: 'Hold',
              consequence: 'holds the item until you release it',
            ),
            FactoryExplainAction(
              kind: 'stop',
              label: 'Pause',
              consequence: 'ends the item; its branch stays',
            ),
          ],
        ),
      ),
    );
    expect(find.text('Change the model'), findsNothing);
    expect(find.text('Hold'), findsNothing);
    expect(
      [for (final b in tester.widgetList<Btn>(find.byType(Btn))) b.label],
      ['Retry', 'Pause'],
    );
  });

  testWidgets('explain card keeps the retry form the person edits', (
    tester,
  ) async {
    RecoveryChoice? retried;
    await pump(
      tester,
      subject(),
      status(explain: explain(), retryNeedsRounds: true),
      retried: (choice) => retried = choice,
    );
    expect(find.byType(RecoveryForm), findsOneWidget);
    await tester.tap(find.widgetWithText(Btn, 'Retry'));
    await tester.pumpAndSettle();
    expect(retried, isNotNull);
    expect(retried!.rounds, greaterThan(0));
    expect(retried!.note, 'Clean /tmp, then retry.');
  });

  testWidgets('a refused retry is shown under the explained card', (
    tester,
  ) async {
    await pump(
      tester,
      subject(),
      status(explain: explain()),
      retryWork: (_) async => throw BridgeFailure(
        409,
        jsonEncode({
          'error':
              'factory conflict: the retry answers a decision this item is '
              'no longer stopped on',
          'code': 'conflict',
        }),
      ),
    );
    await tester.tap(find.widgetWithText(Btn, 'Retry'));
    await tester.pump();
    await tester.pump();
    expect(
      find.text(
        'factory conflict: the retry answers a decision this item is no '
        'longer stopped on',
      ),
      findsOneWidget,
    );
  });

  testWidgets('stopping the worker is confirmed under the explained card', (
    tester,
  ) async {
    var stoppedWorker = 0;
    await pump(
      tester,
      subject(),
      status(
        explain: explain(
          alternatives: const [
            FactoryExplainAction(
              kind: 'stop_worker',
              label: 'Stop the worker and confirm',
              consequence: "stops the worker's process and records it stopped",
            ),
            FactoryExplainAction(
              kind: 'stop',
              label: 'Pause',
              consequence: 'ends the item; its branch stays',
            ),
          ],
        ),
      ),
      stopWorker: () async => stoppedWorker++,
    );
    await tester.tap(find.widgetWithText(Btn, 'Stop the worker and confirm'));
    await tester.pumpAndSettle();
    expect(find.text('Stop the worker and record it stopped?'), findsOneWidget);
    expect(stoppedWorker, 0);
  });

  testWidgets(
    'an unreadable repository keeps the token copy beside a served explain',
    (tester) async {
      const repositoryReason =
          "the repository can't be read: forge API returned 404";
      final item = factoryItem(
        state: 'needs_input',
        decision: FactoryDecision.fromJson({
          'id': 'decision-repo',
          'kind': 'ci_unavailable',
          'question': '',
          'reason': repositoryReason,
          'effectId': '',
          'createdAt': '2026-12-21T09:00:00Z',
        }),
        history: [factoryEvent(1, 'ci_unavailable', repositoryReason)],
      );
      await pump(
        tester,
        item,
        status(
          cause: repositoryUnreadableCause,
          explain: explain(
            what: "The item's repository couldn't be read.",
            cause: 'external',
            tried: null,
            recommendReason: '',
            alternatives: const [
              FactoryExplainAction(
                kind: 'stop',
                label: 'Pause',
                consequence: 'ends the item; its branch stays',
              ),
            ],
            detail: repositoryReason,
          ),
        ),
      );
      // The served explain names no token and its body is empty here: the
      // card keeps the repository copy the Studio has for this cause.
      expect(find.text("The repository can't be read"), findsOneWidget);
      expect(
        find.textContaining('Check the token in Settings › Connections'),
        findsOneWidget,
      );
      expect(find.textContaining('pull request'), findsNothing);
      expect(find.textContaining('checks'), findsNothing);
      expect(
        find.text("The item's repository couldn't be read."),
        findsNothing,
      );
      final buttons = tester.widgetList<Btn>(find.byType(Btn)).toList();
      expect([for (final button in buttons) button.label], ['Retry', 'Pause']);
      expect(buttons.first.primary, isTrue);
    },
  );
}
