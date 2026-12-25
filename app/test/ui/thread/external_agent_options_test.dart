import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/agent_options_model.dart';
import 'package:marshal_app/src/model/composer_model.dart';
import 'package:marshal_app/src/model/thread_ref.dart' as model;
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/thread/thread_composer.dart';

import '../../support/kit.dart';
import 'support.dart';

AgentOptions _options({String current = 'sonnet'}) => AgentOptions(
  options: [
    AgentOption(
      id: 'model',
      category: 'model',
      name: 'Model',
      current: current,
      values: const [
        AgentOptionValue(
          value: 'sonnet',
          name: 'Sonnet 5',
          description: 'Balanced',
        ),
        AgentOptionValue(
          value: 'opus',
          name: 'Opus 5.6',
          description: 'Most capable',
        ),
      ],
    ),
    const AgentOption(
      id: 'effort',
      category: 'thought_level',
      name: 'Effort',
      current: 'high',
      values: [
        AgentOptionValue(value: 'low', name: 'Low', description: 'Quick'),
        AgentOptionValue(value: 'high', name: 'High', description: 'Thinks'),
      ],
    ),
  ],
);

model.ThreadRef _externalThread() => model.ThreadRef(
  host: 'local',
  id: 'a-1',
  project: '/home/u/marshal',
  title: 'Clean up the fixtures',
  kind: model.ThreadKind.agent,
  status: model.ThreadStatus.idle,
  headline: 'Removing the fixtures nobody reads',
  agent: 'Claude Agent',
  lastActive: DateTime.utc(2026, 11, 17, 4, 10),
);

Future<void> _pump(
  WidgetTester tester, {
  required AgentOptionsModel options,
  bool running = false,
}) async {
  final view = ThreadViewState();
  final composer = ComposerModel.fixture(view: view, running: running);
  await pumpThread(
    tester,
    store: fixtureStore(),
    view: view,
    thread: _externalThread(),
    composer: ThreadComposer(
      model: composer,
      view: view,
      agentOptions: options,
      agentTitle: 'Claude Agent',
    ),
  );
  addTearDown(() {
    composer.dispose();
    view.dispose();
  });
}

/// The mark on a menu's current choice. A finished tool call's dot draws the same
/// glyph, smaller.
final _chosen = find.byWidgetPredicate(
  (widget) =>
      widget is Icon &&
      widget.icon == Glyphs.checkmark &&
      widget.size == Sizes.iconRow,
);

