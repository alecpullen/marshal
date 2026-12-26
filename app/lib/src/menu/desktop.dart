import 'dart:async';

import 'package:launch_at_startup/launch_at_startup.dart';

import '../client/app_mode.dart';
import '../daemon/cli.dart';
import '../daemon/status.dart';
import '../model/place.dart';
import '../model/tray_glance.dart';
import '../ui/shell/window_host.dart';
import 'host.dart';
import 'model.dart';
import 'render.dart';

/// appVersion is this build's version: a release passes
/// `--dart-define=APP_VERSION=<tag>`, and a developer's checkout reads `dev`.
/// The menu names it only when the daemon runs a different build.
const appVersion = String.fromEnvironment('APP_VERSION', defaultValue: 'dev');

/// Every 5 seconds, and immediately after any action: a menu is a glance, so
/// it must not show a state the daemon left minutes ago.
const pollInterval = Duration(seconds: 5);

/// Starts the tray on a machine that has one: the menu-bar item, the menu on
/// the daemon's state, and the Studio window it opens.
///
/// [mode] is the choice made on this device (native apps D3). In *connect* mode
/// the tray reports what this app can reach of the addresses it holds and
/// offers no daemon command at all; [hosts] is where that is read from, and
/// [onTrayUnavailable] is told once when the OS refuses a menu-bar item.
Future<void> startTray({
  AppModeStore? mode,
  List<TrayHostLine> Function()? hosts,
  void Function(String reason)? onTrayUnavailable,
  List<TrayHostGlance> Function()? glances,
  void Function(Place place)? openPlace,
  Future<void> Function(String host, bool paused)? setPaused,
}) async {
  await TrayApp(
    cli: DaemonCli(),
    window: WindowController(ChannelWindowHost()),
    mode: mode,
    hosts: hosts,
    onTrayUnavailable: onTrayUnavailable,
    glances: glances,
    openPlace: openPlace,
    setPaused: setPaused,
  ).start();
}

/// Installs this machine's daemon and starts it — the menu's own *Install*, run
/// on behalf of the first-run screen's *Run Marshal here* (native apps D3).
///
/// It is the same command the menu offers, so a person who took that route
/// finds the tray already describing the daemon it made. It goes through
/// [DaemonCli.installDaemon] for the AppImage's sake: run from the image, the
/// install copies marshal and webbridge to `~/.local/bin` first, so the unit
/// names paths that outlive the mount.
Future<void> installLocalDaemon() async {
  final cli = DaemonCli();
  final note = await cli.installDaemon();
  if (note != null) cli.log(note);
}

/// Stops this machine's daemon and leaves it installed, its data untouched —
/// the menu's own *Stop*, run on behalf of Settings' mode row when the person
/// leaves *run here* and chose to stop it (native apps D3).
///
/// Nothing here uninstalls: a person who returns to *run here* finds the daemon
/// where they left it.
Future<void> stopLocalDaemon() => DaemonCli().run(const ['daemon', 'stop']);

/// TrayApp keeps the menu on the daemon's state and runs the commands the
/// menu offers. A failure is shown in the menu and written to the log; it is
/// never thrown at a user who has no window to read it in.
///
/// [mode] decides which menu this app has at all (native apps D3). In
/// *connect* mode there is no local daemon: the menu reports the addresses the
/// app reaches, runs no `marshal` command, and offers no daemon action.
class TrayApp {
  TrayApp({
    required this.cli,
    required this.window,
    this.mode,
    this.hosts,
    this.onTrayUnavailable,
    this.glances,
    this.openPlace,
    this.setPaused,
    TrayHost? host,
  }) : _injectedHost = host;

  final DaemonCli cli;

  /// The Studio's window, which "Open Studio" opens or focuses.
  final WindowController window;

  /// Whether this desktop app runs Marshal here or connects elsewhere (D3), or
  /// null where the question does not exist. Read on every poll, so a mode the
  /// person changes in Settings reaches the menu without a restart.
  final AppModeStore? mode;

  /// The hosts a *connect* app reaches, as the app knows them right now. It is
  /// read on each poll: the tray never dials one itself.
  final List<TrayHostLine> Function()? hosts;

  /// Told once with the reason the OS would not give this app a menu-bar item.
  /// A Linux session with no AppIndicator support has none; the app still runs
  /// and this is what Settings says about it.
  final void Function(String reason)? onTrayUnavailable;

  /// What the app holds about each host, read on every poll. It is the app's
  /// own read: the tray opens no socket for it.
  final List<TrayHostGlance> Function()? glances;

  /// Opens a place in the Studio's window; the tray shows the window first.
  final void Function(Place place)? openPlace;

  /// Pauses or resumes a host's factory. It throws the reason when refused.
  final Future<void> Function(String host, bool paused)? setPaused;

  /// A host the caller supplied — a test's — used instead of the real tray.
  final TrayHost? _injectedHost;

  late final TrayHost _host =
      _injectedHost ?? RenderHost(onSelect: select, log: cli.log);

