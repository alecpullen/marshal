import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/factory_priority.dart';
import 'package:marshal_app/src/ui/factory/priority_control.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../support/kit.dart';

/// The Studio's shared priority controls (factory queue priority D8): the
/// quiet chip, the four-tier picker, the inherited sentence, the read-only
/// fact and the narrow touch target.
void main() {
  PriorityInfo info(
    String own, {
    String? effective,
    String? donor,
    String? donorTitle,
  }) => PriorityInfo.fromWire(
    priority: own,
    effectivePriority: effective,
    inheritedFrom: donor,
    inheritedFromTitle: donorTitle,
  );

  testWidgets('normal draws no chip at all', (tester) async {
    await pumpKit(tester, const PriorityPill(PriorityInfo.normal()));
    expect(find.byType(Pill), findsNothing);
    expect(find.byType(Text), findsNothing);
  });

  testWidgets('each tier carries its word and its neutral glyph', (
    tester,
  ) async {
    // `normal` is quiet by design (tested above); the other three draw the
    // neutral chip with their own glyph.
    for (final (tier, glyph) in [
      (FactoryPriority.urgent, Glyphs.arrow_up),
      (FactoryPriority.high, Glyphs.chevron_up),
      (FactoryPriority.low, Glyphs.chevron_down),
    ]) {
      await pumpKit(
        tester,
        PriorityPill(PriorityInfo(own: tier, effective: tier)),
      );
      expect(find.text(tier.label), findsOneWidget, reason: tier.label);
      expect(find.byIcon(glyph), findsOneWidget, reason: tier.label);
      // The chip is the ordinary neutral pill: no status colour on its words
      // or icon (Ember §1.3).
      final e = tokens();
      expect(styleOf(tester, tier.label).color, e.muted);
      expect(hasTip(tester, find.text(tier.label), tier.explanation), isTrue);
    }
  });

  testWidgets('an inherited tier says so and names the donor', (tester) async {
    final inherited = info(
      'normal',
      effective: 'urgent',
      donor: 'wo-donor',
      donorTitle: 'Urgent fix',
    );
    await pumpKit(tester, PriorityPill(inherited));

    expect(find.text('Urgent · inherited'), findsOneWidget);
    expect(
      hasTip(
        tester,
        find.text('Urgent · inherited'),
        'Urgent — inherited from Urgent fix. Own priority: Normal.',
      ),
      isTrue,
    );
    // The chip itself takes no tap, so its tip opens on a tap (Ember §9).
    final tips = tester
        .widgetList<Tip>(
          find.ancestor(
            of: find.text('Urgent · inherited'),
            matching: find.byType(Tip),
          ),
        )
        .toList();
    expect(tips.any((tip) => !tip.onTapOwned), isTrue);
  });

  testWidgets('the picker lists all four tiers and reports the choice', (
    tester,
  ) async {
    final picked = <FactoryPriority>[];
    await pumpKit(
      tester,
      PriorityPickerMenu(info: info('normal'), onSelect: picked.add),
    );

    // The anchor names the tier in force with its glyph and a tip.
    expect(find.text('Normal'), findsOneWidget);
    expect(
      hasTip(tester, find.text('Normal'), FactoryPriority.normal.explanation),
      isTrue,
    );

    await tester.tap(find.text('Normal'));
    await tester.pump();

    for (final tier in FactoryPriority.values) {
      // The anchor stays visible under the popover, so the current tier's
      // word appears twice (anchor and choice) while the others appear once.
      expect(
        find.text(tier.label),
        tier == FactoryPriority.normal ? findsNWidgets(2) : findsOneWidget,
        reason: tier.label,
      );
      expect(find.text(tier.explanation), findsOneWidget, reason: tier.label);
    }

    await tester.tap(find.text('High'));
    await tester.pump();
    expect(picked, [FactoryPriority.high]);
  });

  testWidgets('a compact picker shows the effective tier only', (tester) async {
    final picked = <FactoryPriority>[];
    await pumpKit(
      tester,
      PriorityPickerMenu(
        info: info('urgent'),
        compact: true,
        onSelect: picked.add,
      ),
    );
    expect(find.text('Urgent'), findsOneWidget);
    await tester.tap(find.text('Urgent'));
    await tester.pump();
    await tester.tap(find.text('Low'));
    await tester.pump();
    expect(picked, [FactoryPriority.low]);
  });

  testWidgets('with no callback the picker is a read-only fact', (
    tester,
  ) async {
    await pumpKit(
      tester,
      PriorityPickerMenu(
        info: info(
          'normal',
          effective: 'high',
          donor: 'wo-donor',
          donorTitle: 'Parent',
        ),
        onSelect: null,
      ),
    );
    expect(find.byType(Menu), findsNothing);
    expect(find.text('High · inherited'), findsOneWidget);
  });

  testWidgets('a read-only normal tier is a quiet text fact', (tester) async {
    await pumpKit(
      tester,
      const PriorityPickerMenu(info: PriorityInfo.normal(), onSelect: null),
    );
    expect(find.byType(Menu), findsNothing);
    expect(find.byType(Pill), findsNothing);
    expect(find.text('Normal'), findsOneWidget);
  });

  testWidgets('a narrow picker meets the 44 touch target at text scale 2', (
    tester,
  ) async {
    tester.platformDispatcher.textScaleFactorTestValue = 2;
    addTearDown(tester.platformDispatcher.clearTextScaleFactorTestValue);
    await pumpKit(
      tester,
      SizedBox(
        width: Layout.phone - 32,
        child: PriorityPickerMenu(
          info: info(
            'normal',
            effective: 'urgent',
            donor: 'wo-donor',
            donorTitle: 'A very long donor title that must not overflow',
          ),
          onSelect: (_) {},
        ),
      ),
      width: Layout.phone,
      height: 600,
    );
    expect(tester.takeException(), isNull);
    final size = tester.getSize(find.byType(Btn));
    expect(size.height, greaterThanOrEqualTo(Sizes.touch));
  });

  testWidgets('each priority says its order', (tester) async {
    var opened = false;
    await pumpKit(
      tester,
      PriorityPickerMenu(
        info: info('high'),
        onSelect: (_) {},
        orderOf: (tier) => switch (tier) {
          FactoryPriority.high =>
            'Claude agent, then Ollama Cloud, then Openscale',
          FactoryPriority.normal => 'Openscale, then Ollama Cloud',
          _ => 'On this machine, then Openscale, then Ollama Cloud',
        },
        onOrder: () => opened = true,
      ),
    );
    await tester.tap(find.byType(Btn));
    await tester.pumpAndSettle();
    expect(
      find.text('Claude agent, then Ollama Cloud, then Openscale'),
      findsOneWidget,
    );
    expect(find.text('Openscale, then Ollama Cloud'), findsOneWidget);
    expect(
      find.text('On this machine, then Openscale, then Ollama Cloud'),
      findsOneWidget,
    );
    expect(find.byIcon(Glyphs.checkmark), findsOneWidget);
    final menu = tester.widget<Menu>(find.byType(Menu));
    expect(menu.choices.last.place, isTrue);
    expect(menu.choices.last.name, 'Change the order');
    await tester.tap(find.text('Change the order'));
    expect(opened, isTrue);
  });

  testWidgets('urgent follows high', (tester) async {
    await pumpKit(
      tester,
      PriorityPickerMenu(
        info: info('normal'),
        onSelect: (_) {},
        orderOf: (_) => 'Openscale',
      ),
    );
    await tester.tap(find.byType(Btn));
    await tester.pumpAndSettle();
    expect(find.text('Same list as High, ahead of everything'), findsOneWidget);
  });

  testWidgets('without an order the menu keeps the plain explanations', (
    tester,
  ) async {
    await pumpKit(
      tester,
      PriorityPickerMenu(info: info('normal'), onSelect: (_) {}),
    );
    await tester.tap(find.byType(Btn));
    await tester.pumpAndSettle();
    expect(find.text('Change the order'), findsNothing);
    expect(find.text('Same list as High, ahead of everything'), findsNothing);
  });

  testWidgets('a tier with no order words keeps its own explanation', (
    tester,
  ) async {
    await pumpKit(
      tester,
      PriorityPickerMenu(
        info: info('normal'),
        onSelect: (_) {},
        orderOf: (tier) => tier == FactoryPriority.high ? 'Openscale' : '',
      ),
    );
    await tester.tap(find.byType(Btn));
    await tester.pumpAndSettle();
    expect(find.text('Openscale'), findsOneWidget);
    expect(find.text(FactoryPriority.low.explanation), findsOneWidget);
    expect(find.text(FactoryPriority.normal.explanation), findsOneWidget);
  });

  testWidgets('order words without onOrder offer no Change the order', (
    tester,
  ) async {
    await pumpKit(
      tester,
      PriorityPickerMenu(
        info: info('normal'),
        onSelect: (_) {},
        orderOf: (_) => 'Openscale',
      ),
    );
    await tester.tap(find.byType(Btn));
    await tester.pumpAndSettle();
    expect(find.text('Openscale'), findsWidgets);
    expect(find.text('Change the order'), findsNothing);
  });

  testWidgets('a read-only control offers no order, as its doc says', (
    tester,
  ) async {
    await pumpKit(
      tester,
      PriorityPickerMenu(
        info: info('normal'),
        onSelect: null,
        orderOf: (_) => 'Openscale',
        onOrder: () {},
      ),
    );
    expect(find.byType(Btn), findsNothing);
    expect(find.text('Change the order'), findsNothing);
  });
}
