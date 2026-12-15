import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'status.dart';

/// _enoent is errno 2, no such file or directory: what `Process.run`
/// completes with when the executable it was given is not there, on every
/// platform this app runs on.
const _enoent = 2;

/// DaemonCli runs the marshal binary the app ships. Everything the tray
/// knows about Marshal comes through it: the tray never opens the daemon's
/// socket and never reads its files.
///
/// Outside `lib/src/client/`'s `*_io.dart` transports, this is the only file
/// under `lib/` allowed to import `dart:io` (`test/boundary_test.dart`); the
/// tray's other files are pure Dart, so the menu and the models are tested
/// without a process, a socket or a display.
class DaemonCli {
  DaemonCli({
    this._binary,
    this._homeDir,
    this._appImage,
    this._bundleDir,
    this.environment,
    this.timeout = defaultTimeout,
  });

  final String? _binary;
  final String? _homeDir;
  final String? _appImage;
  final String? _bundleDir;

  /// The environment [logPath] reads. The tray uses the process's own; a test
  /// names one, because a test cannot change `Platform.environment`.
  final Map<String, String>? environment;

  /// How long one marshal subcommand may run before the child is killed. A
  /// daemon command that hangs — a wedged service manager, a locked store —
  /// must not leave the tray's poll stacked behind it for ever.
  final Duration timeout;

  static const defaultTimeout = Duration(seconds: 10);

  /// How long a killed child is given to exit before the kill is forced. A
  /// process that ignores SIGTERM would otherwise outlive the bound [timeout]
  /// promised.
  static const killGrace = Duration(seconds: 2);

  String get binary => _binary ?? _locate();

  /// homeDir is `$HOME`. It is injectable because the AppImage's install
  /// writes into it, and a test must not write into a developer's own
  /// `~/.local/bin`.
  String get homeDir => _homeDir ?? Platform.environment['HOME'] ?? '';

  /// appImagePath is the AppImage this app was launched from, or null when it
  /// was launched some other way. The runtime sets `$APPIMAGE` to the file and
  /// mounts the bundle at `$APPDIR`; the mount is gone when the app exits.
  String? get appImagePath {
    final path = _appImage ?? Platform.environment['APPIMAGE'];
    return (path == null || path.isEmpty) ? null : path;
  }

  /// stableDir is `~/.local/bin`: the prefix `scripts/install.sh` uses, and a
  /// directory that outlives an AppImage's mount.
  String get stableDir => '$homeDir/.local/bin';

  /// bundleDir is where this app's own files sit: the running binary's
  /// directory, which is where the bundle keeps `bin/marshal`, `bin/webbridge`
  /// and `share/marshal/studio`.
  String get bundleDir =>
      _bundleDir ?? File(Platform.resolvedExecutable).parent.path;

  /// _locate prefers the binary inside the app bundle, then a developer's
  /// own install, and finally PATH.
  String _locate() {
    final exe = File(Platform.resolvedExecutable).parent;
    final candidates = <String>[
      if (Platform.isMacOS) '${exe.parent.path}/Resources/bin/marshal',
      if (Platform.isLinux) '$bundleDir/bin/marshal',
      '/usr/local/bin/marshal',
      '${Platform.environment['HOME'] ?? ''}/.local/bin/marshal',
    ];
    for (final path in candidates) {
      if (File(path).existsSync()) return path;
    }
    return 'marshal';
  }

  /// status reads one status document. It throws [MarshalMissingException]
  /// when there is no marshal binary to run, and [DaemonException] when the
  /// binary said nothing or when its output is not a document this app
  /// speaks.
  Future<DaemonStatus> status() async {
    final result = await _spawn(const ['daemon', 'status', '--json']);
    final out = (result.stdout as String).trim();
    if (out.isEmpty) {
      final err = (result.stderr as String).trim();
      throw DaemonException(
        err.isEmpty ? 'marshal daemon status said nothing' : err,
      );
    }
    return DaemonStatus.fromJson(jsonDecode(out) as Map<String, dynamic>);
  }

  /// run runs one marshal subcommand and throws [DaemonException] if it
  /// failed, carrying the binary's own message; a missing binary is
  /// [MarshalMissingException] here too, so what a broken bundle reports
  /// does not depend on which action hit it.
  ///
  /// [withBinary] runs a different copy of the binary than [binary] would
  /// find, which is what [installDaemon] needs: the copy it just wrote, not
  /// the one inside an AppImage's mount.
  Future<void> run(List<String> args, {String? withBinary}) async {
    final result = await _spawn(args, withBinary);
    if (result.exitCode != 0) {
      final err = (result.stderr as String).trim();
      throw DaemonException(
        err.isEmpty
            ? 'marshal ${args.join(' ')} exited ${result.exitCode}'
            : err,
      );
    }
  }