  DaemonStatus? _status;
  String? _failure;
  bool _marshalMissing = false;
  bool _launchAtLogin = false;

  /// The last menu built, so a click can be resolved to the row the person saw.
  TrayMenu? _menu;

  /// The last good read of what the app holds about each host. A failed read
  /// keeps it (spec M12).
  List<TrayHostGlance> _glances = const [];

  /// Whether the current run of failed glance reads has been logged.
  bool _glanceFailureLogged = false;

  /// Why the last pause or resume was refused, until the next is tried.
  String? _pauseFailure;

  /// Whether the OS has refused a menu-bar item, so this app runs with no
  /// icon. It is reported once and never retried: a session that has no tray
  /// will not grow one.
  bool _trayUnavailable = false;

  /// Whether a status read is already running. The poll fires every 5 seconds
  /// and an action re-reads at once, so without this a slow daemon stacks
  /// subprocess after subprocess in the app's isolate.
  bool _refreshing = false;

  /// Whether this app reaches Marshal elsewhere rather than running it here.
  bool get _connects => mode != null && !mode!.runsHere;

  /// start draws the menu once and then keeps it current. It returns as soon
  /// as the tray is up; the poll keeps the isolate alive.
  Future<void> start() async {
    launchAtStartup.setup(appName: 'Marshal', appPath: cli.executable);
    _launchAtLogin = await _readLaunchAtLogin();
    await refresh();
    Timer.periodic(pollInterval, (_) => refresh());
  }

  /// refresh re-reads what the menu reports and redraws it — the poll's own
  /// tick. A test drives the menu through this, because the tray itself needs
  /// a display and a menu bar.
  ///
  /// A failed read keeps the last good status: a daemon restarting for a
  /// second is not a reason to empty the menu. A missing binary is the
  /// exception (§5): there is no status left to keep, the menu names
  /// `marshal not found`, and the daemon actions are dropped with it.
  ///
  /// One read at a time: a tick that arrives while the last is still waiting on
  /// a slow daemon skips rather than spawning a second `marshal` beside it.
  ///
  /// In *connect* mode nothing is asked: the menu is built from what the app
  /// itself reaches, so no `marshal` command runs at all.
  Future<void> refresh() async {
    if (_refreshing) return;
    _refreshing = true;
    try {
      if (_connects) {
        _status = null;
        _failure = null;
        _marshalMissing = false;
        await _show();
        return;
      }
      var missing = false;
      try {
        _status = await cli.status();
        _failure = null;
      } on MarshalMissingException {
        missing = true;
        _status = null;
        _failure = null;
      } catch (error) {
        _failure = error.toString();
      }
      _marshalMissing = missing;
      await _show();
    } finally {
      _refreshing = false;
    }
  }

  Future<void> _show() async {
    final glancesNow = _readGlances();
    final menu = _connects
        // `_connectHosts()` records a failed read in `_failure`, and
        // `failure: _failure` reads it back: the two arguments are ordered
        // because Dart evaluates them left to right, so reordering them would
        // show "no host added yet" over a read that failed.
        ? connectMenuFor(
            hosts: _connectHosts(),
            launchAtLogin: _launchAtLogin,
            failure: _failure,
            glances: glancesNow,
            pauseFailure: _pauseFailure,
          )
        : menuFor(
            appVersion: appVersion,
            logExists: cli.logExists,
            launchAtLogin: _launchAtLogin,
            status: _status,
            failure: _failure,
            marshalMissing: _marshalMissing,
            appImage: cli.appImagePath != null,
            glances: glancesNow,
            pauseFailure: _pauseFailure,
          );
    _menu = menu;
    try {
      await _host.show(menu);
    } catch (error) {
      // A desktop with no AppIndicator has no menu-bar item to draw into. The
      // app is still the Studio's window, so it keeps running and the reason
      // is reported once (native apps D3, task 3).
      if (_trayUnavailable) return;
      _trayUnavailable = true;
      onTrayUnavailable?.call(error.toString());
      cli.log('tray: no menu-bar item: $error');
    }
  }

  /// What the app holds about each host, or the last good read when this one
  /// throws (spec M12), logging the first failure of a run.
  List<TrayHostGlance> _readGlances() {
    final read = glances;
    if (read == null) return const [];
    try {
      final next = read();
      _glances = next;
      _glanceFailureLogged = false;
      return next;
    } catch (error) {
      if (!_glanceFailureLogged) {
        _glanceFailureLogged = true;
        cli.log('tray: what the app holds: $error');
      }
      return _glances;
    }
  }

  /// The hosts a connect menu reports, or none when the app cannot name them.
  ///
  /// The read belongs to the app (`trayHostLines`), but it runs on the poll's
  /// timer, where a throw has no caller to catch it: it is guarded like the
  /// daemon's own read, and the menu says the state is unavailable rather than
  /// the app losing its tray (native apps D3).
  List<TrayHostLine> _connectHosts() {
    try {
      return hosts?.call() ?? const [];
    } catch (error) {
      _failure = error.toString();
      return const [];
    }
  }

