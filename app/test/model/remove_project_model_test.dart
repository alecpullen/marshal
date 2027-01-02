import 'dart:async';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/remove_project_model.dart';

void main() {
  test('load is ready when nothing blocks the removal', () async {
    final removal = removalFixture();
    final model = RemoveProjectModel(
      root: removal.root,
      read: (root) async => removal,
      remove: (_) async => const [],
    );

    await model.load();

    expect(model.state, RemoveProjectState.ready);
    expect(model.removal, same(removal));
    expect(model.disconnect, isFalse);
  });

  test('load is blocked while work items are open', () async {
    final removal = removalFixture(
      openItems: const [
        ProjectRemovalItem(id: 'i-1', title: 'Draft', state: 'queued'),
      ],
    );
    final model = RemoveProjectModel(
      root: removal.root,
      read: (root) async => removal,
      remove: (_) async => const [],
    );

    await model.load();

    expect(model.state, RemoveProjectState.blocked);
    expect(model.removal!.openItems.single.title, 'Draft');
  });

  test('a read that fails leaves the removal unread', () async {
    final model = RemoveProjectModel(
      root: '/home/u/kardexis',
      read: (root) async => throw BridgeFailure(500, 'the host did not answer'),
      remove: (_) async => const [],
    );

    await model.load();

    expect(model.state, RemoveProjectState.unread);
    expect(model.failure, contains('the host did not answer'));
  });

  test('a 409 carries a fresh removal and goes back to blocked', () async {
    final fresh = removalFixture(
      openItems: const [
        ProjectRemovalItem(
          id: 'i-2',
          title: 'Price-alert evaluation',
          state: 'implementing',
        ),
      ],
    );
    final model = RemoveProjectModel(
      root: fresh.root,
      read: (root) async => removalFixture(root: root),
      remove: (_) async => throw BridgeFailure(
        409,
        '1 unfinished work item(s) block removing the project',
        code: 'open_work',
        body: {'removal': fresh.toJson()},
      ),
    );
    await model.load();
    expect(model.state, RemoveProjectState.ready);

    await model.remove();

    expect(model.state, RemoveProjectState.blocked);
    expect(model.removal!.openItems.single.title, 'Price-alert evaluation');
    expect(model.failure, isNull);
  });

  test(
    'a 409 whose removal body does not decode is failed, not stuck',
    () async {
      final model = RemoveProjectModel(
        root: '/home/u/kardexis',
        read: (root) async => removalFixture(root: root),
        remove: (_) async => throw BridgeFailure(
          409,
          '1 unfinished work item(s) block removing the project',
          code: 'open_work',
          body: const {
            'removal': {'root': '/home/u/kardexis', 'openItems': 'not a list'},
          },
        ),
      );
      await model.load();
      expect(model.state, RemoveProjectState.ready);

      await model.remove();

      expect(model.state, RemoveProjectState.failed);
      expect(model.failure, isNotNull);
    },
  );

  test('another refusal is failed and keeps the choice', () async {
    final model = RemoveProjectModel(
      root: '/home/u/kardexis',
      read: (root) async => removalFixture(root: root),
      remove: (_) async => throw BridgeFailure(500, 'nothing was changed'),
    );
    await model.load();
    model.disconnect = true;

    await model.remove();

    expect(model.state, RemoveProjectState.failed);
    expect(model.failure, contains('nothing was changed'));
    expect(model.disconnect, isTrue, reason: 'the choice is kept');
  });

  test('a second remove while one is on its way does nothing', () async {
    final gate = Completer<List<ProjectStatus>>();
    var calls = 0;
    final model = RemoveProjectModel(
      root: '/home/u/kardexis',
      read: (root) async => removalFixture(root: root),
      remove: (_) {
        calls++;
        return gate.future;
      },
    );
    await model.load();

    final first = model.remove();
    final second = model.remove();
    expect(model.state, RemoveProjectState.removing);
    expect(calls, 1);
    gate.complete(const []);
    await first;
    await second;

    expect(calls, 1);
    expect(model.state, RemoveProjectState.removed);
  });

  test('disconnect is false at first and is sent only when chosen', () async {
    final requests = <RemoveProjectRequest>[];
    final model = RemoveProjectModel(
      root: '/home/u/kardexis',
      read: (root) async => removalFixture(root: root),
      remove: (request) async {
        requests.add(request);
        if (requests.length == 1) throw BridgeFailure(500, 'try again');
        return const [];
      },
    );
    await model.load();

    await model.remove();
    expect(requests.single.root, '/home/u/kardexis');
    expect(requests.single.disconnect, isNull);
    expect(requests.single.toJson().containsKey('disconnect'), isFalse);

    model.disconnect = true;
    await model.remove();
    expect(requests.last.disconnect, isTrue);
    expect(requests.last.toJson()['disconnect'], isTrue);
  });
}
