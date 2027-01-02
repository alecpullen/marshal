import 'dart:async';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart' show BridgeFailure;
import 'package:marshal_app/src/model/item_overview_store.dart';
import 'package:marshal_app/src/model/model_choices.dart';
import 'package:marshal_app/src/model/work_item_model.dart' as wmodel;
import 'package:marshal_app/src/ui/factory/item_model_sheet.dart';
import 'package:marshal_app/src/ui/factory/work_item_screen.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../model/support.dart';
import '../../support/kit.dart';

const _models = [
  ModelChoice(
    ref: 'opencode-go/deepseek-v4.1-flash',
    provider: 'opencode-go',
    model: 'deepseek-v4.1-flash',
    thinkingLevels: ['low', 'high'],
  ),
  ModelChoice(
    ref: 'ollama-cloud/deepseek-v4.1-flash:1214',
    provider: 'ollama-cloud',
    model: 'deepseek-v4.1-flash:1214',
  ),
];

void main() {
  Future<void> pumpSheet(
    WidgetTester tester, {
    bool follows = false,
    String current = '',
    String currentThinking = '',
    String currentAgent = '',
    List<String> agents = const [],
    Future<void> Function()? onDefault,
    Future<void> Function(String, String)? onModel,
    Future<void> Function(String)? onAgent,
  }) async {
    await pumpKit(
      tester,
      Builder(
        builder: (context) => Btn(
          'open',
          onTap: () => unawaited(
            showItemModelSheet(
              context,
              role: RouteRole.implementer,
              follows: follows,
              defaultWords: 'DeepSeek V4.1 Flash, default effort',
              current: current,
              currentThinking: currentThinking,
              currentAgent: currentAgent,
              agents: agents,
              models: _models,
              onDefault: onDefault ?? () async {},
              onModel: onModel ?? (_, _) async {},
              onAgent: onAgent,
            ),
          ),
        ),
      ),
      height: 900,
    );
    await tester.tap(find.text('open'));
    await tester.pumpAndSettle();
  }

  testWidgets('an item goes back to the default', (tester) async {
    var followed = 0;
    var chosen = 0;
    await pumpSheet(
      tester,
      follows: false,
      current: 'ollama-cloud/deepseek-v4.1-flash:1214',
      onDefault: () async => followed++,
      onModel: (_, _) async => chosen++,
    );
    await tester.tap(find.text('Project default'));
    await tester.pumpAndSettle();
    expect(find.text('Follows the default when it changes'), findsOneWidget);
    await tester.tap(find.text('Follow the default'));
    await tester.pumpAndSettle();
    expect(followed, 1);
    expect(chosen, 0);
  });

  testWidgets('a chosen model is sent for its role only', (tester) async {
    var followed = 0;
    final sent = <(String, String)>[];
    await pumpSheet(
      tester,
      follows: true,
      onDefault: () async => followed++,
      onModel: (model, thinking) async => sent.add((model, thinking)),
    );
    await tester.tap(find.text('Another model'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Choose a model'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('opencode-go/deepseek-v4.1-flash'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('High'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Change the model'));
    await tester.pumpAndSettle();
    expect(followed, 0);
    expect(sent, [('opencode-go/deepseek-v4.1-flash', 'high')]);
  });

  testWidgets('a refusal is said in the sheet', (tester) async {
    await pumpSheet(
      tester,
      follows: true,
      onDefault: () async => throw BridgeFailure(409, 'the item moved'),
    );
    await tester.tap(find.text('Follow the default'));
    await tester.pumpAndSettle();
    expect(find.textContaining('the item moved'), findsOneWidget);
    expect(find.text('Follow the default'), findsOneWidget);
  });

  testWidgets('an agent route is shown and kept', (tester) async {
    final sent = <String>[];
    await pumpSheet(
      tester,
      follows: false,
      currentAgent: 'claude',
      agents: const ['claude', 'codex'],
      onAgent: (agent) async => sent.add(agent),
    );
    expect(find.text('claude'), findsWidgets);
    await tester.tap(find.text('Change the model'));
    await tester.pumpAndSettle();
    expect(sent, ['claude']);
  });

  testWidgets('changing a chosen model keeps its effort', (tester) async {
    final sent = <(String, String)>[];
    await pumpSheet(
      tester,
      follows: false,
      current: 'opencode-go/deepseek-v4.1-flash',
      currentThinking: 'low',
      onModel: (model, thinking) async => sent.add((model, thinking)),
    );
    await tester.tap(find.text('Change the model'));
    await tester.pumpAndSettle();
    expect(sent, [('opencode-go/deepseek-v4.1-flash', 'low')]);
  });

  testWidgets('re-picking the same model keeps its effort', (tester) async {
    final sent = <(String, String)>[];
    await pumpSheet(
      tester,
      follows: false,
      current: 'opencode-go/deepseek-v4.1-flash',
      currentThinking: 'low',
      onModel: (model, thinking) async => sent.add((model, thinking)),
    );
    await tester.tap(find.text('DeepSeek V4.1 Flash'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('opencode-go/deepseek-v4.1-flash').last);
    await tester.pumpAndSettle();
    await tester.tap(find.text('Change the model'));
    await tester.pumpAndSettle();
    expect(sent, [('opencode-go/deepseek-v4.1-flash', 'low')]);
  });

  FactoryItem itemWith({
    String state = 'implementing',
    bool follows = true,
    bool withTurn = true,
    bool reviewPool = false,
  }) {
    final raw = factoryItem(state: state).toJson();
    final config = (raw['draft'] as Map)['config'] as Map;
    config['implementerFollows'] = follows;
    config['reviewerFollows'] = follows;
    if (!reviewPool) {
      config['implementerPool'] = 'builds';
      if (withTurn) {
        raw['effects'] = [
          factoryEffect(
            'implement',
            poolModel: 'opencode-go/deepseek-v4.1-flash',
            poolReason: 'normal priority',
          ).toJson(),
        ];
      }
    } else {
      config['reviewerPool'] = 'reviews';
    }
    // An approved item reads its approval's configuration, and a route change
    // is admitted only on an approved item.
    final approval = factoryApproval().toJson();
    (approval['config'] as Map).addAll(config);
    raw['approvals'] = [approval];
    return FactoryItem.fromJson(raw);
  }

  ItemOverviewView overviewOf(String title) => ItemOverviewView(
    status: ItemOverviewStatus.ready,
    data: FactoryItemOverview.fromJson({
      'itemId': 'x',
      'now': {
        'kind': 'working',
        'title': title,
        'since': '2026-12-24T12:00:00Z',
      },
      'steps': const [],
      'rounds': const [],
      'workers': const [],
      'decisionsChange': false,
    }),
  );

  testWidgets('a working state that is not a turn keeps its words', (
    tester,
  ) async {
    final item = itemWith();
    await pumpKit(
      tester,
      WorkItemScreen(
        item: wmodel.WorkItemView.of('local', item),
        overview: overviewOf('Fixing the failed checks'),
        onChangeModel: (_, _) {},
      ),
      height: 1800,
    );
    expect(find.text('Fixing the failed checks'), findsOneWidget);
    expect(find.text('Building on Opencode Go'), findsNothing);
  });

  testWidgets('a running turn heading names its provider', (tester) async {
    final item = itemWith();
    await pumpKit(
      tester,
      WorkItemScreen(
        item: wmodel.WorkItemView.of('local', item),
        overview: overviewOf('Building the change'),
        onChangeModel: (_, _) {},
      ),
      height: 1800,
    );
    expect(find.text('Building on Opencode Go'), findsOneWidget);
  });

  testWidgets('an ended item offers no change', (tester) async {
    final item = itemWith(state: 'closed');
    await pumpKit(
      tester,
      WorkItemScreen(
        item: wmodel.WorkItemView.of('local', item),
        onChangeModel: (_, _) {},
      ),
      height: 1800,
    );
    expect(find.text('Who does the work'), findsOneWidget);
    expect(find.text('Change'), findsNothing);
  });

  testWidgets('the item says who does the work and offers change', (
    tester,
  ) async {
    final item = itemWith();
    RouteRole? asked;
    await pumpKit(
      tester,
      WorkItemScreen(
        item: wmodel.WorkItemView.of('local', item),
        onChangeModel: (role, follows) => asked = role,
      ),
      height: 1800,
    );
    expect(find.text('Who does the work'), findsOneWidget);
    expect(
      find.text('DeepSeek V4.1 Flash on Opencode Go, default effort'),
      findsOneWidget,
    );
    expect(
      find.textContaining('Project default. Normal priority'),
      findsOneWidget,
    );
    await tester.tap(find.text('Change'));
    await tester.pumpAndSettle();
    expect(asked, RouteRole.implementer);
  });

  testWidgets('a role with no turn names no provider', (tester) async {
    final raw = factoryItem(state: 'implementing').toJson();
    final config = (raw['draft'] as Map)['config'] as Map;
    config['reviewerFollows'] = true;
    config['reviewerPool'] = 'reviews';
    final approval = factoryApproval().toJson();
    final approvalConfig = (approval['config'] as Map);
    approvalConfig['reviewerFollows'] = true;
    approvalConfig['reviewerPool'] = 'reviews';
    raw['approvals'] = [
      {
        ...approval,
        'reviewerPoolRoutes': [
          {'model': 'openscale.so/deepseek-v4.1-flash'},
        ],
      },
    ];
    final item = FactoryItem.fromJson(raw);
    final turns = wmodel.workItemTurnsOf(item, item.approvals.last.config);
    expect(turns.single.label, 'Reviewing');
    expect(turns.single.value, 'DeepSeek V4.1 Flash, default effort');
    expect(
      turns.single.reason,
      'Project default. The provider is chosen when the review starts.',
    );
  });
}