  /// select runs one menu item, by its id, as a click does.
  ///
  /// The tray itself needs a display and a menu bar (no test here has one), so
  /// this is the entry point a test drives the menu through: everything below
  /// it is the menu's rules.
  ///
  /// A *connect* app runs no `marshal` command (D3): its menu offers none, and
  /// an id that reached one anyway does nothing rather than running it.
  ///
  /// No branch throws: the tray plugin calls this from its own callback, where
  /// an escaping error would reach the isolate with no window to show it in, so
  /// a failure becomes the menu's own state and a line in the log.
  Future<void> select(String id) async {
    try {
      await _select(id);
    } catch (error) {
      _failure = error.toString();
      await _host.notify(error.toString());
      await _show();
    }
  }

  Future<void> _select(String id) async {
    final place = _menu?.item(id)?.place;
    if (place != null) {
      await window.show();
      openPlace?.call(place);
      return;
    }
    if (id.startsWith('pause:')) {
      return _setPaused(id.substring('pause:'.length), true);
    }
    if (id.startsWith('resume:')) {
      return _setPaused(id.substring('resume:'.length), false);
    }
    switch (id) {
      case 'studio':
        return window.show();
      case 'fleet':
        return _daemonCommand(const ['fleet']);
      case 'install':
        return _installDaemon();
      case 'start':
        return _daemonCommand(const ['daemon', 'start']);
      case 'stop':
        return _daemonCommand(const ['daemon', 'stop']);
      case 'log':
        if (_connects) return;
        return cli.open(cli.logPath);
      case 'login':
        return _toggleLaunchAtLogin();
      case 'quit':
        // Quit is the window's own call (the `quit` channel method, answered
        // by both runners), not a `dart:io` exit: the Runner owns the app's
        // life, and the window is the one thing that can end it.
        return window.quit();
      default:
        // A host row (`host:<name>`) or an id this build does not know: the
        // menu draws those disabled, so nothing is asked of the app.
        return;
    }
  }

  /// Pauses or resumes one host's factory and reports a refusal under the
  /// pause row, never as a lost daemon (spec M6).
  Future<void> _setPaused(String host, bool paused) async {
    _pauseFailure = null;
    final set = setPaused;
    if (set != null) {
      try {
        await set(host, paused);
      } catch (error) {
        _pauseFailure = 'Could not ${paused ? 'pause' : 'resume'}: $error';
        cli.log(_pauseFailure!);
      }
    }
    await refresh();
  }

  /// Runs one daemon command, unless this app has no daemon to command. In
  /// *connect* mode the menu does not offer these, and nothing here runs a
  /// `marshal` binary.
  Future<void> _daemonCommand(List<String> args) async {
    if (_connects) return;
    await _run(args);
  }

  /// _run runs one daemon command, reports a failure in the log, and then
  /// re-reads the status either way — a stop that failed and a stop that
  /// worked both change what the menu should say.
  Future<void> _run(List<String> args) async {
    try {
      await cli.run(args);
    } catch (error) {
      _failure = error.toString();
      await _host.notify(error.toString());
    }
    await refresh();
  }

  /// _installDaemon installs the daemon's service, and is the refresh route
  /// too: the menu offers it as *Update Marshal Daemon…* when the service is
  /// already installed and the app is running from an AppImage.
  ///
  /// It is not [_run] with another argument because an AppImage has something
  /// to say first: it copies marshal and webbridge out of the mount before
  /// `daemon install` runs, since the unit that command writes names the
  /// binaries' resolved paths and a path inside the AppImage is gone when the
  /// app exits. The note goes to [_host.notify], which on this platform is
  /// the daemon's log — the pinned tray plugin has no notification API — so a
  /// person who chose *run here* learns where the daemon's binaries are.
  Future<void> _installDaemon() async {
    if (_connects) return;
    try {
      final note = await cli.installDaemon();
      if (note != null) {
        // notify, and nothing else: the tray host's only implementation logs,
        // so logging here as well put every note in the log twice.
        await _host.notify(note);
      }
    } catch (error) {
      _failure = error.toString();
      await _host.notify(error.toString());
    }
    await refresh();
  }

  Future<void> _toggleLaunchAtLogin() async {
    try {
      // Read first: the login item is the OS's, not the app's, so a change
      // made outside the app is what the toggle acts on.
      if (await launchAtStartup.isEnabled()) {
        await launchAtStartup.disable();
      } else {
        await launchAtStartup.enable();
      }
      _launchAtLogin = await launchAtStartup.isEnabled();
    } catch (error) {
      _failure = error.toString();
      await _host.notify(error.toString());
    }
    await refresh();
  }

  Future<bool> _readLaunchAtLogin() async {
    try {
      return await launchAtStartup.isEnabled();
    } catch (_) {
      // A host without the plugin's platform channel has no login item to
      // report; the menu shows it off and the toggle reports the failure.
      return false;
    }
  }
}
