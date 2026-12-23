import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  testWidgets('it names the search and its key, and opens on a press', (
    tester,
  ) async {
    var opened = 0;
    await pumpKit(
      tester,
      SearchButton(
        label: 'Search or run a command',
        shortcut: '⌘K',
        onTap: () => opened++,
      ),
    );
    expect(find.text('⌘K'), findsOneWidget);
    await tester.tap(find.text('Search or run a command'));
    expect(opened, 1);
  });
}
