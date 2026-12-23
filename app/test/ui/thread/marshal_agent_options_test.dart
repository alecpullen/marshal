import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/agent_options_model.dart';
import 'package:marshal_app/src/model/composer_model.dart';
import 'package:marshal_app/src/model/thread_ref.dart' as model;
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/ui/thread/thread_composer.dart';

import '../../support/kit.dart';
import 'support.dart';

/// Marshal's own session options: two models and an effort control, as the
/// daemon reports them (docs/session-model-choice).
AgentOptions _marshalOptions({String current = 'p/m'}) => AgentOptions(
  options: [
    AgentOption(
      id: 'model',
      category: 'model',
      name: 'Model',
      current: current,
      values: const [
        AgentOptionValue(value: 'p/m', name: 'm', description: 'p'),
        AgentOptionValue(value: 'p/m2', name: 'm2', description: 'p'),
      ],
    ),
    const AgentOption(
      id: 'effort',
      category: 'thought_level',
      name: 'Effort',
      current: 'high',
      values: [
        AgentOptionValue(value: '', name: 'Default'),
        AgentOptionValue(value: 'low', name: 'Low'),
        AgentOptionValue(value: 'high', name: 'High'),
      ],
    ),
  ],
);

model.ThreadRef _marshalThread() => model.ThreadRef(
  host: 'local',
  id: 'a-1',
  project: '/home/u/marshal',
  title: 'Clean up the fixtures',
  kind: model.ThreadKind.agent,
  status: model.ThreadStatus.idle,
  headline: 'Removing the fixtures nobody reads',
  model: 'm',
  lastActive: DateTime.utc(2026, 11, 17, 4, 10),
);

Future<ComposerModel> _pump(
  WidgetTester tester, {
  required AgentOptionsModel options,
}) async {
  final view = ThreadViewState();
  final composer = ComposerModel(
    prompt: (_) async {},
    steer: (_) async {},
    cancel: () async {},
    setMode: (_) async {},
    access: () async =>
        const AccessState(mode: 'act', auto: false, system: false, revision: 1),
    view: view,
    model: 'qwen3-coder',
  );
  await pumpThread(
    tester,
    store: fixtureStore(),
    view: view,
    thread: _marshalThread(),
    composer: ThreadComposer(
      model: composer,
      view: view,
      agentOptions: options,
    ),
  );
  addTearDown(() {
    composer.dispose();
    view.dispose();
  });
  return composer;
}

void main() {
  testWidgets('a Marshal thread names its model and effort', (tester) async {
    final options = AgentOptionsModel(
      read: () async => _marshalOptions(),
      set: (_, _) async => _marshalOptions(current: 'p/m2'),
    );
    addTearDown(options.dispose);
    await options.refresh();
    await _pump(tester, options: options);

    expect(find.text('m'), findsOneWidget);
    expect(find.text('High'), findsOneWidget);
    expect(
      hasTip(tester, find.text('m'), 'The model of this conversation'),
      isTrue,
    );
    expect(
      hasTip(tester, find.text('High'), 'The effort of this conversation'),
      isTrue,
    );
  });

  testWidgets('the Marshal model menu lists the provider second', (
    tester,
  ) async {
    final picks = <(String, String)>[];
    final options = AgentOptionsModel(
      read: () async => _marshalOptions(),
      set: (id, value) async {
        picks.add((id, value));
        return _marshalOptions(current: 'p/m2');
      },
    );
    addTearDown(options.dispose);
    await options.refresh();
    await _pump(tester, options: options);

    await tester.tap(find.text('m'));
    await tester.pumpAndSettle();
    expect(find.text('m2'), findsOneWidget);
    expect(find.text('p'), findsNWidgets(2));

    await tester.tap(find.text('m2'));
    await tester.pumpAndSettle();
    expect(picks, [('model', 'p/m2')]);
    expect(find.text('m2'), findsOneWidget);
  });

  testWidgets('a factory session keeps its label when no options are offered', (
    tester,
  ) async {
    final options = AgentOptionsModel(
      read: () async => const AgentOptions(options: []),
      set: (_, _) async => const AgentOptions(options: []),
    );
    addTearDown(options.dispose);
    await options.refresh();
    final composer = await _pump(tester, options: options);

    expect(find.text(composer.model!), findsOneWidget);
    expect(
      hasTip(
        tester,
        find.text(composer.model!),
        'The model of this conversation',
      ),
      isTrue,
    );
    expect(find.byTooltip('The effort of this conversation'), findsNothing);
  });
}
