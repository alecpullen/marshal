import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart' as contract;
import 'package:marshal_app/src/client/fleet_profiles.dart';
import 'package:marshal_app/src/client/host.dart' show HostKind, HostReach;
import 'package:marshal_app/src/model/fleet_store.dart'
    show HostTunnel, HostView;
import 'package:marshal_app/src/model/hosts_model.dart';

/// The `marshal fleet` commands as a test scripts them: every one is recorded
/// in the order it ran, and each can be made to fail.
class _Runner implements FleetProfiles {
  @override
  bool get supported => true;

  /// Every command, in the order it ran: "add studio me@studio", "remove
  /// studio", …
  final calls = <String>[];

  /// What `add` answers with, when it fails.
  Object? addFailure;

  @override
  Future<void> add(String name, String destination) async {
    calls.add('add $name $destination');
    final failure = addFailure;
    if (failure != null) throw failure;
  }

  @override
  Future<void> remove(String name) async {
    calls.add('remove $name');
  }
}

/// A runner whose daemon takes the remote binary a profile runs, which is the
/// optional Marshal path the form supplies (contract.HostAdd.Marshal).
class _MarshalRunner extends _Runner implements MarshalProfiles {
  @override
  Future<void> addWithMarshal(
    String name,
    String destination,
    String marshal,
  ) async {
    calls.add('add $name $destination $marshal');
  }
}

HostView _host(
  String name, {
  HostReach reach = HostReach.unreachable,
  String? via,
  String? destination,
  HostTunnel? tunnel,
}) => HostView(
  name: name,
  kind: HostKind.server,
  reach: reach,
  lastContact: DateTime.utc(2026, 11, 17, 4, 8),
  via: via,
  destination: destination,
  tunnel: tunnel,
);

