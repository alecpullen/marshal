/// What a browser build does instead of starting a tray: nothing.
///
/// The Studio is the page there — there is no menu-bar item, no window to
/// open and no login item — so the tray's code is not compiled in at all
/// (F2 decision 2; the finding's conditional import).
library;

/// Starts the menu-bar item on a platform that has one. A browser has none.
///
/// The parameters are the desktop's alone (native apps D3): a page has no mode
/// to honour, no tray icon to report a host in, and no login item.
Future<void> startTray({
  Object? mode,
  List<Object> Function()? hosts,
  void Function(String reason)? onTrayUnavailable,
  List<Object> Function()? glances,
  void Function(Never place)? openPlace,
  Future<void> Function(String, bool)? setPaused,
}) async {}

/// Installs this machine's daemon. A browser runs no daemon, so there is
/// nothing to install: the first-run screen that offers it is a desktop's
/// (native apps D3).
Future<void> installLocalDaemon() async =>
    throw UnsupportedError('a browser runs no daemon');

/// Stops this machine's daemon. A browser runs none to stop.
Future<void> stopLocalDaemon() async =>
    throw UnsupportedError('a browser runs no daemon');
