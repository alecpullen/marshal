import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  final e = tokens();

  Widget row({
    Status status = Status.failed,
    List<AskAction> actions = const [],
    bool selected = false,
    VoidCallback? onTap,
    WorkRowForm form = WorkRowForm.wide,
  }) => SizedBox(
    width: 720,
    child: WorkRow(
      status: status,
      title: 'Restack after the rebase',
      sentence: 'main moved 3 commits since the plan',
      stage: const StageMarker(
        stages: 5,
        current: 1,
        status: Status.failed,
        tooltip: 'Implement · round 1 of 3',
      ),
      where: 'marshal · studio-box',
      age: '5h',
      actions: actions,
      selected: selected,
      onTap: onTap,
      form: form,
    ),
  );

  testWidgets('wide shows title, sentence, where and age', (tester) async {
    await pumpKit(tester, row());
    expect(find.text('Restack after the rebase'), findsOneWidget);
    expect(find.text('main moved 3 commits since the plan'), findsOneWidget);
    expect(find.text('marshal · studio-box'), findsOneWidget);
    expect(find.text('5h'), findsOneWidget);
    expect(find.byType(StageMarker), findsOneWidget);
  });

  testWidgets('narrow hides the stage', (tester) async {
    await pumpKit(tester, row(form: WorkRowForm.narrow));
    expect(find.byType(StageMarker), findsNothing);
    expect(find.text('Restack after the rebase'), findsOneWidget);
  });

  testWidgets('a stopped row colours its sentence err', (tester) async {
    await pumpKit(tester, row(status: Status.failed));
    expect(styleOf(tester, 'main moved 3 commits since the plan').color, e.err);

    await pumpKit(tester, row(status: Status.running));
    expect(
      styleOf(tester, 'main moved 3 commits since the plan').color,
      e.muted,
    );
  });

  testWidgets('tapping the row calls onTap but tapping a button does not', (
    tester,
  ) async {
    var rows = 0;
    var drops = 0;
    await pumpKit(
      tester,
      row(
        actions: [AskAction('Drop it', primary: true, onTap: () => drops++)],
        onTap: () => rows++,
      ),
    );
    await tester.tap(find.text('Restack after the rebase'));
    expect(rows, 1);
    expect(drops, 0);

    await tester.tap(find.text('Drop it'));
    expect(rows, 1);
    expect(drops, 1);
  });

  testWidgets('a menu sits at the row\'s end and does not open the row', (
    tester,
  ) async {
    var rows = 0;
    var held = 0;
    await pumpKit(
      tester,
      SizedBox(
        width: 720,
        child: WorkRow(
          status: Status.running,
          title: 'A row',
          sentence: 'A sentence',
          age: '1m',
          menu: [MenuChoice('Hold', 'You have it', onSelect: () => held++)],
          onTap: () => rows++,
        ),
      ),
    );
    await tester.tap(find.byIcon(Glyphs.ellipsis));
    await tester.pump();
    await tester.tap(find.text('Hold'));
    await tester.pump();
    expect((rows, held), (0, 1));
  });

  test('more than two actions asserts', () {
    expect(
      () => WorkRow(
        status: Status.needsYou,
        title: 'A row',
        sentence: 'A sentence',
        age: '1m',
        actions: const [
          AskAction('One', onTap: null),
          AskAction('Two', onTap: null),
          AskAction('Three', onTap: null),
        ],
      ),
      throwsAssertionError,
    );
  });

  testWidgets('its semantics label names the status', (tester) async {
    final handle = tester.ensureSemantics();
    await pumpKit(tester, row(status: Status.failed));
    final node = tester.getSemantics(find.byType(WorkRow));
    expect(node.label, contains('Failed'));
    handle.dispose();
  });

  testWidgets('a status tip replaces the status word everywhere it is said', (
    tester,
  ) async {
    final handle = tester.ensureSemantics();
    await pumpKit(
      tester,
      WorkRow(
        status: Status.ready,
        statusTip: 'Done',
        title: 'Checked Journal patches again',
        sentence: 'Known flaky test, now passing',
        age: '3m',
      ),
    );
    expect(tester.widget<Dot>(find.byType(Dot)).tooltip, 'Done');
    final label = tester.getSemantics(find.byType(WorkRow)).label;
    expect(label, contains('Done'));
    expect(label, isNot(contains('Ready')));
    handle.dispose();
  });
}
