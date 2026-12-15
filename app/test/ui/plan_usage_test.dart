import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/plan_usage_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/shared/plan_usage.dart';

/// Subscription usage in the Studio (design U5, plan 3): the meters and balance
/// lines Connections draws, the *Plans* group Settings › Usage adds above its
/// chart, and the Overview's warning near a limit.
void main() {
  final now = DateTime.utc(2026, 12, 13, 8, 0);

  Future<void> pump(WidgetTester tester, Widget screen) async {
    tester.view.physicalSize = const Size(1200, 1400);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: screen),
    );
  }

  /// A reading whose windows and balances are the ones [provider] reported.
  PlanReading reading({
    String host = 'local',
    String provider = 'ollama-cloud',
    String? plan,
    List<PlanWindow> windows = const [],
    List<PlanBalance> balances = const [],
    Duration age = const Duration(minutes: 2),
    String? error,
  }) => PlanReading(
    host: host,
    provider: provider,
    plan: plan,
    windows: windows,
    balances: balances,
    observedAt: now.subtract(age),
    error: error,
  );

  group('the card Connections draws', () {
    testWidgets('a window shows its name, its reset and its share', (
      tester,
    ) async {
      await pump(
        tester,
        PlanUsageCard(
          reading: reading(
            windows: [
              PlanWindow(
                label: '5 hours',
                used: .72,
                resetAt: DateTime(2026, 12, 13, 14),
              ),
            ],
          ),
          now: now,
        ),
      );

      expect(find.text('5 hours · resets 14:00'), findsOneWidget);
      expect(find.text('72%'), findsOneWidget);
      expect(find.byType(Meter), findsOneWidget);
      // The reading's age shows once it is over a minute.
      expect(find.text('Read 2m ago'), findsOneWidget);
    });

    testWidgets('a balance reads as money, and only what it is out of', (
      tester,
    ) async {
      await pump(
        tester,
        PlanUsageCard(
          reading: reading(
            balances: const [
              PlanBalance(
                label: 'included',
                remaining: 72.5,
                allowance: 100,
                currency: 'USD',
              ),
              PlanBalance(label: 'purchased', remaining: 25, currency: 'USD'),
            ],
          ),
          now: now,
        ),
      );

      expect(find.text('Included \$72.50 of \$100'), findsOneWidget);
      expect(find.text('Purchased \$25'), findsOneWidget);
    });

    testWidgets('it is stale at ten minutes, and shows the age until then', (
      tester,
    ) async {
      await pump(
        tester,
        PlanUsageCard(
          reading: reading(
            age: const Duration(minutes: 9),
            windows: const [PlanWindow(label: 'week', used: .5)],
          ),
          now: now,
        ),
      );
      expect(find.byType(StateMessage), findsNothing);
      expect(find.text('Read 9m ago'), findsOneWidget);

      await pump(
        tester,
        PlanUsageCard(
          reading: reading(
            age: const Duration(minutes: 12),
            windows: const [PlanWindow(label: 'week', used: .5)],
          ),
          now: now,
        ),
      );
      final stale = tester
          .widgetList<StateMessage>(find.byType(StateMessage))
          .map((message) => message.kind);
      expect(stale, contains(StateKind.stale));
      // The numbers stay under the stale marker: a stale reading is never
      // hidden.
      expect(find.text('week'), findsOneWidget);
    });

    testWidgets('an error is a line beside the last good numbers', (
      tester,
    ) async {
      await pump(
        tester,
        PlanUsageCard(
          reading: reading(
            windows: const [PlanWindow(label: 'week', used: .4)],
            error: 'the balance endpoint refused the key',
          ),
          now: now,
        ),
      );

      expect(find.text('week'), findsOneWidget);
      expect(find.text('40%'), findsOneWidget);
      expect(
        find.text('The last read failed: the balance endpoint refused the key'),
        findsOneWidget,
      );
    });
  });

  group('the Plans group', () {
    testWidgets('a provider that reports nothing draws no meter', (
      tester,
    ) async {
      await pump(
        tester,
        PlanUsagePlans(
          readings: [
            reading(provider: 'no-reader'),
            reading(
              provider: 'ollama-cloud',
              windows: const [PlanWindow(label: 'week', used: .3)],
            ),
          ],
          now: now,
          title: 'Plans',
        ),
      );

      expect(find.text('ollama-cloud'), findsOneWidget);
      expect(find.text('no-reader'), findsNothing);
      expect(find.byType(Meter), findsOneWidget);
      // The group is labelled for what it is: a host with no reader draws no
      // label at all, so the label's presence is worth pinning too.
      expect(find.text('PLANS'), findsOneWidget);
    });

    testWidgets('it is absent when nothing reports', (tester) async {
      await pump(
        tester,
        PlanUsagePlans(
          readings: [reading(provider: 'no-reader')],
          now: now,
          title: 'Plans',
        ),
      );

      expect(find.text('PLANS'), findsNothing);
      expect(find.byType(Meter), findsNothing);
    });

    testWidgets('it names the host when more than one is in scope', (
      tester,
    ) async {
      await pump(
        tester,
        PlanUsagePlans(
          readings: [
            reading(
              host: 'studio',
              windows: const [PlanWindow(label: 'week', used: .3)],
            ),
          ],
          now: now,
          title: 'Plans',
          showHost: true,
        ),
      );

      expect(find.text('studio'), findsOneWidget);
    });
  });

  group('the Overview warning', () {
    testWidgets('it names the provider, the host and the reset', (
      tester,
    ) async {
      await pump(
        tester,
        PlanUsageWarnings(
          warnings: [
            PlanWarning(
              reading: reading(provider: 'chatgpt', host: 'studio'),
              window: PlanWindow(
                label: '5 hours',
                used: .94,
                resetAt: DateTime(2026, 12, 13, 14),
              ),
            ),
          ],
          now: now,
        ),
      );

      expect(
        find.text('chatgpt is at 94% of its 5 hours window on studio'),
        findsOneWidget,
      );
      expect(find.text('Resets 14:00'), findsOneWidget);
    });

    testWidgets('it opens Connections on the host it names', (tester) async {
      String? opened;
      await pump(
        tester,
        PlanUsageWarnings(
          warnings: [
            PlanWarning(
              reading: reading(provider: 'chatgpt', host: 'studio'),
              window: const PlanWindow(label: '5 hours', used: .94),
            ),
          ],
          now: now,
          onOpen: (host) => opened = host,
        ),
      );

      await tester.tap(find.text('Open Connections'));
      await tester.pump();

      expect(opened, 'studio');
    });

    testWidgets('it says nothing when no window is near a limit', (
      tester,
    ) async {
      await pump(tester, PlanUsageWarnings(warnings: const [], now: now));

      expect(find.text('Open Connections'), findsNothing);
    });
  });

  group('the model behind them', () {
    test('a window below 90% is not a warning, and one at 90% is', () {
      final model = PlanUsageModel.fixture(
        readings: [
          reading(
            windows: const [
              PlanWindow(label: '5 hours', used: .89),
              PlanWindow(label: 'week', used: .9),
            ],
          ),
        ],
        now: () => now,
      );
      addTearDown(model.dispose);

      expect(model.warnings.map((w) => w.window.label), ['week']);
    });

    test('a window that drops below the limit takes its warning with it', () {
      final hot = PlanUsageModel.fixture(
        readings: [
          reading(windows: const [PlanWindow(label: 'week', used: .95)]),
        ],
        now: () => now,
      );
      addTearDown(hot.dispose);
      expect(hot.warnings, hasLength(1));

      final cooled = PlanUsageModel.fixture(
        readings: [
          reading(windows: const [PlanWindow(label: 'week', used: .4)]),
        ],
        now: () => now,
      );
      addTearDown(cooled.dispose);
      expect(cooled.warnings, isEmpty);
    });

    test('the Connections card is drawn for the host that holds a reading', () {
      final model = PlanUsageModel.fixture(
        readings: [
          reading(
            host: 'studio',
            windows: const [PlanWindow(label: 'week', used: .3)],
          ),
        ],
        now: () => now,
      );
      addTearDown(model.dispose);

      expect(model.forProvider('studio', 'ollama-cloud'), isNotNull);
      // A host with no reading answers null, which is what draws no meter.
      expect(model.forProvider('local', 'ollama-cloud'), isNull);
    });
  });
}
