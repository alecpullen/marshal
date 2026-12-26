import 'package:flutter/rendering.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  final e = tokens();

  testWidgets('a document joins a wrapped paragraph', (tester) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 400,
        child: Narration(text: 'one\ntwo', document: true),
      ),
    );
    expect(find.text('one two', findRichText: true), findsOneWidget);
    expect(find.text('one\ntwo', findRichText: true), findsNothing);
  });

  testWidgets('a document joins a wrapped list item', (tester) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 400,
        child: Narration(text: '- one\n  two', document: true),
      ),
    );
    expect(find.text('one two', findRichText: true), findsOneWidget);
  });

  testWidgets('a reply keeps its line breaks', (tester) async {
    await pumpKit(
      tester,
      const SizedBox(width: 400, child: Narration(text: 'one\ntwo')),
    );
    expect(find.text('one\ntwo', findRichText: true), findsOneWidget);
    expect(find.text('one two', findRichText: true), findsNothing);
  });

  testWidgets('a document keeps a break that was asked for', (tester) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 400,
        child: Narration(text: 'one  \ntwo', document: true),
      ),
    );
    expect(find.text('one\ntwo', findRichText: true), findsOneWidget);
    expect(find.text('one two', findRichText: true), findsNothing);
  });

  testWidgets('a paragraph is read at the reading role', (tester) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 400,
        child: Narration(text: 'There are 96 fixture files.'),
      ),
    );
    final root =
        tester
                .widget<Text>(
                  find.descendant(
                    of: find.byType(Narration),
                    matching: find.byType(Text),
                  ),
                )
                .textSpan!
            as TextSpan;
    final first = root.children!.first as TextSpan;
    expect(first.style!.fontSize, e.reading.fontSize);
  });

  testWidgets('strong and inline code take their styles from the tokens', (
    tester,
  ) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 400,
        child: Narration(text: 'There are **96** files and `82` load.'),
      ),
    );
    final rich = tester.widget<Text>(
      find.descendant(of: find.byType(Narration), matching: find.byType(Text)),
    );
    final spans = (rich.textSpan! as TextSpan).children!.cast<TextSpan>();
    final strong = spans.firstWhere((span) => span.text == '96');
    final code = spans.firstWhere((span) => span.text == '82');
    expect(strong.style!.fontWeight, e.bodyStrong.fontWeight);
    expect(code.style!.fontFamily, Ember.monoFamily);
  });

  testWidgets('a list keeps its markers and every item', (tester) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 400,
        child: Narration(text: '- one\n- two\n\n1. first\n2. second'),
      ),
    );
    expect(find.text('•'), findsNWidgets(2));
    expect(find.text('1.'), findsOneWidget);
    expect(find.text('2.'), findsOneWidget);
  });

  testWidgets('a fenced block is drawn as output, not as prose', (
    tester,
  ) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 400,
        child: Narration(text: 'Ran it:\n\n```\nok  0.12s\n```'),
      ),
    );
    expect(find.byType(OutputBlock), findsOneWidget);
  });

  testWidgets('plain text with no Markdown is still shown', (tester) async {
    await pumpKit(tester, const Narration(text: 'Just words'));
    expect(find.text('Just words'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });

  testWidgets('a link is words until the caller says what it opens', (
    tester,
  ) async {
    final opened = <String>[];
    await pumpKit(
      tester,
      Narration(
        text: 'See [the change](/floor?item=a) and [the log](/nowhere).',
        linkFor: (href) => href == '/nowhere' ? null : () => opened.add(href),
      ),
    );
    await tester.tapOnText(find.textRange.ofSubstring('the change'));
    expect(opened, ['/floor?item=a']);

    // An address nothing here opens is drawn as the prose around it.
    final rich = tester.widget<Text>(find.byType(Text));
    final spans = (rich.textSpan! as TextSpan).children!.cast<TextSpan>();
    final link = spans.firstWhere((span) => span.text == 'the change');
    final words = spans.firstWhere((span) => span.text == 'the log');
    expect(link.style!.color, tokens().accent);
    expect(words.style!.color, tokens().reading.color);
    expect(words.recognizer, isNull);
  });

  const table =
      '| Setting | Where it is read | What changing it affects |\n'
      '|---|---|---|\n'
      '| max_attempts | queue/worker.go | Every job of every project |';

  Finder cell(String words) => find.text(words, findRichText: true);

  /// Whether no word of the cell saying [words] is broken across lines.
  bool whole(WidgetTester tester, String words) {
    final paragraph = tester.renderObject<RenderParagraph>(
      find.byWidgetPredicate(
        (w) => w is RichText && w.text.toPlainText() == words,
      ),
    );
    return paragraph.size.width >=
        paragraph.getMinIntrinsicWidth(double.infinity).floorToDouble();
  }

  testWidgets('a table that fits fills the width and does not pan', (
    tester,
  ) async {
    await pumpKit(
      tester,
      const SizedBox(width: 700, child: Narration(text: table)),
    );
    expect(tester.getSize(find.byType(Table)).width, moreOrLessEquals(700));
    expect(find.byTooltip('Show more columns'), findsNothing);
  });

  testWidgets('a table too wide for its words pans, and breaks none of them', (
    tester,
  ) async {
    await pumpKit(
      tester,
      const SizedBox(width: 200, child: Narration(text: table)),
    );
    for (final words in [
      'Setting',
      'max_attempts',
      'What changing it affects',
    ]) {
      expect(whole(tester, words), isTrue, reason: words);
    }
    expect(tester.getSize(find.byType(Table)).width, greaterThan(200));
    final before = tester.getTopLeft(cell('Setting')).dx;
    await tester.tap(find.byTooltip('Show more columns'));
    await tester.pump();
    expect(tester.getTopLeft(cell('Setting')).dx, lessThan(before));
    await tester.drag(find.byType(Table), const Offset(400, 0));
    await tester.pump();
    expect(tester.getTopLeft(cell('Setting')).dx, before);
    // Nothing around it can scroll sideways.
    expect(find.byType(Scrollable), findsNothing);
    expect(tester.takeException(), isNull);
  });
}
