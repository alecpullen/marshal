// [GeneralPreferences]'s parameters are named as its callers read them and its
// fields stay private, so `save` cannot be an initializing formal.
// ignore_for_file: prefer_initializing_formals

import 'package:flutter/foundation.dart';

import '../client/app_mode.dart';
import '../client/contract.g.dart' show DaemonInfo;
import 'age.dart';
import 'fleet_store.dart' show describeFailure;
import 'section_model.dart';
import 'thread_view_state.dart';

/// How the window is coloured: as the system is, or as the person chose
/// (design-system.md §2).
enum Appearance { system, light, dark }

/// What General sets, held where every screen reads it and kept on the device
/// that chose it.
///
/// Nothing here is written to the bridge: appearance and density are this
/// device's, saved through [save] so a reload or a reopened window opens on
/// the choice last made, and another browser or computer keeps its own.
class GeneralPreferences extends ChangeNotifier {
  /// Preferences that open as the saved [appearance] and [density] names, and
  /// that keep a change through [save].
  ///
  /// A saved name that is not one of [Appearance]'s or [Density]'s values is
  /// ignored, so a value written by another version opens on the default
  /// rather than failing.
  GeneralPreferences({
    String? appearance,
    String? density,
    String? chatLayout,
    String? codingLayout,
    void Function(String key, String value)? save,
  }) : _save = save,
       _chatLayout = _saved(TranscriptLayout.values, chatLayout),
       _codingLayout = _saved(TranscriptLayout.values, codingLayout),
       _appearance = _saved(Appearance.values, appearance) ?? Appearance.system,
       _density = _saved(Density.values, density) ?? Density.reading;

  Appearance _appearance;
  Density _density;

  TranscriptLayout? _chatLayout;
  TranscriptLayout? _codingLayout;

  /// Where this device keeps a choice, or null where nothing keeps it.
  final void Function(String key, String value)? _save;

  /// The value of [values] named [name], or null when none is.
  static T? _saved<T extends Enum>(List<T> values, String? name) {
    for (final value in values) {
      if (value.name == name) return value;
    }
    return null;
  }

  Appearance get appearance => _appearance;

  /// What a transcript opens as; a thread's own switch still overrides it.
  Density get density => _density;

  /// The layout the person last chose for transcripts of [kind], or null when
  /// they chose none. A factory worker's has no choice.
  TranscriptLayout? layoutFor(TranscriptKind kind) => switch (kind) {
    TranscriptKind.chat => _chatLayout,
    TranscriptKind.coding => _codingLayout,
    TranscriptKind.worker => null,
  };

  void setLayout(TranscriptKind kind, TranscriptLayout next) {
    if (kind == TranscriptKind.worker || layoutFor(kind) == next) return;
    if (kind == TranscriptKind.chat) {
      _chatLayout = next;
    } else {
      _codingLayout = next;
    }
    notifyListeners();
    _save?.call(
      kind == TranscriptKind.chat ? 'layout.talks' : 'layout.coding',
      next.name,
    );
  }

  /// The brightness the whole Studio follows; null is the system's.
  Brightness? get brightness => switch (_appearance) {
    Appearance.system => null,
    Appearance.light => Brightness.light,
    Appearance.dark => Brightness.dark,
  };

  /// The theme's name in the design system's words.
  String get appearanceWords => switch (_appearance) {
    Appearance.system => 'System',
    Appearance.light => 'Light',
    Appearance.dark => 'Dark',
  };

  /// The density's name, as the thread screen names it.
  String get densityWords => _density.words;

  void setAppearance(Appearance next) {
    if (next == _appearance) return;
    _appearance = next;
    notifyListeners();
    _save?.call('appearance', next.name);
  }

  void setDensity(Density next) {
    if (next == _density) return;
    _density = next;
    notifyListeners();
    _save?.call('density', next.name);
  }
}

/// One choice of a setting with a fixed set of values.
@immutable
class GeneralChoice {
  const GeneralChoice({
    required this.value,
    required this.label,
    required this.about,
  });

  /// The value as the model holds it: `Appearance.dark` is `dark`.
  final String value;

  final String label;

  /// One line saying what choosing it means.
  final String about;
}

/// One named fact a read-only setting's detail lists: a key and what it
/// does, or a fact about the daemon and its value.
@immutable
class GeneralLine {
  const GeneralLine(this.term, this.meaning);

  final String term;
  final String meaning;
}

/// One row of General: a setting, what it is for, and what it is now.
///
/// A setting with [choices] is edited by choosing one; a setting with
/// [lines] is read. Both draw [note] under the detail when they have one.
@immutable
class GeneralSetting {
  const GeneralSetting({
    required this.id,
    required this.name,
    required this.description,
    required this.value,
    this.choices = const [],
    this.lines = const [],
    this.note,
  });

  final String id;
  final String name;

  /// One line: what the setting decides.
  final String description;

  /// What it is set to now, in the design system's words.
  final String value;

  final List<GeneralChoice> choices;
  final List<GeneralLine> lines;
  final String? note;

  bool get offersChoices => choices.isNotEmpty;

