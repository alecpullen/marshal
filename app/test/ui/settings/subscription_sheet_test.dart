import 'dart:async';
import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/connections_model.dart';
import 'package:marshal_app/src/model/subscription_sign_in_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/settings/connection_forms.dart';
import 'package:marshal_app/src/ui/settings/subscription_sheet.dart';

/// A transport with canned routes and one-shot answers, recording what the
/// client sent.
class _Scripted implements Transport {
  _Scripted(this.replies);

  final Map<String, Response> replies;
  final Map<String, List<Response>> once = {};
  final requests = <Request>[];

  void replyOnce(String method, String path, Response response) =>
      once.putIfAbsent('$method $path', () => []).add(response);

  @override
  Future<Response> send(Request request) async {
    requests.add(request);
    final key = '${request.method} ${request.path}';
    final queued = once[key];
    if (queued != null && queued.isNotEmpty) return queued.removeAt(0);
    return replies[key] ??
        Response(
          status: 404,
          body: jsonEncode({'error': 'no canned route for $key'}),
        );
  }

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}

Response _json(Object value) => Response(status: 200, body: jsonEncode(value));

Map<String, dynamic> _waiting({
  String code = 'WXKT-4R9QZ',
  String url = 'https://auth.openai.com/codex/device',
  String? expiresAt,
}) => {
  'state': 'waiting',
  'url': url,
  'code': code,
  'expiresAt':
      expiresAt ??
      DateTime.now().add(const Duration(minutes: 15)).toUtc().toIso8601String(),
  'kept': 'file',
};

Map<String, dynamic> _modelsBody() => {
  'providers': <String, dynamic>{},
  'models': <String, dynamic>{},
  'overrides': <String, dynamic>{},
  'discovered': <String, dynamic>{},
  'customAgents': <String>[],
  'budgets': {
    'dailyUsd': 0,
    'perAgentUsd': 0,
    'onDailyCap': 'pause',
    'onAgentCap': 'pause',
  },
};

const _templates = [
  {
    'id': 'openai-codex',
    'label': 'OpenAI (ChatGPT subscription)',
    'type': 'openai_codex',
    'baseUrl': 'https://chatgpt.com/backend-api',
    'auth': 'oauth',
    'toolCalling': true,
  },
];

_Scripted _baseRoutes() => _Scripted({
  'GET /api/repos': _json(const []),
  'GET /api/credentials': _json(const []),
  'GET /api/models': _json(_modelsBody()),
  'GET /api/models/templates': _json(_templates),
});

Future<void> _pumpOpen(
  WidgetTester tester,
  ConnectionsModel model, {
  String name = 'codex-sub',
  String host = '127.0.0.1',
}) async {
  await tester.pumpWidget(
    LinkOpener(
      open: (_) {},
      child: EmberApp(
        brightness: Brightness.light,
        home: Builder(
          builder: (context) => Center(
            child: Btn(
              'Open sign in',
              onTap: () => unawaited(
                showSubscriptionSheet(context, model, name: name, host: host),
              ),
            ),
          ),
        ),
      ),
    ),
  );
  await tester.tap(find.text('Open sign in'));
  await tester.pump();
  await tester.pump(const Duration(milliseconds: 250));
}

Future<void> _pumpFixture(WidgetTester tester, Widget child) async {
  await tester.pumpWidget(
    EmberApp(
      brightness: Brightness.light,
      home: Center(
        child: ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: Layout.reading),
          child: Surface(level: SurfaceLevel.card, child: child),
        ),
      ),
    ),
  );
  await tester.pump();
}

Widget _sheet(
  SubscriptionSignInModel signIn, {
  ProbeAnswer? fixedProbe,
  bool fixedProbing = false,
}) {
  final model = ConnectionsModel.fixture();
  return Builder(
    builder: (context) => buildSubscriptionSignInSheet(
      context,
      model: model,
      signIn: signIn,
      name: 'openai-codex',
      host: '127.0.0.1',
      fixedProbe: fixedProbe,
      fixedProbing: fixedProbing,
    ),
  );
}

