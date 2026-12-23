import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  final e = tokens();

  AskCard ask({
    AskKind kind = AskKind.decision,
    AskPlacement placement = AskPlacement.inbox,
    List<AskAction>? actions,
    VoidCallback? onOpenSource,
    bool showHeader = true,
  }) => AskCard(
    kind: kind,
    title: kind == AskKind.approval
        ? 'go test ./internal/...'
        : 'Should recovery survive a daemon restart?',
    body: 'Persisting approvals widens the scope by one pull request.',
    waiting: '12m',
    waitingSince: 'Asked at 14:02',
    source: 'marshal › Reliable session recovery',
    onOpenSource: onOpenSource,
    placement: placement,
    showHeader: showHeader,
    actions:
        actions ??
        [
          AskAction('Keep to reconnects', onTap: () {}),
          AskAction('Expand scope', onTap: () {}),
          AskAction('Discuss', onTap: () {}),
        ],
  );

  Future<void> pump(WidgetTester tester, AskCard card) =>
      pumpKit(tester, SizedBox(width: 640, child: card));

  testWidgets('a blocking ask needs you: attention border, warn icon, word', (
    tester,
  ) async {
    await pump(tester, ask());
    expect(tester.widget<Box>(find.byType(Box)).tone, BoxTone.attention);
    expect(tester.widget<Icon>(find.byType(Icon).first).color, e.warn);
    expect(find.text('Decision'), findsOneWidget);
  });

  testWidgets('a review draft or intake is there to look at: plain border', (
    tester,
  ) async {
    for (final kind in [AskKind.review, AskKind.intake, AskKind.preference]) {
      await pump(tester, ask(kind: kind));
      expect(tester.widget<Box>(find.byType(Box)).tone, BoxTone.plain);
      expect(tester.widget<Icon>(find.byType(Icon).first).color, e.muted);
      expect(find.text(kind.word), findsOneWidget);
    }
  });

  testWidgets('the marked action is the one primary', (tester) async {
    var kept = 0;
    await pump(
      tester,
      ask(
        actions: [
          AskAction('Keep to reconnects', primary: true, onTap: () => kept++),
          AskAction('Expand scope', onTap: () {}),
          AskAction('Discuss', onTap: () {}),
        ],
      ),
    );
    final buttons = tester.widgetList<Btn>(find.byType(Btn)).toList();
    expect(buttons.map((b) => b.primary), [true, false, false]);
    await tester.tap(find.text('Keep to reconnects'));
    expect(kept, 1);
  });

  testWidgets('a card with no marked action has no primary', (tester) async {
    await pump(tester, ask());
    final buttons = tester.widgetList<Btn>(find.byType(Btn)).toList();
    expect(buttons.map((b) => b.primary), [false, false, false]);
  });

  testWidgets('an approval shows its command in mono', (tester) async {
    await pump(tester, ask(kind: AskKind.approval));
    expect(
      styleOf(tester, 'go test ./internal/...').fontFamily,
      Ember.monoFamily,
    );
  });

  testWidgets('placements: inbox shows all, overview drops the body, thread '
      'drops the source', (tester) async {
    const body = 'Persisting approvals widens the scope by one pull request.';
    const source = 'marshal › Reliable session recovery';

    await pump(tester, ask(kind: AskKind.question));
    expect(find.text(body), findsOneWidget);
    expect(find.text(source), findsOneWidget);

    await pump(
      tester,
      ask(kind: AskKind.question, placement: AskPlacement.overview),
    );
    expect(find.text(body), findsNothing);
    expect(find.text(source), findsOneWidget);

    // A decision keeps its body on the Overview: it cannot be answered
    // without it.
    await pump(tester, ask(placement: AskPlacement.overview));
    expect(find.text(body), findsOneWidget);

    await pump(tester, ask(placement: AskPlacement.thread));
    expect(find.text(source), findsNothing);
  });

  testWidgets('the source opens its thread; the wait has its exact time', (
    tester,
  ) async {
    var opened = 0;
    await pump(tester, ask(onOpenSource: () => opened++));
    await tester.tap(find.text('marshal › Reliable session recovery'));
    expect(opened, 1);
    expect(hasTip(tester, find.text('waiting 12m'), 'Asked at 14:02'), isTrue);
  });

  // The slot a card's answer is read against sits between its context and its
  // actions: a person sees what they are answering before they answer (§5).
  testWidgets('its detail sits between the context and the actions', (
    tester,
  ) async {
    await pump(
      tester,
      AskCard(
        kind: AskKind.decision,
        title: 'Review rounds are not converging',
        body: 'should-fix and blocking per review: 2, 1, 1',
        detail: const Text('the open findings'),
        waiting: '7m',
        actions: [AskAction('Accept and mark ready', onTap: () {})],
      ),
    );
    final body = tester.getTopLeft(
      find.text('should-fix and blocking per review: 2, 1, 1'),
    );
    final detail = tester.getTopLeft(find.text('the open findings'));
    final action = tester.getTopLeft(find.text('Accept and mark ready'));
    expect(detail.dy, greaterThan(body.dy));
    expect(action.dy, greaterThan(detail.dy));
  });

  testWidgets('on a phone the actions wrap and nothing overflows', (
    tester,
  ) async {
    await pumpKit(tester, SizedBox(width: 340, child: ask()), width: 390);
    expect(tester.takeException(), isNull);
  });

  // The wait is the card's own duration, not part of the source beside it
  // (§5): the meta row takes the card's width, so the wait sits at its end.
  testWidgets('the wait sits at the right end of the meta row', (tester) async {
    await pumpKit(tester, SizedBox(width: 480, child: ask()));

    final contentRight =
        tester.getTopRight(find.byType(Box)).dx - Space.s16 - Sizes.border;
    expect(
      tester.getTopRight(find.text('waiting 12m')).dx,
      moreOrLessEquals(contentRight, epsilon: 0.5),
    );
  });

  // At 240 wide the wait drops to its own line at the right rather than
  // overflowing the card: the row is a wrap, so nothing leaves the border.
  testWidgets('a narrow card drops the wait to its own line', (tester) async {
    await pumpKit(tester, SizedBox(width: 240, child: ask()));

    expect(tester.takeException(), isNull);
    final content = tester.getRect(find.byType(Box));
    final wait = tester.getRect(find.text('waiting 12m'));
    expect(wait.right, lessThanOrEqualTo(content.right - Sizes.border));
    expect(wait.left, greaterThanOrEqualTo(content.left + Sizes.border));
  });

  // A cause is a fact about the stop, drawn as a pill beside the wait
  // (factory decision cards R3).
  testWidgets('its cause is drawn as a pill beside the wait', (tester) async {
    await pump(
      tester,
      AskCard(
        kind: AskKind.decision,
        title: 'The worker’s turn ended without finishing.',
        cause: 'environment',
        waiting: '7m',
        actions: [AskAction('Retry', primary: true, onTap: () {})],
      ),
    );
    expect(find.widgetWithText(Pill, 'environment'), findsOneWidget);
    expect(find.text('waiting 7m'), findsOneWidget);
  });

  testWidgets('detail placement has no border', (tester) async {
    await pump(tester, ask(placement: AskPlacement.detail));
    expect(find.byType(Box), findsNothing);
    expect(
      styleOf(tester, 'Should recovery survive a daemon restart?').fontSize,
      e.title.fontSize,
    );
    expect(
      styleOf(
        tester,
        'Persisting approvals widens the scope by one pull request.',
      ).fontSize,
      e.reading.fontSize,
    );
  });

  testWidgets('detail placement can leave out the header a pane has', (
    tester,
  ) async {
    await pump(tester, ask(placement: AskPlacement.detail, showHeader: false));
    // Neither the kind and wait line nor the title is drawn twice; the context
    // and the actions are.
    expect(
      find.text('Should recovery survive a daemon restart?'),
      findsNothing,
    );
    expect(find.text('waiting 12m'), findsNothing);
    expect(
      find.text('Persisting approvals widens the scope by one pull request.'),
      findsOneWidget,
    );
    expect(find.byType(Btn), findsWidgets);
  });

  testWidgets('deck stacks its actions full width', (tester) async {
    await pump(
      tester,
      ask(
        placement: AskPlacement.deck,
        actions: [
          AskAction('Approve once', primary: true, onTap: () {}),
          AskAction('Deny', onTap: () {}),
          AskAction('Answer in words', onTap: () {}),
        ],
      ),
    );
    final buttons = tester.widgetList<Btn>(find.byType(Btn)).toList();
    expect(buttons.map((b) => b.expand), everyElement(isTrue));
    expect(buttons.map((b) => b.primary), [true, false, false]);
    final primary = tester.getRect(
      find.ancestor(of: find.text('Approve once'), matching: find.byType(Btn)),
    );
    final deny = tester.getRect(
      find.ancestor(of: find.text('Deny'), matching: find.byType(Btn)),
    );
    final words = tester.getRect(
      find.ancestor(
        of: find.text('Answer in words'),
        matching: find.byType(Btn),
      ),
    );
    expect(primary.height, greaterThanOrEqualTo(Sizes.touch));
    expect(primary.bottom, lessThanOrEqualTo(deny.top));
    expect(deny.top, moreOrLessEquals(words.top, epsilon: 0.5));
    expect(primary.width, greaterThan(deny.width));
  });
}
