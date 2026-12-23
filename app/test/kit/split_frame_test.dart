import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  test('it fits a medium window less the rail', () {
    expect(SplitFrame.fits(Layout.medium - Layout.rail - Sizes.border), isTrue);
    expect(SplitFrame.fits(Layout.narrow), isFalse);
  });

  testWidgets('the list is its column and the page is never a phone\'s', (
    tester,
  ) async {
    double? page;
    await pumpKit(
      tester,
      SplitFrame(
        list: const SizedBox.expand(key: ValueKey('list')),
        page: Builder(
          builder: (context) {
            page = MediaQuery.sizeOf(context).width;
            return const SizedBox.expand();
          },
        ),
      ),
      width: 800,
      height: 600,
    );
    expect(
      tester.getSize(find.byKey(const ValueKey('list'))).width,
      Layout.workList,
    );
    expect(page, Layout.narrow);
  });

  testWidgets('a list header says its name and how many', (tester) async {
    await pumpKit(tester, const ListHeader(title: 'Work', count: 5));
    expect(find.text('Work'), findsOneWidget);
    expect(find.text('5'), findsOneWidget);
  });
}
