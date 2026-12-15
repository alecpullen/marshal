import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart' show PutGrantRequest;
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/clients_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/library/mcp_tab.dart';

/// A transport that answers canned routes and records what was asked.
class _Scripted implements Transport {
  _Scripted(this._replies);

  final Map<String, Response> _replies;
  final requests = <Request>[];

  @override
  Future<Response> send(Request request) async {
    requests.add(request);
    return _replies['${request.method} ${request.path}'] ??
        Response(status: 404, body: jsonEncode({'error': 'no canned route'}));
  }

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}

/// The id the bridge keys the project's grants by, which is not its root.
const _projectID = '111986a217d85cb5';

/// The run controls are the stop card's actions, served through factory_act
/// (factory-manager design D4): the Studio grants them, and their own
/// authority, beside approval's rather than as part of it.
void main() {
  Future<void> pump(WidgetTester tester, Widget screen) async {
    // Tall enough that the whole grant editor — every capability, both
    // authorities and Save — is on screen, so a tap is a real tap.
    tester.view.physicalSize = const Size(1000, 2400);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: screen),
    );
  }

  /// One grant as the bridge sends it. A capability written before it existed
  /// is left out, which is how an older grant reads.
  Map<String, Object?> grantJson({
    bool? operate,
    String? operateAuthority,
    String approvalAuthority = '',
    bool saved = false,
  }) => {
    'clientId': 'c-1',
    'projectId': _projectID,
    'grant': {
      'projectId': _projectID,
      'read': true,
      'createDraft': false,
      'editDraft': false,
      'answerQuestion': false,
      'approveAndQueue': false,
      'approvalAuthority': approvalAuthority,
      'operate': ?operate,
      'operateAuthority': ?operateAuthority,
    },
    'version': saved ? 'v2' : 'v1',
  };

  Future<ClientsModel> modelFor(_Scripted transport) async {
    final model = ClientsModel(
      BridgeClient(transport),
      projects: const [(root: '/home/u/marshal', id: _projectID)],
    );
    addTearDown(model.dispose);
    await model.load();
    return model;
  }

  Response clients() => Response(
    status: 200,
    body: jsonEncode([
      {
        'id': 'c-1',
        'name': 'editor',
        'ownerId': 'owner-1',
        'createdAt': '2026-11-17T03:00:00Z',
      },
    ]),
  );

  testWidgets('run controls can be granted', (tester) async {
    // The capability and its authority are two facts on the wire, and the
    // bridge refuses the capability without one: the editor writes both.
    final transport = _Scripted({
      'GET /api/clients': clients(),
      'GET /api/clients/c-1/factory-grants/$_projectID': Response(
        status: 200,
        body: jsonEncode(grantJson()),
      ),
      'PUT /api/clients/c-1/factory-grants/$_projectID': Response(
        status: 200,
        body: jsonEncode(
          grantJson(
            operate: true,
            operateAuthority: 'user_directed',
            saved: true,
          ),
        ),
      ),
    });
    final model = await modelFor(transport);

    await pump(tester, McpTab(model: model));
    await tester.tap(find.text('editor'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('/home/u/marshal'));
    await tester.pumpAndSettle();

    // A grant that never named the capability reads as off.
    expect(find.text('Run controls'), findsOneWidget);
    expect(
      find.textContaining('Run controls authority: No authority'),
      findsOneWidget,
    );

    await tester.tap(find.text('Run controls'));
    await tester.pumpAndSettle();
    // The authority row for the run controls is the second one: approval's
    // words come first, and each choice sets only its own capability.
    await tester.tap(find.text('User-directed').at(1));
    await tester.pumpAndSettle();
    expect(
      find.textContaining('Run controls authority: User-directed'),
      findsOneWidget,
    );

    await tester.tap(find.text('Save the grant'));
    await tester.pumpAndSettle();

    final write = transport.requests.singleWhere(
      (request) => request.method == 'PUT',
    );
    final body = jsonDecode(jsonEncode(write.body! as PutGrantRequest)) as Map;
    final grant = body['grant'] as Map;
    expect(
      grant['operate'],
      isTrue,
      reason: 'the capability is written as part of the whole grant',
    );
    expect(
      grant['operateAuthority'],
      'user_directed',
      reason: 'the run controls carry the authority the person chose',
    );
    expect(find.textContaining('Saved for /home/u/marshal'), findsOneWidget);
  });

  testWidgets('run controls have their own authority', (tester) async {
    // Standing approval does not imply standing run controls, and vice
    // versa: choosing one leaves the other exactly as the bridge served it.
    final transport = _Scripted({
      'GET /api/clients': clients(),
      'GET /api/clients/c-1/factory-grants/$_projectID': Response(
        status: 200,
        body: jsonEncode(
          grantJson(
            operate: false,
            operateAuthority: 'user_directed',
            approvalAuthority: 'standing',
          ),
        ),
      ),
      'PUT /api/clients/c-1/factory-grants/$_projectID': Response(
        status: 200,
        body: jsonEncode(
          grantJson(
            operate: true,
            operateAuthority: 'standing',
            approvalAuthority: 'standing',
            saved: true,
          ),
        ),
      ),
    });
    final model = await modelFor(transport);

    await pump(tester, McpTab(model: model));
    await tester.tap(find.text('editor'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('/home/u/marshal'));
    await tester.pumpAndSettle();

    // The two authorities are shown apart: approval standing, run controls
    // user-directed, exactly as served.
    expect(find.textContaining('Approval authority: Standing'), findsOneWidget);
    expect(
      find.textContaining('Run controls authority: User-directed'),
      findsOneWidget,
    );

    await tester.tap(find.text('Run controls'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Standing').at(1));
    await tester.pumpAndSettle();

    await tester.tap(find.text('Save the grant'));
    await tester.pumpAndSettle();

    final write = transport.requests.singleWhere(
      (request) => request.method == 'PUT',
    );
    final body = jsonDecode(jsonEncode(write.body! as PutGrantRequest)) as Map;
    final grant = body['grant'] as Map;
    expect(grant['approvalAuthority'], 'standing');
    expect(grant['operate'], isTrue);
    expect(
      grant['operateAuthority'],
      'standing',
      reason: 'the run controls’ own authority is what changed',
    );
  });
}
