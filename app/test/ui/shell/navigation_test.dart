import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/settings/settings_place.dart';
import 'package:marshal_app/src/ui/shell/placeholder.dart';
import 'package:marshal_app/src/ui/shell/shell.dart';
import 'package:marshal_app/src/ui/shell/sidebar.dart';

import '../../support/screens.dart' show shellHosts, shellNavFor, shellNow;

/// The one navigation panel (design-system.md, Navigation): slim or expanded,
/// for the app's places and for Settings' sections alike, and a drawer below
/// `Layout.narrow`.
void main() {
  Widget shellAt(Place place, {bool expanded = false, List<Place>? opened}) {
    final nav = shellNavFor(place);
    return EmberApp(
      brightness: Brightness.light,
      home: Shell(
        nav: nav,
        hosts: shellHosts,
        place: place,
        now: shellNow,
        initiallyExpanded: expanded,
        onSelect: (place) => opened?.add(place),
        onLeaveSettings: () => opened?.add(const Place.floor()),
        content: (_) => plannedPlace(place, nav),
      ),
    );
  }

  Future<void> window(WidgetTester tester, double width) async {
    tester.view.physicalSize = Size(width, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
  }

  /// The places the slim rail offered, with the words each is called.
  final destinations = {
    Glyphs.square_grid_2x2: 'Factory floor',
    Glyphs.arrow_merge: 'Pull requests',
    Glyphs.bolt: 'Automations',
    Glyphs.book: 'Library',
    Glyphs.gear: 'Settings',
  };

  /// The panel's trailing edge, drawn only while it is docked beside a page.
  Finder edge() => find.descendant(
    of: find.byType(NavPanel),
    matching: find.byWidgetPredicate(
      (widget) => widget is SizedBox && widget.width == Sizes.border,
    ),
  );

  Finder inPanel(Finder finder) =>
      find.descendant(of: find.byType(NavPanel), matching: finder);

  testWidgets('the toggle moves one panel between slim and expanded', (
    tester,
  ) async {
    await window(tester, 1440);
    await tester.pumpWidget(shellAt(const Place.floor()));

    expect(find.byType(NavPanel), findsOneWidget);
    expect(tester.getSize(find.byType(NavPanel)).width, Layout.rail);
    expect(edge(), findsOneWidget);

    await tester.tap(find.byTooltip('Expand the navigation'));
    await tester.pump();
    // In place: still the one panel, wider, and no icon column beside it.
    expect(find.byType(NavPanel), findsOneWidget);
    expect(tester.getSize(find.byType(NavPanel)).width, Layout.sidebarLabelled);
    expect(tester.getTopLeft(find.byType(NavPanel)).dx, 0);
    for (final icon in destinations.keys) {
      // The panel's own icon: the bar's tray carries the tray icon too.
      expect(inPanel(find.byIcon(icon)), findsOneWidget, reason: '$icon once');
    }

    await tester.tap(find.byTooltip('Collapse the navigation'));
    await tester.pump();
    expect(find.byType(NavPanel), findsOneWidget);
    expect(tester.getSize(find.byType(NavPanel)).width, Layout.rail);
    expect(find.text('Projects'), findsNothing);
  });

  testWidgets('every rail destination is in the expanded panel, labelled', (
    tester,
  ) async {
    await window(tester, 1440);
    final opened = <Place>[];
    await tester.pumpWidget(
      shellAt(const Place.floor(), expanded: true, opened: opened),
    );

    for (final MapEntry(key: icon, value: label) in destinations.entries) {
      expect(inPanel(find.text(label)), findsOneWidget, reason: label);
      expect(inPanel(find.byIcon(icon)), findsOneWidget, reason: label);
    }
    // The places the sidebar always had, and the foot, are there too. Marshal
    // is the workspace name as well as the place, so it is drawn twice.
    expect(inPanel(find.text('Marshal')), findsNWidgets(2));
    for (final label in ['Now', 'Open Fleet in TUI']) {
      expect(inPanel(find.text(label)), findsOneWidget, reason: label);
    }
    // Counts survive the move: Now carries the queue, and a pull request
    // its ready count.
    expect(inPanel(find.text('3')), findsOneWidget);
    expect(inPanel(find.text('1')), findsOneWidget);
    // The workspace name, search and tree come in the labelled sidebar: the
    // name and search above the places, Projects below them.
    expect(find.text('Marshal'), findsNWidgets(2));
    expect(find.byType(Field), findsOneWidget);
    expect(find.text('Projects'), findsOneWidget);
    expect(
      tester.getTopLeft(find.text('Projects')).dy,
      greaterThan(tester.getBottomLeft(find.text('Now')).dy),
    );

    await tester.tap(find.text('Library'));
    await tester.pump();
    expect(opened, [const Place(PlaceKind.library)]);
  });

  testWidgets('the active place is highlighted slim and expanded', (
    tester,
  ) async {
    await window(tester, 1440);
    final e = Ember.resolve(Brightness.light);
    await tester.pumpWidget(shellAt(const Place(PlaceKind.pulls)));
    expect(
      tester.widget<Icon>(find.byIcon(Glyphs.arrow_merge)).color,
      e.accent,
    );
    // The panel's own Factory floor icon: the bar carries none of its own.
    expect(
      tester.widget<Icon>(inPanel(find.byIcon(Glyphs.square_grid_2x2))).color,
      e.muted,
    );

    await tester.tap(find.byTooltip('Expand the navigation'));
    await tester.pump();
    final selected = [
      for (final row in tester.widgetList<NavRow>(find.byType(NavRow)))
        if (row.selected) row.label,
    ];
    expect(selected, ['Pull requests']);
    expect(
      tester.widget<Icon>(find.byIcon(Glyphs.arrow_merge)).color,
      e.accent,
    );
  });

  for (final expanded in [false, true]) {
    testWidgets(
      'Settings shares the panel, ${expanded ? 'expanded' : 'slim'}',
      (tester) async {
        await window(tester, 1440);
        final opened = <Place>[];
        await tester.pumpWidget(
          shellAt(
            const Place(PlaceKind.settings, section: 'models'),
            expanded: expanded,
            opened: opened,
          ),
        );

        // Settings opens expanded; the person may still collapse it there.
        if (!expanded) {
          await tester.tap(find.byTooltip('Collapse the navigation'));
          await tester.pump();
        }
        expect(find.byType(NavPanel), findsOneWidget);
        expect(find.byType(Sidebar), findsOneWidget);
        expect(
          tester.getSize(find.byType(NavPanel)).width,
          expanded ? Layout.sidebarLabelled : Layout.rail,
        );
        for (final kind in SettingsSectionKind.values) {
          if (expanded) {
            expect(inPanel(find.text(kind.label)), findsOneWidget);
          } else {
            expect(find.byTooltip(kind.label), findsOneWidget);
          }
        }
        // A way back out is the first row of the panel.
        await tester.tap(expanded ? find.text('Back') : find.byTooltip('Back'));
        await tester.pump();
        expect(opened, [const Place.floor()]);
      },
    );
  }

  testWidgets('entering Settings expands the panel on a wide window', (
    tester,
  ) async {
    await window(tester, 1440);
    await tester.pumpWidget(shellAt(const Place.floor()));
    expect(tester.getSize(find.byType(NavPanel)).width, Layout.rail);

    await tester.pumpWidget(
      shellAt(const Place(PlaceKind.settings, section: 'models')),
    );
    await tester.pump();
    expect(tester.getSize(find.byType(NavPanel)).width, Layout.sidebarLabelled);
    expect(inPanel(find.text('Agents')), findsOneWidget);

    // Moving between sections keeps the person's choice.
    await tester.tap(find.byTooltip('Collapse the navigation'));
    await tester.pump();
    await tester.pumpWidget(
      shellAt(const Place(PlaceKind.settings, section: 'agents')),
    );
    await tester.pump();
    expect(tester.getSize(find.byType(NavPanel)).width, Layout.rail);
  });

  testWidgets('a narrow window keeps its drawer closed on entering Settings', (
    tester,
  ) async {
    await window(tester, 390);
    await tester.pumpWidget(shellAt(const Place.floor()));
    await tester.pumpWidget(
      shellAt(const Place(PlaceKind.settings, section: 'models')),
    );
    await tester.pump();
    expect(find.byType(NavPanel), findsNothing);
  });

  testWidgets('Settings rows have the main panel\'s metrics', (tester) async {
    await window(tester, 1440);
    await tester.pumpWidget(shellAt(const Place.floor(), expanded: true));
    final main = tester.getRect(find.widgetWithText(NavRow, 'Now'));
    final mainPanel = tester.getRect(find.byType(NavPanel));
    final mainIcon = tester.getCenter(find.byIcon(Glyphs.clock));

    await tester.pumpWidget(
      shellAt(
        const Place(PlaceKind.settings, section: 'models'),
        expanded: true,
      ),
    );
    final settings = tester.getRect(find.widgetWithText(NavRow, 'Agents'));
    expect(tester.getRect(find.byType(NavPanel)), mainPanel);
    expect(settings.size, main.size);
    expect(settings.left, main.left);
    // The selected section is filled as the selected place is.
    final selected = tester.widget<NavRow>(
      find.widgetWithText(NavRow, 'Models and routing'),
    );
    expect(selected.selected, isTrue);
    // And its icons sit on the same line as the places' icons.
    expect(
      tester.getCenter(find.byIcon(Glyphs.slider_horizontal_3)).dx,
      mainIcon.dx,
    );
  });

  testWidgets('the narrow layout uses the panel as a drawer', (tester) async {
    await window(tester, 390);
    await tester.pumpWidget(shellAt(const Place.floor()));

    // Closed: the page has the window, and no panel is drawn.
    expect(find.byType(NavPanel), findsNothing);

    await tester.tap(find.byTooltip('Projects and threads'));
    await tester.pump();
    // Open: the same panel, expanded, filling the page beneath the app bar,
    // with no toggle of its own and no hairline beside it.
    expect(find.byType(NavPanel), findsOneWidget);
    expect(tester.getSize(find.byType(NavPanel)).width, 390);
    expect(
      tester.getTopLeft(find.byType(NavPanel)).dy,
      greaterThanOrEqualTo(Sizes.touch),
    );
    expect(find.byTooltip('Collapse the navigation'), findsNothing);
    expect(find.byTooltip('Expand the navigation'), findsNothing);
    expect(edge(), findsNothing);
    expect(inPanel(find.text('Library')), findsOneWidget);

    await tester.tap(find.byTooltip('Close the navigation'));
    await tester.pump();
    expect(find.byType(NavPanel), findsNothing);
  });

  testWidgets('Settings is the drawer on a phone', (tester) async {
    await window(tester, 390);
    await tester.pumpWidget(
      shellAt(const Place(PlaceKind.settings, section: 'general')),
    );
    // Closed, no panel takes any of the page's width: the page is the window.
    expect(find.byType(NavPanel), findsNothing);
    expect(
      tester.getSize(find.byType(StateMessage).first).width,
      lessThanOrEqualTo(390),
    );

    await tester.tap(find.byTooltip('Projects and threads'));
    await tester.pump();
    expect(tester.getSize(find.byType(NavPanel)).width, 390);
    expect(inPanel(find.text('Back')), findsOneWidget);
    expect(inPanel(find.text('General')), findsOneWidget);
  });
}
