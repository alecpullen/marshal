import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/work_item_model.dart'
    show WorkItemSourceRefresh, WorkItemView;
import 'package:marshal_app/src/ui/factory/plan_tab.dart';

import '../../model/support.dart';
import '../../support/kit.dart';

/// Where a plan and a spec came from (factory-authoring 4 D2): the Plan tab
/// says which file each was read from, and nothing when it was sent as text.
void main() {
  Map<String, Object?> source(String path, String commit) => {
    'ref': 'docs/x',
    'path': path,
    'commit': commit,
    'blob': 'blob-1',
  };

  /// The tab inside the scroll view its host gives it: the work item's page
  /// wraps every tab, so the tab itself lays out from its natural height.
  Future<void> pumpTab(WidgetTester tester, WorkItemView item) =>
      pumpKit(tester, SingleChildScrollView(child: PlanTab(item: item)));

  testWidgets('the plan tab shows where the spec came from', (tester) async {
    final item = factoryItem(
      id: 'item-1',
      state: 'draft',
      planFrom: source('plans/7.md', '1a2b3c4d5e6f7a8b'),
      specFrom: source('docs/spec.md', '9f8e7d6c5b4a3210'),
    );
    await pumpTab(tester, WorkItemView.of('local', item));

    // The short commit is what git prints, and the ref is the branch it was
    // read at, so a person can open the file they approved.
    expect(find.text('From plans/7.md at 1a2b3c4 on docs/x'), findsOneWidget);
    expect(find.text('From docs/spec.md at 9f8e7d6 on docs/x'), findsOneWidget);
  });

  testWidgets('a draft without a source shows no source line', (tester) async {
    final item = factoryItem(id: 'item-1', state: 'draft');
    await pumpTab(tester, WorkItemView.of('local', item));

    // A plan and a spec sent as text are the whole of what was approved, so
    // there is no file to point at.
    expect(find.textContaining('From '), findsNothing);
  });

  testWidgets('refresh sends the update and says what changed', (tester) async {
    var refreshes = 0;
    final item = factoryItem(
      id: 'item-1',
      state: 'draft',
      specFrom: source('docs/spec.md', '9f8e7d6c5b4a3210'),
    );
    await pumpKit(
      tester,
      SingleChildScrollView(
        child: PlanTab(
          item: WorkItemView.of('local', item),
          onRefreshSources: () async {
            refreshes++;
            return const [
              WorkItemSourceRefresh(
                field: 'spec',
                oldCommit: '9f8e7d6c5b4a3210',
                newCommit: '5e6f7a8b1c2d3e4f',
              ),
            ];
          },
        ),
      ),
    );

    // The action names the ref the draft recorded: refreshing reads that
    // branch, not whichever one a person happens to have checked out.
    await tester.tap(find.text('Refresh from docs/x'));
    await tester.pumpAndSettle();

    expect(refreshes, 1);
    // The answer says which field moved and to what, so the person learns
    // whether anything changed without comparing the text by eye.
    expect(find.text('Specification updated to 5e6f7a8'), findsOneWidget);
  });

  testWidgets('a refresh that moved nothing says it is current', (
    tester,
  ) async {
    final item = factoryItem(
      id: 'item-1',
      state: 'draft',
      planFrom: source('plans/7.md', '1a2b3c4d5e6f7a8b'),
    );
    await pumpKit(
      tester,
      SingleChildScrollView(
        child: PlanTab(
          item: WorkItemView.of('local', item),
          onRefreshSources: () async => const [],
        ),
      ),
    );

    await tester.tap(find.text('Refresh from docs/x'));
    await tester.pumpAndSettle();

    // Nothing was written: the bridge compared every recorded file and found
    // each one unchanged, and the tab says so rather than claiming an update.
    expect(find.text('Already current'), findsOneWidget);
  });

  testWidgets('an approved item offers no refresh', (tester) async {
    final item = factoryItem(
      id: 'item-1',
      state: 'implementing',
      planFrom: source('plans/7.md', '1a2b3c4d5e6f7a8b'),
    );
    await pumpKit(
      tester,
      SingleChildScrollView(
        child: PlanTab(
          item: WorkItemView.of('local', item),
          onRefreshSources: () async => const [],
        ),
      ),
    );

    // The approved bytes are what the worker was given: re-reading the file
    // would rewrite the plan the person approved.
    expect(find.textContaining('Refresh from'), findsNothing);
  });
}
