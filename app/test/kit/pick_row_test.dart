import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  Widget row({
    bool chosen = false,
    bool expanded = false,
    VoidCallback? onChoose,
    VoidCallback? onExpand,
  }) => SizedBox(
    width: 320,
    child: PickRow(
      title: 'A dial has no timeout',
      warn: 'Should-fix',
      meta: 'tunnels/forward.go:88',
      chosen: chosen,
      onChoose: onChoose,
      refusal: 'One thread takes at most 25',
      expanded: expanded,
      onExpand: onExpand ?? () {},
      details: const Text('The dial waits for ever.'),
    ),
  );

  testWidgets('the mark chooses and the row opens', (tester) async {
    var chose = 0;
    var opened = 0;
    await pumpKit(
      tester,
      row(onChoose: () => chose++, onExpand: () => opened++),
    );

    await tester.tap(find.byType(ChoiceMark));
    expect((chose, opened), (1, 0));
    await tester.tap(find.text('A dial has no timeout'));
    expect((chose, opened), (1, 1));
    expect(find.text('The dial waits for ever.'), findsNothing);
  });

  testWidgets('an open row shows its details, and a chosen one says so', (
    tester,
  ) async {
    final semantics = tester.ensureSemantics();
    await pumpKit(tester, row(chosen: true, expanded: true, onChoose: () {}));

    expect(find.text('The dial waits for ever.'), findsOneWidget);
    expect(
      tester.getSemantics(find.byType(ChoiceMark)),
      isSemantics(isChecked: true),
    );
    semantics.dispose();
  });

  testWidgets('a mark that cannot be pressed says why', (tester) async {
    await pumpKit(tester, row());

    expect(
      find.byWidgetPredicate(
        (w) => w is Tip && w.message == 'One thread takes at most 25',
      ),
      findsOneWidget,
    );
  });

  testWidgets('a group row is its name, what it holds and what to mind', (
    tester,
  ) async {
    var opened = false;
    await pumpKit(
      tester,
      SizedBox(
        width: 320,
        child: GroupRow(
          name: 'web/bridge',
          line: '388 notes in 121 files',
          warn: '6 should-fix',
          onTap: () => opened = true,
        ),
      ),
    );

    expect(find.text('388 notes in 121 files'), findsOneWidget);
    expect(find.text('6 should-fix'), findsOneWidget);
    await tester.tap(find.text('web/bridge'));
    expect(opened, isTrue);
  });
}
