import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/inspect_model.dart';
import 'package:marshal_app/src/ui/inspector/inspect_tab.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../support/kit.dart';

/// The node the fixture holds, as `InspectModel.seeded` takes it.
InspectModel _model() => InspectModel.seeded(
  facts: const InspectFacts(
    title: 'read internal/viewmodel/detail.go',
    kind: 'tool',
    actor: 'agent',
    why: 'Find where the fold test reads its fixture',
    took: '120 ms',
    sandbox: 'restricted · network isolated',
    approval: 'auto · read-only',
    callId: 'call_4d1e',
    output: 'Applied 1 read.',
    arguments: '{\n  "path": "internal/viewmodel/detail.go"\n}',
    thinking: ['The fold test loads a fixture beside it.'],
  ),
);

/// A model for a node that was selected: without an id the tab asks for one.
Future<InspectModel> _selected() async {
  final model = _model();
  // A seeded model reads nothing from a bridge, so selecting keeps the facts
  // it was given and only records which node is shown.
  await model.select('n-1');
  return model;
}

void main() {
  testWidgets('the node’s facts are listed, and each tab shows its own body', (
    tester,
  ) async {
    final model = await _selected();
    await pumpKit(
      tester,
      SizedBox(width: 400, height: 800, child: InspectTab(model: model)),
      width: 500,
      height: 900,
    );
    await tester.pumpAndSettle();

    // Decision 11's facts: actor, why, timing, sandbox, approval, call id.
    expect(find.text('read internal/viewmodel/detail.go'), findsOneWidget);
    expect(find.text('Actor'), findsOneWidget);
    expect(find.text('agent'), findsOneWidget);
    expect(
      find.text('Find where the fold test reads its fixture'),
      findsOneWidget,
    );
    expect(find.text('120 ms'), findsOneWidget);
    expect(find.text('restricted · network isolated'), findsOneWidget);
    expect(find.text('auto · read-only'), findsOneWidget);
    expect(find.text('call_4d1e'), findsOneWidget);

    // Output is the tab it opens on.
    expect(find.text('Applied 1 read.'), findsOneWidget);

    // Arguments is that call's own.
    await tester.tap(find.text('Arguments'));
    await tester.pumpAndSettle();
    expect(find.textContaining('internal/viewmodel/detail.go'), findsWidgets);
    expect(find.textContaining('"path"'), findsOneWidget);

    // Thinking is what the node recorded, not an empty panel.
    await tester.tap(find.text('Thinking'));
    await tester.pumpAndSettle();
    expect(
      find.text('The fold test loads a fixture beside it.'),
      findsOneWidget,
    );

    // The model request is read on demand: until it is, the tab says so.
    await tester.tap(find.text('Model request'));
    await tester.pumpAndSettle();
    expect(find.text('Open this tab to read the request.'), findsOneWidget);
  });

  testWidgets('the model request is shown once it has been read', (
    tester,
  ) async {
    final model = await _selected();
    // What the bridge answers when the request has been read.
    model.modelRequest = 'qwen2.5: 12 messages, 4 tool calls.';
    await pumpKit(
      tester,
      SizedBox(width: 400, height: 800, child: InspectTab(model: model)),
      width: 500,
      height: 900,
    );
    await tester.pumpAndSettle();

    await tester.tap(find.text('Model request'));
    await tester.pumpAndSettle();
    expect(find.text('qwen2.5: 12 messages, 4 tool calls.'), findsOneWidget);
  });

  testWidgets('with no node selected the tab asks for one', (tester) async {
    await pumpKit(
      tester,
      SizedBox(width: 400, height: 800, child: InspectTab(model: _model())),
      width: 500,
      height: 900,
    );
    await tester.pumpAndSettle();

    expect(find.byType(StateMessage), findsOneWidget);
    expect(find.text('Select a step to inspect it.'), findsOneWidget);
    expect(find.text('Actor'), findsNothing);
  });

  testWidgets('a failed retry keeps the last good detail as stale', (
    tester,
  ) async {
    final node = NodeDetailResponse(
      node: const WireNode(
        id: 'n1',
        kind: 'tool',
        tool: WireTool(
          name: 'file.edit',
          display: 'Edit file',
          calls: [WireCall(callID: 'call_8f21c0', durationMs: 300)],
        ),
      ),
      detail: const NodeDetail(
        step: StepDetail(owner: 'agent', why: 'Drop the dead entries'),
        calls: [
          CallDetail(
            callID: 'call_8f21c0',
            toolName: 'file.edit',
            output: 'Applied 1 edit.',
          ),
        ],
      ),
    );
    final path = '/api/sessions/s-1/nodes/n1';
    final transport = _Scripted({'GET $path': _answer(node)});
    final model = InspectModel(BridgeClient(transport), sessionId: 's-1');

    await model.select('n1');
    expect(model.stale, isFalse);

    // The retry fails: the facts shown last stay, marked stale.
    transport.answers['GET $path'] = const Response(
      status: 502,
      body: '{"error":"the bridge faulted"}',
    );
    await model.select('n1');
    expect(model.stale, isTrue);

    await pumpKit(
      tester,
      SizedBox(width: 400, height: 800, child: InspectTab(model: model)),
      width: 500,
      height: 900,
    );
    await tester.pumpAndSettle();

    expect(find.text('Edit file'), findsOneWidget);
    expect(find.text('This detail may be behind.'), findsOneWidget);
    expect(find.text('Try again'), findsOneWidget);
    // The stale banner reports the last good read's age, never "now ago".
    expect(find.text('Last updated now ago'), findsNothing);
    expect(find.textContaining('Last updated'), findsOneWidget);
    // The technical detail waits behind Details.
    expect(find.textContaining('HTTP 502'), findsNothing);
    await tester.tap(find.text('Details'));
    await tester.pumpAndSettle();
    expect(find.textContaining('HTTP 502'), findsOneWidget);

    // Retrying once the bridge answers again refreshes the detail.
    transport.answers['GET $path'] = _answer(node);
    await tester.tap(find.text('Try again'));
    await tester.runAsync(() => Future<void>.delayed(Duration.zero));
    await tester.pumpAndSettle();

    expect(model.stale, isFalse);
    expect(find.text('This detail may be behind.'), findsNothing);
    expect(find.text('Edit file'), findsOneWidget);
  });

  testWidgets('a failed read says so, with retry and technical details', (
    tester,
  ) async {
    final transport = _Scripted({
      'GET /api/sessions/s-1/nodes/n1': const Response(
        status: 502,
        body: '{"error":"the bridge faulted"}',
      ),
    });
    final model = InspectModel(BridgeClient(transport), sessionId: 's-1');
    await model.select('n1');
    expect(model.stale, isFalse);

    await pumpKit(
      tester,
      SizedBox(width: 400, height: 800, child: InspectTab(model: model)),
      width: 500,
      height: 900,
    );
    await tester.pumpAndSettle();

    expect(find.text('the bridge faulted'), findsOneWidget);
    expect(find.text('Try again'), findsOneWidget);
    expect(find.textContaining('HTTP 502'), findsNothing);
    await tester.tap(find.text('Details'));
    await tester.pumpAndSettle();
    expect(find.textContaining('HTTP 502'), findsOneWidget);
  });

  testWidgets('a child’s Inspect keeps the parent’s request out', (
    tester,
  ) async {
    final model = await _selected();
    model.modelRequest =
        'The parent agent’s request is not shown for a subagent.';
    await pumpKit(
      tester,
      SizedBox(width: 400, height: 800, child: InspectTab(model: model)),
      width: 500,
      height: 900,
    );
    await tester.pumpAndSettle();

    await tester.tap(find.text('Model request'));
    await tester.pumpAndSettle();
    expect(
      find.text('The parent agent’s request is not shown for a subagent.'),
      findsOneWidget,
    );
  });
}

Response _answer(NodeDetailResponse node) => Response(
  status: 200,
  headers: const {'content-type': 'application/json'},
  body: jsonEncode(node.toJson()),
);

/// A transport answering the routes a test canned, so a widget test reaches
/// the model's failure and recovery without a socket.
class _Scripted implements Transport {
  _Scripted(this.answers);

  final Map<String, Response> answers;

  @override
  Future<Response> send(Request request) async {
    final response = answers['${request.method} ${request.path}'];
    if (response == null) {
      return const Response(status: 404, body: '{"error":"no canned route"}');
    }
    return response;
  }

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}
