import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/work_item_model.dart';
import 'package:marshal_app/src/ui/factory/checks_tab.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../model/support.dart';
import '../../support/kit.dart';

/// The Checks tab's review findings (design-system.md §7, R14): each finding
/// keeps its own open panel and its own add result, and a findings list that
/// changes or shrinks never indexes past its end.
void main() {
  WorkItemView view({
    List<String> titles = const ['Name the stage in words', 'A second finding'],
  }) => WorkItemView.of(
    'local',
    factoryItem(
      id: 'item-checks',
      state: 'checking',
      rounds: [
        factoryRound(
          number: 1,
          ci: factoryCI(checks: [factoryCheck(name: 'test')]),
          review: factoryReview(
            number: 1,
            findings: [
              for (final title in titles) factoryFinding(title: title),
            ],
          ),
        ),
      ],
    ),
  );

  Future<({String words, bool ok})> Function(WorkItemFinding, int) toBacklog(
    List<String> added,
  ) => (finding, index) async {
    added.add(finding.title);
    return (words: 'In the backlog', ok: true);
  };

  testWidgets('ChecksTab keeps each finding\'s add note to that finding', (
    tester,
  ) async {
    final added = <String>[];
    await pumpKit(
      tester,
      ChecksTab(item: view(), onAddToBacklog: toBacklog(added)),
      width: 900,
      height: 1800,
    );

    // Open the first finding and send it: its sheet says where it went.
    await tester.tap(find.text('Name the stage in words'));
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(Btn, 'Add to backlog'));
    await tester.pumpAndSettle();
    expect(added, ['Name the stage in words']);
    expect(find.text('In the backlog'), findsOneWidget);

    // The second finding's sheet is its own: no note from the first, and its
    // Add button is offered.
    await tester.tap(find.text('A second finding'));
    await tester.pumpAndSettle();
    expect(find.text('In the backlog'), findsNothing);
    expect(
      tester.widget<Btn>(find.widgetWithText(Btn, 'Add to backlog')).onTap,
      isNotNull,
    );
  });

  testWidgets('ChecksTab survives a findings list that shrinks', (
    tester,
  ) async {
    final added = <String>[];
    await pumpKit(
      tester,
      ChecksTab(item: view(), onAddToBacklog: toBacklog(added)),
      width: 900,
      height: 1800,
    );

    // Open the second finding, then a poll brings a round whose findings list
    // holds only the first: nothing is indexed past the new list's end.
    await tester.tap(find.text('A second finding'));
    await tester.pumpAndSettle();
    await pumpKit(
      tester,
      ChecksTab(
        item: view(titles: const ['Name the stage in words']),
        onAddToBacklog: toBacklog(added),
      ),
      width: 900,
      height: 1800,
    );

    expect(tester.takeException(), isNull);
    expect(find.text('Name the stage in words'), findsOneWidget);
  });
}
