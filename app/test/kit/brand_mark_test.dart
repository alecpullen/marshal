import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  testWidgets('it is a small square', (tester) async {
    await pumpKit(tester, const Center(child: BrandMark()));
    expect(
      tester.getSize(find.byType(BrandMark)),
      const Size.square(Space.s20),
    );
  });

  testWidgets('the Marshal tab draws the M, tinted by the selection', (
    tester,
  ) async {
    final e = tokens();
    Widget bar(int current) => TabBarBottom(
      current: current,
      onSelect: (_) {},
      tabs: const [
        BottomTab('Now', Glyphs.clock),
        BottomTab.drawn('Marshal', MarshalIcon.draw),
      ],
    );
    MarshalIcon mark() => tester.widget(find.byType(MarshalIcon));

    await pumpKit(tester, bar(0));
    expect(mark().size, Sizes.iconTab);
    expect(mark().color, e.muted);
    await pumpKit(tester, bar(1));
    await tester.pumpAndSettle();
    expect(mark().color, e.accent);
  });

  testWidgets('the slim rail draws the M at the navigation size', (
    tester,
  ) async {
    await pumpKit(
      tester,
      SizedBox(
        height: 400,
        child: NavPanel(
          expanded: false,
          items: [
            NavPanelItem(
              draw: MarshalIcon.draw,
              label: 'Marshal',
              onTap: () {},
            ),
          ],
        ),
      ),
    );
    expect(
      tester.getSize(find.byType(MarshalIcon)),
      const Size.square(Sizes.iconNav),
    );
    expect(hasTip(tester, find.byType(MarshalIcon), 'Marshal'), isTrue);
  });
}
