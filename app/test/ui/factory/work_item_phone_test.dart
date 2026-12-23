import 'package:flutter/rendering.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../support/kit.dart';
import '../../support/screens.dart';

/// The work item's page on a phone (Studio redesign D18).
void main() {
  Future<void> pump(WidgetTester tester, String name) async {
    tester.view.physicalSize = const Size(390, 844);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: screens.firstWhere((s) => s.name == name).ready(),
      ),
    );
  }

  testWidgets('the action bar holds primary and secondary, the primary wider, '
      'and the rest is under more', (tester) async {
    await pump(tester, 'work item · a recovery at a restack');

    final bar = tester.widget<ActionBar>(find.byType(ActionBar));
    expect(bar.actions, hasLength(2));
    expect(bar.actions.last.primary, isTrue);
    // The secondary is as wide as its label, which is read in full.
    final label = tester.renderObject<RenderParagraph>(
      find.text(bar.actions.first.label),
    );
    expect(label.didExceedMaxLines, isFalse);
    // Why comes before the plan, in one column.
    expect(
      tester.getTopLeft(find.text('Why it stopped')).dy,
      lessThan(tester.getTopLeft(find.text('Plan').last).dy),
    );
    // The tabs stay on one row.
    expect(
      tester.getTopLeft(find.text('Plan').first).dy,
      tester.getTopLeft(find.text('Overview')).dy,
    );
  });

  testWidgets('the excerpt is cut at six lines, with Show all', (tester) async {
    final lines = [for (var i = 1; i <= 12; i++) 'conflict file_$i.go'];
    await pumpKit(
      tester,
      WhyBlock(
        status: Status.failed,
        heading: 'Why it stopped',
        sentence: 'main moved.',
        excerpt: lines.join('\n'),
      ),
      width: 390,
      height: 844,
    );
    final excerpt = find.textContaining('conflict file_1.go');
    expect(tester.widget<Text>(excerpt).maxLines, 6);
    await tester.tap(find.text('Show all'));
    await tester.pump();
    expect(tester.widget<Text>(excerpt).maxLines, isNull);
  });
}
