import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart' show PutGrantRequest;
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/clients_model.dart';
import 'package:marshal_app/src/model/local_time.dart' show exactTimeLabel;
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

/// A client's factory grant (factory-manager plan 6, task 3): merging and
/// completing are their own capability and authority, the standing authority is
/// asked for before it is stored, and a grant that was made says when and from
/// where.
void main() {
  Future<void> pump(WidgetTester tester, Widget screen) async {
    tester.view.physicalSize = const Size(1000, 1000);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: screen),
    );
  }

  /// One grant as the bridge sends it. The merge fields are left out when they
  /// are null, which is how a grant written before they existed reads.
  Map<String, Object?> grantJson({
    bool? operate,
    String? operateAuthority,
    bool? merge,
    String? mergeAuthority,
    Map<String, Object?>? mergeStanding,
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
      'approvalAuthority': 'user_directed',
      'operate': ?operate,
      'operateAuthority': ?operateAuthority,
      'merge': ?merge,
      'mergeAuthority': ?mergeAuthority,
      'mergeStanding': ?mergeStanding,
    },
    'version': saved ? 'v2' : 'v1',
  };

  /// A model that has read one grant, on the screen where it is edited.
  Future<ClientsModel> open(WidgetTester tester, _Scripted transport) async {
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
    return model;
  }

  Map<String, Object?> clients = {
    'id': 'c-1',
    'name': 'editor',
    'ownerId': 'owner-1',
    'createdAt': '2026-11-17T03:00:00Z',
  };

  testWidgets('standing merge asks first', (tester) async {
    final transport = _Scripted({
      'GET /api/clients': Response(status: 200, body: jsonEncode([clients])),
      'GET /api/clients/c-1/factory-grants/$_projectID': Response(
        status: 200,
        body: jsonEncode(grantJson()),
      ),
      'PUT /api/clients/c-1/factory-grants/$_projectID': Response(
        status: 200,
        body: jsonEncode(
          grantJson(merge: true, mergeAuthority: 'standing', saved: true),
        ),
      ),
    });
    await open(tester, transport);

    // Merging is its own row, and a grant that never named it reads as off.
    await tester.ensureVisible(find.text('Merge and complete'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Merge and complete'));
    await tester.pumpAndSettle();

    // Choosing standing asks first: the screen says what it allows and writes
    // nothing until the person agrees.
    await tester.ensureVisible(find.text('Standing').last);
    await tester.pumpAndSettle();
    await tester.tap(find.text('Standing').last);
    await tester.pumpAndSettle();
    expect(find.text('Allow Marshal to merge without asking?'), findsOneWidget);
    expect(
      find.textContaining('without asking you, whenever the factory’s checks'),
      findsOneWidget,
    );
    expect(
      transport.requests.where((request) => request.method == 'PUT'),
      isEmpty,
      reason: 'asking is not saving',
    );

    await tester.tap(find.text('Allow standing merges'));
    await tester.pumpAndSettle();
    expect(find.text('Merge and complete authority: Standing'), findsOneWidget);

    await tester.tap(find.text('Save the grant'));
    await tester.pumpAndSettle();

    final write = transport.requests.singleWhere(
      (request) => request.method == 'PUT',
    );
    final body = jsonDecode(jsonEncode(write.body! as PutGrantRequest)) as Map;
    final grant = body['grant'] as Map;
    expect(grant['merge'], isTrue);
    expect(grant['mergeAuthority'], 'standing');
    // The record is the bridge's to stamp, so the surface sends none of its
    // own: a record this app wrote could claim a grant nobody made.
    expect(grant.containsKey('mergeStanding'), isFalse);
    // Choosing merging said nothing about approval.
    expect(grant['approvalAuthority'], 'user_directed');
  });

  testWidgets('the grant shows when it was made', (tester) async {
    final transport = _Scripted({
      'GET /api/clients': Response(status: 200, body: jsonEncode([clients])),
      'GET /api/clients/c-1/factory-grants/$_projectID': Response(
        status: 200,
        body: jsonEncode(
          grantJson(
            merge: true,
            mergeAuthority: 'standing',
            mergeStanding: {
              'grantedAt': '2026-12-12T09:30:00Z',
              'grantedBy': 'studio',
            },
          ),
        ),
      ),
    });
    await open(tester, transport);

    expect(find.text('Merge and complete authority: Standing'), findsOneWidget);
    expect(
      find.textContaining(
        'Granted ${exactTimeLabel(DateTime.utc(2026, 12, 12, 9, 30))} '
        'via studio.',
      ),
      findsOneWidget,
    );
  });

  testWidgets('a standing value with no record says it grants nothing', (
    tester,
  ) async {
    final transport = _Scripted({
      'GET /api/clients': Response(status: 200, body: jsonEncode([clients])),
      'GET /api/clients/c-1/factory-grants/$_projectID': Response(
        status: 200,
        body: jsonEncode(grantJson(mergeAuthority: 'standing')),
      ),
    });
    await open(tester, transport);

    // A hand-written standing value is not a grant: the bridge treats it as
    // user-directed, and the screen says that rather than showing no line at
    // all.
    expect(
      find.textContaining('it acts as user-directed until a surface grants it'),
      findsOneWidget,
    );
  });

  testWidgets('the standing confirmation does not follow the tab to another '
      'project', (tester) async {
    const otherID = 'abababababababab';
    final transport = _Scripted({
      'GET /api/clients': Response(status: 200, body: jsonEncode([clients])),
      'GET /api/clients/c-1/factory-grants/$_projectID': Response(
        status: 200,
        body: jsonEncode(grantJson()),
      ),
      'GET /api/clients/c-1/factory-grants/$otherID': Response(
        status: 200,
        body: jsonEncode({
          'clientId': 'c-1',
          'projectId': otherID,
          'grant': {
            'projectId': otherID,
            'read': true,
            'approvalAuthority': 'user_directed',
          },
          'version': 'v1',
        }),
      ),
    });

    final model = ClientsModel(
      BridgeClient(transport),
      projects: const [
        (root: '/home/u/marshal', id: _projectID),
        (root: '/home/u/other', id: otherID),
      ],
    );
    addTearDown(model.dispose);
    await model.load();
    await pump(tester, McpTab(model: model));
    await tester.tap(find.text('editor'));
    await tester.pumpAndSettle();

    // Ask for standing merge on the first project, then leave without
    // answering.
    await tester.tap(find.text('/home/u/marshal'));
    await tester.pumpAndSettle();
    await tester.ensureVisible(find.text('Standing').last);
    await tester.pumpAndSettle();
    await tester.tap(find.text('Standing').last);
    await tester.pumpAndSettle();
    expect(find.text('Allow Marshal to merge without asking?'), findsOneWidget);

    await tester.ensureVisible(find.text('Back to the client'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Back to the client'));
    await tester.pumpAndSettle();

    // The other project's editor asks nothing: the confirmation belonged to
    // the project it was opened in, and answering it here would have granted
    // standing merge on work the person never saw.
    await tester.tap(find.text('/home/u/other'));
    await tester.pumpAndSettle();
    expect(
      find.text('Allow Marshal to merge without asking?'),
      findsNothing,
      reason: 'the confirmation carried over to another project',
    );
    expect(find.text('Allow standing merges'), findsNothing);
  });

  testWidgets('choosing a merge authority keeps the run controls', (
    tester,
  ) async {
    // Merging and the run controls are independent capabilities, each with its
    // own authority (factory-manager design D4 and D6). A write that chose one
    // and dropped the other would clear a grant the person still holds, so the
    // grant builder carries every field it does not own.
    final transport = _Scripted({
      'GET /api/clients': Response(status: 200, body: jsonEncode([clients])),
      'GET /api/clients/c-1/factory-grants/$_projectID': Response(
        status: 200,
        body: jsonEncode(
          grantJson(operate: true, operateAuthority: 'standing'),
        ),
      ),
      'PUT /api/clients/c-1/factory-grants/$_projectID': Response(
        status: 200,
        body: jsonEncode(
          grantJson(
            operate: true,
            operateAuthority: 'standing',
            merge: true,
            mergeAuthority: 'user_directed',
            saved: true,
          ),
        ),
      ),
    });
    await open(tester, transport);

    await tester.ensureVisible(find.text('Merge and complete'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Merge and complete'));
    await tester.pumpAndSettle();

    // User-directed is stored at once, so no confirmation stands in the way.
    await tester.ensureVisible(find.text('User-directed').last);
    await tester.pumpAndSettle();
    await tester.tap(find.text('User-directed').last);
    await tester.pumpAndSettle();
    expect(
      find.text('Merge and complete authority: User-directed'),
      findsOneWidget,
    );

    await tester.ensureVisible(find.text('Save the grant'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save the grant'));
    await tester.pumpAndSettle();

    final write = transport.requests.singleWhere(
      (request) => request.method == 'PUT',
    );
    final body = jsonDecode(jsonEncode(write.body! as PutGrantRequest)) as Map;
    final grant = body['grant'] as Map;
    expect(grant['merge'], isTrue);
    expect(grant['mergeAuthority'], 'user_directed');
    // Everything the write did not touch is exactly as it was.
    expect(grant['operate'], isTrue);
    expect(grant['operateAuthority'], 'standing');
    expect(grant['approvalAuthority'], 'user_directed');
  });
}
