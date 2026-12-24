import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  void noop() {}

  Widget buildBar({
    VoidCallback? onHostTap,
    VoidCallback? onAction,
    int runningCount = 0,
    bool compact = false,
    TelemetryUsage? usage,
  }) => TopBar(
    title: 'Factory floor',
    subtitle: '3 active',
    compact: compact,
    usage: usage,
    extras: [
      if (runningCount > 0) RunningPill(count: runningCount),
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
    facts: const [
      SpendMeter(
        label: r'$4.20 / $10',
        fraction: 0.42,
        tooltip: 'Daily spend: 42% of cap',
      ),
      Pill('All projects'),
    ],
    actions: [Btn.primary('New work item', onTap: onAction ?? noop)],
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
      expect(find.byType(Hairline), findsOneWidget);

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
    });
  }

  testWidgets('subtitle sits beside the title', (tester) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 800,
        child: TopBar(title: 'Factory floor', subtitle: '3 active'),
      ),
      width: 864,
    );
    expect(find.text('Factory floor'), findsOneWidget);
    expect(find.text('3 active'), findsOneWidget);
    final title = tester.getTopLeft(find.text('Factory floor'));
    final subtitle = tester.getTopLeft(find.text('3 active'));
    expect(subtitle.dx, greaterThan(title.dx));
    expect(subtitle.dy, closeTo(title.dy, 8));
  });

  testWidgets(
    'an extras widget shrinks as the row narrows, a facts widget never does',
    (tester) async {
      Widget probe(String name, double w) =>
          SizedBox(key: ValueKey(name), width: w, height: 16);
      Widget bar() => TopBar(
        title: 'Floor',
        extras: [probe('first', 400), probe('second', 200)],
        facts: [probe('fact', 120)],
      );

      double widthOf(String name) =>
          tester.getSize(find.byKey(ValueKey(name))).width;

      await pumpKit(tester, SizedBox(width: 2000, child: bar()), width: 2064);
      expect(widthOf('first'), 400);
      expect(widthOf('second'), 200);
      expect(widthOf('fact'), 120);

      await pumpKit(tester, SizedBox(width: 500, child: bar()), width: 564);
      expect(widthOf('first'), lessThan(400));
      expect(widthOf('second'), lessThan(200));
      expect(widthOf('fact'), 120);
    },
  );

  testWidgets('leading, search and status occupy their slots', (tester) async {
    await pumpKit(
      tester,
      SizedBox(
        width: 900,
        child: TopBar(
          title: 'Floor',
          leading: const SizedBox(key: ValueKey('lead'), width: 28, height: 28),
          search: const SizedBox(
            key: ValueKey('search'),
            width: 160,
            height: 28,
          ),
          status: const SizedBox(
            key: ValueKey('status'),
            width: 60,
            height: 28,
          ),
          actions: [Btn.primary('New', onTap: noop)],
        ),
      ),
      width: 964,
    );
    final lead = tester.getCenter(find.byKey(const ValueKey('lead')));
    final title = tester.getCenter(find.text('Floor'));
    final search = tester.getCenter(find.byKey(const ValueKey('search')));
    final status = tester.getCenter(find.byKey(const ValueKey('status')));
    final action = tester.getCenter(find.text('New'));
    expect(lead.dx, lessThan(title.dx));
    expect(title.dx, lessThan(search.dx));
    expect(search.dx, lessThan(status.dx));
    expect(status.dx, lessThan(action.dx));
  });

  testWidgets('two primary actions fail the assertion', (tester) async {
    await pumpKit(
      tester,
      SizedBox(
        width: 800,
        child: TopBar(
          title: 'Floor',
          actions: [
            Btn.primary('One', onTap: noop),
            Btn.primary('Two', onTap: noop),
          ],
        ),
      ),
      width: 864,
    );
    expect(tester.takeException(), isA<AssertionError>());
  });

  testWidgets('a primary action after a plain one fails', (tester) async {
    await pumpKit(
      tester,
      SizedBox(
        width: 800,
        child: TopBar(
          title: 'Floor',
          actions: [
            Btn('Plain', onTap: noop),
            Btn.primary('Primary', onTap: noop),
          ],
        ),
      ),
      width: 864,
    );
    expect(tester.takeException(), isA<AssertionError>());
  });

  testWidgets('compact draws two rows, the second only when it has content', (
    tester,
  ) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 390,
        child: TopBar(title: 'Floor', subtitle: '3 active', compact: true),
      ),
      width: 454,
    );
    expect(find.byType(Wrap), findsOneWidget);
    expect(find.text('Floor'), findsOneWidget);
    expect(find.text('3 active'), findsOneWidget);
    expect(find.byType(Hairline), findsOneWidget);

    await pumpKit(
      tester,
      const SizedBox(width: 390, child: TopBar(title: 'Floor', compact: true)),
      width: 454,
    );
    expect(find.byType(Wrap), findsNothing);
    expect(find.text('Floor'), findsOneWidget);
    expect(find.byType(Hairline), findsOneWidget);
  });

  testWidgets('compact puts the shell chrome on the first row', (tester) async {
    await pumpKit(
      tester,
      SizedBox(
        width: 390,
        child: TopBar(
          title: 'Floor',
          subtitle: '3 active',
          compact: true,
          leading: const SizedBox(key: ValueKey('lead'), width: 28, height: 28),
          search: const SizedBox(
            key: ValueKey('search'),
            width: 28,
            height: 28,
          ),
          status: const SizedBox(
            key: ValueKey('status'),
            width: 28,
            height: 28,
          ),
        ),
      ),
      width: 454,
    );
    final lead = tester.getCenter(find.byKey(const ValueKey('lead')));
    final title = tester.getCenter(find.text('Floor'));
    final search = tester.getCenter(find.byKey(const ValueKey('search')));
    final status = tester.getCenter(find.byKey(const ValueKey('status')));
    final subtitle = tester.getCenter(find.text('3 active'));
    expect(lead.dx, lessThan(title.dx));
    expect(title.dx, lessThan(search.dx));
    expect(search.dx, lessThan(status.dx));
    expect(subtitle.dy, greaterThan(status.dy));
  });

  testWidgets('with a usage value the indicator draws the percentage', (
    tester,
  ) async {
    await pumpKit(
      tester,
      SizedBox(
        width: 1000,
        child: buildBar(usage: TelemetryUsage(fraction: 0.61, onTap: () {})),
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
        child: buildBar(usage: TelemetryUsage(fraction: 0.61, onTap: () {})),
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
              child: TopBar(
                title: 'Floor',
                subtitle: '3 active',
                extras: const [RunningPill(count: 2)],
                facts: const [Pill('All')],
                actions: [Btn.primary('New item', onTap: noop)],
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

  testWidgets(
    "a phone's New stays beside the title when a second row is drawn",
    (tester) async {
      await pumpKit(
        tester,
        SizedBox(
          width: 390,
          child: TopBar(
            title: 'Marshal',
            subtitle: 'Watching',
            compact: true,
            actions: [NewButton(const [])],
          ),
        ),
      );

      expect(
        tester.getCenter(find.byType(NewButton)).dy,
        tester.getCenter(find.text('Marshal')).dy,
      );
    },
  );

  testWidgets('beside New, an icon action is on the title row, left of it', (
    tester,
  ) async {
    await pumpKit(
      tester,
      TopBar(
        title: 'marshal',
        subtitle: '/home/u/marshal',
        compact: true,
        actions: [
          IconBtn(Glyphs.ellipsis, tooltip: 'Project actions', onTap: () {}),
          NewButton(const []),
        ],
      ),
      width: 390,
    );

    final more = tester.getCenter(find.byTooltip('Project actions'));
    final plus = tester.getCenter(find.byType(NewButton));
    expect(more.dy, tester.getCenter(find.text('marshal')).dy);
    expect(more.dx, lessThan(plus.dx));
    expect(
      tester.getCenter(find.text('/home/u/marshal')).dy,
      greaterThan(more.dy),
    );
  });
}
