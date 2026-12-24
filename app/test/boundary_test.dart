import 'dart:io';

import 'package:flutter_test/flutter_test.dart';

import 'support/source.dart';

/// The boundary rule, enforced rather than remembered. `lib/src/` has four
/// lanes, and each test below holds one edge between them:
///
/// - `daemon/` and `menu/` — the tray. It learns everything from
///   `marshal daemon status --json` and the commands in its menu, through
///   `daemon/cli.dart`, its one file with `dart:io`.
/// - `client/` — the only code that opens a socket or makes a request: a
///   native transport in files ending `_io.dart` and a browser one in files
///   ending `_web.dart`, behind one interface.
/// - `model/` — stores and view models, so every rule in them is a plain
///   unit test: no `dart:io`, no browser, and of Flutter only
///   `package:flutter/foundation.dart` (for `ChangeNotifier`), never
///   widgets, `dart:ui`, Material or Cupertino.
/// - `ui/` — widgets. It reads `model/` and never touches `client/`, and
///   only its kit and its tokens may reach for Material or Cupertino.
///
/// A rule that drifts here is how the layers quietly merge, so a failure is
/// fixed by moving the code, never by widening an exemption.
void main() {
  const cli = 'lib/src/daemon/cli.dart';
  const client = 'lib/src/client';
  const model = 'lib/src/model';
  const ui = 'lib/src/ui';

  /// The tray's files as they were when the rule was written. They may keep
  /// importing what the tray needs; new files get no such allowance.
  const tray = [
    'lib/main.dart',
    'lib/src/daemon/cli.dart',
    'lib/src/daemon/status.dart',
    'lib/src/menu/host.dart',
    'lib/src/menu/model.dart',
    'lib/src/menu/render.dart',
  ];

  final lib = dartFilesUnder('lib');

  bool isIo(String uri) => uri == 'dart:io';

  bool isBrowser(String uri) =>
      const [
        'dart:html',
        'dart:indexed_db',
        'dart:js',
        'dart:js_interop',
        'dart:js_interop_unsafe',
        'dart:js_util',
        'dart:svg',
        'dart:web_audio',
        'dart:web_gl',
      ].contains(uri) ||
      uri.startsWith('package:web/') ||
      uri.startsWith('package:js/');

  bool isMaterial(String uri) =>
      uri.startsWith('package:material_ui/') ||
      uri == 'package:flutter/material.dart';

  bool isCupertino(String uri) =>
      uri.startsWith('package:cupertino_ui/') ||
      uri.startsWith('package:cupertino_icons/') ||
      uri == 'package:flutter/cupertino.dart';

  bool isFlutter(String uri) =>
      uri.startsWith('package:flutter/') ||
      uri.startsWith('package:flutter_') ||
      uri == 'dart:ui' ||
      uri == 'dart:ui_web' ||
      isMaterial(uri) ||
      isCupertino(uri);

  /// The one Flutter library `model/` may import: `ChangeNotifier` lives in
  /// it, and it draws nothing.
  const modelFlutter = 'package:flutter/foundation.dart';

  /// What `model/` may not import: any Flutter library but [modelFlutter],
  /// `dart:io` or a browser API.
  bool modelForbidden(String uri) =>
      (isFlutter(uri) && uri != modelFlutter) || isIo(uri) || isBrowser(uri);

  /// Each file under `lib/` that names a URI [forbidden] says it may not,
  /// as `path: uri` lines for the failure message.
  List<String> offenders(
    bool Function(SourceFile file) applies,
    bool Function(SourceFile file, String uri) forbidden,
  ) => [
    for (final file in lib)
      if (applies(file))
        for (final uri in file.directiveUris)
          if (forbidden(file, uri)) '${file.path}: $uri',
  ];

  test('dart:io only in daemon/cli.dart and client/*_io.dart', () {
    final found = offenders(
      (file) =>
          file.path != cli &&
          !(file.isUnder(client) && file.name.endsWith('_io.dart')),
      (_, uri) => isIo(uri),
    );
    expect(
      found,
      isEmpty,
      reason:
          'dart:io belongs in $cli and in $client/*_io.dart only:\n'
          '${found.join('\n')}',
    );
  });

  test('browser APIs only in client/*_web.dart', () {
    final found = offenders(
      (file) => !(file.isUnder(client) && file.name.endsWith('_web.dart')),
      (_, uri) => isBrowser(uri),
    );
    expect(
      found,
      isEmpty,
      reason:
          'browser APIs belong in $client/*_web.dart only:\n'
          '${found.join('\n')}',
    );
  });

  test('model/ imports only Flutter\'s foundation, no dart:io, no browser', () {
    final found = offenders(
      (file) => file.isUnder(model),
      (_, uri) => modelForbidden(uri),
    );
    expect(
      found,
      isEmpty,
      reason:
          '$model may import $modelFlutter and no other Flutter library:\n'
          '${found.join('\n')}',
    );
  });

  test('the model/ rule allows foundation and forbids the rest', () {
    expect(modelForbidden('package:flutter/foundation.dart'), isFalse);
    expect(modelForbidden('dart:async'), isFalse);
    expect(modelForbidden('package:meta/meta.dart'), isFalse);
    for (final uri in [
      'package:flutter/widgets.dart',
      'package:flutter/services.dart',
      'package:flutter/material.dart',
      'package:flutter/cupertino.dart',
      'package:flutter/src/foundation/change_notifier.dart',
      'package:material_ui/material_ui.dart',
      'dart:ui',
      'dart:io',
      'dart:js_interop',
      'package:web/web.dart',
    ]) {
      expect(modelForbidden(uri), isTrue, reason: uri);
    }
  });

  test('ui/ never imports client/', () {
    final found = offenders((file) => file.isUnder(ui), (file, uri) {
      final target = file.resolve(uri);
      return target != null &&
          (target == client || target.startsWith('$client/'));
    });
    expect(
      found,
      isEmpty,
      reason:
          '$ui reads model/ and never touches $client:\n'
          '${found.join('\n')}',
    );
  });

  test(
    'Material and Cupertino only in ui/kit/, ui/tokens.dart and the tray',
    () {
      final found = offenders(
        (file) =>
            !file.isUnder('$ui/kit') &&
            file.path != '$ui/tokens.dart' &&
            !tray.contains(file.path),
        (_, uri) => isMaterial(uri) || isCupertino(uri),
      );
      expect(
        found,
        isEmpty,
        reason:
            'screens build from the kit; Material and Cupertino stay in '
            '$ui/kit/ and $ui/tokens.dart:\n${found.join('\n')}',
      );
    },
  );

  test("nothing imports the SDK's material.dart or cupertino.dart", () {
    // Flutter 3.50 deprecates both in favour of the material_ui and
    // cupertino_ui packages; the app is on the packages everywhere.
    final found = [
      for (final file in [...lib, ...dartFilesUnder('test')])
        for (final uri in file.directiveUris)
          if (uri == 'package:flutter/material.dart' ||
              uri == 'package:flutter/cupertino.dart')
            '${file.path}: $uri',
    ];
    expect(found, isEmpty, reason: found.join('\n'));
  });

  test('xterm is imported by terminal_view.dart and no other file', () {
    // f4-inspector.md decision 9 states one file imports xterm, and the
    // plan, the record and the file's own doc comment repeat it. The rule is
    // only worth stating if it holds, so it is checked here: a second
    // importer would be a second place the package's types leak through.
    const terminalView = '$ui/inspector/terminal_view.dart';
    final found = offenders(
      (file) => file.path != terminalView,
      (_, uri) => uri.startsWith('package:xterm/'),
    );
    expect(
      found,
      isEmpty,
      reason:
          'only $terminalView may import xterm:\n'
          '${found.join('\n')}',
    );
    expect(
      dartFilesUnder('$ui/inspector')
          .firstWhere((file) => file.path == terminalView)
          .directiveUris,
      contains('package:xterm/xterm.dart'),
      reason:
          '$terminalView is named as the file that imports xterm, and it '
          'must, so this rule is not vacuous',
    );
  });

  test('go_router is imported only under ui/routing/', () {
    // architecture.md §3.2: the router config is the only code that imports
    // go_router, so no model or screen can navigate around it.
    const routing = '$ui/routing';
    final found = [
      for (final file in lib)
        if (!file.isUnder(routing))
          for (final uri in file.directiveUris)
            if (uri.startsWith('package:go_router/')) '${file.path}: $uri',
    ];
    expect(
      found,
      isEmpty,
      reason:
          'go_router belongs in $routing only:\n'
          '${found.join('\n')}',
    );
    expect(
      dartFilesUnder(routing).any(
        (file) => file.directiveUris.any(
          (uri) => uri.startsWith('package:go_router/'),
        ),
      ),
      isTrue,
      reason: '$routing imports go_router, and this rule must see it',
    );
  });

  // Native apps 1, task 3: the address transport is held to the same rules as
  // the unix socket's and the browser's, with no exception.
  test('the native transports are files named for the platform they need', () {
    // A native build reaches a daemon down a unix socket and at the address its
    // proxy publishes (native apps D1). Each is a `client/*_io.dart` file — the
    // dart:io rule above is what holds them — so this asserts that rule sees
    // the newer one rather than passing quietly over it.
    final files = dartFilesUnder(client);
    for (final name in ['transport_io.dart', 'transport_https_io.dart']) {
      final found = [
        for (final file in files)
          if (file.name == name) file,
      ];
      expect(
        found,
        hasLength(1),
        reason: '$name is a native transport, and it has moved',
      );
      expect(
        found.single.directiveUris,
        contains('dart:io'),
        reason:
            '${found.single.path} is a native transport, so it imports '
            'dart:io and is named for it',
      );
    }
  });

  test('a transport is chosen in client/ and named nowhere else', () {
    // One interface picks the transport through a conditional import, so
    // nothing above this lane knows which one a build got. A screen or a model
    // that named one would be a second way in — the seam the TUI rule exists to
    // keep — so it is refused here rather than found in review.
    const transports = ['unixTransport', 'httpsTransport', 'WebTransport'];
    final found = [
      for (final file in lib)
        if (!file.isUnder(client))
          for (final name in transports)
            if (RegExp('\\b$name\\b').hasMatch(file.code))
              '${file.path}: $name',
    ];
    expect(
      found,
      isEmpty,
      reason:
          'transports are chosen in $client, behind the one interface:\n'
          '${found.join('\n')}',
    );
    // The rule must see the transports the app has, or it would pass over a
    // tree that lost them.
    for (final name in transports) {
      expect(
        dartFilesUnder(client)
            .any((file) => RegExp('\\b$name\\b').hasMatch(file.code)),
        isTrue,
        reason: '$name is a transport this app has, and the rule must read it',
      );
    }
  });

  // Native apps 3, task 1: the phone is a platform, and the split is held by
  // tests rather than by a binary that fails at run time (native apps D6).
  test('the phone build is decided in client/, behind one seam', () {
    // The app asks a native platform what it is in the one lane allowed to
    // import dart:io, and every other file reads the answer through the
    // conditional import — as the transports are chosen. A second
    // `Platform.isAndroid` anywhere would be a second answer to "is this a
    // phone", and the two would eventually disagree.
    final asking = [
      for (final file in lib)
        if (RegExp(r'Platform\.isAndroid').hasMatch(file.code)) file.path,
    ];
    expect(
      asking,
      ['$client/platform_io.dart'],
      reason:
          'the phone split is asked of the platform once, in '
          '$client/platform_io.dart:\n${asking.join('\n')}',
    );
    for (final path in [
      '$client/platform.dart',
      '$client/platform_io.dart',
      '$client/platform_stub.dart',
    ]) {
      expect(
        File(path).existsSync(),
        isTrue,
        reason: '$path is the phone seam; it has moved',
      );
    }
    // The phone is an _io platform, so the seam's native half must be the one
    // that asks; the stub is what a browser build gets, and it says no.
    final io = dartFilesUnder(client)
        .firstWhere((file) => file.path == '$client/platform_io.dart');
    expect(io.directiveUris, contains('dart:io'));
    final stub = dartFilesUnder(client)
        .firstWhere((file) => file.path == '$client/platform_stub.dart');
    expect(stub.directiveUris, isNot(contains('dart:io')));
    // A phone runs no Marshal: the composition root starts the tray only on a
    // build that does, so the phone never draws a menu-bar item, and never
    // spawns a binary it does not have.
    //
    // The guard is a block rather than one line because the call carries what
    // the tray shows and what it reports (native apps D3): the mode, each
    // address's reach, and why a desktop has no menu-bar item. What is pinned
    // is the same thing it always was — the only `startTray` call in the
    // composition root is the one under `runsLocalDaemon` — so a phone still
    // cannot reach it.
    expect(
      RegExp(r'if \(runsLocalDaemon\) \{\s*(?://[^\n]*\s*)*await startTray\(')
          .hasMatch(File('lib/main.dart').readAsStringSync()),
      isTrue,
      reason:
          'lib/main.dart starts the tray for a build that runs Marshal here, '
          'and never on the phone',
    );
  });

  test('the Android runner is Marshal, and allows no clear text', () {
    // The phone's runner is a real artifact rather than a folder someone
    // remembered to make: the id it installs as, the permission it needs, and
    // the one rule about transport that is a manifest fact (native apps D1,
    // D5).
    const runner = 'android/app/src/main/AndroidManifest.xml';
    final manifest = File(runner);
    expect(manifest.existsSync(), isTrue, reason: '$runner has moved');
    final code = manifest.readAsStringSync();
    // HTTPS only, with no exception: a daemon on a tailnet is published by
    // `tailscale serve`, which has a valid certificate, so clear text is never
    // the way in (plan 3, task 1).
    expect(
      code,
      contains('android:usesCleartextTraffic="false"'),
      reason: 'the phone reaches HTTPS only, and says so',
    );
    expect(
      code,
      isNot(contains('usesCleartextTraffic="true"')),
      reason: 'no clear-text exception is added to the phone build',
    );
    expect(
      code,
      isNot(contains('networkSecurityConfig')),
      reason: 'no network-security config relaxes clear text either',
    );
    expect(
      code,
      contains('android.permission.INTERNET'),
      reason: 'the app reaches its daemon over the network',
    );
    final module = File('android/app/build.gradle.kts');
    expect(module.existsSync(), isTrue, reason: 'the runner module has moved');
    final gradle = module.readAsStringSync();
    for (final fact in ['applicationId = "dev.marshal.app"', 'minSdk = 24']) {
      expect(gradle, contains(fact), reason: 'the phone build names $fact');
    }
    // The keystore and its passwords are the repository's secrets, never its
    // files (D5).
    expect(
      File('android/.gitignore').readAsStringSync(),
      allOf(contains('key.properties'), contains('*.jks')),
      reason: 'a release key is kept out of the repository',
    );
  });

  test('every exemption points at something that exists', () {
    // Without this, renaming or deleting what a rule exempts would turn the
    // rule into a no-op that still passes.
    for (final path in tray) {
      expect(
        File(path).existsSync(),
        isTrue,
        reason: '$path is named by the tray exemption; it has moved',
      );
    }
    for (final dir in [client, model]) {
      expect(
        Directory(dir).existsSync(),
        isTrue,
        reason: '$dir is a layer the rule names; it has moved',
      );
    }
    expect(
      File('$ui/tokens.dart').existsSync(),
      isTrue,
      reason: '$ui/tokens.dart is exempt from the Material rule; it has moved',
    );
    expect(
      Directory('$ui/kit').existsSync(),
      isTrue,
      reason: '$ui/kit is exempt from the Material rule; it has moved',
    );
  });

  test('no shift reaches past 32 bits', () {
    // The Studio also runs as JavaScript, where `1 << 32` is 0. Tests run on
    // the VM, where it is not, so a wrong one passes every other test here.
    final shift = RegExp(r'<<\s*(3[2-9]|[4-9]\d)\b');
    expect([
      for (final file in lib)
        for (final match in shift.allMatches(file.code))
          '${file.path}:${file.lineOf(match.start)} — write the number out',
    ], isEmpty);
  });
}
