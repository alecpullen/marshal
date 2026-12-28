import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/inference_model.dart';
import 'package:marshal_app/src/model/provider_usage_model.dart';
import 'package:marshal_app/src/ui/inference/inference_button.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../support/inference.dart';
import '../../support/kit.dart';

class _ShareBridge implements Transport {
  final calls = <Request>[];
  bool refuse = false;

  @override
  Stream<String> lines(Request request) => const Stream.empty();

  @override
  Future<Response> send(Request request) async {
    calls.add(request);
    if (request.path == '/api/models/usage/share') {
      if (refuse) {
        return const Response(
          status: 400,
          body: '{"error":"the host refused the choice"}',
        );
      }
      return Response(
        status: 200,
        body: jsonEncode(const ProviderUsageAnswer(providers: []).toJson()),
      );
    }
    return const Response(status: 404, body: '{}');
  }
}

void main() {
  final now = DateTime(2026, 12, 15, 12);

  InferenceModel sharing(_ShareBridge bridge, {ProviderDay? day}) {
    final usage = ProviderUsageModel.fixture(
      hosts: [
        HostPlanUsage(
          host: 'local',
          answer: inferencePlans(
            now,
            day: day ?? shareDayFixture(),
          ).answerFor('local'),
        ),
      ],
      now: () => now,
    );
    return InferenceModel(
      usage: usage,
      healthFor: (_) => null,
      projectsFor: (_) => const [],
      clientFor: (_) => BridgeClient(bridge),
      hosts: () => ['local'],
      now: () => now,
    );
  }

  testWidgets('pressing Use more today sends more for that provider and host', (
    tester,
  ) async {
    final bridge = _ShareBridge();
    final model = sharing(bridge);
    addTearDown(model.dispose);
    await pumpKit(
      tester,
      InferenceButton(model: model),
      width: 1000,
      height: 800,
    );
    await tester.tap(find.byType(GaugeButton));
    await tester.pumpAndSettle();
    expect(find.text('Use more today'), findsOneWidget);
    await tester.tap(find.text('Use more today'));
    await tester.pumpAndSettle();
    final post = bridge.calls.singleWhere(
      (request) => request.path == '/api/models/usage/share',
    );
    expect(post.method, 'POST');
    final body = post.body as ProviderShareRequest;
    expect((body.provider, body.action), ('ollama-cloud', 'more'));
  });

  testWidgets(
    'a refused choice is said under the actions, and the block stays',
    (tester) async {
      final bridge = _ShareBridge()..refuse = true;
      final model = sharing(bridge);
      addTearDown(model.dispose);
      await pumpKit(
        tester,
        InferenceButton(model: model),
        width: 1000,
        height: 800,
      );
      await tester.tap(find.byType(GaugeButton));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Use more today'));
      await tester.pumpAndSettle();
      expect(
        find.textContaining('the host refused the choice'),
        findsOneWidget,
      );
      expect(find.text('Claude'), findsNothing);
      expect(find.text('Ollama Cloud'), findsWidgets);
      expect(find.text('Use more today'), findsOneWidget);
    },
  );

  testWidgets('a phone sheet shows the same block and its choices', (
    tester,
  ) async {
    final bridge = _ShareBridge();
    final model = sharing(bridge);
    addTearDown(model.dispose);
    await pumpKit(
      tester,
      InferenceButton(model: model),
      width: 390,
      height: 800,
    );
    await tester.tap(find.byType(GaugeButton));
    await tester.pumpAndSettle();
    expect(find.text('Inference'), findsWidgets);
    expect(find.text('Use more today'), findsOneWidget);
    await tester.tap(find.text('Use more today'));
    await tester.pumpAndSettle();
    final post = bridge.calls.singleWhere(
      (request) => request.path == '/api/models/usage/share',
    );
    final body = post.body as ProviderShareRequest;
    expect((body.provider, body.action), ('ollama-cloud', 'more'));
  });
}
