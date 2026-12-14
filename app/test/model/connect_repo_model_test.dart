import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/connect_repo_model.dart';

/// A transport that answers canned routes and records what was asked, so a
/// model test exercises the client and its routes without a socket.
class _Scripted implements Transport {
  _Scripted(this._replies);

  /// `METHOD /route` to the answer it gets.
  final Map<String, Response> _replies;

  /// Every request, oldest first.
  final requests = <Request>[];

  @override
  Future<Response> send(Request request) async {
    requests.add(request);
    final reply = _replies['${request.method} ${request.path}'];
    return reply ??
        Response(
          status: 404,
          body: jsonEncode({'error': 'no canned route for ${request.path}'}),
        );
  }

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}

/// Connecting a repository from the Studio (F9 B1): the id a URL suggests, the
/// repository the bridge kept, and its refusal in its own words.
void main() {
  Map<String, Object?> repoJson({
    String id = 'acme-marshal',
    String url = 'https://github.com/acme/marshal.git',
  }) => {'id': id, 'url': url, 'ownerId': 'owner-1', 'forge': 'github'};

  test('the id comes from the repository URL', () {
    expect(
      ConnectRepoModel.idFor('https://github.com/acme/marshal.git'),
      'acme-marshal',
    );
    // A trailing slash and a query string name nothing extra.
    expect(
      ConnectRepoModel.idFor('https://github.com/acme/marshal/'),
      'acme-marshal',
    );
    expect(
      ConnectRepoModel.idFor('https://github.com/acme/marshal?ref=main'),
      'acme-marshal',
    );
  });

  test('registering stores the repository', () async {
    final transport = _Scripted({
      'POST /api/repos': Response(status: 201, body: jsonEncode(repoJson())),
    });
    final model = ConnectRepoModel(BridgeClient(transport));
    addTearDown(model.dispose);

    await model.register(
      url: 'https://github.com/acme/marshal.git',
      id: 'acme-marshal',
    );

    expect(model.busy, isFalse);
    expect(model.failure, isNull);
    expect(model.registered!.id, 'acme-marshal');
    final post = transport.requests.single;
    expect(post.method, 'POST');
    expect(post.path, '/api/repos');
    final sent = post.body! as Repo;
    expect(sent.id, 'acme-marshal');
    expect(sent.url, 'https://github.com/acme/marshal.git');
  });

  test('a refusal is reported in the bridge\'s words', () async {
    final transport = _Scripted({
      'POST /api/repos': Response(
        status: 409,
        body: jsonEncode({'error': 'repo id acme-marshal is taken'}),
      ),
    });
    final model = ConnectRepoModel(BridgeClient(transport));
    addTearDown(model.dispose);

    await model.register(
      url: 'https://github.com/acme/marshal.git',
      id: 'acme-marshal',
    );

    expect(model.registered, isNull);
    expect(model.failure, contains('repo id acme-marshal is taken'));
  });

  group('the API base a self-hosted forge needs', () {
    test('is suggested from the repository URL\'s host', () {
      expect(
        ConnectRepoModel.apiBaseFor('https://git.example.com/acme/widgets.git'),
        'https://git.example.com/api/v1',
      );
      // An scp-like remote names the same host.
      expect(
        ConnectRepoModel.apiBaseFor('git@git.example.com:acme/widgets.git'),
        'https://git.example.com/api/v1',
      );
      // A URL naming no host suggests nothing, so the person is asked.
      expect(ConnectRepoModel.apiBaseFor('/home/me/projects/widgets'), '');
    });

    test('must be an absolute http(s) URL with a host', () {
      expect(
        ConnectRepoModel.apiBaseProblem('https://git.example.com/api/v1'),
        isNull,
      );
      expect(
        ConnectRepoModel.apiBaseProblem('http://127.0.0.1:3000/api/v1'),
        isNull,
      );
      // Empty, relative, schemeless and hostless are all refused.
      expect(ConnectRepoModel.apiBaseProblem(''), isNotNull);
      expect(ConnectRepoModel.apiBaseProblem('/api/v1'), isNotNull);
      expect(
        ConnectRepoModel.apiBaseProblem('git.example.com/api/v1'),
        isNotNull,
      );
      expect(ConnectRepoModel.apiBaseProblem('https://'), isNotNull);
      expect(
        ConnectRepoModel.apiBaseProblem('ftp://git.example.com/api/v1'),
        isNotNull,
      );
    });

    test('is sent with the repository, and GitHub sends none', () async {
      final transport = _Scripted({
        'POST /api/repos': Response(status: 201, body: jsonEncode(repoJson())),
      });
      final model = ConnectRepoModel(BridgeClient(transport));
      addTearDown(model.dispose);

      await model.register(
        url: 'https://git.example.com/acme/widgets.git',
        id: 'acme-widgets',
        forge: 'forgejo',
        apiBase: 'https://git.example.com/api/v1',
      );
      final sent = transport.requests.single.body! as Repo;
      expect(sent.forge, 'forgejo');
      expect(sent.apiBase, 'https://git.example.com/api/v1');
    });
  });
}
