import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  testWidgets('a quiet gauge button says nothing', (tester) async {
    await pumpKit(tester, GaugeButton(tooltip: 'Inference', onTap: () {}));
    expect(find.byType(Text), findsNothing);
  });

  testWidgets('a warning is warn, a fault err, and iconOnly has no words', (
    tester,
  ) async {
    await pumpKit(
      tester,
      GaugeButton(tooltip: 'x', warning: 'Ollama 82%', onTap: () {}),
    );
    expect(styleOf(tester, 'Ollama 82%').color, tokens().warn);
    await pumpKit(
      tester,
      GaugeButton(tooltip: 'x', warning: 'Back', fault: true, onTap: () {}),
    );
    expect(styleOf(tester, 'Back').color, tokens().err);
    await pumpKit(
      tester,
      GaugeButton(tooltip: 'x', warning: 'Back', iconOnly: true, onTap: () {}),
    );
    expect(find.byType(Text), findsNothing);
  });

  testWidgets('the panel links out and names what is not in use', (
    tester,
  ) async {
    var all = 0;
    await pumpKit(
      tester,
      InferencePanel(
        providers: const [ProviderReading(name: 'Openscale', lanes: 2)],
        unused: const [('OpenCode Go', '82% of the month')],
        onAllUsage: () => all++,
      ),
    );
    expect(find.text('Not in use'), findsOneWidget);
    expect(find.text('0/2'), findsOneWidget);
    await tester.tap(find.text('All usage'));
    expect(all, 1);
  });

  testWidgets('a switch and a segmented choice answer a press', (tester) async {
    bool? on;
    int? chosen;
    await pumpKit(
      tester,
      Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Toggle(value: false, tooltip: 'Wait', onChanged: (v) => on = v),
          Segmented(
            labels: const ['7 days', '30 days'],
            index: 0,
            onChanged: (i) => chosen = i,
          ),
        ],
      ),
    );
    await tester.tap(find.byType(Toggle));
    await tester.tap(find.text('30 days'));
    expect((on, chosen), (true, 1));
  });

  testWidgets('an ordered list moves and removes from its menu', (
    tester,
  ) async {
    (int, int)? moved;
    await pumpKit(
      tester,
      SizedBox(
        width: 360,
        child: OrderList(
          name: 'High',
          items: const [
            OrderItem(id: 'a', title: 'Ollama'),
            OrderItem(id: 'b', title: 'Openscale'),
          ],
          onMove: (from, to) => moved = (from, to),
          onRemove: (_) {},
        ),
      ),
    );
    await tester.tap(
      find.byTooltip('Change, move or remove Openscale in High'),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('Move up'));
    expect(moved, (1, 0));
  });

  testWidgets('a share, a day and an attention line are read out', (
    tester,
  ) async {
    var seen = 0;
    await pumpKit(
      tester,
      SizedBox(
        width: 600,
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            const ShareList([Share(name: 'm', value: '5 bn', fraction: 1)]),
            const DayChart(
              days: [
                DayBar(label: 'Today', value: 1, words: '1m', tip: 'Today: 1m'),
              ],
            ),
            AttentionLine('Paused', action: 'See', onAction: () => seen++),
          ],
        ),
      ),
    );
    expect(find.text('5 bn'), findsOneWidget);
    expect(find.byTooltip('Today: 1m'), findsOneWidget);
    await tester.tap(find.text('See'));
    expect(seen, 1);
  });

  testWidgets('a row says its state and next', (tester) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 360,
        child: OrderList(
          name: 'High',
          items: [
            OrderItem(
              id: 'a',
              title: 'Openscale',
              detail: 'DeepSeek V4.1 Flash',
              state: 'Both full-speed lanes busy, runs slower',
              next: true,
            ),
            OrderItem(
              id: 'b',
              title: 'Ollama Cloud',
              detail: 'DeepSeek V4.1 Flash',
              state: '82% used, kept for high priority',
              tight: true,
            ),
          ],
        ),
      ),
    );
    expect(find.text('Next'), findsOneWidget);
    expect(
      find.text('Both full-speed lanes busy, runs slower'),
      findsOneWidget,
    );
    expect(find.text('82% used, kept for high priority'), findsOneWidget);
    expect(find.bySemanticsLabel(RegExp(r'^Openscale, Next')), findsOneWidget);
  });

  testWidgets('Next is drawn in the ready colour', (tester) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 360,
        child: OrderList(
          name: 'High',
          items: [OrderItem(id: 'a', title: 'Openscale', next: true)],
        ),
      ),
    );
    final pill = tester.widget<Pill>(find.byType(Pill));
    expect(pill.status, Status.ready);
  });

  testWidgets('a long state wraps and nothing overflows at 320', (
    tester,
  ) async {
    await pumpKit(
      tester,
      SizedBox(
        width: 320,
        child: OrderList(
          name: 'Normal',
          items: const [
            OrderItem(
              id: 'a',
              title: 'Ollama Cloud with a very long provider name',
              detail: 'DeepSeek V4.1 Flash, low effort, and more words',
              state:
                  'Both full-speed lanes busy, runs slower, and the rest of '
                  'the words that a narrow phone has to wrap',
            ),
          ],
          onAdd: () {},
        ),
      ),
      width: 320,
    );
    expect(tester.takeException(), isNull);
    expect(find.text('Add to this list'), findsOneWidget);
  });

  testWidgets('the menu changes, moves and removes', (tester) async {
    var changed = -1;
    var added = false;
    await pumpKit(
      tester,
      SizedBox(
        width: 360,
        child: OrderList(
          name: 'High',
          items: const [
            OrderItem(id: 'a', title: 'Ollama'),
            OrderItem(id: 'b', title: 'Openscale'),
          ],
          onMove: (_, _) {},
          onRemove: (_) {},
          onChange: (i) => changed = i,
          onAdd: () => added = true,
        ),
      ),
    );
    await tester.tap(
      find.byTooltip('Change, move or remove Openscale in High'),
    );
    await tester.pumpAndSettle();
    expect(find.text('Change model or effort'), findsOneWidget);
    expect(find.text('Move up'), findsOneWidget);
    expect(find.text('Remove'), findsOneWidget);
    await tester.tap(find.text('Change model or effort'));
    await tester.pumpAndSettle();
    expect(changed, 1);
    await tester.tap(find.text('Add to this list'));
    expect(added, isTrue);
  });
}
