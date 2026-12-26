import 'package:flutter/gestures.dart';
import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/kit/press.dart';

import '../support/kit.dart';

const _targetKey = Key('peek target');

Widget _label(BuildContext context) =>
    Text('A work item outline', style: Ember.of(context).bodyStrong);

Widget _target({double width = 120, double height = 40}) => SizedBox(
  key: _targetKey,
  width: width,
  height: height,
  child: const Text('Rest on this row'),
);

void main() {
  testWidgets('it opens after 500 ms and closes when the pointer leaves', (
    tester,
  ) async {
    await pumpKit(tester, Peek(builder: _label, child: _target()));
    final mouse = await hover(tester, find.byKey(_targetKey));
    await tester.pump(const Duration(milliseconds: 400));
    expect(find.text('A work item outline'), findsNothing);
    await tester.pump(const Duration(milliseconds: 200));
    expect(find.text('A work item outline'), findsOneWidget);

    await mouse.moveTo(const Offset(1, 1));
    await tester.pump();
    expect(find.text('A work item outline'), findsNothing);
  });

  testWidgets('it opens beside its target and level with it', (tester) async {
    await pumpKit(tester, Peek(builder: _label, child: _target()));
    await hover(tester, find.byKey(_targetKey));
    await tester.pump(const Duration(milliseconds: 500));
    final target = tester.getRect(find.byKey(_targetKey));
    final bubble = tester.getRect(find.text('A work item outline'));
    final bubblePanel = tester.getRect(
      find.byWidgetPredicate(
        (widget) => widget is SizedBox && widget.width == Layout.peek,
      ),
    );
    expect(bubble.left, greaterThan(target.right));
    expect(bubblePanel.left, target.right + Space.s8);
    expect(bubblePanel.top, target.top);
  });

  testWidgets('with no room at the right it opens below, and above near the '
      'bottom', (tester) async {
    await pumpKit(
      tester,
      Align(
        alignment: Alignment.topRight,
        child: Peek(builder: _label, child: _target()),
      ),
    );
    final mouse = await hover(tester, find.byKey(_targetKey));
    await tester.pump(const Duration(milliseconds: 500));
    final right = tester.getRect(find.byKey(_targetKey));
    final below = tester.getRect(
      find.byWidgetPredicate(
        (widget) => widget is SizedBox && widget.width == Layout.peek,
      ),
    );
    expect(below.top, right.bottom + Space.s8);
    expect(below.right, lessThanOrEqualTo(800 - Space.s8));

    await mouse.moveTo(const Offset(1, 1));
    await tester.pump();
    await pumpKit(
      tester,
      Align(
        alignment: Alignment.bottomRight,
        child: Peek(side: PeekSide.below, builder: _label, child: _target()),
      ),
    );
    await mouse.moveTo(tester.getCenter(find.byKey(_targetKey)));
    await tester.pump(const Duration(milliseconds: 500));
    final bottom = tester.getRect(find.byKey(_targetKey));
    final above = tester.getRect(
      find.byWidgetPredicate(
        (widget) => widget is SizedBox && widget.width == Layout.peek,
      ),
    );
    expect(above.bottom, bottom.top - Space.s8);
  });

  testWidgets('a Tip inside the target shows alone', (tester) async {
    await pumpKit(
      tester,
      Peek(
        builder: _label,
        child: Tip(message: 'Inner tip', onTapOwned: false, child: _target()),
      ),
    );
    await hover(tester, find.byKey(_targetKey));
    await tester.pump(const Duration(milliseconds: 600));
    expect(find.text('Inner tip'), findsOneWidget);
    expect(find.text('A work item outline'), findsNothing);
  });

  testWidgets('onRest runs once after 200 ms, and not for a pointer passing '
      'over', (tester) async {
    var rested = 0;
    await pumpKit(
      tester,
      Peek(builder: _label, onRest: () => rested++, child: _target()),
    );
    final mouse = await hover(tester, find.byKey(_targetKey));
    await tester.pump(const Duration(milliseconds: 100));
    await mouse.moveTo(const Offset(1, 1));
    await tester.pump(const Duration(milliseconds: 300));
    expect(rested, 0);

    await mouse.moveTo(tester.getCenter(find.byKey(_targetKey)));
    await tester.pump(const Duration(milliseconds: 199));
    expect(rested, 0);
    await tester.pump(const Duration(milliseconds: 1));
    expect(rested, 1);
    await tester.pump(const Duration(seconds: 1));
    expect(rested, 1);
  });

  testWidgets('an open bubble redraws when its listenable changes', (
    tester,
  ) async {
    final count = ValueNotifier<int>(0);
    addTearDown(count.dispose);
    await pumpKit(
      tester,
      Peek(
        listenable: count,
        builder: (context) => Text('Count ${count.value}'),
        child: _target(),
      ),
    );
    await hover(tester, find.byKey(_targetKey));
    await tester.pump(const Duration(milliseconds: 500));
    expect(find.text('Count 0'), findsOneWidget);
    count.value = 1;
    await tester.pump();
    expect(find.text('Count 1'), findsOneWidget);
  });

  testWidgets('a press on the target still reaches it', (tester) async {
    var pressed = 0;
    await pumpKit(
      tester,
      Peek(
        builder: _label,
        child: Press(
          onTap: () => pressed++,
          builder: (context, state) => const SizedBox(
            key: _targetKey,
            width: 120,
            height: 40,
            child: Text('Rest on this row'),
          ),
        ),
      ),
    );
    final mouse = await hover(tester, find.byKey(_targetKey));
    await tester.pump(const Duration(milliseconds: 500));
    expect(find.text('A work item outline'), findsOneWidget);

    await tester.tap(find.byKey(_targetKey));
    expect(pressed, 1);
    await mouse.moveTo(const Offset(1, 1));
    await tester.pump();
  });
}
