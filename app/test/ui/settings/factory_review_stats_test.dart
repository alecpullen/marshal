import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/factory_review_stats_model.dart';
import 'package:marshal_app/src/model/factory_settings_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/settings/factory_section.dart';

import '../../support/kit.dart';

void main() {
  final stats = const [
    FactoryReviewStats(
      model: 'anthropic/claude-sonnet',
      reviews: 12,
      sendBackPerReview: 0.25,
      cleanRate: 0.75,
      fixedRate: 1,
      ciEscapes: 2,
      medianSeconds: 300,
      p90Seconds: 600,
    ),
  ];

  testWidgets('review stats table renders each state', (tester) async {
    final settings = FactorySettingsModel.fixture(lanes: 3, slotLimit: 8);
    addTearDown(settings.dispose);
    for (final (state, kind) in [
      (FactoryReviewStatsState.loading, StateKind.loading),
      (FactoryReviewStatsState.empty, StateKind.empty),
      (FactoryReviewStatsState.error, StateKind.error),
      (FactoryReviewStatsState.unavailable, StateKind.unavailable),
      (FactoryReviewStatsState.stale, StateKind.stale),
    ]) {
      final model = state == FactoryReviewStatsState.stale
          ? FactoryReviewStatsModel.fixture(stats: stats, state: state)
          : FactoryReviewStatsModel.fixture(state: state);
      await pumpKit(
        tester,
        FactorySection(model: settings, reviewStats: model),
        width: 1000,
        height: 1000,
      );
      expect(
        tester
            .widgetList<StateMessage>(find.byType(StateMessage))
            .map((m) => m.kind),
        contains(kind),
        reason: 'review stats $state shows no StateMessage.${kind.name}',
      );
      if (state != FactoryReviewStatsState.stale) {
        expect(find.text('anthropic/claude-sonnet'), findsNothing);
      }
    }

    // The data state draws one row per model with every fact.
    final data = FactoryReviewStatsModel.fixture(stats: stats);
    await pumpKit(
      tester,
      FactorySection(model: settings, reviewStats: data),
      width: 1000,
      height: 1000,
    );
    expect(find.text('anthropic/claude-sonnet'), findsOneWidget);
    expect(find.text('12'), findsOneWidget);
    expect(find.text('0.25'), findsOneWidget);
    expect(find.text('75%'), findsOneWidget);
    expect(find.text('100%'), findsOneWidget);
    expect(find.text('2'), findsWidgets);
    expect(find.text('5m'), findsOneWidget);
    expect(find.text('10m'), findsOneWidget);
  });
}
