import '../daemon/status.dart';

/// TrayItem is one clickable row. id is what the app switches on.
class TrayItem {
  const TrayItem({
    required this.id,
    required this.label,
    this.enabled = true,
    this.checkbox = false,
    this.checked = false,
  });

  final String id;
  final String label;
  final bool enabled;

  /// Whether the row is drawn as a checkbox. It is separate from [checked]
  /// because an unchecked checkbox is still a checkbox: launch-at-login must
  /// read as a toggle that is off, not as a plain action.
  final bool checkbox;
  final bool checked;

  @override
  String toString() => 'TrayItem($id, "$label", enabled: $enabled)';
}

/// TraySeparator draws a dividing line.
class TraySeparator {
  const TraySeparator();

  @override
  String toString() => 'TraySeparator()';
}

/// TrayMenu is the menu as data, so it can be tested without a tray.
class TrayMenu {
  const TrayMenu({required this.title, required this.entries});

  final String title;
  final List<Object> entries;

  /// item returns the entry with this id, or null when the menu does not
  /// offer it. Exactly one of install/start/stop is ever present.
  TrayItem? item(String id) {
    for (final entry in entries) {
      if (entry is TrayItem && entry.id == id) return entry;
    }
    return null;
  }
}

/// menuFor turns one status into the menu. "Open Studio" is its first item:
/// the window is what the app is for, and the daemon's state is what the menu
/// reports once it is open. A null status with a failure is
/// the app's own failure to read it; a null status without one means "not
/// read yet".
///
/// A [failure] beside a status keeps the last good status — the menu still
/// names the daemon and still offers its actions — and says the state is
/// stale, rather than emptying itself over one failed poll.
///
/// [marshalMissing] is the one state with no status to keep: the binary the
/// menu would have asked is not there, so the line names it (§5) and no
/// daemon action is offered, whether or not a stale status is still around.
///
/// [appImage] is whether this app was launched from an AppImage. It changes
/// one thing: an installed service gets an *Update Marshal Daemon…* item,
/// because an AppImage's install runs from copies in `~/.local/bin` that a
/// newer image does not replace on its own.
TrayMenu menuFor({
  required String appVersion,
  required bool logExists,
  required bool launchAtLogin,
  DaemonStatus? status,
  String? failure,
  bool marshalMissing = false,
  bool appImage = false,
}) {
  final entries = <Object>[
    // The Studio is the app's one window, and the menu-bar item is its only
    // way in while `LSUIElement` keeps the Dock empty (F2 decision 1).
    const TrayItem(id: 'studio', label: 'Open Studio'),
    const TraySeparator(),
    TrayItem(
      id: 'status',
      label: _statusLine(appVersion, status, failure, marshalMissing),
      enabled: false,
    ),
    const TraySeparator(),
    const TrayItem(id: 'fleet', label: 'Open Fleet…'),
  ];

  // A missing binary backs no daemon action, so none is offered even over a
  // stale status (§5): an action that cannot work is not offered at all.
  if (status != null && !marshalMissing) {
    if (!status.service.installed) {
      entries.add(
        const TrayItem(id: 'install', label: 'Install Marshal Daemon…'),
      );
    } else {
      // An AppImage installs the daemon from copies it puts in
      // `~/.local/bin`, because the unit cannot name a path inside the mount.
      // Those copies are not the image: upgrading the AppImage leaves them at
      // the release that first installed them, so an install already in place
      // needs a route that refreshes them. Without one there is no way to
      // update a daemon installed by *run here* but by hand.
      if (appImage) {
        entries.add(
          const TrayItem(id: 'install', label: 'Update Marshal Daemon…'),
        );
      }
      entries.add(
        status.service.running
            ? const TrayItem(id: 'stop', label: 'Stop Daemon')
            : const TrayItem(id: 'start', label: 'Start Daemon'),
      );
    }
  }

  entries
    ..add(const TraySeparator())
    ..add(TrayItem(id: 'log', label: 'Open Log…', enabled: logExists))
    ..add(
      TrayItem(
        id: 'login',
        label: 'Launch at Login',
        checkbox: true,
        checked: launchAtLogin,
      ),
    )
    ..add(const TraySeparator())
    ..add(const TrayItem(id: 'quit', label: 'Quit'));

  return TrayMenu(title: 'Marshal', entries: entries);
}

String _statusLine(
  String appVersion,
  DaemonStatus? status,
  String? failure,
  bool marshalMissing,
) {
  // A missing binary is named for itself, not dressed up as "status
  // unavailable": the menu has nothing left to ask, and §5 gives the state
  // its own reading.
  if (marshalMissing) return 'Marshal — marshal not found';
  if (status == null) {
    return failure != null
        ? 'Marshal — status unavailable'
        : 'Marshal — starting…';
  }
  final line = _stateLine(appVersion, status);
  return failure != null ? '$line · status unavailable' : line;
}

String _stateLine(String appVersion, DaemonStatus status) {
  if (!status.service.installed) return 'Marshal — not installed';
  final daemon = status.daemon;
  if (daemon == null) {
    // A running service whose socket stays silent is a hung daemon, not a
    // stopped one — the service manager contradicts "stopped" — so the
    // reading is "not answering" (§4), with Stop still the offered action.
    return status.service.running
        ? 'Marshal — daemon not answering'
        : 'Marshal — daemon stopped';
  }
  final projects = daemon.projects.length;
  final noun = projects == 1 ? 'project' : 'projects';
  final line =
      'Marshal — running (pid ${status.service.pid}) · $projects $noun';
  // Version skew is visible rather than silent: a bundled app and an
  // installed daemon can be different builds.
  if (daemon.version.isNotEmpty && daemon.version != appVersion) {
    return '$line · daemon ${daemon.version} (app $appVersion)';
  }
  return line;
}
