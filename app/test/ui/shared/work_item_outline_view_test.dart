import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/work_item_outline.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/shared/work_item_outline_view.dart';

import '../../support/kit.dart';

WorkItemOutline _outline({bool titled = true}) => WorkItemOutline(
  title: titled ? 'Checks station on the assembly line' : '',
  now: 'Implementing · 12m',
  goal: 'The assembly line shows its checks as a station of their own.',
  facts: const [
    OutlineFact(
      'Builder',
      'deepseek-v4.1-flash',
      note: 'Openscale · low effort',
    ),
    OutlineFact(
      'Reviewer',
      'deepseek-v4.1-flash',
      note: 'Opencode Go · default effort',
    ),
    OutlineFact(
      'Plan',
      '4 of 6 steps done',
      note: 'Now: each page uses its shape',
    ),
    OutlineFact('Rounds', '4 of 10', note: 'Round 3 was sent back: 1 fault'),
    OutlineFact(
      'Pull request',
      '#857 draft',
      note: '6 of 6 checks passed',
      passed: true,
    ),
    OutlineFact('Holds up', '1 queued item'),
  ],
);

void main() {
  testWidgets('it draws the whole title and every fact in order', (
    tester,
  ) async {
    final outline = _outline();
    await pumpKit(tester, WorkItemOutlineView(outline, status: Status.running));
    final title = tester.widget<Text>(
      find.text('Checks station on the assembly line'),
    );
    expect(title.maxLines, isNull);
    expect(title.style, tokens().bodyStrong);
    expect(find.text('Implementing · 12m'), findsOneWidget);
    expect(find.text(outline.goal), findsOneWidget);

    final labels = [
      'Builder',
      'Reviewer',
      'Plan',
      'Rounds',
      'Pull request',
      'Holds up',
    ];
    final ys = [
      for (final label in labels) tester.getTopLeft(find.text(label)).dy,
    ];
    for (var i = 1; i < ys.length; i++) {
      expect(ys[i], greaterThan(ys[i - 1]), reason: labels[i]);
    }
    expect(find.text('Openscale · low effort'), findsOneWidget);
    expect(find.text('6 of 6 checks passed'), findsOneWidget);
    final facts = tester
        .widget<PropertyList>(find.byType(PropertyList))
        .properties;
    final checks = facts.singleWhere((fact) => fact.label == 'Pull request');
    expect(checks.note, '6 of 6 checks passed');
    expect(checks.tone, Status.ready);
  });

  testWidgets('without a title it starts with the status line', (tester) async {
    await pumpKit(
      tester,
      WorkItemOutlineView(
        _outline(titled: false),
        status: Status.running,
        showTitle: false,
      ),
    );
    expect(find.text('Checks station on the assembly line'), findsNothing);
    final title = tester.getRect(find.text('Implementing · 12m'));
    expect(title.top, tester.getRect(find.byType(Column).first).top);
    expect(find.text('Builder'), findsOneWidget);
  });

  testWidgets('an idle status line wears muted ink, not faint', (tester) async {
    await pumpKit(tester, WorkItemOutlineView(_outline(), status: Status.idle));
    final now = tester.widget<Text>(find.text('Implementing · 12m'));
    expect(now.style?.color, tokens().muted);
  });

  testWidgets('a failed tally takes the failed tone', (tester) async {
    const outline = WorkItemOutline(
      title: 'Checks station on the assembly line',
      now: 'Implementing · 12m',
      goal: '',
      facts: [
        OutlineFact(
          'Pull request',
          '#857 draft · 1 of 2 checks passed · 1 failed',
          failed: true,
        ),
      ],
    );
    await pumpKit(tester, WorkItemOutlineView(outline, status: Status.running));
    final fact = tester
        .widget<PropertyList>(find.byType(PropertyList))
        .properties
        .single;
    expect(fact.tone, Status.failed);
  });

  testWidgets('it holds at a text scale of two', (tester) async {
    await pumpKit(
      tester,
      MediaQuery(
        data: const MediaQueryData(textScaler: TextScaler.linear(2)),
        child: WorkItemOutlineView(_outline(), status: Status.running),
      ),
      width: 390,
      height: 1400,
    );
    expect(tester.takeException(), isNull);
    expect(find.text('Checks station on the assembly line'), findsOneWidget);
    expect(find.text('Holds up'), findsOneWidget);
    expect(find.text('1 queued item'), findsOneWidget);
  });
}
