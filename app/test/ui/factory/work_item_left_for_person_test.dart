import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/work_item_model.dart'
    show
        WorkItemView,
        leftForPersonCountWords,
        leftForPersonLabel,
        readyToMergeRowName;
import 'package:marshal_app/src/ui/factory/work_item_screen.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../model/support.dart';
import '../../support/kit.dart';

/// The steps a worker could not do and left for a person (design D4): the item
/// panel lists them under their own heading, and a ready item says in its Ready
/// to merge row how many there are, so nothing is forgotten after the merge.
void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  const three = [
    'Push the release tag (needs a push token)',
    'Run the suite on Fedora (needs a Fedora machine)',
    'Publish the package (needs a registry token)',
  ];

  Future<void> pump(
    WidgetTester tester, {
    required List<String> leftForPerson,
    String state = 'implementing',
  }) => pumpKit(
    tester,
    WorkItemScreen(
      item: WorkItemView.of(
        'local',
        factoryItem(state: state, leftForPerson: leftForPerson),
      ),
      now: now,
      pulls: const [],
    ),
    width: 1000,
    height: 2000,
  );

  Finder heading() => find.byWidgetPredicate(
    (widget) => widget is Label && widget.text == leftForPersonLabel,
  );

  testWidgets('the item panel lists the steps left for a person', (
    tester,
  ) async {
    await pump(tester, leftForPerson: three);

    // The label is drawn in the kit's uppercase, so it is found as the label it
    // is rather than by its text.
    expect(heading(), findsOneWidget);
    for (final step in three) {
      expect(find.text(step), findsOneWidget);
    }
  });

  testWidgets('an item with nothing left for a person draws no heading', (
    tester,
  ) async {
    await pump(tester, leftForPerson: const []);

    expect(heading(), findsNothing);
  });

  testWidgets('a ready item says how many steps are left for a person', (
    tester,
  ) async {
    await pump(tester, leftForPerson: three, state: 'ready');

    // The header chip now says the group's words too, so the ready row is
    // found in the property list.
    expect(
      find.descendant(
        of: find.byType(PropertyList),
        matching: find.text(readyToMergeRowName),
      ),
      findsOneWidget,
    );
    expect(find.text(leftForPersonCountWords(three.length)), findsOneWidget);
  });
}
