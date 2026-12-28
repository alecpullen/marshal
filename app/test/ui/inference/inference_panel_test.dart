import 'dart:async';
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

  /// When not null, each share choice adds its own completer here and waits on
  /// it before answering, so a test can hold one provider's choice in flight.
  List<Completer<void>>? hold;

  @override
  Stream<String> lines(Request request) => const Stream.empty();

  @override
  Future<Response> send(Request request) async {
    calls.add(request);
    if (request.path == '/api/models/usage/share') {
      final holding = hold;
      if (holding != null) {
        final waiting = Completer<void>();
        holding.add(waiting);
        await waiting.future;
      }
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


InferenceModel _sharingTwo(_ShareBridge bridge, DateTime now, {ProviderDay? day}) {
  final providerDay = day ?? shareDayFixture(used: true);
  final usage = ProviderUsageModel.fixture(
    hosts: [
      HostPlanUsage(
        host: 'local',
        answer: ProviderUsageAnswer(
          providers: [
            ProviderUsage(
              provider: 'ollama-cloud',
              plan: 'pro',
              observedAt: '2026-12-15T12:00:00Z',
              source: 'poll',
              day: providerDay,
              windows: [
                UsageWindow(
                  label: 'week',
                  used: .82,
                  resetAt: '2026-12-18T12:00:00Z',
                ),
              ],
            ),
            ProviderUsage(
              provider: 'opencode-go',
              plan: 'pro',
              observedAt: '2026-12-15T12:00:00Z',
              source: 'poll',
              day: providerDay,
              windows: [
                UsageWindow(
                  label: 'week',
                  used: .70,
                  resetAt: '2026-12-18T12:00:00Z',
                ),
              ],
            ),
          ],
        ),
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

  testWidgets('a refusal goes when the panel is opened again', (tester) async {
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
    await tester.tap(find.byType(GaugeButton));
    await tester.pumpAndSettle();
    bridge.refuse = false;
    await tester.tap(find.byType(GaugeButton));
    await tester.pumpAndSettle();
    expect(find.textContaining('the host refused the choice'), findsNothing);
  });

  testWidgets('a choice in flight holds its own provider only', (tester) async {
    final bridge = _ShareBridge()..hold = [];
    final model = _sharingTwo(bridge, now);
    addTearDown(model.dispose);
    await pumpKit(
      tester,
      InferenceButton(model: model),
      width: 1000,
      height: 800,
    );
    await tester.tap(find.byType(GaugeButton));
    await tester.pumpAndSettle();
    final more = find.text('Use more today');
    expect(more, findsNWidgets(2));
    // Start the second provider's choice, then the first's, and let the first
    // answer while the second is still in flight.
    await tester.tap(more.last);
    await tester.pump();
    await tester.tap(more.first);
    await tester.pump();
    expect(bridge.hold, hasLength(2));
    bridge.hold![1].complete();
    await tester.pump();
    await tester.pump();
    final posts = bridge.calls
        .where((request) => request.path == '/api/models/usage/share')
        .toList();
    expect(posts, hasLength(2));
    // The second provider's choice is still in flight, so its buttons stay
    // disabled and another press sends nothing.
    await tester.tap(more.last, warnIfMissed: false);
    await tester.pump();
    expect(
      bridge.calls
          .where((request) => request.path == '/api/models/usage/share')
          .length,
      2,
    );
    bridge.hold![0].complete();
    await tester.pump();
    await tester.pump();
  });
}
