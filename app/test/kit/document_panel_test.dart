import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  Future<void> pump(
    WidgetTester tester, {
    List<DocBlock> blocks = const [DocBlock(text: 'The words.')],
    void Function(String, int, String)? onComment,
    bool docked = true,
    Widget? state,
  }) => pumpKit(
    tester,
    SizedBox(
      width: 440,
      height: 560,
      child: DocumentPanel(
        tabs: const [TabItem('Spec')],
        index: 0,
        onTab: (_) {},
        documentKey: 'spec',
        blocks: blocks,
        onComment: onComment,
        docked: docked,
        state: state,
      ),
    ),
  );

  testWidgets('a pressed block takes a comment', (t) async {
    final taken = <(String, int, String)>[];
    await pump(t, onComment: (a, b, c) => taken.add((a, b, c)));

    await t.tap(find.textContaining('The words.', findRichText: true));
    await t.pump();
    await t.enterText(find.byType(EditableText), ' Why? ');
    await t.pump();
    await t.tap(find.text('Add comment'));

    expect(taken, [('The words.', 0, 'Why?')]);
  });

  testWidgets('Escape puts the comment away', (t) async {
    await pump(t, onComment: (_, _, _) {});
    await t.tap(find.textContaining('The words.', findRichText: true));
    await t.pump();

    await t.sendKeyEvent(LogicalKeyboardKey.escape);
    await t.pump();

    expect(find.byType(EditableText), findsNothing);
  });

  testWidgets('a changed block says so', (t) async {
    await pump(t, blocks: const [DocBlock(text: 'New.', changed: true)]);

    expect(find.text('Changed'), findsOneWidget);
    expect(find.text('Marked paragraphs changed.'), findsOneWidget);
  });

  testWidgets('a page of its own says a paragraph can be pressed', (t) async {
    await pump(t, onComment: (_, _, _) {}, docked: false);

    expect(find.text('Press a paragraph to comment.'), findsOneWidget);
  });

  testWidgets('a state stands in place of the words', (t) async {
    await pump(t, state: const StateMessage.loading());

    expect(find.byType(StateMessage), findsOneWidget);
    expect(find.textContaining('The words.', findRichText: true), findsNothing);
  });

  testWidgets('with no document there is no row of tabs', (t) async {
    await pumpKit(
      t,
      SizedBox(
        width: 440,
        height: 560,
        child: DocumentPanel(
          tabs: const [],
          index: 0,
          onTab: (_) {},
          onClose: () {},
          state: const StateMessage.loading(),
        ),
      ),
    );

    expect(find.byType(Tabs), findsNothing);
    expect(find.byType(Hairline), findsNothing);
    expect(find.byTooltip('Close the documents'), findsOneWidget);
  });
}