void main() {
  test('add runs add, then discovery', () async {
    final runner = _Runner();
    final model = HostsModel(
      () => const <HostView>[],
      profiles: runner,
      rediscover: () async => runner.calls.add('discover'),
    );

    await model.add(const HostDraft(name: 'studio', destination: 'me@studio'));

    expect(runner.calls, ['add studio me@studio', 'discover']);
  });

  test('add needs a name and a destination', () async {
    final runner = _Runner();
    final model = HostsModel(
      () => const <HostView>[],
      profiles: runner,
      rediscover: () async => runner.calls.add('discover'),
    );

    for (final draft in const [
      HostDraft(name: '', destination: 'me@studio'),
      HostDraft(name: 'studio', destination: ''),
      HostDraft(name: '  ', destination: '  '),
    ]) {
      await expectLater(
        model.add(draft),
        throwsA(
          isA<FleetProfileFailure>().having(
            (failure) => failure.message,
            'words',
            'A host needs a name and an SSH destination',
          ),
        ),
      );
    }
    expect(runner.calls, isEmpty, reason: 'nothing is written');
  });

  test('add trims both fields', () async {
    final runner = _Runner();
    final model = HostsModel(
      () => const <HostView>[],
      profiles: runner,
      rediscover: () async => runner.calls.add('discover'),
    );

    await model.add(
      const HostDraft(name: ' studio ', destination: ' me@studio '),
    );

    expect(runner.calls, ['add studio me@studio', 'discover']);
  });

  test('a failed add stores nothing and throws its words', () async {
    final runner = _Runner()
      ..addFailure = const FleetProfileFailure(
        'studio is already in fleet.toml',
      );
    final model = HostsModel(
      () => const <HostView>[],
      profiles: runner,
      rediscover: () async => runner.calls.add('discover'),
    );

    await expectLater(
      model.add(const HostDraft(name: 'studio', destination: 'me@studio')),
      throwsA(
        isA<FleetProfileFailure>().having(
          (failure) => failure.message,
          'words',
          'studio is already in fleet.toml',
        ),
      ),
    );
    expect(runner.calls, ['add studio me@studio']);
  });

  test('fetch attaches each host’s tunnel', () async {
    final since = DateTime.utc(2026, 11, 17, 4, 0);
    final model = HostsModel(
      () => [_host('box', destination: 'me@box'), _host('studio')],
      tunnels: () async => {
        'box': HostTunnel(
          state: 'down',
          lastError: 'Permission denied (publickey).',
          since: since,
        ),
      },
    );

    await model.load();

    final box = model.items.first;
    expect(box.tunnel?.state, 'down');
    expect(box.tunnel?.lastError, 'Permission denied (publickey).');
    expect(box.tunnel?.since, since);
    expect(box.destination, 'me@box', reason: 'every other field is kept');
    expect(box.name, 'box');
    expect(model.items.last.tunnel, isNull, reason: 'no tunnel reported');
  });

  test('a tunnel reader that fails leaves the rows as they are', () async {
    final model = HostsModel(
      () => [_host('box', destination: 'me@box')],
      tunnels: () async =>
          throw const FleetProfileFailure('the daemon is not answering'),
    );

    await model.load();

    expect(model.items.single.name, 'box');
    expect(model.items.single.tunnel, isNull);
    expect(
      model.error,
      isNull,
      reason: 'a tunnel is an extra fact, not the list',
    );
  });

  test('remove runs remove, then forgets', () async {
    final runner = _Runner();
    final forgotten = <String>[];
    final model = HostsModel(
      () => [_host('studio')],
      profiles: runner,
      forget: forgotten.add,
    );

    await model.remove('studio');

    expect(runner.calls, ['remove studio']);
    expect(forgotten, ['studio']);
  });

  test('a model without profiles cannot add', () async {
    final model = HostsModel(() => const <HostView>[]);

    expect(model.canAdd, isFalse);
    await expectLater(
      model.add(const HostDraft(name: 'studio', destination: 'me@studio')),
      throwsA(isA<FleetProfileFailure>()),
    );
  });

  test(
    'the daemon’s hosts document gives a host its problem and enrollment',
    () async {
      final enrolled = DateTime.utc(2026, 11, 15, 9, 0);
      final model = HostsModel(
        () => [_host('box', destination: 'me@box')],
        hosts: () async => contract.HostList(
          hosts: [
            contract.DaemonHost(
              name: 'box',
              ssh: 'me@box',
              state: contract.HostState.hostDown,
              socket: '/tmp/box.sock',
              since: 1763300000000,
              enrolledAt: enrolled.millisecondsSinceEpoch,
              problem: const contract.HostProblem(
                kind: contract.HostProblemKind.hostProblemAuthentication,
                detail: 'Permission denied (publickey).',
                remedy: 'Accept me@box’s host key for the service account.',
              ),
            ),
          ],
        ),
      );

      await model.load();

      expect(model.reported, isTrue);
      expect(
        model.enrolledAtFor('box'),
        enrolled,
        reason: 'the profile’s enrollment is a fact of its own',
      );
      final problem = model.problemFor('box');
      expect(problem?.kind, contract.HostProblemKind.hostProblemAuthentication);
      expect(problem?.remedy, contains('service account'));
      expect(
        model.problemFor('elsewhere'),
        isNull,
        reason: 'a host with no problem carries none',
      );
    },
  );

  test('the preview reach the daemon reports is the model’s', () async {
    final model = HostsModel(
      () => const <HostView>[],
      hosts: () async => const contract.HostList(
        hosts: [],
        preview: contract.PreviewCapability(
          available: false,
          local: true,
          reason: 'no public preview origin is configured',
          action: 'Set [daemon] preview_url to it.',
        ),
      ),
    );

    expect(model.preview, isNull, reason: 'nothing has been read yet');

    await model.load();

    expect(model.preview?.available, isFalse);
    expect(model.preview?.local, isTrue);
    expect(model.preview?.action, contains('preview_url'));
  });

  test('a hosts reader that fails leaves what the daemon last said', () async {
    var fail = false;
    final model = HostsModel(
      () => [_host('box')],
      hosts: () async {
        if (fail) {
          throw const FleetProfileFailure('the daemon is not answering');
        }
        return const contract.HostList(
          hosts: [
            contract.DaemonHost(
              name: 'box',
              ssh: 'me@box',
              state: contract.HostState.hostDown,
              socket: '/tmp/box.sock',
              since: 1,
              problem: contract.HostProblem(
                kind: contract.HostProblemKind.hostProblemDaemonDown,
                remedy: 'Start marshal’s daemon on me@box.',
              ),
            ),
          ],
        );
      },
    );
    await model.load();
    expect(model.problemFor('box'), isNotNull);

    fail = true;
    await model.load();

    expect(
      model.problemFor('box'),
      isNotNull,
      reason: 'a blip does not blank what the daemon already said',
    );
    expect(model.error, isNull, reason: 'the hosts are still the list');
  });

  test(
    'add passes the remote marshal path where the runner can carry it',
    () async {
      final runner = _MarshalRunner();
      final model = HostsModel(
        () => const <HostView>[],
        profiles: runner,
        rediscover: () async => runner.calls.add('discover'),
      );

      await model.add(
        const HostDraft(
          name: 'box',
          destination: 'me@box',
          marshal: '/opt/marshal',
        ),
      );

      expect(runner.calls, ['add box me@box /opt/marshal', 'discover']);
    },
  );

  test('add without a marshal path keeps the two-field command', () async {
    final runner = _MarshalRunner();
    final model = HostsModel(
      () => const <HostView>[],
      profiles: runner,
      rediscover: () async => runner.calls.add('discover'),
    );

    await model.add(const HostDraft(name: 'box', destination: 'me@box'));

    expect(runner.calls, ['add box me@box', 'discover']);
  });

  test(
    'add names a marshal path a build cannot carry, rather than dropping it',
    () async {
      final runner = _Runner();
      final model = HostsModel(() => const <HostView>[], profiles: runner);

      await expectLater(
        model.add(
          const HostDraft(
            name: 'box',
            destination: 'me@box',
            marshal: '/opt/marshal',
          ),
        ),
        throwsA(
          isA<FleetProfileFailure>().having(
            (failure) => failure.message,
            'words',
            allOf(
              contains('cannot name the remote marshal binary'),
              contains('fleet.toml'),
            ),
          ),
        ),
      );
      expect(runner.calls, isEmpty, reason: 'nothing is written');
    },
  );
}
