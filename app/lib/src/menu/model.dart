import 'package:flutter/foundation.dart';

import '../daemon/status.dart';
import '../model/place.dart';
import '../model/tray_glance.dart';

/// TrayItem is one clickable row. id is what the app switches on.
@immutable
class TrayItem {
  const TrayItem({
    required this.id,
    required this.label,
    this.enabled = true,
    this.checkbox = false,
    this.checked = false,
    this.children = const [],
    this.place,
  });

  final String id;
  final String label;
  final bool enabled;

  /// Whether the row is drawn as a checkbox. It is separate from [checked]
  /// because an unchecked checkbox is still a checkbox: launch-at-login must
  /// read as a toggle that is off, not as a plain action.
  final bool checkbox;
  final bool checked;

  /// [TrayItem]s and [TraySeparator]s.
  final List<Object> children;

  /// Where in the Studio a click opens, or null for a row that is a command
  /// or a fact.
  final Place? place;

  @override
  bool operator ==(Object other) =>
      other is TrayItem &&
      other.id == id &&
      other.label == label &&
      other.enabled == enabled &&
      other.checkbox == checkbox &&
      other.checked == checked &&
      listEquals(other.children, children) &&
      other.place == place;

  @override
  int get hashCode => Object.hash(
    id,
    label,
    enabled,
    checkbox,
    checked,
    Object.hashAll(children),
    place,
  );

  @override
  String toString() => 'TrayItem($id, "$label", enabled: $enabled)';
}

/// TraySeparator draws a dividing line.
@immutable
class TraySeparator {
  const TraySeparator();

  @override
  bool operator ==(Object other) => other is TraySeparator;

  @override
  int get hashCode => 0;

  @override
  String toString() => 'TraySeparator()';
}

/// TrayMenu is the menu as data, so it can be tested without a tray.
@immutable
class TrayMenu {
  const TrayMenu({
    required this.title,
    required this.entries,
    this.iconText = '',
  });

  final String title;
  final List<Object> entries;

  /// The words beside the icon; empty for none (spec M10).
  final String iconText;

  /// item returns the entry with this id, at any depth, or null when the menu
  /// does not offer it.
  TrayItem? item(String id) {
    TrayItem? search(List<Object> entries) {
      for (final entry in entries) {
        if (entry is TrayItem) {
          if (entry.id == id) return entry;
          final nested = search(entry.children);
          if (nested != null) return nested;
        }
      }
      return null;
    }

    return search(entries);
  }

  @override
  bool operator ==(Object other) =>
      other is TrayMenu &&
      other.title == title &&
      other.iconText == iconText &&
      listEquals(other.entries, entries);

  @override
  int get hashCode => Object.hash(title, iconText, Object.hashAll(entries));
}

/// What a *connect* app can reach of one host, in the tray's words (native apps
/// D3): the four states a connection is in, never a colour alone.
enum TrayReach {
  /// A daemon answered the last time it was asked.
  connected,

  /// It answered before and has not just now.
  stale,

  /// Nothing answers at that address.
  unreachable,

  /// The proxy there asked for a browser sign-in this app cannot give (D2).
  signedOut,
}

/// One host a *connect* app reaches, as the tray reports it: the name the
/// person gave it and what the app can reach of it.
///
/// The tray holds no socket and runs no command to learn this (D3): the app
/// itself follows each address, and hands the tray what it found.
class TrayHostLine {
  const TrayHostLine({required this.name, required this.reach});

  final String name;
  final TrayReach reach;

  /// The reach in words, which is how every state is shown (§8).
  String get words => switch (reach) {
    TrayReach.connected => 'connected',
    TrayReach.stale => 'stale',
    TrayReach.unreachable => 'unreachable',
    TrayReach.signedOut => 'signed out',
  };

  @override
  String toString() => 'TrayHostLine($name, $words)';
}

