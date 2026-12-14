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

/// A client's factory grant (queue plan 5, task 5): the backlog capability is
/// one more entry the client may add and edit, written as an optional boolean
/// that an absent grant reads as off.
void main() {
  Future<void> pump(WidgetTester tester, Widget screen) async {
    // Tall enough for a grant editor with every capability, both authorities
    // and Save on screen, so a tap is a real tap.
    tester.view.physicalSize = const Size(1000, 2400);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: screen),
    );
  }

  /// One grant as the bridge sends it: `backlog` is left out when [backlog] is
  /// null, which is how a grant written before the capability existed reads.
  Map<String, Object?> grantJson({bool? backlog, bool saved = false}) => {
    'clientId': 'c-1',
    'projectId': _projectID,
    'grant': {
      'projectId': _projectID,
      'read': true,
      'createDraft': false,
      'editDraft': false,
      'answerQuestion': false,
      'approveAndQueue': false,
      'approvalAuthority': '',
      'backlog': ?backlog,
    },
    'version': saved ? 'v2' : 'v1',
  };

  testWidgets('the backlog capability round-trips', (tester) async {
    final transport = _Scripted({
      'GET /api/clients': Response(
        status: 200,
        body: jsonEncode([
          {
            'id': 'c-1',
            'name': 'editor',
            'ownerId': 'owner-1',
            'createdAt': '2026-11-17T03:00:00Z',
          },
        ]),
      ),
      'GET /api/clients/c-1/factory-grants/$_projectID': Response(
        status: 200,
        body: jsonEncode(grantJson()),
      ),
      'PUT /api/clients/c-1/factory-grants/$_projectID': Response(
        status: 200,
        body: jsonEncode(grantJson(backlog: true, saved: true)),
      ),
    });
    final model = ClientsModel(
      BridgeClient(transport),
      projects: const [(root: '/home/u/marshal', id: _projectID)],
    );
    addTearDown(model.dispose);
    await model.load();

    await pump(tester, McpTab(model: model));
    await tester.tap(find.text('editor'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('/home/u/marshal'));
    await tester.pumpAndSettle();

    // A grant that never named the capability reads as off; turning it on
    // adds a second capability to the one already granted (Read).
    expect(find.text('Off'), findsWidgets);
    await tester.tap(find.text('Backlog: add and edit entries'));
    await tester.pumpAndSettle();
    expect(find.text('On'), findsNWidgets(2));

    // The editor scrolls: the merge and complete section sits below these
    // capabilities now, so save is reached the way a person reaches it.
    await tester.ensureVisible(find.text('Save the grant'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save the grant'));
    await tester.pumpAndSettle();

    final write = transport.requests.singleWhere(
      (request) => request.method == 'PUT',
    );
    final body = jsonDecode(jsonEncode(write.body! as PutGrantRequest)) as Map;
    expect(
      (body['grant'] as Map)['backlog'],
      isTrue,
      reason: 'the capability is written as part of the whole grant',
    );

    // What the bridge stored is what the editor now shows.
    expect(find.textContaining('Saved for /home/u/marshal'), findsOneWidget);
    expect(find.text('On'), findsNWidgets(2));
  });

  testWidgets('a grant that already grants the backlog reads as on', (
    tester,
  ) async {
    final transport = _Scripted({
      'GET /api/clients': Response(
        status: 200,
        body: jsonEncode([
          {
            'id': 'c-1',
            'name': 'editor',
            'ownerId': 'owner-1',
            'createdAt': '2026-11-17T03:00:00Z',
          },
        ]),
      ),
      'GET /api/clients/c-1/factory-grants/$_projectID': Response(
        status: 200,
        body: jsonEncode(grantJson(backlog: true)),
      ),
      'PUT /api/clients/c-1/factory-grants/$_projectID': Response(
        status: 200,
        body: jsonEncode(grantJson(backlog: false, saved: true)),
      ),
    });
    final model = ClientsModel(
      BridgeClient(transport),
      projects: const [(root: '/home/u/marshal', id: _projectID)],
    );
    addTearDown(model.dispose);
    await model.load();

    await pump(tester, McpTab(model: model));
    await tester.tap(find.text('editor'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('/home/u/marshal'));
    await tester.pumpAndSettle();

    // Read and the backlog are the two capabilities this grant holds.
    expect(find.text('On'), findsNWidgets(2));

    // Turning it off writes that off, which is only possible if the stored
    // capability was read as on.
    await tester.tap(find.text('Backlog: add and edit entries'));
    await tester.pumpAndSettle();
    expect(find.text('On'), findsOneWidget);

    await tester.ensureVisible(find.text('Save the grant'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save the grant'));
    await tester.pumpAndSettle();

    final write = transport.requests.singleWhere(
      (request) => request.method == 'PUT',
    );
    final body = jsonDecode(jsonEncode(write.body! as PutGrantRequest)) as Map;
    expect((body['grant'] as Map)['backlog'], isFalse);
  });
}
