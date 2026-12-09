import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/attention.dart' as model;
import 'package:marshal_app/src/model/inbox_model.dart' as model;
import 'package:marshal_app/src/model/thread_ref.dart' as model;
import 'package:marshal_app/src/ui/inbox/inbox.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

/// Needs you when a person arrives from a notification (plan 5 task 3): the ask
/// the link names is marked, and the receipt says what rechecking it found —
/// still waiting, already answered, or unreadable because its host is not
/// answering.
void main() {
  final asked = DateTime.utc(2026, 11, 17, 4, 10);
  final now = DateTime.utc(2026, 11, 17, 4, 22);

  model.Ask ask() => model.Ask(
    host: 'local',
    id: 'tc-1',
    kind: model.AskKind.approval,
    thread: model.ThreadRef(
      host: 'local',
      id: 'a-1',
      project: '/home/u/marshal',
      title: 'Reliable session recovery',
      kind: model.ThreadKind.agent,
      status: model.ThreadStatus.needsYou,
      headline: '',
      lastActive: asked,
    ),
    title: 'git push',
    body: 'The branch is ready',
    actions: const [
      model.AskAction('Approve once', primary: true),
      model.AskAction('Deny'),
    ],
    since: asked,
    source: model.AskSource.fleet,
    scope: model.AskScope.everyone,
  );

  /// The link a notification carries for [ask].
  model.AskLink link() => const model.AskLink(
    occurrence: 'inst-1:approval:tc-1',
    host: 'local',
    thread: 'a-1',
  );

  Widget page({model.AskLink? from, model.AskReceipt? receipt}) => EmberApp(
    brightness: Brightness.light,
    home: Inbox(
      asks: [ask()],
      now: now,
      link: from,
      receipt: receipt,
      onDismissLink: () {},
    ),
  );

  testWidgets('a waiting ask is marked when a notification opened it', (
    tester,
  ) async {
    await tester.pumpWidget(
      page(
        from: link(),
        receipt: model.AskReceipt(
          state: model.AskReceiptState.pending,
          host: 'local',
          ask: 'git push',
        ),
      ),
    );

    // The card the link names is marked, above the card itself.
    expect(find.text('FROM YOUR NOTIFICATION'), findsOneWidget);
    expect(find.text('This decision is still waiting'), findsOneWidget);
    // The ask's own words and its host, not a generic "you have work".
    expect(find.text('On local: git push'), findsOneWidget);
    // It is still answered here, on the host that owns it.
    expect(find.text('Approve once'), findsOneWidget);
  });

  testWidgets('an ask another device answered reads a receipt, not a card to '
      'answer', (tester) async {
    await tester.pumpWidget(
      page(
        from: link(),
        receipt: model.AskReceipt(
          state: model.AskReceiptState.resolved,
          host: 'local',
          ask: 'git push',
          at: now.subtract(const Duration(minutes: 3)),
        ),
      ),
    );

    expect(find.text('This decision was already answered'), findsOneWidget);
    expect(find.textContaining('Answered 3m ago'), findsOneWidget);
    // The receipt is the answer: nothing invites a second settlement.
    expect(find.text('Dismiss'), findsOneWidget);
  });

  testWidgets('an unreachable host is labelled and never read as clear', (
    tester,
  ) async {
    await tester.pumpWidget(
      page(
        from: link(),
        receipt: model.AskReceipt(
          state: model.AskReceiptState.stale,
          host: 'box',
          reason: 'box did not answer: connection refused',
        ),
      ),
    );

    expect(find.text('box is not answering'), findsOneWidget);
    expect(find.text('box did not answer: connection refused'), findsOneWidget);
  });

  testWidgets('an ask the daemon no longer holds says so', (tester) async {
    await tester.pumpWidget(
      page(
        from: link(),
        receipt: model.AskReceipt(
          state: model.AskReceiptState.unknown,
          host: 'local',
          reason:
              'This daemon no longer keeps this ask, so its outcome cannot be '
              'read here.',
        ),
      ),
    );

    expect(find.text('This decision cannot be read here'), findsOneWidget);
  });
}
