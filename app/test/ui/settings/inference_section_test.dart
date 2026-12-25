import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/settings/inference_section.dart';

import '../../support/inference.dart';
import '../../support/kit.dart';

void main() {
  final now = DateTime(2026, 12, 14, 12);

  testWidgets('the page has a Usage tab and an Order tab', (tester) async {
    final model = inferenceFixture(now);
    final usage = usageFixture(now);
    final order = orderFixture();
    addTearDown(model.dispose);
    addTearDown(usage.dispose);
    addTearDown(order.dispose);
    await pumpKit(
      tester,
      SizedBox(
        width: 1000,
        height: 1600,
        child: InferenceSection(
          model: model,
          usage: usage,
          order: order,
          host: 'local',
        ),
      ),
      width: 1100,
      height: 1700,
    );
    expect(find.text('8.4 billion in 7 days'), findsOneWidget);
    expect(find.text('Not in use: Opencode Go, 82% of the month'), findsOne);

    await tester.tap(find.text('Order'));
    await tester.pumpAndSettle();
    expect(model.tab.value, 1);
    for (final tier in ['High', 'Normal', 'Low']) {
      expect(find.text(tier), findsOneWidget);
    }
    expect(find.text('Never review on this machine'), findsOneWidget);
    expect(find.byType(Toggle), findsNWidgets(2));
  });

  testWidgets('a real host: the metered rule, and nothing about this machine', (
    tester,
  ) async {
    final model = inferenceFixture(now);
    model.tab.value = 1;
    final usage = usageFixture(now);
    final order = realOrderFixture();
    addTearDown(model.dispose);
    addTearDown(usage.dispose);
    addTearDown(order.dispose);
    await pumpKit(
      tester,
      SizedBox(
        width: 1000,
        height: 1600,
        child: InferenceSection(
          model: model,
          usage: usage,
          order: order,
          host: 'local',
        ),
      ),
      width: 1100,
      height: 1700,
    );
    expect(
      find.text('Keep some of Ollama Cloud for high priority'),
      findsOneWidget,
    );
    expect(find.text('80%'), findsOneWidget);
    expect(find.text('Never review on this machine'), findsNothing);
    expect(
      find.text('Work you approve from now on can use a provider you add.'),
      findsOneWidget,
    );
  });
}