  /// This setting with [value] chosen, which is the edit a save writes.
  GeneralSetting chosen(String value) => GeneralSetting(
    id: id,
    name: name,
    description: description,
    value: value,
    choices: choices,
    lines: lines,
    note: note,
  );

  /// The label of what is chosen now, for the row's value.
  String get chosenLabel {
    for (final choice in choices) {
      if (choice.value == value) return choice.label;
    }
    return value;
  }
}

/// Settings' General section (F7 decision 7): appearance, the density a
/// transcript opens as, the keyboard map, and the local daemon's state.
///
/// Everything but the daemon is this window's; the daemon's state is what
/// `GET /api/daemon` answers, the same document the tray reads.
class GeneralModel extends SectionModel<GeneralSetting> {
  GeneralModel({
    required this.preferences,
    this.mode,
    this.stopDaemon,
    this.dropDaemonHosts,
    this.trayUnavailable,
    this.keyboard = const [],
    this.daemonReader,
    DateTime Function()? now,
  }) : _now = now ?? DateTime.now;

  /// A model already holding its rows, for a test or the gallery: no read
  /// happens, and [daemon] is what the daemon row reports.
  GeneralModel.fixture({
    required this.preferences,
    this.mode,
    this.stopDaemon,
    this.dropDaemonHosts,
    this.trayUnavailable,
    this.keyboard = const [],
    DaemonInfo? daemon,
    DateTime Function()? now,
  }) : daemonReader = null,
       _now = now ?? DateTime.now {
    _reported = daemon;
    replaceItems(_settings());
  }

  final GeneralPreferences preferences;

  /// The mode this app runs in, or null in a build where the question does not
  /// exist: a browser was served by the daemon it reaches, so it never chose
  /// (native apps D3).
  final AppModeStore? mode;

  /// Stops this machine's daemon, leaving it installed and its data untouched
  /// — what leaving *run here* asks about. Null where this build runs no
  /// daemon it could stop.
  ///
  /// It stops the service and nothing else: the mode row never uninstalls, so
  /// a person who returns to *run here* finds the daemon still there.
  final Future<void> Function()? stopDaemon;

  /// Drops the hosts a daemon found, called when the choice becomes *connect*
  /// (native apps D3). Null in a build with no daemon to find any.
  ///
  /// It is what the choice means in the host list: *connect* runs no daemon, so
  /// a host reached down this machine's socket is not one this app can reach.
  /// The addresses the person added are the registry's to keep.
  final void Function()? dropDaemonHosts;

  /// Why this desktop shows no menu-bar item, read when the rows are built, or
  /// null when it has one (native apps D3, task 3).
  ///
  /// A Linux session with no AppIndicator support has no tray to draw into. The
  /// app still runs — its window is the Studio — and this is what says so once,
  /// here, rather than failing to start or repeating it in a dialog.
  final String? Function()? trayUnavailable;

  /// The thread screen's keys, as (key, what it does). The screen reads the
  /// same list to bind them, so this can never describe a different map.
  final List<(String, String)> keyboard;

  /// Where the daemon's state is read from, or null when nothing reads it.
  final Future<DaemonInfo> Function()? daemonReader;

  final DateTime Function() _now;

  DaemonInfo? _reported;
  String? _daemonError;

  /// The daemon's last answer, or null before it answered.
  DaemonInfo? get daemon => _reported;

  @override
  Future<List<GeneralSetting>> fetch() async {
    final read = daemonReader;
    if (read != null) {
      try {
        _reported = await read();
        _daemonError = null;
      } catch (error) {
        // A daemon that does not answer is not the section failing: the rest
        // of General still sets what it sets, and the row says what it found.
        _reported = null;
        _daemonError = describeFailure(error);
      }
    }
    return _settings();
  }

  @override
  Object keyOf(GeneralSetting item) => item.id;

  @override
  bool isNew(GeneralSetting item) => false;

  /// Writes the choice the person made and answers the row it makes: this
  /// window's preferences follow at once, and the row says what they are now.
  @override
  Future<GeneralSetting> persist(GeneralSetting item) async {
    switch (item.id) {
      case 'appearance':
        preferences.setAppearance(
          Appearance.values.firstWhere(
            (value) => value.name == item.value,
            orElse: () => preferences.appearance,
          ),
        );
      case 'density':
        preferences.setDensity(
          Density.values.firstWhere(
            (value) => value.name == item.value,
            orElse: () => preferences.density,
          ),
        );
      case 'mode':
        // Leaving *run here* answers the one question the change asks: whether
        // this machine's daemon stops. Only the choice that says so stops it —
        // the mode row never removes a daemon, so returning to *run here*
        // finds it still installed.
        //
        // Leaving it also answers what the host list is: a daemon host is a
        // socket this machine's daemon answers on, and *connect* runs none, so
        // the hosts a daemon found go and the addresses the person added stay
        // (native apps D3). Without this they would keep streaming under a mode
        // that says they cannot be reached.
        final next = item.value == 'runHere'
            ? AppMode.runHere
            : AppMode.connect;
        if (item.value == 'connectStop') await stopDaemon?.call();
        if (next == AppMode.connect) dropDaemonHosts?.call();
        mode?.choose(next);
      default:
        // The keyboard map and the daemon's state are read, not written.
        break;
    }
    return _settings().firstWhere((setting) => setting.id == item.id);
  }

