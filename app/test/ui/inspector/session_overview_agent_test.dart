import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/session_overview.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/thread_ref.dart';
import 'package:marshal_app/src/ui/inspector/session_overview.dart';
import 'package:marshal_app/src/ui/kit/kit.dart' hide ThreadKind;

StackStore _store() => StackStore.seeded(
  const StackSnapshot(
    sessionID: 's-1',
    rev: 1,
    roots: ['turn:1'],
    nodes: [
      WireNode(id: 'turn:1', kind: 'turn', children: ['msg:1']),
      WireNode(
        id: 'msg:1',
        kind: 'message',
        parent: 'turn:1',
        message: WireMessage(role: 'user', content: 'Go.'),
      ),
    ],
  ),
);

ThreadRef _thread({
  String? agent,
  String? model,
  String? effort,
  String? provider,
  String? preset,
}) => ThreadRef(
  host: 'local',
  id: 's-1',
  project: '/w/alpha',
  title: 'Session',
  kind: ThreadKind.session,
  status: ThreadStatus.idle,
  headline: '',
  lastActive: DateTime.utc(2026, 11, 17, 4),
  agent: agent,
  model: model,
  effort: effort,
  provider: provider,
  preset: preset,
);

Future<void> _pump(WidgetTester tester, SessionOverview overview) async {
  tester.view.physicalSize = const Size(1280, 800);
  tester.view.devicePixelRatio = 1;
  addTearDown(tester.view.reset);
  await tester.pumpWidget(
    EmberApp(
      brightness: Brightness.light,
      home: SizedBox(
        width: 400,
        height: 700,
        child: SessionOverviewPanel(overview: overview),
      ),
    ),
  );
  await tester.pumpAndSettle();
}

void main() {
  testWidgets('an external agent row names the agent, model and effort', (
    tester,
  ) async {
    final store = _store();
    addTearDown(store.dispose);
    await _pump(
      tester,
      SessionOverview.fromStack(
        store,
        thread: _thread(
          agent: 'Claude Agent',
          model: 'Opus 5.6',
          effort: 'High',
        ),
      ),
    );
    expect(find.text('Agent'), findsOneWidget);
    expect(find.text('Claude Agent · Opus 5.6 · High'), findsOneWidget);
    expect(find.text('Route'), findsNothing);
  });

  testWidgets('an agent row leaves out what is not known', (tester) async {
    final store = _store();
    addTearDown(store.dispose);
    await _pump(
      tester,
      SessionOverview.fromStack(
        store,
        thread: _thread(agent: 'Claude Agent', model: 'Opus 5.6'),
      ),
    );
    expect(find.text('Claude Agent · Opus 5.6'), findsOneWidget);

    final alone = _store();
    addTearDown(alone.dispose);
    await _pump(
      tester,
      SessionOverview.fromStack(alone, thread: _thread(agent: 'Claude Agent')),
    );
    expect(find.text('Claude Agent'), findsOneWidget);
  });

  testWidgets('an older daemon\'s Marshal route is never shown', (
    tester,
  ) async {
    final store = _store();
    addTearDown(store.dispose);
    await _pump(
      tester,
      SessionOverview.fromStack(
        store,
        thread: _thread(
          agent: 'Claude Agent',
          model: 'deepseek-v4.1-flash',
          provider: 'ollama-cloud',
          preset: 'ollama-cloud/deepseek-v4.1-flash',
        ),
      ),
    );
    expect(find.textContaining('deepseek'), findsNothing);
    expect(find.textContaining('ollama'), findsNothing);
    expect(find.text('Agent'), findsOneWidget);
    expect(find.text('Route'), findsNothing);
  });

  testWidgets('a Marshal session keeps its Route row', (tester) async {
    final store = _store();
    addTearDown(store.dispose);
    await _pump(
      tester,
      SessionOverview.fromStack(
        store,
        thread: _thread(model: 'qwen3', provider: 'local'),
      ),
    );
    expect(find.text('Route'), findsOneWidget);
    expect(find.text('qwen3 · local'), findsOneWidget);
  });
}
