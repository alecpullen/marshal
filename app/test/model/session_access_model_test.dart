import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/session_access_model.dart';

/// A transport that answers canned replies, keyed by `'<method> <path>'`,
/// and records every request it was handed.
///
/// A key may hold more than one reply: they are answered in turn, the last
/// one repeating, so a test can say that the same route answered differently
/// the second time it was read.
class _Scripted implements Transport {
  _Scripted(this._replies);

  final Map<String, List<Response>> _replies;
  final requests = <Request>[];

  @override
  Future<Response> send(Request request) async {
    requests.add(request);
    final answers = _replies['${request.method} ${request.path}'];
    if (answers == null || answers.isEmpty) {
      return Response(
        status: 404,
        body: jsonEncode({'error': 'no canned route'}),
      );
    }
    return answers.length == 1 ? answers.first : answers.removeAt(0);
  }

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}

/// One project as the bridge reports it. [projectID] null is a project whose
/// bridge has not minted a factory id, which is the one case the access
/// routes cannot name.
ProjectStatus _project({
  String? projectID = 'p-1',
  String root = '/home/u/alpha',
}) => ProjectStatus(
  root: root,
  available: true,
  trust: TrustState.trustTrusted,
  isolation: 'available',
  mcpProjectID: projectID,
);

/// One project's access view as the bridge answers it: the default layer, the
/// effective access and nothing stored on top.
Map<String, dynamic> _viewJSON({String version = 'v1'}) => {
  'state': 'connected',
  'projectId': 'p-1',
  'default': {
    'access': {'read': true, 'createDraft': true},
    'version': version,
  },
  'effective': {'read': true, 'createDraft': true},
  'editable': true,
};

Response _json(Object body) => Response(status: 200, body: jsonEncode(body));

/// The Sessions tab's model: what the access routes answer, and what a save
/// leaves behind when the layer changed underneath it
/// (docs/studio-session-access/design.md §4).
void main() {
  test('a project without a factory id is refused', () async {
    final transport = _Scripted(const {});
    final model = SessionAccessModel(BridgeClient(transport));
    addTearDown(model.dispose);
    final project = _project(projectID: null);

    expect(() => model.projectAccess(project), throwsStateError);
    expect(
      () => model.saveDefault(
        project,
        MarshalAccessView.fromJson(_viewJSON()),
        const MarshalFactoryAccess(createDraft: true),
      ),
      throwsStateError,
    );
    // Nothing was asked of the bridge: the id is missing before any read.
    expect(transport.requests, isEmpty);
  });

  test('a save sends the version it was read with', () async {
    final transport = _Scripted({
      'GET /api/projects': [
        _json([_project().toJson()]),
      ],
      'GET /api/marshal/access': [_json(_viewJSON())],
      'PUT /api/marshal/access/default': [_json(_viewJSON())],
    });
    final model = SessionAccessModel(BridgeClient(transport));
    addTearDown(model.dispose);
    final project = _project();

    final view = await model.projectAccess(project);
    expect(view.default_.version, 'v1');

    final save = await model.saveDefault(
      project,
      view,
      const MarshalFactoryAccess(createDraft: false),
    );

    expect(save.conflicted, isFalse);
    final puts = transport.requests.where(
      (request) =>
          request.method == 'PUT' &&
          request.path == '/api/marshal/access/default',
    );
    expect(puts, hasLength(1));
    final body = puts.single.body;
    expect(body, isA<PutMarshalAccessDefaultRequest>());
    final request = body as PutMarshalAccessDefaultRequest;
    expect(request.projectID, 'p-1');
    expect(request.version, 'v1');
    expect(request.access.createDraft, isFalse);
  });

  test('a 409 answers the layer that won', () async {
    final transport = _Scripted({
      'GET /api/marshal/access': [
        _json(_viewJSON()),
        _json(_viewJSON(version: 'v2')),
      ],
      'PUT /api/marshal/access/default': [
        Response(status: 409, body: jsonEncode({'error': 'version'})),
      ],
    });
    final model = SessionAccessModel(BridgeClient(transport));
    addTearDown(model.dispose);
    final project = _project();

    final view = await model.projectAccess(project);
    final save = await model.saveDefault(
      project,
      view,
      const MarshalFactoryAccess(createDraft: false),
    );

    expect(save.conflicted, isTrue);
    expect(save.stored.default_.version, 'v2');
  });
}
