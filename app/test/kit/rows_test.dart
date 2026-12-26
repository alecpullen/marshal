import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  final e = tokens();

  Widget rows(List<RowItem> items) => SizedBox(width: 600, child: Rows(items));

  testWidgets(
    'name, description and value in one flush box, hairlines between',
    (tester) async {
      await pumpKit(
        tester,
        rows(const [
          RowItem(name: 'Hosts', description: 'Where work runs', value: '3'),
          RowItem(name: 'Network', description: 'What agents may reach'),
          RowItem(name: 'Secrets', description: 'Kept out of containers'),
        ]),
      );
      expect(find.byType(Box), findsOneWidget);
      expect(find.byType(Hairline), findsNWidgets(2));
      expect(styleOf(tester, 'Hosts').fontWeight, e.bodyStrong.fontWeight);
      expect(styleOf(tester, 'Where work runs').color, e.muted);
      expect(styleOf(tester, '3').color, e.muted);
    },
  );

  testWidgets('the value and the chevron sit at the row’s right edge', (
    tester,
  ) async {
    await pumpKit(
      tester,
      rows([
        RowItem(
          name: 'Hosts',
          description: 'Where work runs',
          value: '3 of 8 slots',
          onTap: () {},
        ),
      ]),
    );
    final row = tester.getRect(find.byType(Rows));
    final value = tester.getRect(find.text('3 of 8 slots'));
    final chevron = tester.getRect(find.byIcon(Glyphs.chevron_right));
    // The chevron ends at the row's right inset; the value sits beside it
    // with the row's gap between them. The name is the row's only flexible
    // child, so nothing is left blank after the chevron.
    expect(
      chevron.right,
      moreOrLessEquals(row.right - Space.s16, epsilon: 1.5),
    );
    expect(
      chevron.left - value.right,
      moreOrLessEquals(Space.s8, epsilon: 0.5),
    );
  });

  testWidgets('a spark row does not overflow at a very narrow width', (
    tester,
  ) async {
    await pumpKit(
      tester,
      SizedBox(
        width: 240,
        child: Rows([
          RowItem(
            name: 'Watch',
            description: 'Samples today',
            value: '128 of 200',
            spark: const RowSpark([1, 2, 3, 2, 4], label: 'Samples'),
            onTap: () {},
          ),
        ]),
      ),
    );
    expect(tester.takeException(), isNull);
    expect(find.text('128 of 200'), findsOneWidget);
  });

  testWidgets('a row that opens has a chevron and takes a tap', (tester) async {
    var opened = 0;
    await pumpKit(
      tester,
      rows([
        RowItem(
          name: 'Hosts',
          description: 'Where work runs',
          onTap: () => opened++,
        ),
        const RowItem(name: 'Usage', description: 'Cost and tokens'),
      ]),
    );
    expect(find.byIcon(Glyphs.chevron_right), findsOneWidget);
    await tester.tap(find.text('Hosts'));
    expect(opened, 1);

    await hover(tester, find.text('Hosts'));
    final fill = tester
        .widgetList<Container>(
          find.ancestor(
            of: find.text('Hosts'),
            matching: find.byType(Container),
          ),
        )
        .map((c) => c.color)
        .whereType<Color>();
    expect(fill, contains(e.hover));
  });

  testWidgets('a planned row is the planned state: disabled, saying so', (
    tester,
  ) async {
    await pumpKit(
      tester,
      rows(const [
        RowItem(name: 'This Mac', description: 'Desktop notifications'),
        RowItem.planned(name: 'Signal', description: 'Not available yet'),
      ]),
    );
    expect(find.byType(StateMessage), findsOneWidget);
    expect(find.text('Planned'), findsOneWidget);
    expect(styleOf(tester, 'Signal').color, e.muted);
  });

  testWidgets('a mono row sets a path in mono, and a selected row is filled', (
    tester,
  ) async {
    await pumpKit(
      tester,
      rows(const [
        RowItem(
          name: 'internal/viewmodel/index.json',
          description: 'Changed by this thread',
          value: '+0 −9',
          mono: true,
          selected: true,
        ),
        RowItem(
          name: 'internal/repo/symbols_test.go',
          description: 'Changed by this thread',
          value: '+3 −11',
          mono: true,
        ),
      ]),
    );
    expect(
      styleOf(tester, 'internal/viewmodel/index.json').fontFamily,
      Ember.monoFamily,
    );
    final fills = [
      for (final c in tester.widgetList<Container>(
        find.descendant(
          of: find.byType(Rows),
          matching: find.byType(Container),
        ),
      ))
        c.color,
    ];
    expect(fills, contains(e.selected));
  });

  testWidgets('a control is drawn at the right end', (tester) async {
    var changed = false;
    await pumpKit(
      tester,
      SizedBox(
        width: 390,
        child: Rows([
          RowItem(
            name: 'Look at the screens Argos took',
            description: 'Check changed screens for clear faults',
            control: Toggle(
              value: false,
              tooltip: 'Look at the screens Argos took',
              onChanged: (v) => changed = v,
            ),
          ),
        ]),
      ),
      width: 390,
    );
    final row = tester.getRect(find.byType(Rows));
    final name = tester.getRect(find.text('Look at the screens Argos took'));
    final toggle = tester.getRect(find.byType(Toggle));
    expect(toggle.left, greaterThan(name.left));
    expect(
      row.right - toggle.right,
      lessThanOrEqualTo(Space.s16 + Sizes.border),
    );
    await tester.tap(find.byType(Toggle));
    expect(changed, isTrue);
  });
}
