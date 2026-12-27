import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  Widget target({
    required ValueChanged<String> onDrop,
    bool Function(String data)? accepts,
    Key? gripKey,
    Key? targetKey,
    String title = 'A row',
  }) => SizedBox(
    width: 400,
    child: Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        RankTarget<String>(
          key: targetKey,
          accepts: accepts ?? (_) => true,
          onDrop: onDrop,
          child: const SizedBox(
            key: ValueKey('target'),
            height: 40,
            child: Text('Target'),
          ),
        ),
        RankGrip<String>(
          key: gripKey,
          data: 'a',
          title: title,
          tooltip: 'Drag to move this row',
        ),
      ],
    ),
  );

  testWidgets('dropping a row tells the target which one', (tester) async {
    final dropped = <String>[];
    await pumpKit(
      tester,
      target(onDrop: dropped.add, gripKey: const ValueKey('grip')),
    );
    final grip = find.byKey(const ValueKey('grip'));
    expect(
      hasTip(
        tester,
        find.byIcon(Glyphs.line_horizontal_3),
        'Drag to move this row',
      ),
      isTrue,
    );

    final gesture = await tester.startGesture(tester.getCenter(grip));
    await tester.pump();
    await gesture.moveTo(
      tester.getCenter(find.byKey(const ValueKey('target'))),
    );
    await tester.pump();
    await gesture.up();
    await tester.pumpAndSettle();

    expect(dropped, ['a']);
  });

  testWidgets('a row the target refuses is not dropped', (tester) async {
    final dropped = <String>[];
    await pumpKit(
      tester,
      target(
        onDrop: dropped.add,
        accepts: (data) => data == 'other',
        gripKey: const ValueKey('grip'),
      ),
    );
    final gesture = await tester.startGesture(
      tester.getCenter(find.byKey(const ValueKey('grip'))),
    );
    await tester.pump();
    await gesture.moveTo(
      tester.getCenter(find.byKey(const ValueKey('target'))),
    );
    await tester.pump();
    await gesture.up();
    await tester.pumpAndSettle();

    expect(dropped, isEmpty);
  });
}
