import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/work_item_model.dart' show WorkItemView;
import 'package:marshal_app/src/ui/factory/work_item_screen.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../model/support.dart';
import '../../support/kit.dart';

/// A stopped item's page says *Stopped* in red, as the lists and Now do; one
/// that only waits on an answer or an approval keeps *Needs you*.
void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  WorkItemView view({required String kind, String? cause}) => WorkItemView.of(
    'local',
    factoryItem(
      state: 'needs_input',
      stage: 'implement',
      decision: FactoryDecision.fromJson({
        'id': 'decision-1',
        'kind': kind,
        'question': kind == 'question' ? 'Keep the old shim?' : '',
        'reason': 'main moved 3 commits since the plan was approved',
        'effectId': 'effect-1',
        'createdAt': '2026-11-17T11:00:00Z',
      }),
    ),
    status: FactoryItemStatus(
      itemID: 'item-1',
      cause: cause,
      retryNeedsRounds: false,
      unpushed: 0,
      unpushedKnown: false,
      observedAt: now.toIso8601String(),
      waitingSince: now.toIso8601String(),
    ),
  );

  Future<void> pump(WidgetTester tester, WorkItemView item, double width) =>
      pumpKit(
        tester,
        WorkItemScreen(item: item, now: now),
        width: width,
        height: 900,
      );

  Status marker(WidgetTester tester) =>
      tester.widget<StageMarker>(find.byType(StageMarker)).status;

  for (final (layout, width) in [('desktop', 1200.0), ('phone', 390.0)]) {
    testWidgets('a stopped item reads Stopped on a $layout', (tester) async {
      await pump(
        tester,
        view(kind: 'restack_conflict', cause: 'restack_conflict'),
        width,
      );
      expect(find.textContaining('Stopped'), findsWidgets);
      expect(find.textContaining('Needs you'), findsNothing);
      expect(marker(tester), Status.failed);
      expect(
        tester.widget<WhyBlock>(find.byType(WhyBlock)).status,
        Status.failed,
      );
    });

    testWidgets('a question keeps Needs you on a $layout', (tester) async {
      await pump(tester, view(kind: 'question'), width);
      expect(find.textContaining('Needs you'), findsWidgets);
      expect(find.textContaining('Stopped'), findsNothing);
      expect(marker(tester), Status.needsYou);
    });
  }
}
