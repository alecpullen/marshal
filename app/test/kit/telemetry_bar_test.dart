import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  Widget buildBar({
    VoidCallback? onHostTap,
    VoidCallback? onAction,
    int runningCount = 0,
    TelemetryUsage? usage,
  }) => TelemetryBar(
    title: 'Factory floor',
    subtitle: '3 active',
    runningCount: runningCount,
    usage: usage,
    hosts: [
      HostChip(
        label: 'studio-box',
        status: Status.running,
        tooltip: 'studio-box: 2 workers running',
        onTap: onHostTap,
      ),
      const HostChip(
        label: 'mac-mini',
        status: Status.ready,
        tooltip: 'mac-mini: ready',
      ),
    ],
    spendLabel: r'$4.20 / $10',
    spendFraction: 0.42,
    spendTooltip: 'Daily spend: 42% of cap',
    filter: const Pill('All projects'),
    primaryAction: Btn.primary('New work item', onTap: onAction ?? () {}),
  );

  for (final width in [390.0, 800.0, 1440.0]) {
    testWidgets('renders cleanly without overflow at $width px', (
      tester,
    ) async {
      final errors = <FlutterErrorDetails>[];
      final oldHandler = FlutterError.onError;
      FlutterError.onError = (d) => errors.add(d);
      addTearDown(() => FlutterError.onError = oldHandler);

      await pumpKit(
        tester,
        SizedBox(width: width, child: buildBar()),
        width: width + 64,
      );

      expect(errors, isEmpty);
      expect(find.text('Factory floor'), findsOneWidget);
      expect(find.text('New work item'), findsOneWidget);
      expect(find.byType(Scrollable), findsNothing);

      if (width >= Layout.narrow) {
        expect(find.text('studio-box'), findsOneWidget);
        expect(find.text(r'$4.20 / $10'), findsOneWidget);
        expect(
          hasTip(
            tester,
            find.text('studio-box'),
            'studio-box: 2 workers running',
          ),
          isTrue,
        );
      } else {
        expect(find.text('studio-box'), findsNothing);
        expect(find.text(r'$4.20 / $10'), findsNothing);
      }
    });
  }

  testWidgets('tapping host chip and primary action fires callbacks', (
    tester,
  ) async {
    var hostTaps = 0;
    var actionTaps = 0;
    await pumpKit(
      tester,
      SizedBox(
        width: 1000,
        child: buildBar(
          onHostTap: () => hostTaps++,
          onAction: () => actionTaps++,
        ),
      ),
      width: 1100,
    );

    await tester.tap(find.text('studio-box'));
    await tester.tap(find.text('New work item'));
    expect(hostTaps, 1);
    expect(actionTaps, 1);
  });

  testWidgets('with a usage value the indicator draws the percentage', (
    tester,
  ) async {
    await pumpKit(
      tester,
      SizedBox(
        width: 1000,
        child: buildBar(
          usage: TelemetryUsage(fraction: 0.61, onTap: () {}),
        ),
      ),
      width: 1100,
    );

    expect(find.text('⚡'), findsOneWidget);
    expect(find.text('61%'), findsOneWidget);
    expect(styleOf(tester, '61%').color, tokens().muted);
  });

  testWidgets('a fault usage draws the percentage in the fault colour', (
    tester,
  ) async {
    await pumpKit(
      tester,
      SizedBox(
        width: 1000,
        child: buildBar(
          usage: TelemetryUsage(fraction: 0.94, fault: true, onTap: () {}),
        ),
      ),
      width: 1100,
    );

    expect(find.text('94%'), findsOneWidget);
    expect(styleOf(tester, '94%').color, tokens().err);
  });

  testWidgets('with no usage value no indicator appears', (tester) async {
    await pumpKit(
      tester,
      SizedBox(width: 1000, child: buildBar()),
      width: 1100,
    );

    expect(find.text('⚡'), findsNothing);
  });

  testWidgets(
    'runningCount shows live pill when wide and hides cleanly when tight',
    (tester) async {
      await pumpKit(
        tester,
        SizedBox(width: 1000, child: buildBar(runningCount: 2)),
        width: 1100,
      );
      expect(find.text('2 running'), findsOneWidget);

      for (final width in [390.0, 800.0, 1440.0]) {
        await pumpKit(
          tester,
          SizedBox(width: width, child: buildBar(runningCount: 2)),
          width: width + 64,
        );
        expect(
          tester.takeException(),
          isNull,
          reason: 'overflow at $width, scale 1.0',
        );
      }

      for (final width in [390.0, 800.0, 1440.0]) {
        await pumpKit(
          tester,
          MediaQuery(
            data: const MediaQueryData(textScaler: TextScaler.linear(2.0)),
            child: SizedBox(
              width: width,
              child: TelemetryBar(
                title: 'Floor',
                subtitle: '3 active',
                runningCount: 2,
                filter: const Pill('All'),
                primaryAction: Btn.primary('New item', onTap: () {}),
              ),
            ),
          ),
          width: width + 64,
        );
        expect(
          tester.takeException(),
          isNull,
          reason: 'overflow at $width, scale 2.0',
        );
      }
    },
  );
}