  /// What is written under a setting whose choice is this device's only.
  static const deviceOnly =
      'Kept on this device: another browser or computer keeps its own.';

  /// One way this app can run, as the mode row offers it (native apps D3).
  ///
  /// Two of the three choices arrive at *connect*, and they differ only in what
  /// happens to this machine's daemon on the way: the question a person leaving
  /// *run here* has to answer.
  static const _modeChoices = [
    GeneralChoice(
      value: 'runHere',
      label: 'Run Marshal here',
      about:
          'This app runs and manages the daemon on this machine, and reaches '
          'other machines through its tunnels',
    ),
    GeneralChoice(
      value: 'connect',
      label: 'Connect to Marshal elsewhere',
      about:
          'This app runs no daemon here. One already running on this machine '
          'is left running',
    ),
    GeneralChoice(
      value: 'connectStop',
      label: 'Connect, and stop this machine’s daemon',
      about:
          'Leaves it installed with its data untouched, and the menu-bar item '
          'can start it again',
    ),
  ];

  /// The mode row, or none in a build where the question does not exist.
  ///
  /// Its value is the mode in force, so the two choices that arrive at
  /// *connect* both read as *Connect* once they are saved: what differs is
  /// what happened on the way, not where the app ends up.
  List<GeneralSetting> _modeSetting() {
    final store = mode;
    if (store == null) return const [];
    final tray = trayUnavailable?.call();
    return [
      GeneralSetting(
        id: 'mode',
        name: 'Where Marshal runs',
        description:
            'Whether this app runs the daemon on this machine or connects to '
            'one elsewhere',
        value: store.runsHere ? 'runHere' : 'connect',
        choices: _modeChoices,
        note: [
          'Changing this never removes this machine’s daemon: leaving run here '
              'asks whether to stop it or leave it running. $deviceOnly',
          // Said once, here, where a person looks for it — a desktop with no
          // menu-bar item is still the Studio's window (task 3).
          if (tray != null && tray.trim().isNotEmpty)
            'This desktop has no menu-bar item, so the app is its window: $tray',
        ].join(' '),
      ),
    ];
  }

  List<GeneralSetting> _settings() => [
    ..._modeSetting(),
    GeneralSetting(
      id: 'appearance',
      name: 'Appearance',
      description: 'Whether the Studio is light, dark, or as the system is',
      value: preferences.appearance.name,
      choices: const [
        GeneralChoice(
          value: 'system',
          label: 'System',
          about: 'Follow the system’s light or dark setting',
        ),
        GeneralChoice(value: 'light', label: 'Light', about: 'Always light'),
        GeneralChoice(value: 'dark', label: 'Dark', about: 'Always dark'),
      ],
      note: deviceOnly,
    ),
    GeneralSetting(
      id: 'density',
      name: 'Transcript density',
      description: 'Which view a transcript opens with',
      value: preferences.density.name,
      choices: const [
        GeneralChoice(
          value: 'reading',
          label: 'Reading',
          about: 'The answer first, with the work folded',
        ),
        GeneralChoice(
          value: 'full',
          label: 'Everything',
          about: 'Every recorded operation and timing',
        ),
      ],
      note:
          'Each transcript keeps its own switch, so this is what one opens with '
          'rather than a rule. $deviceOnly',
    ),
    GeneralSetting(
      id: 'keyboard',
      name: 'Keyboard map',
      description: 'Every key a transcript answers',
      value: '${keyboard.length} keys',
      lines: [for (final (key, what) in keyboard) GeneralLine(key, what)],
      note: 'The transcript reads this same list to bind its keys.',
    ),
    GeneralSetting(
      id: 'daemon',
      name: 'Local daemon',
      description: 'This machine’s daemon, as the tray reads it',
      value: _daemonValue(),
      lines: _daemonLines(),
      note: _daemonNote(),
    ),
  ];

  String _daemonValue() {
    final reported = _reported;
    if (reported != null) return 'Running · v${reported.version}';
    return _daemonError == null ? 'Not reported yet' : 'Not answering';
  }

  List<GeneralLine> _daemonLines() {
    final reported = _reported;
    if (reported == null) return const [];
    final started = DateTime.fromMillisecondsSinceEpoch(reported.startedAt);
    return [
      GeneralLine('Version', reported.version),
      GeneralLine('Profile', reported.profile),
      GeneralLine('PID', '${reported.pid}'),
      GeneralLine('Started', '${relativeAge(started, _now())} ago'),
      GeneralLine('Socket', reported.socket),
      GeneralLine('Projects', '${reported.projects.length}'),
      GeneralLine('Pinned', '${reported.pinned.length}'),
    ];
  }

  String _daemonNote() {
    if (_reported != null) {
      return 'The same document `marshal daemon status --json` prints, which '
          'the tray reads.';
    }
    final note = _daemonError;
    if (note == null) return 'The daemon has not been asked yet.';
    return 'The daemon did not answer: $note';
  }
}
