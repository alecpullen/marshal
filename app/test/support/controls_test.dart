import 'dart:async';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import 'controls.dart';
import 'studio_app.dart';

/// `pressableControls` and `PressWitness` on their own: what counts as a
/// control, what a press is seen to change, and that a dead control is named.
void main() {
  Future<void> pump(WidgetTester tester, Widget child) async {
    tester.view.physicalSize = const Size(800, 700);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Align(
          alignment: Alignment.topLeft,
          child: SizedBox(width: 400, child: child),
        ),
      ),
    );
  }

  testWidgets('finds a button, an icon and a row', (tester) async {
    await pump(
      tester,
      Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Row(
            children: [
              Btn('Save', onTap: () {}),
              const SizedBox(width: 8),
              IconBtn(Glyphs.plus, tooltip: 'Add item', onTap: () {}),
            ],
          ),
          Rows([
            RowItem(name: 'Alpha', description: 'The first row', onTap: () {}),
          ]),
        ],
      ),
    );

    final controls = pressableControls(tester);
    expect(controls.map((c) => c.name), [
      'Save',
      'Add item',
      'Alpha The first row',
    ]);
    expect(controls[0].at.dy, lessThan(controls[2].at.dy));
  });

  testWidgets('leaves out a disabled button and a text field', (tester) async {
    await pump(
      tester,
      Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          const Btn('Disabled'),
          const Field(label: 'Name'),
          Btn('Enabled', onTap: () {}),
        ],
      ),
    );

    expect(pressableControls(tester).map((c) => c.name), ['Enabled']);
  });

  testWidgets('a press that opens a menu counts', (tester) async {
    final handle = tester.ensureSemantics();
    final studio = await StudioFixture.start(tester);
    addTearDown(() async {
      await tester.pumpWidget(const SizedBox.shrink());
      studio.dispose();
    });
    await pump(
      tester,
      Menu(
        choices: [
          MenuChoice('One', 'The first choice', onSelect: () {}),
          MenuChoice('Two', 'The second choice', onSelect: () {}),
        ],
        anchor: (context, toggle) =>
            IconBtn(Glyphs.ellipsis, tooltip: 'More', onTap: toggle),
      ),
    );

    final before = PressWitness.read(tester, studio);
    await tester.tap(find.byTooltip('More'));
    await tester.pump();
    await tester.pump();
    final after = PressWitness.read(tester, studio);

    expect(after.movedSince(before), isTrue);
    handle.dispose();
  });

  testWidgets('a press that sends a request counts', (tester) async {
    final handle = tester.ensureSemantics();
    final studio = await StudioFixture.start(tester);
    addTearDown(() async {
      await tester.pumpWidget(const SizedBox.shrink());
      studio.dispose();
    });
    await pump(
      tester,
      Btn(
        'Ping',
        onTap: () => unawaited(
          studio.client.daemon().then((_) {}, onError: (Object _) {}),
        ),
      ),
    );

    final before = PressWitness.read(tester, studio);
    await tester.tap(find.text('Ping'));
    await tester.runAsync(
      () => Future<void>.delayed(const Duration(milliseconds: 50)),
    );
    await tester.pump();
    final after = PressWitness.read(tester, studio);

    expect(after.requests, greaterThan(before.requests));
    expect(after.movedSince(before), isTrue);
    handle.dispose();
  });

  testWidgets('a control wired to nothing is named', (tester) async {
    final handle = tester.ensureSemantics();
    final studio = await StudioFixture.start(tester);
    addTearDown(() async {
      await tester.pumpWidget(const SizedBox.shrink());
      studio.dispose();
    });
    await pump(tester, Btn('Does nothing', onTap: () {}));

    final controls = pressableControls(tester);
    expect(controls.single.name, 'Does nothing');
    final before = PressWitness.read(tester, studio);
    await tester.tapAt(controls.single.at);
    await tester.pump();
    final after = PressWitness.read(tester, studio);
    // The dead control is recognised and named, so the test can say which one
    // did nothing.
    expect(after.movedSince(before), isFalse);
    expect(controls.single.name, 'Does nothing');
    handle.dispose();
  });
}
