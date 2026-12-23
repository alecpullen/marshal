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
}
