@TestOn('!windows')
library;

import 'dart:convert';
import 'dart:io';

import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/app_mode.dart';
import 'package:marshal_app/src/daemon/cli.dart';
import 'package:marshal_app/src/menu/desktop.dart';
import 'package:marshal_app/src/menu/host.dart';
import 'package:marshal_app/src/menu/model.dart';
import 'package:marshal_app/src/model/tray_glance.dart';
import 'package:marshal_app/src/ui/shell/window_host.dart';

/// The tray in *connect* mode (native apps D3, task 3): it reports the hosts
/// the app reaches, opens the Studio, and runs no `marshal` command at all.
///
/// The fake binary is a script in a temporary directory that records every call
/// it was given, so "runs no command" is asserted rather than assumed.
void main() {
  late Directory dir;

  setUp(() async {
    dir = await Directory.systemTemp.createTemp('marshal-tray-connect-');
    addTearDown(() => dir.delete(recursive: true));
  });

  /// A `marshal` that records every call it was given and fails everything.
  Future<String> fakeMarshal() async {
    final script = File('${dir.path}/marshal');
    await script.writeAsString('''
#!/bin/sh
printf '%s\\n' "\$*" >> '${dir.path}/calls'
exit 2
''');
    final chmod = await Process.run('chmod', ['755', script.path]);
    expect(chmod.exitCode, 0, reason: 'the fake marshal must be executable');
    return script.path;
  }

  /// A `marshal` that records every call it was given and answers one status
  /// document: the daemon installed, running, and answering.
  Future<String> fakeRunningMarshal() async {
    final script = File('${dir.path}/marshal');
    final status = jsonEncode({
      'schemaVersion': 1,
      'answering': true,
      'service': {'installed': true, 'running': true, 'pid': 4321},
      'linger': {'supported': true, 'enabled': true},
      'daemon': {
        'version': '0.9.1',
        'projects': ['/home/u/src/marshal'],
        'children': <Object>[],
        'socket': '${dir.path}/daemon.sock',
        'hosts': <Object>[],
      },
    });
    await script.writeAsString('''
#!/bin/sh
printf '%s\\n' "\$*" >> '${dir.path}/calls'
if [ "\$1" = daemon ] && [ "\$2" = status ]; then
  printf '%s\\n' '$status'
  exit 0
fi
exit 2
''');
    final chmod = await Process.run('chmod', ['755', script.path]);
    expect(chmod.exitCode, 0, reason: 'the fake marshal must be executable');
    return script.path;
  }

  /// Every call the fake binary ran. A binary never spawned has written no
  /// file, which is no calls rather than an error.
  Future<List<String>> calls() async {
    final file = File('${dir.path}/calls');
    if (!file.existsSync()) return const [];
    return file.readAsLines();
  }

  /// The app a test drives: [mode] in force, [hosts] as the app knows them, and
  /// a tray host that records what was drawn.
  TrayApp appFor({
    required AppMode mode,
    List<TrayHostLine> hosts = const [],
    TrayHost? tray,
    String? binary,
    void Function(String reason)? onTrayUnavailable,
  }) => TrayApp(
    cli: DaemonCli(binary: binary ?? '${dir.path}/not-a-marshal'),
    window: WindowController(_RecordingWindow()),
    mode: AppModeStore(null)..choose(mode),
    hosts: () => hosts,
    onTrayUnavailable: onTrayUnavailable,
    host: tray ?? _RecordingTray(),
  );

  // Native apps D3, task 3: run here is today's app, and its half of the mode
  // gate is pinned here too — through the store a production start reads. An
  // inverted run-here condition would put every such desktop on the connect
  // menu, so this asserts the daemon menu is the one drawn.
  group('run here mode', () {
    test('keeps the daemon menu and ignores the address hosts', () async {
      final binary = await fakeRunningMarshal();
      final tray = _RecordingTray();
      var hostsRead = 0;
      final app = TrayApp(
        cli: DaemonCli(binary: binary),
        window: WindowController(_RecordingWindow()),
        mode: AppModeStore(null)..choose(AppMode.runHere),
        hosts: () {
          hostsRead++;
          return const [
            TrayHostLine(name: 'strix', reach: TrayReach.connected),
          ];
        },
        host: tray,
      );

      await app.refresh();
      final menu = tray.last;

      expect(
        await calls(),
        contains('daemon status --json'),
        reason: 'a run-here app asks this machine’s daemon',
      );
      expect(
        hostsRead,
        0,
        reason: 'the addresses are a connect-mode read, not a daemon’s',
      );
      expect(menu.item('reach:strix'), isNull);
      expect(menu.item('fleet'), isNotNull);
      expect(menu.item('log'), isNotNull);
      expect(menu.item('stop'), isNotNull, reason: 'the daemon is running');
      expect(menu.item('status')!.label, startsWith('Marshal — running'));
    });

    test('still runs the daemon commands its menu offers', () async {
      final binary = await fakeRunningMarshal();
      final app = TrayApp(
        cli: DaemonCli(binary: binary),
        window: WindowController(_RecordingWindow()),
        mode: AppModeStore(null)..choose(AppMode.runHere),
        hosts: () => const [],
        host: _RecordingTray(),
      );

      await app.refresh();
      await app.select('fleet');
      await app.select('log');

      expect(
        await calls(),
        containsAllInOrder(['daemon status --json', 'fleet']),
        reason: 'a run-here app still commands its daemon',
      );
    });
  });

  // The connect side is the rest of this file: it runs no daemon command at
  // all, and every daemon action is absent rather than disabled.
  group('connect mode', () {
    test('runs no marshal command to draw its menu', () async {
      final binary = await fakeMarshal();
      final tray = _RecordingTray();
      final app = appFor(
        mode: AppMode.connect,
        hosts: const [TrayHostLine(name: 'strix', reach: TrayReach.connected)],
        tray: tray,
        binary: binary,
      );

      await app.refresh();

      expect(
        await calls(),
        isEmpty,
        reason: 'a connect app has no daemon to ask',
      );
      expect(tray.shown, hasLength(1), reason: 'the menu was still drawn');
    });

    test('shows each host and what the app can reach of it', () async {
      final tray = _RecordingTray();
      final app = appFor(
        mode: AppMode.connect,
        hosts: const [
          TrayHostLine(name: 'strix', reach: TrayReach.connected),
          TrayHostLine(name: 'box', reach: TrayReach.unreachable),
          TrayHostLine(name: 'tower', reach: TrayReach.signedOut),
          TrayHostLine(name: 'old', reach: TrayReach.stale),
        ],
        tray: tray,
      );

      await app.refresh();
      final menu = tray.last;

      expect(
        [
          menu.item('reach:strix')!.label,
          menu.item('reach:box')!.label,
          menu.item('reach:tower')!.label,
          menu.item('reach:old')!.label,
        ],
        [
          'strix — connected',
          'box — unreachable',
          'tower — signed out',
          'old — stale',
        ],
        reason: 'every state is named in words, never by colour alone',
      );
      // A host's line reports; it does not act.
      for (final id in ['reach:strix', 'reach:box']) {
        expect(menu.item(id)!.enabled, isFalse);
      }
    });

    test('offers no daemon action at all', () async {
      final tray = _RecordingTray();
      final app = appFor(
        mode: AppMode.connect,
        hosts: const [TrayHostLine(name: 'strix', reach: TrayReach.connected)],
        tray: tray,
      );

      await app.refresh();
      final menu = tray.last;

      for (final id in ['install', 'start', 'stop', 'fleet', 'log']) {
        expect(
          menu.item(id),
          isNull,
          reason: '$id is a daemon action a connect app does not have',
        );
      }
      // The two things it does offer, and the app's own login item.
      expect(menu.item('studio'), isNotNull);
      expect(menu.item('login'), isNotNull);
      expect(menu.item('quit'), isNotNull);
    });

    test('opens the Studio and nothing else from its menu', () async {
      final binary = await fakeMarshal();
      final window = _RecordingWindow();
      final app = TrayApp(
        cli: DaemonCli(binary: binary),
        window: WindowController(window),
        mode: AppModeStore(null)..choose(AppMode.connect),
        hosts: () => const [],
        host: _RecordingTray(),
      );

      await app.refresh();
      await app.select('studio');
      // An id this mode does not offer — a stale click, or a test's — must run
      // no command either.
      await app.select('install');
      await app.select('start');
      await app.select('stop');
      await app.select('fleet');
      await app.select('log');
      await app.select('quit');

      expect(window.calls, ['show', 'quit']);
      expect(await calls(), isEmpty);
    });

    test('an address that answers says so at a glance', () async {
      final tray = _RecordingTray();
      final app = appFor(
        mode: AppMode.connect,
        hosts: const [
          TrayHostLine(name: 'strix', reach: TrayReach.connected),
          TrayHostLine(name: 'box', reach: TrayReach.unreachable),
        ],
        tray: tray,
      );

      await app.refresh();

      expect(tray.last.item('status')!.label, 'Marshal — 2 hosts, 1 connected');
      expect(tray.last.item('status')!.enabled, isFalse);
    });

    test(
      'with no address added, says so rather than naming a daemon',
      () async {
        final tray = _RecordingTray();
        final app = appFor(mode: AppMode.connect, tray: tray);

        await app.refresh();

        expect(tray.last.item('status')!.label, 'Marshal — no host added yet');
      },
    );

    test('a hosts read that failed is not read as no host added', () async {
      final tray = _RecordingTray();
      final app = TrayApp(
        cli: DaemonCli(binary: '${dir.path}/not-a-marshal'),
        window: WindowController(_RecordingWindow()),
        mode: AppModeStore(null)..choose(AppMode.connect),
        // The app's own read of what it reaches, on the poll's timer: a throw
        // here used to be reported as an empty list, which is a different
        // fact (native apps D3).
        hosts: () => throw StateError('the fleet is not up yet'),
        host: tray,
      );

      await app.refresh();

      expect(
        tray.last.item('status')!.label,
        'Marshal — status unavailable',
        reason: 'the app cannot say what the addresses it holds reach',
      );
    });

    test('one host reads as its own state, not a count', () async {
      final tray = _RecordingTray();
      final app = appFor(
        mode: AppMode.connect,
        hosts: const [TrayHostLine(name: 'strix', reach: TrayReach.signedOut)],
        tray: tray,
      );

      await app.refresh();

      expect(tray.last.item('status')!.label, 'Marshal — strix signed out');
    });

    test(
      'a connect app shows a host’s usage and runs no marshal command',
      () async {
        final binary = await fakeMarshal();
        final tray = _RecordingTray();
        final app = TrayApp(
          cli: DaemonCli(binary: binary),
          window: WindowController(_RecordingWindow()),
          mode: AppModeStore(null)..choose(AppMode.connect),
          hosts: () => const [
            TrayHostLine(name: 'strix', reach: TrayReach.connected),
          ],
          glances: () => [
            TrayHostGlance(
              name: 'strix',
              connected: true,
              state: 'connected',
              paused: false,
              providers: const [
                TrayProviderLine(
                  id: 'opencode-go',
                  label: 'OpenCode Go: 43% of the week, 4 working',
                  details: ['Week: 43%'],
                ),
              ],
            ),
          ],
          host: tray,
        );

        await app.refresh();

        final menu = tray.last;
        expect(
          menu.item('provider:strix|opencode-go')!.label,
          'OpenCode Go: 43% of the week, 4 working',
        );
        expect(menu.item('inference'), isNotNull);
        expect(menu.item('pause:strix'), isNotNull);
        expect(
          await calls(),
          isEmpty,
          reason: 'a connect app draws its usage without asking marshal',
        );
      },
    );

    test('the last row says what the app is connected to', () async {
      String label(List<TrayHostLine> hosts, {String? failure}) =>
          connectMenuFor(
            hosts: hosts,
            launchAtLogin: false,
            failure: failure,
          ).item('marshal')!.label;

      expect(
        label(const [TrayHostLine(name: 'strix', reach: TrayReach.connected)]),
        'Connected to strix',
      );
      expect(
        label(const [
          TrayHostLine(name: 'strix', reach: TrayReach.unreachable),
        ]),
        'strix is unreachable',
      );
      expect(
        label(const [
          TrayHostLine(name: 'strix', reach: TrayReach.connected),
          TrayHostLine(name: 'box', reach: TrayReach.unreachable),
        ]),
        '2 hosts, 1 connected',
      );
      expect(label(const []), 'No host added yet');
      expect(
        label(const [], failure: 'the fleet is not up yet'),
        'Marshal: status unavailable',
      );
    });
  });

  // Native apps D3, task 3: a desktop with no AppIndicator still runs; it says
  // why once, and the app is its window.
  group('a desktop with no menu-bar item', () {
    test('keeps running and reports the reason once', () async {
      final reasons = <String>[];
      final tray = _FailingTray();
      final app = appFor(
        mode: AppMode.connect,
        tray: tray,
        onTrayUnavailable: reasons.add,
      );

      // Neither refresh throws: a session with no tray has none on the next
      // poll either, so the app keeps going and says it once.
      await app.refresh();
      await app.refresh();
      await app.refresh();

      expect(reasons, hasLength(1), reason: 'said once, not once a poll');
      expect(reasons.single, contains('no AppIndicator'));
      expect(tray.attempts, 3, reason: 'each poll still tried to draw');
    });

    test('is never reported when the tray works', () async {
      final reasons = <String>[];
      final app = appFor(
        mode: AppMode.connect,
        tray: _RecordingTray(),
        onTrayUnavailable: reasons.add,
      );

      await app.refresh();

      expect(reasons, isEmpty);
    });
  });
}

/// A tray host that records the menus it was shown.
class _RecordingTray implements TrayHost {
  final shown = <TrayMenu>[];

  TrayMenu get last => shown.last;

  @override
  Future<void> show(TrayMenu menu) async => shown.add(menu);

  @override
  Future<void> notify(String message) async {}
}

/// A tray host the OS refuses to draw into, as a Linux session with no
/// AppIndicator does.
class _FailingTray implements TrayHost {
  int attempts = 0;

  @override
  Future<void> show(TrayMenu menu) async {
    attempts++;
    throw PlatformException(
      code: 'tray_unavailable',
      message: 'no AppIndicator support on this desktop',
    );
  }

  @override
  Future<void> notify(String message) async {}
}

/// A window that records what the app asked of it.
class _RecordingWindow implements WindowHost {
  final calls = <String>[];

  @override
  Future<void> show() async => calls.add('show');

  @override
  Future<void> hide() async => calls.add('hide');

  @override
  Future<void> quit() async => calls.add('quit');

  @override
  void addCloseListener(VoidCallback listener) {}

  @override
  void removeCloseListener(VoidCallback listener) {}
}
