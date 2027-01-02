import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  const rows = [
    GroupCardRow(
      provider: 'Ollama Cloud',
      model: 'deepseek-v4.1-flash:1214',
      words: '34% of today\u2019s share left',
      fraction: 0.34,
      note: '2 working',
    ),
    GroupCardRow(
      provider: 'Opencode Go',
      model: 'deepseek-v4.1-flash',
      words: '92% of today\u2019s share left',
      fraction: 0.92,
      next: true,
    ),
    GroupCardRow(
      provider: 'Openscale',
      model: 'deepseek/deepseek-v4.1-flash',
      words: 'No usage limit',
      lanes: 2,
      busy: 2,
      note: 'Both lanes busy',
    ),
  ];

  GroupCard card({List<GroupCardRow> items = rows}) => GroupCard(
    name: 'DeepSeek V4.1 Flash',
    rows: items,
    shared: true,
    onEdit: () {},
    onShared: (_) {},
    onKeep: (_) {},
    onRemove: (_) {},
  );

  testWidgets('a row says its provider, model, words and note in one label', (
    tester,
  ) async {
    final handle = tester.ensureSemantics();
    await pumpKit(tester, card());
    expect(
      find.bySemanticsLabel(
        'Ollama Cloud, deepseek-v4.1-flash:1214, '
        '34% of today\u2019s share left, 2 working',
      ),
      findsOneWidget,
    );
    expect(
      find.bySemanticsLabel(
        'Opencode Go, deepseek-v4.1-flash, '
        '92% of today\u2019s share left, Next turn',
      ),
      findsOneWidget,
    );
    handle.dispose();
  });

  testWidgets('the switch has its tooltip', (tester) async {
    await pumpKit(tester, card());
    expect(
      tester
          .widgetList<Tip>(find.byType(Tip))
          .any((tip) => tip.message == 'Share the work'),
      isTrue,
    );
  });

  testWidgets('at 320 wide with text at twice the size nothing overflows', (
    tester,
  ) async {
    tester.platformDispatcher.textScaleFactorTestValue = 2;
    addTearDown(tester.platformDispatcher.clearTextScaleFactorTestValue);
    await pumpKit(
      tester,
      SingleChildScrollView(
        child: card(
          items: const [
            GroupCardRow(
              provider: 'Ollama Cloud',
              model: 'deepseek-v4.1-flash:1214',
              words: '34% of today\u2019s share left',
              fraction: 0.34,
              note: '2 working',
            ),
            GroupCardRow(
              provider: 'Opencode Go',
              model: 'deepseek-v4.1-flash',
              words: 'No usage limit',
              lanes: 2,
              busy: 2,
              warning:
                  'Opencode Go now serves build 0105 here. This group was made '
                  'with 1214.',
            ),
          ],
        ),
      ),
      width: 320,
    );
    expect(tester.takeException(), isNull);
  });

  testWidgets('a long model name wraps and is not cut', (tester) async {
    const long = 'deepseek/deepseek-v4.1-flash-very-long-provider-model-name';
    await pumpKit(
      tester,
      card(
        items: const [
          GroupCardRow(
            provider: 'Openscale',
            model: long,
            words: 'No usage limit',
          ),
        ],
      ),
      width: 320,
    );
    expect(tester.takeException(), isNull);
    final text = tester.widget<Text>(find.text(long));
    expect(text.overflow, isNull);
    expect(text.maxLines, isNull);
    expect(tester.getSize(find.text(long)).height, greaterThan(20));
  });
}
