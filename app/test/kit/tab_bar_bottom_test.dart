import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  final e = tokens();

  const tabs = [
    BottomTab('Now', Glyphs.clock, badge: 3),
    BottomTab('Work', Glyphs.line_horizontal_3),
    BottomTab('PRs', Glyphs.arrow_branch),
    BottomTab('Agents', Glyphs.text_bubble),
    BottomTab('More', Glyphs.ellipsis),
  ];

  testWidgets('marks the current tab and calls onSelect', (tester) async {
    var selected = -1;
    await pumpKit(
      tester,
      SizedBox(
        width: 390,
        child: TabBarBottom(
          tabs: tabs,
          current: 0,
          onSelect: (i) => selected = i,
        ),
      ),
    );
    expect(tester.widget<Icon>(find.byIcon(Glyphs.clock)).color, e.accent);
    expect(
      tester.widget<Icon>(find.byIcon(Glyphs.line_horizontal_3)).color,
      e.muted,
    );
    await tester.tap(find.text('Work'));
    expect(selected, 1);
  });

  testWidgets('a badge shows its count', (tester) async {
    await pumpKit(
      tester,
      SizedBox(
        width: 390,
        child: TabBarBottom(tabs: tabs, current: 0, onSelect: (i) {}),
      ),
    );
    expect(find.text('3'), findsOneWidget);
  });
}
