import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  final e = tokens();

  testWidgets('active item uses accent and inactive uses muted', (
    tester,
  ) async {
    await pumpKit(
      tester,
      Rail(
        items: [
          RailItem(
            icon: Glyphs.square_grid_2x2,
            tooltip: 'Factory floor',
            active: true,
            onTap: () {},
          ),
          RailItem(
            icon: Glyphs.tray,
            tooltip: 'Needs you',
            active: false,
            onTap: () {},
          ),
        ],
      ),
    );

    final icons = tester.widgetList<Icon>(find.byType(Icon)).toList();
    expect(icons, hasLength(2));
    expect(icons[0].color, e.accent);
    expect(icons[1].color, e.muted);
  });

  testWidgets('count badge renders when count > 0 and hides when 0 or null', (
    tester,
  ) async {
    await pumpKit(
      tester,
      Rail(
        items: [
          RailItem(
            icon: Glyphs.tray,
            tooltip: 'Needs you',
            count: 3,
            countTone: Status.needsYou,
            onTap: () {},
          ),
          RailItem(
            icon: Glyphs.arrow_branch,
            tooltip: 'Pull requests',
            count: 0,
            onTap: () {},
          ),
          RailItem(
            icon: Glyphs.gear,
            tooltip: 'Settings',
            count: null,
            onTap: () {},
          ),
        ],
      ),
    );

    expect(find.text('3'), findsOneWidget);
    expect(find.text('0'), findsNothing);
    expect(styleOf(tester, '3'), e.monoSmall.tint(e.onAccent));
  });

  testWidgets(
    'every item and footer item has a Tip and tapping invokes onTap',
    (tester) async {
      var tappedItem = 0;
      var tappedFooter = 0;
      await pumpKit(
        tester,
        Rail(
          items: [
            RailItem(
              icon: Glyphs.square_grid_2x2,
              tooltip: 'Factory floor',
              onTap: () => tappedItem++,
            ),
          ],
          footer: [
            RailItem(
              icon: Glyphs.chevron_right,
              tooltip: 'Open in TUI',
              onTap: () => tappedFooter++,
            ),
          ],
        ),
      );

      expect(
        hasTip(tester, find.byIcon(Glyphs.square_grid_2x2), 'Factory floor'),
        isTrue,
      );
      expect(
        hasTip(tester, find.byIcon(Glyphs.chevron_right), 'Open in TUI'),
        isTrue,
      );

      await tester.tap(find.byIcon(Glyphs.square_grid_2x2));
      await tester.tap(find.byIcon(Glyphs.chevron_right));
      expect(tappedItem, 1);
      expect(tappedFooter, 1);
    },
  );
}