void main() {
  Future<void> pumpPage(WidgetTester tester, Widget home) async {
    tester.view.physicalSize = const Size(1000, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      LinkOpener(
        open: (_) {},
        child: EmberApp(brightness: Brightness.light, home: home),
      ),
    );
  }

  testWidgets('add provider starts with the subscription', (tester) async {
    final transport = _baseRoutes()
      ..replies['POST /api/models/providers/openai-codex/sign-in'] = _json(
        _waiting(code: 'TEMPLATE-CODE'),
      );
    final model = ConnectionsModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();
    await pumpPage(
      tester,
      Builder(
        builder: (context) => Center(
          child: Btn(
            'Add provider',
            onTap: () =>
                unawaited(showProviderSheet(context, model, host: '127.0.0.1')),
          ),
        ),
      ),
    );
    await tester.tap(find.text('Add provider'));
    await tester.pumpAndSettle();

    expect(find.text('ChatGPT subscription'), findsOneWidget);
    expect(
      find.text('Sign in with your account. No API key needed'),
      findsOneWidget,
    );
    expect(find.text('or use a key or an address'), findsOneWidget);

    await tester.tap(find.text('ChatGPT subscription'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 250));
    expect(find.text('Sign in to ChatGPT'), findsOneWidget);
    expect(find.text('TEMPLATE-CODE'), findsOneWidget);
    await tester.tap(find.text('Cancel'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 250));
  });

  testWidgets('it shows the page, the code and the time left', (tester) async {
    final transport = _baseRoutes()
      ..replies['POST /api/models/providers/codex-sub/sign-in'] = _json(
        _waiting(),
      );
    final model = ConnectionsModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await _pumpOpen(tester, model);

    expect(find.text('Sign in to ChatGPT'), findsOneWidget);
    expect(find.text('Open this page on any device'), findsOneWidget);
    expect(find.text('https://auth.openai.com/codex/device'), findsOneWidget);
    expect(find.text('Open the page'), findsOneWidget);
    expect(find.text('Copy link'), findsOneWidget);
    expect(find.text('Enter this code there'), findsOneWidget);
    expect(find.text('WXKT-4R9QZ'), findsOneWidget);
    expect(find.text('Copy'), findsOneWidget);
    expect(find.text('Waiting for you to approve it'), findsOneWidget);
    expect(
      find.byWidgetPredicate(
        (widget) =>
            widget is Text &&
            RegExp(r'^\d{1,2}:\d{2}$').hasMatch(widget.data ?? ''),
      ),
      findsOneWidget,
    );
    await tester.tap(find.text('Cancel'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 250));
  });

  testWidgets('it says the sign-in is kept in a file that is not encrypted', (
    tester,
  ) async {
    final transport = _baseRoutes()
      ..replies['POST /api/models/providers/codex-sub/sign-in'] = _json(
        _waiting(),
      );
    final model = ConnectionsModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await _pumpOpen(tester, model, host: '127.0.0.1');
    expect(
      find.text(
        'The sign-in will be kept on 127.0.0.1 in a private file, because it '
        'has no keyring. The file is not encrypted.',
      ),
      findsOneWidget,
    );
    await tester.tap(find.text('Cancel'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 250));
  });

  testWidgets('it says signed in by itself', (tester) async {
    final transport = _baseRoutes()
      ..replies['POST /api/models/providers/codex-sub/sign-in'] = _json({
        'state': 'in',
        'kept': 'file',
        'plan': 'plus',
      })
      ..replies['POST /api/models/probe'] = _json({
        'models': [
          for (var i = 0; i < 6; i++)
            {'id': 'gpt-5.6-$i', 'contextWindow': 131072},
        ],
      });
    final model = ConnectionsModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await _pumpOpen(tester, model);
    await tester.pumpAndSettle();

    expect(find.text('Signed in'), findsOneWidget);
    expect(find.text('ChatGPT Plus · 6 models'), findsOneWidget);
    expect(find.text('Done'), findsOneWidget);
    expect(find.text('Choose where it is used'), findsOneWidget);
    expect(
      transport.requests.where((r) => r.path == '/api/models/probe'),
      hasLength(1),
    );
  });

  testWidgets('it says reading its models while the probe runs', (
    tester,
  ) async {
    final probe = Completer<Response>();
    final transport = _baseRoutes()
      ..replies['POST /api/models/providers/codex-sub/sign-in'] = _json({
        'state': 'in',
        'kept': 'file',
        'plan': 'plus',
      });
    final gated = _GatedProbe(transport, probe.future);
    final model = ConnectionsModel(BridgeClient(gated));
    addTearDown(model.dispose);
    await _pumpOpen(tester, model);

    expect(find.text('Reading its models'), findsOneWidget);
    probe.complete(
      _json({
        'models': [
          {'id': 'gpt-6-astra'},
        ],
      }),
    );
    await tester.pumpAndSettle();
    expect(find.text('ChatGPT Plus · 1 model'), findsOneWidget);
  });

  testWidgets('a code that ran out offers a new one', (tester) async {
    final transport = _baseRoutes()
      ..replies['POST /api/models/providers/codex-sub/sign-in'] = _json(
        _waiting(),
      );
    transport.replyOnce(
      'POST',
      '/api/models/providers/codex-sub/sign-in',
      _json({
        'state': 'failed',
        'reason': 'expired',
        'message': 'The sign-in code ran out',
        'kept': 'file',
      }),
    );
    final model = ConnectionsModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await _pumpOpen(tester, model);

    expect(find.text('The code ran out'), findsOneWidget);
    expect(find.textContaining('device code sign-in'), findsOneWidget);
    expect(find.text('Get a new code'), findsOneWidget);

    await tester.tap(find.text('Get a new code'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 250));
    expect(find.text('WXKT-4R9QZ'), findsOneWidget);
    expect(find.text('Waiting for you to approve it'), findsOneWidget);
    await tester.tap(find.text('Cancel'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 250));
  });

  testWidgets('each failure has its own words', (tester) async {
    final cases = <String, (String, String)>{
      'refused': ('ChatGPT refused the sign-in', 'It ended the sign-in.'),
      'unavailable': (
        'ChatGPT did not offer a sign-in code',
        'may not allow signing in with a code',
      ),
      'network': (
        'This host could not reach ChatGPT',
        'Check the connection and get a new code.',
      ),
      'storage': ('This host cannot keep the sign-in', 'sign_ins = "file"'),
    };
    for (final entry in cases.entries) {
      final message = entry.key == 'storage'
          ? 'Set [credentials] sign_ins = "file" in the config.'
          : entry.key == 'network'
          ? ''
          : 'the host said ${entry.key}';
      final signIn = SubscriptionSignInModel.fixture(
        signIn: ProviderSignIn(
          state: 'failed',
          reason: entry.key,
          message: message,
          kept: 'file',
        ),
      );
      await _pumpFixture(tester, _sheet(signIn));
      expect(find.text(entry.value.$1), findsOneWidget, reason: entry.key);
      expect(
        find.textContaining(entry.value.$2),
        findsOneWidget,
        reason: entry.key,
      );
      if (entry.key == 'refused' || entry.key == 'unavailable') {
        expect(
          find.textContaining('Security in ChatGPT’s settings'),
          findsOneWidget,
          reason: entry.key,
        );
      }
      if (entry.key == 'storage') {
        expect(find.text(message), findsOneWidget);
      }
    }
  });

  testWidgets('cancel ends it on the host', (tester) async {
    final transport = _baseRoutes()
      ..replies['POST /api/models/providers/codex-sub/sign-in'] = _json(
        _waiting(),
      )
      ..replies['DELETE /api/models/providers/codex-sub/sign-in'] = _json({
        'state': 'out',
        'kept': 'file',
      });
    final model = ConnectionsModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await _pumpOpen(tester, model);

    await tester.tap(find.text('Cancel'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 250));

    final deletes = transport.requests.where((r) => r.method == 'DELETE');
    expect(deletes, hasLength(1));
    expect(deletes.single.path, '/api/models/providers/codex-sub/sign-in');
    expect(find.text('Sign in to ChatGPT'), findsNothing);
  });

  testWidgets('the code is whole at 320 and at twice the text size', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(320, 700);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final signIn = SubscriptionSignInModel.fixture(
      signIn: ProviderSignIn(
        state: 'waiting',
        url: 'https://auth.openai.com/codex/device',
        code: 'WXKT-4R9QZ',
        expiresAt: DateTime.now()
            .add(const Duration(minutes: 14))
            .toIso8601String(),
        kept: 'file',
      ),
    );
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: MediaQuery(
          data: const MediaQueryData(textScaler: TextScaler.linear(2)),
          child: SingleChildScrollView(child: _sheet(signIn)),
        ),
      ),
    );
    await tester.pump();
    expect(tester.takeException(), isNull);
    expect(find.text('WXKT-4R9QZ'), findsOneWidget);
  });
}

/// A transport whose probe request waits for [probe] before it answers, so a
/// test can see the reading state.
class _GatedProbe implements Transport {
  _GatedProbe(this.inner, this.probe);

  final _Scripted inner;
  final Future<Response> probe;

  @override
  Future<Response> send(Request request) async {
    if (request.method == 'POST' && request.path == '/api/models/probe') {
      inner.requests.add(request);
      return probe;
    }
    return inner.send(request);
  }

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}
