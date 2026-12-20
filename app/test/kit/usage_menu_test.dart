import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  final e = tokens();

  const row = UsageMenuRow(
    provider: 'opencode-go',
    plan: 'Plus',
    age: '4m',
    windows: [
      UsageMenuWindow(label: '5 hours', fraction: 0.61, resetAt: '14:00'),
      UsageMenuWindow(label: 'week', fraction: 0.94, limited: true),
    ],
    balances: [UsageMenuBalance(label: 'included', remaining: 72.5)],
    error: 'the balance endpoint answered 429',
  );

  testWidgets('a row draws its provider, windows, balances, age and error', (
    tester,
  ) async {
    await pumpKit(tester, const UsageMenu(rows: [row]));

    expect(find.text('opencode-go'), findsOneWidget);
    expect(find.text('Plus'), findsOneWidget);
    expect(find.text('5 hours · resets 14:00'), findsOneWidget);
    expect(find.text('61%'), findsOneWidget);
    expect(find.text('week'), findsOneWidget);
    expect(find.text('Included \$72.50'), findsOneWidget);
    expect(find.text('Read 4m ago'), findsOneWidget);
    expect(
      find.text('The last read failed: the balance endpoint answered 429'),
      findsOneWidget,
    );
    expect(
      tester
          .widget<Meter>(
            find.byWidgetPredicate(
              (widget) => widget is Meter && widget.label == 'week',
            ),
          )
          .fault,
      isTrue,
    );
  });

  testWidgets('a limited window is drawn in the fault colour', (tester) async {
    await pumpKit(
      tester,
      const UsageMenu(
        rows: [
          UsageMenuRow(
            provider: 'opencode-go',
            windows: [
              UsageMenuWindow(label: 'week', fraction: 0.94, limited: true),
            ],
          ),
        ],
      ),
    );

    expect(styleOf(tester, '94%').color, e.err);
    expect(
      tester
          .widget<Meter>(
            find.byWidgetPredicate(
              (widget) => widget is Meter && widget.label == 'week',
            ),
          )
          .fault,
      isTrue,
    );
  });

  testWidgets('a window at ninety percent or more is a fault', (tester) async {
    await pumpKit(
      tester,
      const UsageMenu(
        rows: [
          UsageMenuRow(
            provider: 'opencode-go',
            windows: [UsageMenuWindow(label: 'week', fraction: 0.9)],
          ),
        ],
      ),
    );

    expect(styleOf(tester, '90%').color, e.err);
  });

  testWidgets('loading draws a loading message in place of the rows', (
    tester,
  ) async {
    await pumpKit(tester, const UsageMenu(rows: [], loading: true));

    final messages = tester
        .widgetList<StateMessage>(find.byType(StateMessage))
        .map((message) => message.kind);
    expect(messages, [StateKind.loading]);
  });

  testWidgets('nothing to show draws an empty message', (tester) async {
    await pumpKit(tester, const UsageMenu(rows: []));

    final messages = tester
        .widgetList<StateMessage>(find.byType(StateMessage))
        .map((message) => message.kind);
    expect(messages, [StateKind.empty]);
    expect(
      find.text('No provider reports plan usage.'),
      findsOneWidget,
    );
  });

  testWidgets('an error draws the sentence and offers a retry', (tester) async {
    var retried = 0;
    await pumpKit(
      tester,
      UsageMenu(
        rows: const [],
        error: 'the host did not answer',
        onRetry: () => retried++,
      ),
    );

    final messages = tester
        .widgetList<StateMessage>(find.byType(StateMessage))
        .map((message) => message.kind);
    expect(messages, [StateKind.error]);
    expect(find.text('the host did not answer'), findsOneWidget);

    await tester.tap(find.text('Try again'));
    expect(retried, 1);
  });

  testWidgets('a stale reading keeps its numbers under the stale marker', (
    tester,
  ) async {
    await pumpKit(
      tester,
      const UsageMenu(
        rows: [
          UsageMenuRow(
            provider: 'opencode-go',
            windows: [UsageMenuWindow(label: 'week', fraction: 0.5)],
          ),
        ],
        stale: true,
        staleAge: '12m',
      ),
    );

    final messages = tester
        .widgetList<StateMessage>(find.byType(StateMessage))
        .map((message) => message.kind);
    expect(messages, contains(StateKind.stale));
    expect(find.text('50%'), findsOneWidget);
  });
}