void main() {
  testWidgets('the chips name the agent\'s model and effort', (tester) async {
    final options = AgentOptionsModel(
      read: () async => _options(),
      set: (_, _) async => _options(current: 'opus'),
    );
    addTearDown(options.dispose);
    await options.refresh();
    await _pump(tester, options: options);

    expect(find.text('Sonnet 5'), findsOneWidget);
    expect(find.text('High'), findsOneWidget);
    expect(
      hasTip(tester, find.text('Sonnet 5'), "Claude Agent's model"),
      isTrue,
    );
    expect(hasTip(tester, find.text('High'), "Claude Agent's effort"), isTrue);
  });

  testWidgets('a menu lists the values with their descriptions', (
    tester,
  ) async {
    final picks = <(String, String)>[];
    final options = AgentOptionsModel(
      read: () async => _options(),
      set: (id, value) async {
        picks.add((id, value));
        return _options(current: 'opus');
      },
    );
    addTearDown(options.dispose);
    await options.refresh();
    await _pump(tester, options: options);

    await tester.tap(find.text('Sonnet 5'));
    await tester.pumpAndSettle();

    expect(find.text('Opus 5.6'), findsOneWidget);
    expect(find.text('Most capable'), findsOneWidget);
    expect(_chosen, findsOneWidget);

    await tester.tap(find.text('Opus 5.6'));
    await tester.pumpAndSettle();
    expect(picks, [('model', 'opus')]);
    expect(find.text('Opus 5.6'), findsOneWidget);
  });

  testWidgets('an unknown current value still draws both chips', (
    tester,
  ) async {
    final picks = <(String, String)>[];
    AgentOptions unknown({String current = ''}) => AgentOptions(
      options: [
        AgentOption(
          id: 'model',
          category: 'model',
          name: 'Model',
          current: current,
          values: const [
            AgentOptionValue(value: 'sonnet', name: 'Sonnet 5'),
            AgentOptionValue(value: 'opus', name: 'Opus 5.6'),
          ],
        ),
        const AgentOption(
          id: 'effort',
          category: 'thought_level',
          name: 'Effort',
          current: '',
          values: [
            AgentOptionValue(value: 'low', name: 'Low'),
            AgentOptionValue(value: 'high', name: 'High'),
          ],
        ),
      ],
    );
    final options = AgentOptionsModel(
      read: () async => unknown(),
      set: (id, value) async {
        picks.add((id, value));
        return unknown(current: value);
      },
    );
    addTearDown(options.dispose);
    await options.refresh();
    await _pump(tester, options: options);

    expect(find.text('Model'), findsOneWidget);
    expect(find.text('Effort'), findsOneWidget);

    await tester.tap(find.text('Model'));
    await tester.pumpAndSettle();
    expect(find.text('Sonnet 5'), findsOneWidget);
    expect(find.text('Opus 5.6'), findsOneWidget);
    expect(_chosen, findsNothing);

    await tester.tap(find.text('Opus 5.6'));
    await tester.pumpAndSettle();
    expect(picks, [('model', 'opus')]);
    expect(find.text('Opus 5.6'), findsOneWidget);
  });

  testWidgets('no options draws neither chip, nor Marshal\'s model', (
    tester,
  ) async {
    final options = AgentOptionsModel(
      read: () async => const AgentOptions(options: []),
      set: (_, _) async => const AgentOptions(options: []),
    );
    addTearDown(options.dispose);
    await options.refresh();
    final view = ThreadViewState();
    final composer = ComposerModel.fixture(view: view);
    await pumpThread(
      tester,
      store: fixtureStore(),
      view: view,
      thread: _externalThread(),
      composer: ThreadComposer(
        model: composer,
        view: view,
        agentOptions: options,
        agentTitle: 'Claude Agent',
      ),
    );
    expect(find.byTooltip("Claude Agent's model"), findsNothing);
    expect(find.byTooltip("Claude Agent's effort"), findsNothing);
    expect(find.text('qwen3-coder'), findsNothing);
    composer.dispose();
    view.dispose();
  });

  testWidgets('while a turn runs the menu says when it applies', (
    tester,
  ) async {
    final options = AgentOptionsModel(
      read: () async => _options(),
      set: (_, _) async => _options(current: 'opus'),
    );
    addTearDown(options.dispose);
    await options.refresh();
    await _pump(tester, options: options, running: true);

    await tester.tap(find.text('Sonnet 5'));
    await tester.pumpAndSettle();
    expect(find.text('Applies from your next message'), findsOneWidget);
  });

  testWidgets('a refused change is restored and says why', (tester) async {
    final options = AgentOptionsModel(
      read: () async => _options(),
      set: (_, _) async =>
          throw BridgeFailure(409, '{"error":"the agent no longer offers it"}'),
    );
    addTearDown(options.dispose);
    await options.refresh();
    await _pump(tester, options: options);

    await tester.tap(find.text('Sonnet 5'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Opus 5.6'));
    await tester.pumpAndSettle();

    expect(find.text('Sonnet 5'), findsOneWidget);
    expect(find.text('the agent no longer offers it'), findsOneWidget);
  });

  testWidgets('at a phone width the chips wrap without overflow', (
    tester,
  ) async {
    final options = AgentOptionsModel(
      read: () async => _options(),
      set: (_, _) async => _options(current: 'opus'),
    );
    addTearDown(options.dispose);
    await options.refresh();
    await _pump(tester, options: options);
    tester.view.physicalSize = const Size(390, 700);
    await tester.pumpAndSettle();
    expect(tester.takeException(), isNull);
    expect(find.text('Sonnet 5'), findsOneWidget);
    expect(find.text('High'), findsOneWidget);
  });
}
