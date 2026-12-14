import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/work_item_model.dart' show WorkItemView;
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
}
