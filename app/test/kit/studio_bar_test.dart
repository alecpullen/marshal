import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  Widget bar(PageBarData data, {bool expanded = true}) => StudioBar(
    data: data,
    expanded: expanded,
    onToggle: () {},
    brandWidth: expanded ? Layout.sidebarLabelled : Layout.rail,
    onSearch: () {},
    searchShortcut: 'Ctrl K',
    fixed: const Text('fixed'),
  );

  Future<void> pump(WidgetTester tester, Widget child, double width) async {
    await pumpKit(
      tester,
      OverflowBox(
        alignment: Alignment.topLeft,
        minWidth: width,
        maxWidth: width,
        child: child,
      ),
      width: width,
    );
    await tester.pump();
  }

  testWidgets('centres the search and writes the path and facts', (
    tester,
  ) async {
    var back = 0;
    await pump(
      tester,
      bar(
        PageBarData(
          parentLabel: 'Work',
          onParent: () => back++,
          title: 'Restack',
          facts: const [Text('round 1')],
        ),
      ),
      1440,
    );
    expect(find.text('Marshal'), findsOneWidget);
    expect(find.text('round 1'), findsOneWidget);
    await tester.tap(find.text('Work'));
    expect(back, 1);
  });

  testWidgets('a narrow bar drops the facts and makes the search an icon', (
    tester,
  ) async {
    await pump(
      tester,
      bar(
        const PageBarData(
          title: 'Library',
          facts: [Text('a long description that cannot fit beside the title')],
        ),
        expanded: false,
      ),
      800,
    );
    expect(find.textContaining('long description'), findsNothing);
    expect(find.byType(SearchButton), findsNothing);
    expect(find.byTooltip('Search or run a command'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });

  testWidgets('actions that do not fit are offered in a menu', (tester) async {
    var shared = 0;
    await pump(
      tester,
      bar(
        PageBarData(
          title: 'A conversation',
          actions: [
            Btn('Reading', onTap: () {}),
            Btn('Another view', onTap: () {}),
            Btn('Share', onTap: () => shared++),
          ],
        ),
      ),
      1000,
    );
    expect(find.text('Share'), findsNothing);
    await tester.tap(find.byTooltip('More actions'));
    await tester.pump();
    await tester.tap(find.text('Share'));
    expect(shared, 1);
  });
}