/// The rows both modes share: what needs the person, what runs, the providers
/// and *Open Inference…*, ending without a separator (spec M1, M2, M3, M5, M9).
/// Empty for no hosts.
List<Object> glanceEntries(List<TrayHostGlance> glances) {
  if (glances.isEmpty) return const [];
  final entries = <Object>[];
  final several = glances.length > 1;
  final needs = [for (final glance in glances) ...glance.needs];
  if (needs.isEmpty) {
    entries.add(
      const TrayItem(id: 'needs', label: 'Nothing needs you', enabled: false),
    );
  } else {
    final count = needs.length;
    final shown = count > trayNeedsShown ? needs.take(trayNeedsShown) : needs;
    final children = <Object>[
      for (final need in shown)
        TrayItem(
          id: 'need:${need.host}|${need.id}',
          label: several ? '${need.label} (${need.host})' : need.label,
          place: need.place,
        ),
      if (count > trayNeedsShown)
        TrayItem(
          id: 'needs:more',
          label: '${count - trayNeedsShown} more…',
          place: const Place.now(show: 'needs'),
        ),
    ];
    entries.add(
      TrayItem(
        id: 'needs',
        label: count == 1 ? '1 thing needs you' : '$count things need you',
        children: children,
      ),
    );
  }
  final connected = [
    for (final glance in glances)
      if (glance.connected) glance,
  ];
  final working = connected.fold<int>(0, (sum, g) => sum + g.working);
  final waiting = connected.fold<int>(0, (sum, g) => sum + g.waiting);
  final allPaused =
      connected.isNotEmpty && connected.every((g) => g.paused == true);
  final String work;
  if (allPaused) {
    work = working > 0
        ? 'Factory paused, $working finishing'
        : 'Factory paused';
  } else {
    final parts = [
      if (working > 0) '$working working',
      if (waiting > 0) '$waiting waiting',
    ];
    work = parts.isEmpty ? 'Nothing is running' : parts.join(', ');
  }
  entries.add(TrayItem(id: 'work', label: work, enabled: false));
  if (connected.isNotEmpty || several) {
    entries.add(const TraySeparator());
    for (final glance in glances) {
      if (several) {
        entries.add(
          TrayItem(
            id: 'host:${glance.name}',
            label: glance.connected
                ? glance.name
                : '${glance.name}: ${glance.state}',
            enabled: false,
          ),
        );
      }
      for (final provider in glance.providers) {
        final id = 'provider:${glance.name}|${provider.id}';
        if (provider.details.isEmpty) {
          entries.add(TrayItem(id: id, label: provider.label, enabled: false));
        } else {
          entries.add(
            TrayItem(
              id: id,
              label: provider.label,
              children: [
                for (var index = 0; index < provider.details.length; index++)
                  TrayItem(
                    id: '$id:$index',
                    label: provider.details[index],
                    enabled: false,
                  ),
              ],
            ),
          );
        }
      }
    }
  }
  entries.add(
    const TrayItem(
      id: 'inference',
      label: 'Open Inference…',
      place: Place(PlaceKind.settings, section: 'inference'),
    ),
  );
  return entries;
}

/// *Pause factory* or *Resume factory* for each host that can be asked, and
/// under them the disabled [failure] line when there is one (spec M6).
List<TrayItem> pauseEntries(List<TrayHostGlance> glances, {String? failure}) {
  final several = glances.length > 1;
  return [
    for (final glance in glances)
      if (glance.paused case final paused?)
        TrayItem(
          id: paused ? 'resume:${glance.name}' : 'pause:${glance.name}',
          label: paused
              ? (several
                    ? 'Resume factory on ${glance.name}'
                    : 'Resume factory')
              : (several ? 'Pause factory on ${glance.name}' : 'Pause factory'),
        ),
    if (failure != null)
      TrayItem(id: 'pause-failure', label: failure, enabled: false),
  ];
}

/// The first full provider's words, in menu order, or empty (spec M10).
String trayIconText(List<TrayHostGlance> glances) {
  for (final glance in glances) {
    for (final provider in glance.providers) {
      final full = provider.full;
      if (full != null) return full;
    }
  }
  return '';
}

/// The menu a *connect* app shows (native apps D3): what needs the person,
/// what runs, each host's providers, the Studio, and what this app can reach
/// of each address it keeps.
///
/// There is no local daemon in this mode, so there is no install, start, stop
/// or restart to offer, no log to open, and no `marshal` command the menu could
/// run: every daemon action is absent rather than disabled. Launch at login
/// stays — it is the app's own login item, not the daemon's.
TrayMenu connectMenuFor({
  required List<TrayHostLine> hosts,
  required bool launchAtLogin,
  String? failure,
  List<TrayHostGlance> glances = const [],
  String? pauseFailure,
}) {
  final glance = glanceEntries(glances);
  final entries = <Object>[...glance];
  if (glance.isNotEmpty) entries.add(const TraySeparator());
  entries
    ..addAll(pauseEntries(glances, failure: pauseFailure))
    ..add(const TrayItem(id: 'studio', label: 'Open Studio'))
    ..add(
      TrayItem(
        id: 'marshal',
        label: _connectLabel(hosts, failure),
        children: <Object>[
          TrayItem(
            id: 'status',
            label: _connectLine(hosts, failure),
            enabled: false,
          ),
          // A host's line reports; it is not an action. Opening one is the
          // Studio's own host switcher, which is what the window is opened on.
          for (final host in hosts)
            TrayItem(
              id: 'reach:${host.name}',
              label: '${host.name} — ${host.words}',
              enabled: false,
            ),
          const TraySeparator(),
          TrayItem(
            id: 'login',
            label: 'Launch at Login',
            checkbox: true,
            checked: launchAtLogin,
          ),
        ],
      ),
    )
    ..add(const TraySeparator())
    ..add(const TrayItem(id: 'quit', label: 'Quit'));
  return TrayMenu(
    title: 'Marshal',
    entries: entries,
    iconText: trayIconText(glances),
  );
}

