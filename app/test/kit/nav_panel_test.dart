import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import 'package:marshal_app/src/ui/kit/press.dart';

import '../support/kit.dart';

void main() {
  final e = tokens();

  NavPanelItem item(
    IconData icon,
    String label, {
    bool active = false,
    int? count,
    Status tone = Status.needsYou,
    VoidCallback? onTap,
  }) => NavPanelItem(
    icon: icon,
    label: label,
    active: active,
    count: count,
    countTone: tone,
    onTap: onTap ?? () {},
  );

  List<NavPanelItem> places({VoidCallback? onTap}) => [
    item(Glyphs.square_grid_2x2, 'Factory floor', active: true, onTap: onTap),
    item(Glyphs.tray, 'Needs you', count: 3),
    item(Glyphs.arrow_merge, 'Pull requests', count: 0, tone: Status.ready),
    item(Glyphs.gear, 'Settings'),
  ];

  Widget panel({bool expanded = true, VoidCallback? onToggle}) => SizedBox(
    height: 480,
    child: NavPanel(
      expanded: expanded,
      onToggle: onToggle ?? () {},
      items: places(),
    ),
  );

  testWidgets('collapsed it is the slim rail: icons, tips, no labels', (
    tester,
  ) async {
    await pumpKit(tester, panel(expanded: false));

    expect(tester.getSize(find.byType(NavPanel)).width, Layout.rail);
    expect(find.text('Factory floor'), findsNothing);
    expect(find.text('Needs you'), findsNothing);
    for (final (icon, tip) in [
      (Glyphs.square_grid_2x2, 'Factory floor'),
      (Glyphs.tray, 'Needs you'),
      (Glyphs.arrow_merge, 'Pull requests'),
      (Glyphs.gear, 'Settings'),
      (Glyphs.sidebar_left, 'Expand the navigation'),
    ]) {
      expect(find.byIcon(icon), findsOneWidget);
      expect(hasTip(tester, find.byIcon(icon), tip), isTrue, reason: tip);
    }
  });

  testWidgets('expanded it is one wider column with every label once', (
    tester,
  ) async {
    await pumpKit(tester, panel());

    expect(tester.getSize(find.byType(NavPanel)).width, Layout.sidebarLabelled);
    for (final label in [
      'Factory floor',
      'Needs you',
      'Pull requests',
      'Settings',
    ]) {
      expect(find.text(label), findsOneWidget);
    }
    // One column: each icon is drawn once, not once in a rail and once beside
    // it.
    for (final icon in [
      Glyphs.square_grid_2x2,
      Glyphs.tray,
      Glyphs.arrow_merge,
      Glyphs.gear,
      Glyphs.sidebar_left,
    ]) {
      expect(find.byIcon(icon), findsOneWidget);
    }
    expect(find.byType(NavPanel), findsOneWidget);
    expect(
      hasTip(
        tester,
        find.byIcon(Glyphs.sidebar_left),
        'Collapse the navigation',
      ),
      isTrue,
    );
  });

  testWidgets('the toggle changes the state and asks the caller', (
    tester,
  ) async {
    var toggled = 0;
    await pumpKit(tester, panel(onToggle: () => toggled++));

    await tester.tap(find.byIcon(Glyphs.sidebar_left));
    expect(toggled, 1);
  });

  testWidgets('an icon stays where it is when the panel expands', (
    tester,
  ) async {
    await pumpKit(tester, panel(expanded: false));
    final collapsed = {
      for (final icon in [
        Glyphs.square_grid_2x2,
        Glyphs.gear,
        Glyphs.sidebar_left,
      ])
        icon: tester.getCenter(find.byIcon(icon)),
    };

    await pumpKit(tester, panel());
    for (final MapEntry(key: icon, value: before) in collapsed.entries) {
      final after = tester.getCenter(find.byIcon(icon));
      expect((after.dx - before.dx).abs(), lessThanOrEqualTo(1));
    }
    // Rows keep their order and height too: the toggle moves nothing down.
    expect(
      tester.getCenter(find.byIcon(Glyphs.gear)).dy,
      collapsed[Glyphs.gear]!.dy,
    );
  });

  testWidgets('the active item is highlighted in both states', (tester) async {
    await pumpKit(tester, panel(expanded: false));
    expect(
      tester.widget<Icon>(find.byIcon(Glyphs.square_grid_2x2)).color,
      e.accent,
    );
    expect(tester.widget<Icon>(find.byIcon(Glyphs.tray)).color, e.muted);
    expect(
      decorationsUnder(
        tester,
        find.ancestor(
          of: find.byIcon(Glyphs.square_grid_2x2),
          matching: find.byType(Press),
        ),
      ).any((decoration) => decoration.color == e.selected),
      isTrue,
    );

    await pumpKit(tester, panel());
    expect(
      tester.widget<Icon>(find.byIcon(Glyphs.square_grid_2x2)).color,
      e.accent,
    );
    final rows = tester.widgetList<NavRow>(find.byType(NavRow)).toList();
    expect(
      [
        for (final row in rows)
          if (row.selected) row.label,
      ],
      ['Factory floor'],
    );
  });

  testWidgets('a count is a badge in either state', (tester) async {
    // The labelled sidebar carries its count as a badge in the item's tone,
    // slim or expanded (Studio redesign D5): Now's needs-you count is warn.
    await pumpKit(tester, panel(expanded: false));
    expect(find.text('3'), findsOneWidget);
    expect(find.text('0'), findsNothing);
    expect(styleOf(tester, '3'), e.monoSmall.tint(e.onAccent));

    await pumpKit(tester, panel());
    expect(find.text('3'), findsOneWidget);
    expect(find.text('0'), findsNothing);
    expect(styleOf(tester, '3'), e.monoSmall.tint(e.onAccent));
  });

  testWidgets('tapping an item invokes it in either state', (tester) async {
    var taps = 0;
    for (final expanded in [false, true]) {
      await pumpKit(
        tester,
        SizedBox(
          height: 480,
          child: NavPanel(
            expanded: expanded,
            onToggle: () {},
            items: places(onTap: () => taps++),
          ),
        ),
      );
      await tester.tap(find.byIcon(Glyphs.square_grid_2x2));
    }
    expect(taps, 2);
  });

  testWidgets('the header and body are drawn only when expanded', (
    tester,
  ) async {
    Widget withBody(bool expanded) => SizedBox(
      height: 480,
      child: NavPanel(
        expanded: expanded,
        onToggle: () {},
        items: places(),
        header: const Text('header'),
        body: const [Text('body')],
        footer: [item(Glyphs.chevron_right_square, 'Open Fleet in TUI')],
      ),
    );
    await pumpKit(tester, withBody(false));
    expect(find.text('header'), findsNothing);
    expect(find.text('body'), findsNothing);
    expect(find.byIcon(Glyphs.chevron_right_square), findsOneWidget);
    expect(find.text('Open Fleet in TUI'), findsNothing);

    await pumpKit(tester, withBody(true));
    expect(find.text('header'), findsOneWidget);
    expect(find.text('body'), findsOneWidget);
    expect(find.text('Open Fleet in TUI'), findsOneWidget);
  });

  testWidgets('sections and places share one metric', (tester) async {
    final sections = [
      item(Glyphs.slider_horizontal_3, 'General', active: true),
      item(Glyphs.link, 'Connections'),
    ];
    await pumpKit(
      tester,
      Row(
        children: [
          SizedBox(
            height: 480,
            child: NavPanel(onToggle: () {}, items: places()),
          ),
          SizedBox(
            height: 480,
            child: NavPanel(
              onToggle: () {},
              back: item(Glyphs.chevron_left, 'Back'),
              heading: 'Settings',
              items: sections,
            ),
          ),
        ],
      ),
    );
    final panels = find.byType(NavPanel);
    expect(tester.getSize(panels.at(0)), tester.getSize(panels.at(1)));
    final placeRow = tester.getRect(find.widgetWithText(NavRow, 'Needs you'));
    final sectionRow = tester.getRect(
      find.widgetWithText(NavRow, 'Connections'),
    );
    expect(sectionRow.height, placeRow.height);
    expect(sectionRow.width, placeRow.width);
    expect(
      sectionRow.left - tester.getTopLeft(panels.at(1)).dx,
      placeRow.left - tester.getTopLeft(panels.at(0)).dx,
    );
    expect(find.text('Back'), findsOneWidget);
    expect(
      find.descendant(of: panels.at(1), matching: find.text('Settings')),
      findsOneWidget,
    );
  });

  testWidgets('without a toggle the panel fills its parent', (tester) async {
    await pumpKit(
      tester,
      SizedBox(
        width: 360,
        height: 480,
        child: NavPanel(docked: false, items: places()),
      ),
    );
    expect(tester.getSize(find.byType(NavPanel)).width, 360);
    expect(find.byIcon(Glyphs.sidebar_left), findsNothing);
    expect(find.text('Factory floor'), findsOneWidget);
  });
}
