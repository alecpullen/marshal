import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/provider_usage_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/shell/plan_usage.dart';

import '../../support/kit.dart';

void main() {
  final now = DateTime.utc(2026, 12, 25, 9);

  ProviderUsageModel modelWith(List<ProviderUsage> providers) =>
      ProviderUsageModel.fixture(
        hosts: [
          HostPlanUsage(
            host: 'local',
            answer: ProviderUsageAnswer(providers: providers),
          ),
        ],
        now: () => now,
      );

  testWidgets('the usage popover names Claude agent', (tester) async {
    final model = modelWith([
      ProviderUsage(
        provider: 'agent:claude',
        plan: 'pro',
        observedAt: now.subtract(const Duration(minutes: 2)).toIso8601String(),
        source: 'poll',
        windows: [UsageWindow(label: '5 hours', used: .48)],
      ),
    ]);
    addTearDown(model.dispose);

    await pumpKit(tester, UsageMenu(rows: planUsageRows(model)));

    expect(find.text('Claude agent'), findsOneWidget);
    expect(find.text('agent:claude'), findsNothing);
    expect(find.text('pro'), findsOneWidget);
    expect(find.text('48%'), findsOneWidget);
  });

  testWidgets('a failed Claude reading keeps its bars', (tester) async {
    final model = modelWith([
      ProviderUsage(
        provider: 'agent:claude',
        plan: 'pro',
        observedAt: now.subtract(const Duration(minutes: 2)).toIso8601String(),
        source: 'poll',
        windows: [
          UsageWindow(label: '5 hours', used: .48),
          UsageWindow(label: 'week', used: .341),
        ],
        error: 'Claude Agent did not report its plan usage',
      ),
    ]);
    addTearDown(model.dispose);

    await pumpKit(tester, UsageMenu(rows: planUsageRows(model)));

    expect(find.text('Claude agent'), findsOneWidget);
    expect(find.text('48%'), findsOneWidget);
    expect(find.text('34%'), findsOneWidget);
    expect(
      find.text(
        'The last read failed: Claude Agent did not report its plan usage',
      ),
      findsOneWidget,
    );
  });
}
