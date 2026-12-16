import 'package:flutter/foundation.dart';

import 'preference_store.dart';

/// What this desktop app does with Marshal (native apps D3): runs the daemon on
/// this machine, as the tray always has, or reaches a daemon that runs
/// elsewhere and keeps no local one at all.
///
/// A browser has no such choice — it is the page the daemon served — so this is
/// read only by a build with a tray and a preference store of its own.
enum AppMode {
  /// Today's app: the tray installs and manages this machine's daemon, and
  /// other machines are reached through its tunnels.
  runHere,

  /// No daemon runs here. The hosts are the addresses the person added, and the
  /// tray shows their connections and offers no daemon command (D3).
  connect,
}

/// What this start does, from the choice saved last and what answers now.
///
/// The choice is the person's, so a saved one is obeyed however the machine
/// looks afterwards. With none saved — a first start, or an app that never had
/// a choice saved — *run here* is taken without asking when a local daemon
/// already answers, because that is the app such a person already uses; only a
/// machine with nothing answering asks the question (task 1).
enum AppStart { ask, runHere, connect }

/// What this start does. A saved choice wins; else a daemon already answering
/// on this machine means *run here*; else the person is asked.
AppStart startOf({required AppMode? saved, required bool localDaemonAnswers}) {
  if (saved != null) {
    return saved == AppMode.connect ? AppStart.connect : AppStart.runHere;
  }
  return localDaemonAnswers ? AppStart.runHere : AppStart.ask;
}

/// Whether this start shows the question rather than the Studio.
///
/// It reads [startOf]'s answer, never the machine's present state, so a start
/// that resolved to *run here* or *connect* cannot put the question in front of
/// somebody who already answered it (task 1). The [saved] mode is part of the
/// rule rather than the caller's: a device that has a choice never asks.
bool asksFirst(AppStart start, AppMode? saved) =>
    start == AppStart.ask && saved == null;

/// Whether this start asks this machine whether a daemon answers here.
///
/// The probe spawns `marshal daemon status --json`, so it is a build that has
/// the binary and could act on the answer (native apps D3, D6): a phone's
/// spawn cannot succeed and its two answers are ones it cannot take, and a
/// browser never chose. A saved choice is never re-examined either — that is
/// the whole point of keeping it.
bool probesDaemon({required AppMode? saved, required bool runsLocally}) =>
    saved == null && runsLocally;

/// Whether this start draws the question, as the composition root decides it:
/// [start]'s rule, and the platform's (native apps D3, D6).
///
/// A phone and a browser answer no, whatever [start] says — a phone because it
/// runs no daemon to choose between and has no binary to probe with, so its
/// first start is the add-a-host form instead, and a browser because it was
/// served by the daemon it reaches. It is named here, beside the rule it gates,
/// because the home switch in `main()` is otherwise unreachable from a test.
bool asksFirstHere({
  required AppStart start,
  required AppMode? saved,
  required bool supported,
  required bool runsLocally,
}) => supported && runsLocally && asksFirst(start, saved);

/// The mode this device chose, kept in its own preferences beside the
/// appearance and the hosts it reaches by address (native apps D1).
///
/// A value this build did not write — another version's, or a hand-edited
/// file — is no choice it can honour, so it reads as none saved and the next
/// start asks, rather than failing to open.
class AppModeStore extends ChangeNotifier {
  AppModeStore(this._store) : _mode = _parse(_store?.read(key));

  /// The key the mode is kept under.
  static const key = 'app.mode';

  final PreferenceStore? _store;

  AppMode? _mode;

  /// The choice saved on this device, or null when none is.
  AppMode? get mode => _mode;

  /// Whether this build can keep a choice at all: a build with no store keeps
  /// one for this visit only, exactly as it keeps an added host.
  bool get supported => _store != null;

  /// Whether this app runs the daemon on this machine. An app with nothing
  /// saved reads as *run here*: that is what the app did before the question
  /// existed, and it is what a build with no way to ask must keep doing.
  bool get runsHere => _mode != AppMode.connect;

  /// Keeps [next] as this device's choice, now and for the starts after it.
  void choose(AppMode next) {
    if (next == _mode) return;
    _mode = next;
    _store?.write(key, next.name);
    notifyListeners();
  }

  static AppMode? _parse(String? saved) {
    for (final mode in AppMode.values) {
      if (mode.name == saved) return mode;
    }
    return null;
  }
}