  /// installDaemon installs the daemon's service, and returns a note saying
  /// what it had to do first, or null when there was nothing to say.
  ///
  /// `marshal daemon install` writes the *resolved* paths of the binaries it
  /// was run from into the service it installs: the unit names the marshal
  /// that ran, and `daemon.FindWebbridge` puts the webbridge beside that
  /// resolved marshal. Run from inside an AppImage, both of those are under
  /// the mount the runtime makes for one run, so the unit would name a
  /// directory that no longer exists the next time systemd started it — a
  /// daemon that dies at every login, for no visible reason.
  ///
  /// This therefore copies the bundle's marshal and webbridge to [stableDir]
  /// first and installs from the copies. Upgrading the AppImage does not
  /// update them until the next install, which is what the note says.
  Future<String?> installDaemon() async {
    if (appImagePath == null) {
      await run(const ['daemon', 'install']);
      return null;
    }
    final note = _copyStableBinaries();
    await run(const ['daemon', 'install'], withBinary: '$stableDir/marshal');
    return note;
  }

  /// _copyStableBinaries puts this bundle's marshal and webbridge in
  /// [stableDir], and returns the note the menu logs and shows.
  ///
  /// A bundle without them fails here rather than installing from the mount:
  /// an install that names a stale directory looks like it worked and dies at
  /// the next login, which is worse than an install that did not happen. Both
  /// sources are checked before anything is written, so a bundle missing one
  /// of them leaves no half-install and no empty `~/.local/bin` behind.
  ///
  /// Each binary is staged beside its target and renamed over it. Copying
  /// straight onto the target would truncate it in place: that fails with
  /// ETXTBSY while an older copy is still executing the daemon — the state a
  /// machine is in every time it re-installs over a running one — and it
  /// follows a pre-existing symlink, so a `~/.local/bin/marshal` left by the
  /// tarball's `scripts/install.sh` would be written through into whatever it
  /// pointed at. A rename replaces the directory entry itself, which is
  /// atomic, works over a running binary, and replaces a symlink instead of
  /// writing through it.
  String _copyStableBinaries() {
    if (homeDir.isEmpty) {
      throw DaemonException(
        'no HOME to install marshal and webbridge into: '
        '$stableDir is where the daemon service must point',
      );
    }
    const names = ['marshal', 'webbridge'];
    for (final name in names) {
      if (!File('$bundleDir/bin/$name').existsSync()) {
        throw DaemonException(
          'the bundle has no bin/$name to install; reinstall Marshal',
        );
      }
    }
    final dir = Directory(stableDir)..createSync(recursive: true);
    for (final name in names) {
      final target = '${dir.path}/$name';
      final staged = File('$target.new');
      File('$bundleDir/bin/$name').copySync(staged.path);
      // The executable bit is set before the rename, so the target is never
      // visible without it: the unit's ExecStart must name a program.
      final chmod = Process.runSync('chmod', ['0755', staged.path]);
      if (chmod.exitCode != 0) {
        staged.deleteSync();
        throw DaemonException(
          'could not make $target executable: ${(chmod.stderr as String).trim()}',
        );
      }
      staged.renameSync(target);
    }
    return 'Installed marshal and webbridge into ${dir.path}: the daemon '
        'service must not name a path inside the AppImage, which is mounted '
        'for one run. A newer AppImage refreshes them only when you choose '
        'Update Marshal Daemon… again.';
  }

