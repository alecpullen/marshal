import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/model_choices.dart';
import 'package:marshal_app/src/model/order_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/settings/order_add_sheet.dart';

import '../../support/kit.dart';

const _claude = OrderAddition(
  id: 'agent:claude',
  name: 'Claude agent',
  fact: '65% of the week',
  agent: true,
  models: [
    ModelChoice(
      ref: 'agent:claude/haiku',
      provider: 'agent:claude',
      model: 'haiku',
      thinkingLevels: ['low', 'high'],
    ),
  ],
);

const _openscale = OrderAddition(
  id: 'openscale.so',
  name: 'Openscale',
  fact: '82% of the month',
  models: [
    ModelChoice(
      ref: 'openscale.so/deepseek-v4.1-flash',
      provider: 'openscale.so',
      model: 'deepseek-v4.1-flash',
    ),
  ],
  listed: true,
);

const _ollama = OrderAddition(
  id: 'ollama-cloud',
  name: 'Ollama Cloud',
  fact: '',
  models: [
    ModelChoice(
      ref: 'ollama-cloud/deepseek-v4.1-flash',
      provider: 'ollama-cloud',
      model: 'deepseek-v4.1-flash',
    ),
  ],
  model: 'ollama-cloud/deepseek-v4.1-flash',
  thinking: 'low',
  problem: 'Signed out',
);

/// Opens the sheet from a button and keeps its answer in [answer].
Future<void> _open(
  WidgetTester tester, {
  required List<OrderAddition> additions,
  OrderSide side = OrderSide.builds,
  OrderAddition? editing,
  ValueNotifier<Object?>? answer,
  double width = 800,
}) async {
  await pumpKit(
    tester,
    Builder(
      builder: (context) => Btn(
        'Open',
        onTap: () async {
          final picked = await showOrderSheet(
            context,
            list: 'High',
            side: side,
            additions: additions,
            editing: editing,
          );
          answer?.value = picked ?? 'closed';
        },
      ),
    ),
    width: width,
  );
  await tester.tap(find.text('Open'));
  await tester.pumpAndSettle();
}

