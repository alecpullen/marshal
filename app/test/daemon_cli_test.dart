@TestOn('!windows')
library;

import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/daemon/cli.dart';

/// The menu's `marshal not found` state hangs off DaemonCli telling a
/// spawn's missing binary apart from every other failure, so that
/// classification is pinned here the way the menu test pins its label.
///
/// The other rules here are the process itself: a command that hangs is killed
/// rather than left holding the tray's poll, and a data-directory variable set
/// to nothing names the fallback rather than the filesystem root.
void main() {
  late Directory dir;

  setUp(() async {
    dir = await Directory.systemTemp.createTemp('marshal-daemon-cli-');
    addTearDown(() => dir.delete(recursive: true));
  });

  /// A script that sleeps for [seconds] before answering: the hung command a
  /// timeout exists to bound.
  Future<String> sleepyMarshal(int seconds) async {
    final script = File('${dir.path}/marshal');
    await script.writeAsString('#!/bin/sh\nsleep $seconds\nexit 0\n');
    final chmod = await Process.run('chmod', ['755', script.path]);
    expect(chmod.exitCode, 0, reason: 'the fake marshal must be executable');
    return script.path;
  }

  test(
    'a missing binary raises MarshalMissingException, not the raw error',
    () async {
      await expectLater(
        DaemonCli(binary: '/nonexistent/marshal').status(),
        throwsA(
          isA<MarshalMissingException>().having(
            (error) => error.toString(),
            'message',
            'marshal not found',
          ),
        ),
      );
    },
  );

  test('a timed-out subprocess is killed rather than waited on', () async {
    final binary = await sleepyMarshal(30);
    final cli = DaemonCli(
      binary: binary,
      timeout: const Duration(milliseconds: 200),
    );

    final started = DateTime.now();
    await expectLater(
      cli.status(),
      throwsA(
        isA<DaemonException>().having(
          (error) => error.toString(),
          'message',
          contains('did not finish within'),
        ),
      ),
    );

    expect(
      DateTime.now().difference(started),
      lessThan(const Duration(seconds: 10)),
      reason: 'the call returns when the child is killed, not when it exits',
    );
  });

  test('logPath ignores empty data-directory variables', () {
    // An exported-but-empty variable is a common shell accident. Reading it as
    // a directory would name `/marshal` or `/daemon/webbridge.log`: the
    // fallback is the home directory, as it is when the variable is absent.
    expect(
      DaemonCli(
        environment: {
          'MARSHAL_DATA_DIR': '',
          'XDG_DATA_HOME': '',
          'HOME': '/home/u',
        },
      ).logPath,
      '/home/u/.local/share/marshal/daemon/webbridge.log',
    );
    expect(
      DaemonCli(environment: {'XDG_DATA_HOME': '/xdg', 'HOME': '/home/u'})
          .logPath,
      '/xdg/marshal/daemon/webbridge.log',
    );
    expect(
      DaemonCli(environment: {'MARSHAL_DATA_DIR': '/data', 'HOME': '/home/u'})
          .logPath,
      '/data/daemon/webbridge.log',
    );
  });
}