  /// _spawn runs the binary with `args` and names a missing binary
  /// specifically: an absent `marshal` is [MarshalMissingException], §5's
  /// own menu state, while any other spawn failure keeps the raw error — a
  /// permission or an OS problem is not "marshal not found".
  ///
  /// The child is bounded by [timeout]: a command that hangs is killed and
  /// reported as a [DaemonException], so one wedged call cannot hold the
  /// tray's poll open for the life of the app.
  Future<ProcessResult> _spawn(List<String> args, [String? withBinary]) async {
    final Process process;
    try {
      process = await Process.start(withBinary ?? binary, args);
    } on ProcessException catch (error) {
      if (error.errorCode == _enoent) throw const MarshalMissingException();
      rethrow;
    }
    final out = process.stdout.transform(utf8.decoder).join();
    final err = process.stderr.transform(utf8.decoder).join();
    final int exitCode;
    try {
      exitCode = await process.exitCode.timeout(timeout);
    } on TimeoutException {
      process.kill();
      // A child that ignores SIGTERM would outlive the bound it was given:
      // after a short grace it is forced. Windows has no SIGKILL to send —
      // its kill() already terminates the process.
      if (!Platform.isWindows) {
        unawaited(
          process.exitCode
              .timeout(
                killGrace,
                onTimeout: () {
                  process.kill(ProcessSignal.sigkill);
                  return -1;
                },
              )
              .then((_) {}, onError: (Object _) {}),
        );
      }
      // The pipes still have to be drained: a future nobody awaits reports its
      // error to the zone, which is the tray's isolate.
      unawaited(out.then((_) {}, onError: (Object _) {}));
      unawaited(err.then((_) {}, onError: (Object _) {}));
      throw DaemonException(
        'marshal ${args.join(' ')} did not finish within '
        '${timeout.inSeconds}s',
      );
    }
    return ProcessResult(process.pid, exitCode, await out, await err);
  }

  /// open hands a path to the desktop: `open` on macOS, `xdg-open` on Linux.
  /// A host with no opener is a [DaemonException], not a raw spawn error: the
  /// menu reports it the way it reports any other failed action.
  Future<void> open(String target) async {
    final opener = Platform.isMacOS ? 'open' : 'xdg-open';
    try {
      final result = await Process.run(opener, [target]);
      if (result.exitCode != 0) {
        final err = (result.stderr as String).trim();
        throw DaemonException(
          err.isEmpty ? '$opener $target exited ${result.exitCode}' : err,
        );
      }
    } on ProcessException catch (error) {
      throw DaemonException('could not run $opener: ${error.message}');
    }
  }

  /// executable is the running binary, which `launch_at_startup` needs to
  /// name the login item. Here because this file owns `dart:io`.
  String get executable => Platform.resolvedExecutable;

  /// logPath is the daemon's log — `daemon.Paths.Log` in Go: the data
  /// directory's `daemon/webbridge.log`. `$MARSHAL_DATA_DIR` overrides the
  /// data directory, then `$XDG_DATA_HOME/marshal`, then
  /// `~/.local/share/marshal`, in the same order the daemon resolves it. A
  /// variable set to nothing is not a directory, so it is skipped rather than
  /// naming `/marshal` or `/daemon/webbridge.log`.
  String get logPath {
    final env = environment ?? Platform.environment;
    final dataDir = env['MARSHAL_DATA_DIR'] ?? '';
    final xdg = env['XDG_DATA_HOME'] ?? '';
    final data = dataDir.isNotEmpty
        ? dataDir
        : xdg.isNotEmpty
        ? '$xdg/marshal'
        : '${env['HOME'] ?? ''}/.local/share/marshal';
    return '$data/daemon/webbridge.log';
  }

  /// logExists is whether there is a log to open. The menu disables
  /// `Open Log…` when there is not, so it never offers a dead action.
  bool get logExists => File(logPath).existsSync();

  /// log appends one line to the daemon's log. It is where a message with no
  /// window to go in ends up: the pinned tray plugin has no notification
  /// API, so the menu's error reports land in the log the menu can open.
  void log(String message) {
    final file = File(logPath);
    try {
      file.parent.createSync(recursive: true);
      file.writeAsStringSync(
        '${DateTime.now().toUtc().toIso8601String()} marshal-app: $message\n',
        mode: FileMode.append,
        flush: true,
      );
    } on FileSystemException {
      // A log write must never take the tray down with it.
    }
  }
}

/// DaemonException is a marshal invocation the app could not use, with the
/// message the menu shows.
class DaemonException implements Exception {
  DaemonException(this.message);

  final String message;

  @override
  String toString() => message;
}

/// MarshalMissingException is no marshal binary at all: the app's bundle
/// lost its binaries, or PATH has no marshal. It is distinct from
/// [DaemonException] because the menu treats it differently — §5 makes a
/// missing binary non-fatal, read as `marshal not found` with the daemon
/// actions dropped, where a binary that answered wrongly is the ordinary
/// stale-status state.
class MarshalMissingException implements Exception {
  const MarshalMissingException();

  @override
  String toString() => 'marshal not found';
}