/// What the row about Marshal says at a glance in a connect app (spec M8).
String _connectLabel(List<TrayHostLine> hosts, String? failure) {
  if (hosts.isEmpty) {
    return failure != null
        ? 'Marshal: status unavailable'
        : 'No host added yet';
  }
  if (hosts.length == 1) {
    final host = hosts.single;
    return host.reach == TrayReach.connected
        ? 'Connected to ${host.name}'
        : '${host.name} is ${host.words}';
  }
  final connected = hosts.where((h) => h.reach == TrayReach.connected).length;
  return '${hosts.length} hosts, $connected connected';
}

/// What a connect-mode menu says at a glance: how many addresses it holds, and
/// how many of them answer.
///
/// An empty list is two different facts, and the menu tells them apart: no
/// address added yet, or a read that failed, where the app cannot say what the
/// addresses it does hold reach (native apps D3). Saying "no host added yet"
/// over a list the app failed to read would name the wrong cause.
String _connectLine(List<TrayHostLine> hosts, String? failure) {
  if (hosts.isEmpty) {
    return failure != null
        ? 'Marshal — status unavailable'
        : 'Marshal — no host added yet';
  }
  final connected = hosts.where((h) => h.reach == TrayReach.connected).length;
  final noun = hosts.length == 1 ? 'host' : 'hosts';
  final line = hosts.length == 1
      ? 'Marshal — ${hosts.single.name} ${hosts.single.words}'
      : 'Marshal — ${hosts.length} $noun, $connected connected';
  return failure != null ? '$line · status unavailable' : line;
}

/// The preference key under which the tray records why this desktop shows no
/// menu-bar item, or writes nothing when it has one.
///
/// A Linux session with no AppIndicator support has no tray to draw into
/// (native apps D3, task 3). The app still runs — its window is the Studio —
/// and Settings' General reads this once to say why there is no icon, rather
/// than the app failing to start or repeating the news.
const trayUnavailablePreference = 'tray.unavailable';

/// menuFor turns one status and the app's host glances into the menu (spec
/// M1–M12). A null status with a failure is the app's own failure to read it;
/// a null status without one means "not read yet".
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
  List<TrayHostGlance> glances = const [],
  String? pauseFailure,
}) {
  final glance = glanceEntries(glances);
  final entries = <Object>[...glance];
  if (glance.isNotEmpty) entries.add(const TraySeparator());
  entries.addAll(pauseEntries(glances, failure: pauseFailure));

  // A missing binary backs no daemon action, so none is offered even over a
  // stale status (§5): an action that cannot work is not offered at all.
  // Start and install are what a person needs when nothing works, so they
  // stay in the main menu above Open Studio (spec M7).
  if (status != null && !marshalMissing) {
    if (!status.service.installed) {
      entries.add(
        const TrayItem(id: 'install', label: 'Install Marshal Daemon…'),
      );
    } else if (!status.service.running) {
      entries.add(const TrayItem(id: 'start', label: 'Start Daemon'));
    }
  }

  // The Studio is the app's one window, and the menu-bar item is its only
  // way in while `LSUIElement` keeps the Dock empty (F2 decision 1).
  entries.add(const TrayItem(id: 'studio', label: 'Open Studio'));
  entries.add(const TrayItem(id: 'fleet', label: 'Open Fleet…'));

  final children = <Object>[
    TrayItem(
      id: 'status',
      label: _statusLine(appVersion, status, failure, marshalMissing),
      enabled: false,
    ),
    const TraySeparator(),
    if (status != null && !marshalMissing && status.service.installed) ...[
      if (status.service.running)
        const TrayItem(id: 'stop', label: 'Stop Daemon'),
      // An AppImage installs the daemon from copies it puts in
      // `~/.local/bin`, because the unit cannot name a path inside the mount.
      // Those copies are not the image: upgrading the AppImage leaves them at
      // the release that first installed them, so an install already in place
      // needs a route that refreshes them. Without one there is no way to
      // update a daemon installed by *run here* but by hand.
      if (appImage)
        const TrayItem(id: 'install', label: 'Update Marshal Daemon…'),
    ],
    TrayItem(id: 'log', label: 'Open Log…', enabled: logExists),
    TrayItem(
      id: 'login',
      label: 'Launch at Login',
      checkbox: true,
      checked: launchAtLogin,
    ),
  ];
  entries.add(
    TrayItem(
      id: 'marshal',
      label: _marshalLabel(status, failure, marshalMissing),
      children: children,
    ),
  );
  entries.add(const TraySeparator());
  entries.add(const TrayItem(id: 'quit', label: 'Quit'));

  return TrayMenu(
    title: 'Marshal',
    entries: entries,
    iconText: trayIconText(glances),
  );
}

/// What the row about Marshal says at a glance, in the spec's short words
/// (spec M7).
String _marshalLabel(
  DaemonStatus? status,
  String? failure,
  bool marshalMissing,
) {
  if (marshalMissing) return 'marshal was not found';
  if (status == null) {
    return failure != null
        ? 'Marshal: status unavailable'
        : 'Marshal is starting';
  }
  if (!status.service.installed) return 'Marshal is not installed';
  if (status.daemon == null) {
    return status.service.running
        ? 'Marshal is not answering'
        : 'Marshal is stopped';
  }
  return 'Marshal is running';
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
