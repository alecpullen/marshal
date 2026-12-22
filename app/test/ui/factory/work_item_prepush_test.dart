import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/work_item_model.dart' show WorkItemView;
import 'package:marshal_app/src/ui/factory/work_item_screen.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../model/support.dart';
import '../../support/kit.dart';

/// The pre-push check on a work item's Settings (design C4): the Studio shows
/// what the project configured and offers nothing that writes it, because the
/// setting belongs to the approved configuration rather than to one item.
void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  Future<void> pump(WidgetTester tester, FactoryItem subject) async {
    await pumpKit(
      tester,
      WorkItemScreen(
        item: WorkItemView.of('local', subject),
        now: now,
        pulls: const [],
      ),
      width: 1000,
      height: 2000,
    );
    // The Settings live in the Plan tab, which the item opens at only behind
    // its Overview (D11).
    await tester.tap(
      find.descendant(of: find.byType(Tabs), matching: find.text('Plan')),
    );
    await tester.pump();
  }

  testWidgets('the configured check is shown read-only with its bound', (
    tester,
  ) async {
    await pump(
      tester,
      factoryItem(
        prePushCheck: {
          'command': ['scripts/ci/prepush.sh'],
          'timeoutSeconds': 600,
        },
      ),
    );
    expect(find.text('Pre-push check'), findsOneWidget);
    expect(find.text('scripts/ci/prepush.sh · 600s timeout'), findsOneWidget);
    // Read-only: the settings rows carry no control that would write it.
    expect(find.byType(EditableText), findsNothing);
  });

  testWidgets('a project that names no check says so', (tester) async {
    await pump(tester, factoryItem());
    expect(find.text('Pre-push check'), findsOneWidget);
    expect(find.text('None'), findsOneWidget);
  });

  testWidgets('a check with no stated bound shows only its command', (
    tester,
  ) async {
    await pump(
      tester,
      factoryItem(
        prePushCheck: {
          'command': ['scripts/ci/prepush.sh'],
        },
      ),
    );
    expect(find.text('scripts/ci/prepush.sh'), findsOneWidget);
  });
}