void main() {
  testWidgets('the sheet adds an agent with its model and effort', (
    tester,
  ) async {
    final answer = ValueNotifier<Object?>(null);
    await _open(tester, additions: const [_claude], answer: answer);
    expect(find.text('Add to High'), findsWidgets);
    expect(
      find.text('Builds. It goes at the end, and you can drag it up.'),
      findsOneWidget,
    );
    await tester.tap(find.text('Claude agent'));
    await tester.pumpAndSettle();
    expect(
      find.text(
        'Works in its own copy of the project, and asks before it works outside.',
      ),
      findsOneWidget,
    );
    await tester.tap(find.text('Choose a model'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Haiku').last);
    await tester.pumpAndSettle();
    await tester.tap(find.text("The model's own"));
    await tester.pumpAndSettle();
    await tester.tap(find.text('high'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Add to High').last);
    await tester.pumpAndSettle();
    expect(answer.value, (model: 'agent:claude/haiku', thinking: 'high'));
  });

  testWidgets('a model change clears the effort', (tester) async {
    const twoModels = OrderAddition(
      id: 'agent:claude',
      name: 'Claude agent',
      fact: '',
      agent: true,
      models: [
        ModelChoice(
          ref: 'agent:claude/haiku',
          provider: 'agent:claude',
          model: 'haiku',
          thinkingLevels: ['low', 'high'],
        ),
        ModelChoice(
          ref: 'agent:claude/sonnet',
          provider: 'agent:claude',
          model: 'sonnet',
          thinkingLevels: ['low', 'high'],
        ),
      ],
    );
    final answer = ValueNotifier<Object?>(null);
    await _open(tester, additions: const [twoModels], answer: answer);
    await tester.tap(find.text('Claude agent'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Choose a model'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Haiku').last);
    await tester.pumpAndSettle();
    await tester.tap(find.text("The model's own"));
    await tester.pumpAndSettle();
    await tester.tap(find.text('high'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Haiku'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Sonnet').last);
    await tester.pumpAndSettle();
    expect(find.text("The model's own"), findsOneWidget);
    await tester.tap(find.text('Add to High').last);
    await tester.pumpAndSettle();
    expect(answer.value, (model: 'agent:claude/sonnet', thinking: ''));
  });

  testWidgets('a provider in another list keeps its model and effort', (
    tester,
  ) async {
    const elsewhere = OrderAddition(
      id: 'openscale.so',
      name: 'Openscale',
      fact: '',
      models: [
        ModelChoice(
          ref: 'openscale.so/deepseek-v4.1-flash',
          provider: 'openscale.so',
          model: 'deepseek-v4.1-flash',
          thinkingLevels: ['high'],
        ),
      ],
      model: 'openscale.so/deepseek-v4.1-flash',
      thinking: 'high',
    );
    final answer = ValueNotifier<Object?>(null);
    await _open(tester, additions: const [elsewhere], answer: answer);
    await tester.tap(find.text('Openscale'));
    await tester.pumpAndSettle();
    expect(
      find.text('It runs this model in High, Normal and Low.'),
      findsOneWidget,
    );
    // The effort the other list gives is in force: the effort button says it.
    expect(find.text('high'), findsOneWidget);
    await tester.tap(find.text('Add to High').last);
    await tester.pumpAndSettle();
    expect(answer.value, (
      model: 'openscale.so/deepseek-v4.1-flash',
      thinking: 'high',
    ));
  });

  testWidgets('one already here cannot be chosen', (tester) async {
    await _open(tester, additions: const [_openscale]);
    expect(find.text('already here'), findsOneWidget);
    await tester.tap(find.text('Openscale'));
    await tester.pumpAndSettle();
    expect(find.text('Model'), findsNothing);
  });

  testWidgets('a provider with a problem says it and takes no press', (
    tester,
  ) async {
    await _open(tester, additions: const [_ollama]);
    expect(find.text('Signed out'), findsOneWidget);
    await tester.tap(find.text('Ollama Cloud'));
    await tester.pumpAndSettle();
    expect(find.text('Model'), findsNothing);
  });

  testWidgets('Model and Effort are as wide as the sheet', (tester) async {
    await _open(tester, additions: const [_claude], width: 390);
    await tester.tap(find.text('Claude agent'));
    await tester.pumpAndSettle();
    final rows = tester.getRect(find.byType(Rows).first);
    final model = tester.getRect(find.widgetWithText(Btn, 'Choose a model'));
    final effort = tester.getRect(find.widgetWithText(Btn, "The model's own"));
    expect(model.width, moreOrLessEquals(rows.width, epsilon: 0.5));
    expect(effort.width, moreOrLessEquals(rows.width, epsilon: 0.5));
  });

  testWidgets('the sheet closed answers nothing', (tester) async {
    final answer = ValueNotifier<Object?>(null);
    await _open(tester, additions: const [_claude], answer: answer);
    await tester.tap(find.text('Cancel'));
    await tester.pumpAndSettle();
    expect(answer.value, 'closed');
  });

  testWidgets(
    'a typed model of another provider is not taken for the chosen one',
    (tester) async {
      final many = OrderAddition(
        id: 'agent:claude',
        name: 'Claude agent',
        fact: '',
        agent: true,
        models: [
          for (var i = 0; i < 13; i++)
            ModelChoice(
              ref: 'agent:claude/m$i',
              provider: 'agent:claude',
              model: 'm$i',
            ),
        ],
      );
      final answer = ValueNotifier<Object?>(null);
      await _open(tester, additions: [many], answer: answer);
      await tester.tap(find.text('Claude agent'));
      await tester.pumpAndSettle();
      // Thirteen models open the picker, which offers the typed ref.
      await tester.tap(find.text('Choose a model'));
      await tester.pumpAndSettle();
      await tester.enterText(
        find.byType(EditableText).last,
        'local/qwen3-coder',
      );
      await tester.pumpAndSettle();
      await tester.tap(find.text('Use this model as typed'));
      await tester.pumpAndSettle();
      expect(find.text('Choose a model'), findsOneWidget);
      await tester.tap(find.text('Add to High').last);
      await tester.pumpAndSettle();
      expect(answer.value, isNull);
    },
  );
}
