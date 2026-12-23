import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  Widget page(PageBarController controller, Object key, String? title) =>
      PageBarScope(
        controller: controller,
        page: key,
        child: title == null
            ? const SizedBox.shrink()
            : PageBarEntry(PageBarData(title: title)),
      );

  testWidgets('a page is heard after the frame, under its own key only', (
    tester,
  ) async {
    final controller = PageBarController();
    addTearDown(controller.dispose);
    var told = 0;
    controller.addListener(() => told++);

    await pumpKit(tester, page(controller, 'now', 'Now'));
    await tester.pump();
    expect(told, greaterThan(0));
    expect(controller.dataFor('now')?.title, 'Now');
    expect(controller.dataFor('work'), isNull);

    await pumpKit(tester, page(controller, 'now', null));
    expect(controller.dataFor('now'), isNull);
  });

  testWidgets('a muted page says nothing', (tester) async {
    final controller = PageBarController();
    addTearDown(controller.dispose);
    await pumpKit(
      tester,
      PageBarScope(
        controller: controller,
        page: 'work',
        child: const PageBarScope.muted(
          child: PageBarEntry(PageBarData(title: 'Inner')),
        ),
      ),
    );
    expect(controller.dataFor('work'), isNull);
  });
}
