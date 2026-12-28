import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  const days = [
    ShareDay(label: 'Mon', value: 0.15, tip: 'Mon: 15% of the week'),
    ShareDay(
      label: 'Today',
      value: 0.15,
      tip: 'Today: 15% of the week, 15% is today\u2019s share',
      today: true,
      limit: 0.15,
    ),
    ShareDay(
      label: 'Wed',
      value: 0.12,
      tip: 'Wed: about 12% of the week',
      later: true,
    ),
  ];

  testWidgets('each day has its tooltip and its label', (tester) async {
    await pumpKit(tester, const ShareWeek(days: days));
    for (final day in days) {
      expect(
        tester
            .widgetList<Tip>(find.byType(Tip))
            .any((tip) => tip.message == day.tip),
        isTrue,
        reason: day.tip,
      );
      expect(find.text(day.label), findsOneWidget);
    }
  });

  testWidgets('a day to come is dashed and its amount begins with ~', (
    tester,
  ) async {
    await pumpKit(tester, const ShareWeek(days: days));
    expect(find.text('~12%'), findsOneWidget);
    expect(
      find.descendant(
        of: find.byKey(const ValueKey('share-bar-Wed')),
        matching: find.byType(CustomPaint),
      ),
      findsOneWidget,
    );
    expect(find.byKey(const ValueKey('share-bar-Today')), findsOneWidget);
  });

  testWidgets('the limit line stands at the share and at twice the share', (
    tester,
  ) async {
    Future<void> pumpWith(double value) => pumpKit(
      tester,
      ShareWeek(
        days: [
          ShareDay(
            label: 'Today',
            value: value,
            tip: 'Today',
            today: true,
            limit: 0.15,
          ),
        ],
      ),
    );

    await pumpWith(0.15);
    var bar = tester.getRect(find.byKey(const ValueKey('share-bar-Today')));
    var line = tester.getRect(find.byKey(const ValueKey('share-limit-Today')));
    expect(bar.height, greaterThan(0));
    expect((line.top - bar.top).abs(), lessThanOrEqualTo(Space.s2));

    await pumpWith(0.30);
    bar = tester.getRect(find.byKey(const ValueKey('share-bar-Today')));
    line = tester.getRect(find.byKey(const ValueKey('share-limit-Today')));
    expect(bar.height, closeTo(Sizes.shareWeek, 0.01));
    // Halfway down the bar when today's amount is twice its share.
    final fromTop = line.center.dy - bar.top;
    expect(fromTop, closeTo(bar.height / 2, 0.5));
  });

  testWidgets('at 320 wide with text twice the size nothing overflows', (
    tester,
  ) async {
    tester.platformDispatcher.textScaleFactorTestValue = 2.0;
    addTearDown(tester.platformDispatcher.clearTextScaleFactorTestValue);
    await pumpKit(
      tester,
      const SizedBox(
        width: 320,
        child: ShareWeek(
          days: [
            ShareDay(label: 'Mon', value: 0.15, tip: 'Mon'),
            ShareDay(label: 'Tue', value: 0.15, tip: 'Tue'),
            ShareDay(label: 'Wed', value: 0.15, tip: 'Wed'),
            ShareDay(label: 'Thu', value: 0.15, tip: 'Thu'),
            ShareDay(label: 'Fri', value: 0.15, tip: 'Fri'),
            ShareDay(label: 'Sat', value: 0.15, tip: 'Sat'),
            ShareDay(label: 'Sun', value: 0.15, tip: 'Sun'),
          ],
        ),
      ),
      width: 320,
    );
    expect(tester.takeException(), isNull);
  });

  testWidgets('a provider block action answers a press, 44 tall on a phone', (
    tester,
  ) async {
    var more = 0;
    var ignore = 0;
    await pumpKit(
      tester,
      SizedBox(
        width: 320,
        child: ProviderBlock(
          ProviderReading(
            name: 'Claude',
            notes: const ['Today\u2019s share is used.'],
            warnNote: true,
            actions: [
              StateAction('Use more today', onTap: () => more++),
              StateAction('Ignore until Monday', onTap: () => ignore++),
            ],
          ),
        ),
      ),
      width: 320,
    );
    await tester.tap(find.text('Use more today'));
    await tester.tap(find.text('Ignore until Monday'));
    expect((more, ignore), (1, 1));
    expect(
      tester.getSize(find.byType(Btn)).height,
      greaterThanOrEqualTo(Sizes.touch),
    );
  });
}
