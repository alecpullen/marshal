import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

/// The text runs of the one [RichText] whose plain text is [plain].
List<TextSpan> _spansOf(WidgetTester tester, String plain) {
  final rich = tester.widget<RichText>(
    find.byWidgetPredicate(
      (widget) => widget is RichText && widget.text.toPlainText() == plain,
    ),
  );
  final out = <TextSpan>[];
  void walk(InlineSpan span) {
    if (span is! TextSpan) return;
    if (span.text != null) out.add(span);
    for (final child in span.children ?? const <InlineSpan>[]) {
      walk(child);
    }
  }

  walk(rich.text);
  return out;
}

void main() {
  final e = tokens();

  testWidgets('names the finding, its sentence and its file', (tester) async {
    await pumpKit(
      tester,
      const FindingRow(
        title: 'The deck builds its own list',
        severity: 'nit',
        detail: 'The plan asked for the other one.',
        file: 'now_asks.dart:42',
      ),
    );
    expect(find.text('The plan asked for the other one.'), findsOneWidget);
    expect(styleOf(tester, 'now_asks.dart:42').fontFamily, Ember.monoFamily);
    expect(find.text('Blocking'), findsNothing);
  });

  testWidgets('code and bold are drawn without their markers', (tester) async {
    await pumpKit(
      tester,
      const FindingRow(
        title: 'The deck builds its own list of `actions`',
        severity: 'blocking',
        detail: 'The plan asked for the ones **WorkPlace** already offers.',
      ),
    );
    expect(
      find.text('The deck builds its own list of actions', findRichText: true),
      findsOneWidget,
    );
    expect(
      find.text(
        'The plan asked for the ones WorkPlace already offers.',
        findRichText: true,
      ),
      findsOneWidget,
    );

    final title = _spansOf(tester, 'The deck builds its own list of actions');
    final code = title.firstWhere((span) => span.text == 'actions');
    expect(code.style?.fontFamily, Ember.monoFamily);

    final detail = _spansOf(
      tester,
      'The plan asked for the ones WorkPlace already offers.',
    );
    final bold = detail.firstWhere((span) => span.text == 'WorkPlace');
    expect(bold.style?.fontWeight, FontWeight.w600);
  });

  testWidgets('a marker inside code is text', (tester) async {
    await pumpKit(
      tester,
      const FindingRow(
        title: 'Rename `__init__` and `a**b`',
        severity: 'nit',
      ),
    );
    expect(
      find.text('Rename __init__ and a**b', findRichText: true),
      findsOneWidget,
    );
    final spans = _spansOf(tester, 'Rename __init__ and a**b');
    final init = spans.firstWhere((span) => span.text == '__init__');
    expect(init.style?.fontFamily, Ember.monoFamily);
    final stars = spans.firstWhere((span) => span.text == 'a**b');
    expect(stars.style?.fontFamily, Ember.monoFamily);
    expect(stars.style?.fontWeight, isNot(FontWeight.w600));
  });

  testWidgets('a finding a repair must answer says so', (tester) async {
    await pumpKit(
      tester,
      const FindingRow(title: 'It loses work', severity: 'blocking'),
    );
    expect(styleOf(tester, 'Blocking').color, e.err);
    await pumpKit(
      tester,
      const FindingRow(title: 'It is slow', severity: 'should-fix'),
    );
    expect(styleOf(tester, 'Should fix').color, e.warn);
  });
}
