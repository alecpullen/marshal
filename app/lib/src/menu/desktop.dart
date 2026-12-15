import 'dart:async';

import 'package:launch_at_startup/launch_at_startup.dart';

import '../daemon/cli.dart';
import '../daemon/status.dart';
import '../ui/shell/window_host.dart';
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
Future<void> startTray() async {
  await TrayApp(
    cli: DaemonCli(),
    window: WindowController(ChannelWindowHost()),
  ).start();
}

/// TrayApp keeps the menu on the daemon's state and runs the commands the
/// menu offers. A failure is shown in the menu and written to the log; it is
/// never thrown at a user who has no window to read it in.
class TrayApp {
  TrayApp({required this.cli, required this.window});

  final DaemonCli cli;

  /// The Studio's window, which "Open Studio" opens or focuses.
  final WindowController window;

  late final RenderHost _host = RenderHost(onSelect: select, log: cli.log);

  DaemonStatus? _status;
  String? _failure;
  bool _marshalMissing = false;
  bool _launchAtLogin = false;

  /// Whether a status read is already running. The poll fires every 5 seconds
  /// and an action re-reads at once, so without this a slow daemon stacks
  /// subprocess after subprocess in the app's isolate.
  bool _refreshing = false;

  /// start draws the menu once and then keeps it current. It returns as soon
  /// as the tray is up; the poll keeps the isolate alive.
  Future<void> start() async {
    launchAtStartup.setup(appName: 'Marshal', appPath: cli.executable);
    _launchAtLogin = await _readLaunchAtLogin();
    await _refresh();
    Timer.periodic(pollInterval, (_) => _refresh());
  }

  /// _refresh re-reads the status and redraws the menu. A failed read keeps
  /// the last good status: a daemon restarting for a second is not a reason
  /// to empty the menu. A missing binary is the exception (§5): there is no
  /// status left to keep, the menu names `marshal not found`, and the daemon
  /// actions are dropped with it.
  ///
  /// One read at a time: a tick that arrives while the last is still waiting on
  /// a slow daemon skips rather than spawning a second `marshal` beside it.
  Future<void> _refresh() async {
    if (_refreshing) return;
    _refreshing = true;
    try {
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
    await _host.show(
      menuFor(
        appVersion: appVersion,
        logExists: cli.logExists,
        launchAtLogin: _launchAtLogin,
        status: _status,
        failure: _failure,
        marshalMissing: _marshalMissing,
      ),
    );
  }

  /// select runs one menu item, by its id, as a click does.
  ///
  /// The tray itself needs a display and a menu bar (no test here has one), so
  /// this is the entry point a test drives the menu through: everything below
  /// it is the menu's rules.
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
    switch (id) {
      case 'studio':
        return window.show();
      case 'fleet':
        return _run(const ['fleet']);
      case 'install':
        return _run(const ['daemon', 'install']);
      case 'start':
        return _run(const ['daemon', 'start']);
      case 'stop':
        return _run(const ['daemon', 'stop']);
      case 'log':
        return cli.open(cli.logPath);
      case 'login':
        return _toggleLaunchAtLogin();
      case 'quit':
        // Quit is the window's own call (the `quit` channel method, answered
        // by both runners), not a `dart:io` exit: the Runner owns the app's
        // life, and the window is the one thing that can end it.
        return window.quit();
    }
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
    await _refresh();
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
    await _refresh();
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
