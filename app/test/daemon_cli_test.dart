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
void main() {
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
}
