@TestOn('!windows')
library;

import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/daemon/cli.dart';

/// The menu's `marshal not found` state hangs off DaemonCli telling a
/// spawn's missing binary apart from every other failure, so that
/// classification is pinned here the way the menu test pins its label.
///
/// The AppImage tests pin the other rule an install has to keep: the unit
/// `marshal daemon install` writes names resolved binary paths, and a path
/// inside an AppImage's mount stops existing when the app exits. So the
/// copies the install makes are what the unit must name, and a bundle that
/// cannot make them fails instead of writing a unit that dies at login.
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

  test(
    'an AppImage installs copies outside the mount, and installs from them',
    () async {
      final root = Directory.systemTemp.createTempSync('marshal-appimage');
      addTearDown(() => root.deleteSync(recursive: true));

      // The bundle as the AppImage lays it out: the Flutter binary at usr/,
      // with marshal and webbridge in usr/bin beside it.
      final bundle = Directory('${root.path}/usr')..createSync();
      Directory('${bundle.path}/bin').createSync();
      final argv = File('${root.path}/install-argv');
      File(
        '${bundle.path}/bin/marshal',
      ).writeAsStringSync('#!/bin/sh\nprintf "%s\\n" "\$*" > "${argv.path}"\n');
      File('${bundle.path}/bin/webbridge').writeAsStringSync('#!/bin/sh\n');
      final home = Directory('${root.path}/home')..createSync();

      final cli = DaemonCli(
        homeDir: home.path,
        bundleDir: bundle.path,
        appImage: '${root.path}/Marshal_v0.9.1_x86_64.AppImage',
      );
      final note = await cli.installDaemon();

      final staged = File('${home.path}/.local/bin/marshal');
      expect(staged.existsSync(), isTrue);
      expect(File('${home.path}/.local/bin/webbridge').existsSync(), isTrue);
      // The unit's ExecStart names a program: a copy left without the
      // executable bit would install a service that cannot start.
      expect(staged.statSync().mode & 0x49, isNot(0));
      // The note names where they went, because that is where the service
      // will point and an upgrade of the AppImage does not move them.
      expect(note, contains('${home.path}/.local/bin'));
      // And the install ran from the copy, with the arguments the menu gives.
      expect(argv.readAsStringSync().trim(), 'daemon install');
    },
  );

  test('an AppImage with no bundled binaries refuses rather than installing from the mount', () async {
    final root = Directory.systemTemp.createTempSync('marshal-empty-bundle');
    addTearDown(() => root.deleteSync(recursive: true));

    final cli = DaemonCli(
      homeDir: root.path,
      bundleDir: root.path,
      appImage: '${root.path}/Marshal_v0.9.1_x86_64.AppImage',
    );

    await expectLater(
      cli.installDaemon(),
      throwsA(
        isA<DaemonException>().having(
          (error) => error.toString(),
          'message',
          contains('bin/marshal'),
        ),
      ),
    );
    // Nothing was written, not even the directory: a bundle that cannot
    // install must not leave an empty `~/.local/bin` behind.
    expect(Directory('${root.path}/.local/bin').existsSync(), isFalse);
  });

  test(
    'a re-install replaces a staged symlink instead of writing through it',
    () async {
      final root = Directory.systemTemp.createTempSync('marshal-reinstall');
      addTearDown(() => root.deleteSync(recursive: true));

      final bundle = Directory('${root.path}/usr')..createSync();
      Directory('${bundle.path}/bin').createSync();
      File('${bundle.path}/bin/marshal')
          .writeAsStringSync('#!/bin/sh\n# the AppImage copy\n');
      File('${bundle.path}/bin/webbridge').writeAsStringSync('#!/bin/sh\n');

      // The state a machine is in after `scripts/install.sh`: `~/.local/bin`
      // holds symlinks into a shared prefix. Copying straight onto that name
      // would follow the link and overwrite the *shared* binary, which is not
      // this app's to touch.
      final home = Directory('${root.path}/home')..createSync();
      final localBin = Directory('${home.path}/.local/bin')
        ..createSync(recursive: true);
      final shared = File('${root.path}/shared/marshal')
        ..createSync(recursive: true)
        ..writeAsStringSync('#!/bin/sh\n# the tarball install\n');
      Link('${localBin.path}/marshal').createSync(shared.path);

      final cli = DaemonCli(
        homeDir: home.path,
        bundleDir: bundle.path,
        appImage: '${root.path}/Marshal_v0.9.1_x86_64.AppImage',
      );
      await cli.installDaemon();

      // The target is now the bundled copy, not a link to the shared one...
      final staged = File('${localBin.path}/marshal');
      expect(FileSystemEntity.isLinkSync(staged.path), isFalse);
      expect(staged.readAsStringSync(), contains('the AppImage copy'));
      // ...and the file it used to point at is untouched.
      expect(shared.readAsStringSync(), contains('the tarball install'));
      expect(staged.statSync().mode & 0x49, isNot(0));
      // No staging files survive the rename.
      expect(
        File('${localBin.path}/marshal.new').existsSync(),
        isFalse,
        reason: 'the staged copy is renamed, not left beside the target',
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
