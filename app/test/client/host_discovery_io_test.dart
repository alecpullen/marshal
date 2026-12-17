@TestOn('!windows')
library;

import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/app_mode.dart';
import 'package:marshal_app/src/client/host.dart';
import 'package:marshal_app/src/client/host_discovery_io.dart';
import 'package:marshal_app/src/client/preference_store.dart';
import 'package:marshal_app/src/client/url_hosts.dart';
import 'package:marshal_app/src/daemon/cli.dart';

import '../support/fake_bridge.dart';

/// Native discovery against a fake `marshal`: a shell script in a temporary
/// directory that answers `daemon status --json` with the document a test
/// names, fails anything else, and records every call it was given.
///
/// The hosts a daemon reaches are its own tunnels, so the document is what
/// discovery reads and the tunnels' sockets are what it dials (one-daemon D9).
void main() {
  late Directory dir;

  setUp(() async {
    dir = await Directory.systemTemp.createTemp('marshal-host-discovery-');
    addTearDown(() => dir.delete(recursive: true));
    // The test binding answers every HttpClient request 400 so no test
    // reaches the network. This file's hosts are sockets the test starts and
    // owns, so the real client is the fixture being exercised.
    HttpOverrides.global = null;
  });

  /// Writes the fake binary into [dir] and answers its path. It answers
  /// `daemon status --json` with [document], anything else with a failure, and
  /// records each call it ran, one per line, in `calls`.
  Future<String> fakeMarshal(Map<String, Object?> document) async {
    final status = File('${dir.path}/status.json');
    await status.writeAsString(jsonEncode(document));
    final script = File('${dir.path}/marshal');
    await script.writeAsString('''
#!/bin/sh
printf '%s\\n' "\$*" >> '${dir.path}/calls'
case "\$1 \$2" in
  "daemon status") cat '${status.path}' ;;
  *) exit 2 ;;
esac
''');
    final chmod = await Process.run('chmod', ['755', script.path]);
    expect(chmod.exitCode, 0, reason: 'the fake marshal must be executable');
    return script.path;
  }

  /// The status document a test names: a daemon answering at [socket] with
  /// [hosts] as its tunnels.
  Map<String, Object?> statusDocument(
    String socket, {
    List<Map<String, Object?>> hosts = const [],
  }) => {
    'schemaVersion': 1,
    'answering': true,
    'service': {'installed': true, 'running': true, 'pid': 1234},
    'linger': {'supported': true, 'enabled': true},
    'daemon': {
      'version': '0.9.1',
      'socket': socket,
      'projects': <String>[],
      'children': <Object?>[],
      'hosts': hosts,
    },
  };

  /// Every call the script ran, in the order it ran them. A script that was
  /// never spawned has written no file at all, which is no calls rather than
  /// an error: "the binary was not run" is a thing a test asserts.
  Future<List<String>> calls() async {
    final file = File('${dir.path}/calls');
    if (!file.existsSync()) return const [];
    return file.readAsLines();
  }

  test('the local daemon comes first, then each host', () async {
    final binary = await fakeMarshal(
      statusDocument(
        '${dir.path}/daemon.sock',
        hosts: [
          {
            'name': 'box',
            'ssh': 'me@box',
            'state': 'live',
            'socket': '${dir.path}/box.sock',
            'since': 1763300000000,
          },
          {
            'name': 'tower',
            'ssh': 'me@tower',
            'state': 'down',
            'socket': '${dir.path}/tower.sock',
            'lastError': 'connection refused',
            'since': 1763300001000,
          },
        ],
      ),
    );

    final hosts = await discoverHosts(cli: DaemonCli(binary: binary));

    expect(
      [for (final host in hosts) host.name],
      [localHostName, 'box', 'tower'],
      reason: 'the daemon it is reached through comes first',
    );
    expect(
      [for (final host in hosts) host.kind],
      [HostKind.local, HostKind.server, HostKind.server],
    );
  });

  test('a host carries its destination and dials its socket', () async {
    // The socket the document names is the host's own end of its tunnel, so a
    // bridge there is what the host's client reaches.
    final socket = '${dir.path}/box.sock';
    final box = await FakeBridge.onUnixSocket(socket);
    addTearDown(box.close);
    box.reply('GET', '/api/agents', const FakeReply(200, body: '[]'));

    final binary = await fakeMarshal(
      statusDocument(
        '${dir.path}/daemon.sock',
        hosts: [
          {
            'name': 'box',
            'ssh': 'me@box',
            'state': 'live',
            'socket': socket,
            'since': 1763300000000,
          },
        ],
      ),
    );

    final hosts = await discoverHosts(cli: DaemonCli(binary: binary));
    final host = hosts.singleWhere((host) => host.name == 'box');

    expect(host.destination, 'me@box');
    expect(host.kind, HostKind.server);
    expect(await host.client.agents(), isEmpty);
    expect(box.requests.single.uri, '/api/agents');
  });

  test('a host with a preview port names it', () async {
    // A preview of work on a remote host opens through the loopback port the
    // daemon forwards to that host's preview listener, so that host's client
    // names it. A host serving no previews names nothing, and neither does the
    // local daemon, whose previews already open on this machine.
    final binary = await fakeMarshal(
      statusDocument(
        '${dir.path}/daemon.sock',
        hosts: [
          {
            'name': 'box',
            'ssh': 'me@box',
            'state': 'live',
            'socket': '${dir.path}/box.sock',
            'previewPort': 54400,
            'since': 1763300000000,
          },
          {
            'name': 'tower',
            'ssh': 'me@tower',
            'state': 'live',
            'socket': '${dir.path}/tower.sock',
            'since': 1763300000000,
          },
        ],
      ),
    );

    final hosts = await discoverHosts(cli: DaemonCli(binary: binary));

    expect(
      hosts.singleWhere((host) => host.name == 'box').client.previewOrigin,
      'http://localhost:54400',
    );
    expect(
      hosts.singleWhere((host) => host.name == 'tower').client.previewOrigin,
      isNull,
      reason: 'a host serving no previews names no way to them',
    );
    expect(
      hosts
          .singleWhere((host) => host.name == localHostName)
          .client
          .previewOrigin,
      isNull,
      reason: 'the local daemon’s previews open on this machine already',
    );
  });

  test('a host with no socket is not listed', () async {
    // A tunnel that has not bound its socket yet reaches nothing, so the app
    // lists no host it could not dial.
    final binary = await fakeMarshal(
      statusDocument(
        '${dir.path}/daemon.sock',
        hosts: [
          {
            'name': 'box',
            'ssh': 'me@box',
            'state': 'connecting',
            'socket': '',
            'since': 0,
          },
        ],
      ),
    );

    final hosts = await discoverHosts(cli: DaemonCli(binary: binary));

    expect([for (final host in hosts) host.name], [localHostName]);
  });

  test('a silent daemon lists no hosts', () async {
    // The hosts are that daemon's tunnels: with no daemon answering there is
    // no tunnel to reach either.
    final binary = await fakeMarshal({
      'schemaVersion': 1,
      'answering': false,
      'service': {'installed': true, 'running': false, 'pid': 0},
      'linger': {'supported': true, 'enabled': false},
    });

    final hosts = await discoverHosts(cli: DaemonCli(binary: binary));

    expect(hosts, isEmpty);
  });

  test('a mistyped document degrades instead of throwing', () async {
    // Each of these is a status document this app cannot read: a `daemon` that
    // is a string, a `hosts` element that is not an object, and a mistyped
    // field inside one. Each must reach the app as "no hosts", never as an
    // uncaught TypeError escaping the tray's poll.
    final documents = <Map<String, Object?>>[
      {...statusDocument('${dir.path}/daemon.sock'), 'daemon': 'nope'},
      {
        ...statusDocument('${dir.path}/daemon.sock'),
        'daemon': {
          'socket': '${dir.path}/daemon.sock',
          'hosts': ['not-an-object'],
        },
      },
      {
        ...statusDocument('${dir.path}/daemon.sock'),
        'daemon': {
          'socket': '${dir.path}/daemon.sock',
          'hosts': [
            {'name': 'box', 'socket': 42},
          ],
        },
      },
    ];

    for (final document in documents) {
      final binary = await fakeMarshal(document);
      expect(
        await discoverHosts(cli: DaemonCli(binary: binary)),
        isEmpty,
        reason: 'a document this app cannot read reaches no host',
      );
    }
  });

  test('discovery runs only the status command', () async {
    // The app runs no `fleet` command and reads no profile: every host is one
    // the daemon's document names.
    final binary = await fakeMarshal(
      statusDocument(
        '${dir.path}/daemon.sock',
        hosts: [
          {
            'name': 'box',
            'ssh': 'me@box',
            'state': 'live',
            'socket': '${dir.path}/box.sock',
            'since': 1763300000000,
          },
        ],
      ),
    );

    await discoverHosts(cli: DaemonCli(binary: binary));

    expect(await calls(), ['daemon status --json']);
  });

  test(
    'the addresses the person added follow the daemon and its tunnels',
    () async {
      // A host by its address is this device's own, reached over HTTPS at that
      // address (native apps D1) — after the ones the daemon knows, so the host
      // a person is working on is where they left it.
      final binary = await fakeMarshal(
        statusDocument(
          '${dir.path}/daemon.sock',
          hosts: [
            {
              'name': 'box',
              'ssh': 'me@box',
              'state': 'live',
              'socket': '${dir.path}/box.sock',
              'since': 1763300000000,
            },
          ],
        ),
      );
      final urls = UrlHosts(_MemoryPreferences())
        ..add(
          UrlHost(
            name: 'strix',
            url: Uri.parse('https://strix.tailnet.ts.net'),
          ),
        );

      final hosts = await discoverHosts(
        cli: DaemonCli(binary: binary),
        urls: urls,
      );

      expect(
        [for (final host in hosts) host.name],
        [localHostName, 'box', 'strix'],
      );
      final strix = hosts.singleWhere((host) => host.name == 'strix');
      expect(strix.kind, HostKind.server);
      expect(strix.url, Uri.parse('https://strix.tailnet.ts.net'));
      expect(
        strix.destination,
        isNull,
        reason: 'a host reached at an address has no SSH destination',
      );
    },
  );

  test('an address is listed when no daemon answers at all', () async {
    // A phone runs no daemon, and a desktop may be told to reach a Marshal
    // elsewhere: the hosts the person added are still theirs to see, and a
    // host that does not answer is discovered all the same (F1 decision 8).
    final binary = await fakeMarshal({
      'schemaVersion': 1,
      'answering': false,
      'service': {'installed': true, 'running': false, 'pid': 0},
      'linger': {'supported': true, 'enabled': false},
    });
    final urls = UrlHosts(_MemoryPreferences())
      ..add(
        UrlHost(name: 'strix', url: Uri.parse('https://strix.tailnet.ts.net')),
      );

    final hosts = await discoverHosts(
      cli: DaemonCli(binary: binary),
      urls: urls,
    );

    expect([for (final host in hosts) host.name], ['strix']);
  });

  test('a phone asks no daemon, and runs no binary at all', () async {
    // A phone is a client only: it has no `marshal` binary and no socket to
    // dial (native apps D6), so discovery must not look for either. The fake
    // binary would answer a healthy daemon — a phone build still never runs
    // it, and the addresses the person added are the whole fleet.
    final binary = await fakeMarshal(statusDocument('${dir.path}/daemon.sock'));
    final urls = UrlHosts(_MemoryPreferences())
      ..add(
        UrlHost(name: 'strix', url: Uri.parse('https://strix.tailnet.ts.net')),
      );

    final hosts = await discoverHosts(
      cli: DaemonCli(binary: binary),
      urls: urls,
      runsDaemon: false,
    );

    expect(
      [for (final host in hosts) host.name],
      ['strix'],
      reason: 'the phone lists the address it was given, and nothing else',
    );
    expect(hosts.single.kind, HostKind.server);
    expect(hosts.single.url, Uri.parse('https://strix.tailnet.ts.net'));
    expect(
      File('${dir.path}/calls').existsSync(),
      isFalse,
      reason: 'a phone has no marshal binary to run, so none is spawned',
    );
  });

  // Native apps D3, task 1: in connect mode there is no local daemon, so the
  // binary is never run and the list is only the addresses the person added.
  group('connect mode', () {
    test('never runs the marshal binary', () async {
      final binary = await fakeMarshal(
        statusDocument(
          '${dir.path}/daemon.sock',
          hosts: [
            {
              'name': 'box',
              'ssh': 'me@box',
              'state': 'live',
              'socket': '${dir.path}/box.sock',
              'since': 1763300000000,
            },
          ],
        ),
      );

      await discoverHosts(
        cli: DaemonCli(binary: binary),
        mode: AppMode.connect,
      );

      expect(
        await calls(),
        isEmpty,
        reason: 'connect mode has no daemon to ask, so nothing is spawned',
      );
    });

    test('answers only the addresses the person added', () async {
      // The daemon the fixture would report is deliberately a live one with a
      // live tunnel: if either leaked into the answer, this test says so.
      final binary = await fakeMarshal(
        statusDocument(
          '${dir.path}/daemon.sock',
          hosts: [
            {
              'name': 'box',
              'ssh': 'me@box',
              'state': 'live',
              'socket': '${dir.path}/box.sock',
              'since': 1763300000000,
            },
          ],
        ),
      );
      final urls = UrlHosts(_MemoryPreferences())
        ..add(
          UrlHost(
            name: 'strix',
            url: Uri.parse('https://strix.tailnet.ts.net'),
          ),
        );

      final hosts = await discoverHosts(
        cli: DaemonCli(binary: binary),
        urls: urls,
        mode: AppMode.connect,
      );

      expect([for (final host in hosts) host.name], ['strix']);
      expect(
        hosts.single.url,
        Uri.parse('https://strix.tailnet.ts.net'),
        reason: 'the address is the way in',
      );
    });

    test('with no address added, reaches nothing at all', () async {
      final binary = await fakeMarshal(statusDocument('${dir.path}/d.sock'));

      final hosts = await discoverHosts(
        cli: DaemonCli(binary: binary),
        mode: AppMode.connect,
      );

      expect(hosts, isEmpty);
    });
  });

  // A start takes *run here* without asking when a daemon already answers, so
  // nobody using the app today meets the question (task 1).
  group('whether a daemon already answers', () {
    test('is true when one is running with a socket', () async {
      final binary = await fakeMarshal(
        statusDocument('${dir.path}/daemon.sock'),
      );

      expect(await localDaemonAnswers(cli: DaemonCli(binary: binary)), isTrue);
    });

    test('is false when the daemon is installed but silent', () async {
      final binary = await fakeMarshal({
        'schemaVersion': 1,
        'answering': false,
        'service': {'installed': true, 'running': false, 'pid': 0},
        'linger': {'supported': true, 'enabled': false},
      });

      expect(await localDaemonAnswers(cli: DaemonCli(binary: binary)), isFalse);
    });

    test('is false when there is no marshal binary to ask', () async {
      expect(
        await localDaemonAnswers(
          cli: DaemonCli(binary: '${dir.path}/not-a-marshal'),
        ),
        isFalse,
        reason: 'a machine with no Marshal is exactly where the app asks',
      );
    });
  });
}

/// This device's preference store, in memory.
class _MemoryPreferences implements PreferenceStore {
  final Map<String, String> written = {};

  @override
  String? read(String key) => written[key];

  @override
  void write(String key, String value) => written[key] = value;
}
