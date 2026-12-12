import 'dart:async';
import 'dart:convert';

import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import '../client/transport.dart' show BridgeFailure;
import 'agents_model.dart' show AgentsModel;
import 'fleet_store.dart' show describeFailure;

/// The address the ACP registry is read from, named before anything has been
/// fetched: the sheet says where `Show the registry` goes
/// (`internal/agentregistry.URL`, plan 3 Task 8).
const String registryURL =
    'https://cdn.agentclientprotocol.com/registry/v1/latest/registry.json';

/// One entry's availability here, and what Marshal already has of it
/// (`agentregistry.Availability`, plus the two the bridge adds).
enum RegistryRowState {
  /// An installed version of it is the configured entry's command, at the
  /// registry's version.
  installed,

  /// Installed, at another version: the registry has a newer one.
  update,

  /// A build for this machine with a checksum: the one press installs.
  installable,

  /// `npx` or `uvx` only: what to run by hand, which Marshal never runs.
  byHand,

  /// A build for this machine without a checksum, so Marshal cannot tell it
  /// got the right file.
  noChecksum,

  /// No build for this machine.
  noBuild,

  /// Claude, or an archive that carries a program Marshal's user signs in
  /// with: Marshal runs the copy a person installed.
  signsInItself,

  /// A state this Studio does not know, which it lists and never installs.
  unknown;

  static RegistryRowState fromWire(String state) => switch (state) {
    'installed' => RegistryRowState.installed,
    'update' => RegistryRowState.update,
    'installable' => RegistryRowState.installable,
    'by_hand' => RegistryRowState.byHand,
    'no_checksum' => RegistryRowState.noChecksum,
    'no_build' => RegistryRowState.noBuild,
    'signs_in_itself' => RegistryRowState.signsInItself,
    _ => RegistryRowState.unknown,
  };
}

/// Which run of the registry's rows the sheet shows.
enum RegistryFilter {
  all,
  installable;

  /// The words beside the choice.
  String get label => switch (this) {
    RegistryFilter.all => 'All',
    RegistryFilter.installable => 'Can be installed here',
  };
}

/// One row of the registry, immutable (plan 3 Task 8).
///
/// It is what a row and its detail show, in the model's own terms, so `ui/`
/// never imports `client/`. `archive` and `sha256` are the download and the
/// checksum that were shown: an install sends exactly these.
@immutable
class RegistryRow {
  const RegistryRow({
    required this.id,
    required this.name,
    required this.version,
    this.description = '',
    this.authors = const [],
    this.repository = '',
    this.license = '',
    this.licenseURL = '',
    required this.state,
    this.archive = '',
    this.sha256 = '',
    this.command = '',
    this.installed = '',
    this.previous = '',
    this.agent = '',
  });

  /// GET /api/external-agents/registry's agent as a row reads it.
  factory RegistryRow.fromWire(RegistryAgent agent) => RegistryRow(
    id: agent.id,
    name: agent.name,
    version: agent.version,
    description: agent.description ?? '',
    authors: List.unmodifiable(agent.authors ?? const []),
    repository: agent.repository ?? '',
    license: agent.license ?? '',
    licenseURL: agent.licenseURL ?? '',
    state: RegistryRowState.fromWire(agent.state),
    archive: agent.archive ?? '',
    sha256: agent.sha256 ?? '',
    command: agent.command ?? '',
    installed: agent.installed ?? '',
    previous: agent.previous ?? '',
    agent: agent.agent ?? '',
  );

  final String id;
  final String name;
  final String version;
  final String description;

  /// Who publishes it.
  final List<String> authors;

  final String repository;
  final String license;
  final String licenseURL;

  final RegistryRowState state;

  /// The download an install sends.
  final String archive;

  /// The checksum an install sends.
  final String sha256;

  /// `byHand`: the command to run, which Marshal never runs.
  final String command;

  /// The installed version in use, and the one a rollback goes back to.
  final String installed;
  final String previous;

  /// The configured entry's name, when this agent has one.
  final String agent;

  /// A version of it is here and another one is offered: the detail says what
  /// is kept.
  bool get upgradable => state == RegistryRowState.update;

  /// A press installs this row: either a first install or an update.
  bool get installable =>
      state == RegistryRowState.installable || state == RegistryRowState.update;

  /// What the row says of itself, in the design system's words (plan 3 Task 9).
  String get value => switch (state) {
    RegistryRowState.installed =>
      'Installed ${installed.isEmpty ? version : installed}',
    RegistryRowState.update => 'Update to $version',
    RegistryRowState.installable => 'Install',
    RegistryRowState.byHand => 'Run by hand',
    RegistryRowState.noChecksum => 'No checksum',
    RegistryRowState.noBuild => 'Not for this machine',
    RegistryRowState.signsInItself => 'Signs in itself',
    RegistryRowState.unknown => 'Listed',
  };

  @override
  String toString() => 'RegistryRow($id $version, ${state.name})';
}

/// One install as the sheet follows it: the progress a read answered with.
///
/// `state` is the install's own vocabulary — `downloading`, `checking`,
/// `unpacking`, `done`, `failed`, `cancelled` — so a state this Studio does
/// not know still reads as an install that is running.
@immutable
class RegistryInstall {
  const RegistryInstall({
    required this.id,
    required this.version,
    required this.state,
    this.received = 0,
    this.total = 0,
    this.agent = '',
    this.error = '',
  });

  /// GET /api/external-agents/registry/install's answer as the sheet reads it.
  factory RegistryInstall.fromWire(AgentInstall install) => RegistryInstall(
    id: install.id,
    version: install.version,
    state: install.state,
    received: install.received,
    total: install.total ?? 0,
    agent: install.agent ?? '',
    error: install.error ?? '',
  );

  final String id;
  final String version;
  final String state;

  /// How much has arrived, and how much is expected — 0 when the server did
  /// not say, which is when [fraction] is null.
  final int received;
  final int total;

  /// The entry it made or changed.
  final String agent;

  /// The bridge's words when it failed.
  final String error;

  bool get done => state == 'done';
  bool get failed => state == 'failed';
  bool get cancelled => state == 'cancelled';

  /// It has ended one way or another, so nothing is read for it again.
  bool get ended => done || failed || cancelled;

  bool get running => !ended;

  /// How far along it is, or null when the size was not given.
  double? get fraction => total > 0 ? received / total : null;

  /// The state in words.
  String get label => switch (state) {
    'downloading' => 'Downloading',
    'checking' => 'Checking the download',
    'unpacking' => 'Unpacking',
    'done' => 'Installed',
    'failed' => 'Failed',
    'cancelled' => 'Cancelled',
    _ => 'Installing',
  };

  @override
  String toString() => 'RegistryInstall($id $version, $state)';
}

/// Settings › Agents' view of the ACP registry (docs/external-agents/design.md,
/// plan 3 Task 8): what can be installed on this machine, one install as it
/// runs, and the row whose detail is open. No widgets, and no request until a
/// person asks for one.
///
/// Nothing is fetched by itself: opening reads the cache, and only `fetch` —
/// the press on `Show the registry` or `Refresh` — goes to the network for a
/// new one (plan 3: nothing is fetched until a person asks).
class AgentRegistryModel extends ChangeNotifier {
  AgentRegistryModel(
    this._bridge, {
    this.agents,
    this.pollInterval = const Duration(seconds: 1),
  });

  /// A sheet with rows and no bridge, for the gallery and the screens the
  /// enforcement tests pump. Reads and installs on it change nothing: a
  /// fixture holds the state a screen draws.
  AgentRegistryModel.fixture(
    List<RegistryRow> rows, {
    this.agents,
    String source = registryURL,
    bool? fetched,
    DateTime? fetchedAt,
    String platform = '',
    String? error,
    bool loading = false,
    bool unavailable = false,
    RegistryInstall? install,
  }) : _bridge = null,
       pollInterval = const Duration(seconds: 1) {
    _source = source;
    _platform = platform;
    _rows = List.unmodifiable(rows);
    _error = error;
    _unavailable = unavailable;
    _readingRegistry = loading;
    _install = install;
    // A fixture with rows was fetched, unless it says otherwise: a sheet with
    // no rows and no failure is the one `Show the registry` opens.
    final listed = fetched ?? (rows.isNotEmpty || error != null || unavailable);
    _fetchedAt = fetchedAt ?? (listed ? DateTime.now() : null);
  }

  /// The words a 409 `registry_changed` puts on the sheet: the row a person
  /// was reading has changed under them, and nothing is sent again.
  static const String changedMessage =
      'The registry changed while you were reading. Look again before installing.';

  /// The code the bridge's 409 carries when the registry moved on.
  static const String changedCode = 'registry_changed';

  /// What the sheet says when this daemon's marshal cannot list the registry
  /// at all (a 501): a build older than the feature, so a retry cannot help.
  static const String unavailableMessage =
      "This daemon's marshal cannot install external agents yet.";

  /// The section a finished install reloads and opens, so its row is there
  /// with Test on it (plan 3 Task 8, step 6).
  final AgentsModel? agents;

  /// How often a running install's progress is read. One second in the app;
  /// a test injects a shorter one.
  final Duration pollInterval;

  final BridgeClient? _bridge;

  String _source = registryURL;
  String _platform = '';
  List<RegistryRow> _rows = const [];
  DateTime? _fetchedAt;

  bool _readingRegistry = false;
  bool _fetching = false;
  bool _readingProgress = false;
  String? _error;
  bool _unavailable = false;

  String _query = '';
  RegistryFilter _filter = RegistryFilter.all;
  String? _selectedID;

  RegistryInstall? _install;
  bool _installing = false;
  bool _rollingBack = false;
  String _rollbackError = '';
  String? _notice;

  /// The installations this model has already acted on, by id and version, so
  /// the same completion — read once by the poll, then again by a read of the
  /// registry — opens its agent's row only once.
  final Set<String> _completions = {};

  Timer? _poll;
  bool _visible = false;
  bool _disposed = false;

  /// The address the registry is read from, which the sheet names before a
  /// first fetch.
  String get source => _source;

  /// This machine's platform, as the bridge named it.
  String get platform => _platform;

  /// When the registry was fetched, or null when nothing has been fetched yet
  /// — the state in which the sheet offers `Show the registry`.
  DateTime? get fetchedAt => _fetchedAt;

  /// Whether a registry has been fetched, so there are rows to search.
  bool get fetched => _fetchedAt != null;

  /// Every row the registry listed, in the order the sheet shows them: the
  /// installed and updatable ones first, then the installable ones, then the
  /// rest, each by name.
  List<RegistryRow> get rows {
    final words = _words;
    final matched = [
      for (final row in _rows)
        if (_matches(row, words) && _keeps(row)) row,
    ];
    matched.sort((a, b) {
      final byRun = _run(a).compareTo(_run(b));
      if (byRun != 0) return byRun;
      final byName = a.name.toLowerCase().compareTo(b.name.toLowerCase());
      return byName != 0 ? byName : a.id.compareTo(b.id);
    });
    return List.unmodifiable(matched);
  }

  /// The words the search holds, so a field can show them.
  String get query => _query;

  /// The words the rows are filtered by, in the name, the id and the
  /// description: every word has to be in one of them.
  set query(String words) {
    if (_query == words) return;
    _query = words;
    _notify();
  }

  /// Which run of rows is shown: all of them, or only what can be installed.
  RegistryFilter get filter => _filter;

  set filter(RegistryFilter choice) {
    if (_filter == choice) return;
    _filter = choice;
    _notify();
  }

  /// The row whose detail is open, or null. It is held by id, so a fetch that
  /// replaces the rows keeps the sheet on the same agent.
  RegistryRow? get selected {
    final id = _selectedID;
    if (id == null) return null;
    for (final row in _rows) {
      if (row.id == id) return row;
    }
    return null;
  }

  /// Opens [row]'s detail, or closes it with a null.
  void select(RegistryRow? row) {
    final id = row?.id;
    if (_selectedID == id) return;
    _selectedID = id;
    _notify();
  }

  /// A read is in flight: the first one, or a fetch a person asked for.
  bool get loading => _readingRegistry || _fetching;

  /// Why the last read or fetch failed, in the bridge's words; null when it
  /// worked.
  String? get error => _error;

  /// This daemon's marshal cannot list the registry at all (a 501).
  bool get unavailable => _unavailable;

  /// Rows are held and the last read failed: what is shown is the last
  /// registry, and the sheet says its read did not arrive.
  bool get stale => _error != null && _rows.isNotEmpty;

  /// A registry was fetched and nothing matches the search: `No agent matches.`
  bool get empty => fetched && !loading && _error == null && rows.isEmpty;

  /// The install being followed, or the last one this daemon ran.
  RegistryInstall? get progress => _install;

  /// A confirmed install has been sent and its first progress has not arrived.
  bool get installing => _installing;

  /// A confirmed rollback has been sent and its answer has not arrived.
  bool get rollingBack => _rollingBack;

  /// Why the last rollback failed, in the bridge's words; empty when it did
  /// not, or when none was asked for.
  String get rollbackError => _rollbackError;

  /// The sheet's own line about something it just learned: a registry that
  /// changed under the person reading it, or a cancel the bridge refused.
  String? get notice => _notice;

  /// Whether the sheet is open. A closed sheet reads no progress: it stops
  /// when it closes and picks the install up again when it opens.
  bool get visible => _visible;

  /// Opens the sheet: the cached registry is read, and a running install is
  /// picked up. Nothing is fetched — that is [`fetch`], which a person asks
  /// for (plan 3).
  Future<void> open() async {
    if (_disposed) return;
    if (!_visible) {
      _visible = true;
      _notify();
    }
    await _readRegistry();
    // The answer carries the running install, so a sheet opened mid-install
    // follows it from its next second.
    _startPolling();
  }

  /// Closes the sheet: the progress is no longer read until it opens again.
  void close() {
    if (!_visible) return;
    _visible = false;
    _stopPolling();
    _notify();
  }

  /// POST /api/external-agents/registry/fetch: a new registry, fetched because
  /// a person asked for one — `Show the registry` when there is none, and
  /// `Refresh` when there is. A failed fetch keeps the rows it had.
  Future<void> fetch() async {
    final bridge = _bridge;
    if (bridge == null || _fetching) return;
    _fetching = true;
    _error = null;
    _notify();
    try {
      _apply(await bridge.fetchAgentRegistry());
      _unavailable = false;
      _notice = null;
    } on BridgeFailure catch (failure) {
      _refused(failure);
    } catch (failure) {
      _error = describeFailure(failure);
    } finally {
      _fetching = false;
      _notify();
    }
  }

  /// POST /api/external-agents/registry/install: exactly the row that was
  /// shown — its id, its version, its download and its checksum — and then
  /// the progress, read each [pollInterval] until it ends.
  ///
  /// A 409 `registry_changed` fetches and says so, keeping the sheet on the
  /// same agent, and sends nothing again. Any other answer that was lost is
  /// followed by reading the progress: an install is never sent twice.
  Future<void> install(RegistryRow row) async {
    final bridge = _bridge;
    if (bridge == null || _installing) return;
    _notice = null;
    _installing = true;
    _notify();
    try {
      final first = await bridge.installExternalAgent(
        AgentInstallRequest(
          id: row.id,
          version: row.version,
          archive: row.archive,
          sha256: row.sha256,
        ),
      );
      _install = RegistryInstall.fromWire(first);
      _startPolling();
    } on BridgeFailure catch (failure) {
      if (_codeOf(failure) == changedCode) {
        // The registry moved on: show it again, on the same agent, and leave
        // the next press to the person who read it.
        await fetch();
        _notice = changedMessage;
        return;
      }
      // The answer was lost, not the request: what is running is read, and
      // the same install is not sent a second time.
      await _readProgress();
      _startPolling();
    } catch (_) {
      await _readProgress();
      _startPolling();
    } finally {
      _installing = false;
      _notify();
    }
  }

  /// DELETE /api/external-agents/registry/install: ends the install that is
  /// running, and follows it until it reports that it ended.
  Future<void> cancel() async {
    final bridge = _bridge;
    final current = _install;
    if (bridge == null || current == null || !current.running) return;
    try {
      await bridge.cancelAgentInstall();
    } on BridgeFailure catch (failure) {
      _notice = describeFailure(failure);
      _notify();
      return;
    } catch (failure) {
      _notice = describeFailure(failure);
      _notify();
      return;
    }
    await _readProgress();
    _startPolling();
  }

  /// The version before the one in use for [agent], from the rows already
  /// read; empty when no row says it, or when the registry was never read.
  ///
  /// Nothing is fetched for it: the section only offers a rollback once
  /// something has listed the registry (plan 3, task 9).
  String previousFor(String agent) {
    final name = agent.trim();
    if (name.isEmpty) return '';
    for (final row in _rows) {
      if (row.agent == name && row.previous.isNotEmpty) return row.previous;
    }
    return '';
  }

  /// POST /api/external-agents/registry/rollback: [agent] goes back to the
  /// version Marshal kept before this one, and both the registry and the
  /// Agents section are read again so their rows say the version now in use.
  ///
  /// A refusal is held in [rollbackError] for the section to draw; nothing is
  /// sent twice while one is in flight.
  Future<void> rollback(String agent) async {
    final bridge = _bridge;
    final name = agent.trim();
    if (bridge == null || name.isEmpty || _rollingBack) return;
    _rollingBack = true;
    _rollbackError = '';
    _notify();
    try {
      await bridge.rollbackExternalAgent(name);
    } on BridgeFailure catch (failure) {
      _rollbackError = describeFailure(failure);
    } catch (failure) {
      _rollbackError = describeFailure(failure);
    } finally {
      _rollingBack = false;
      _notify();
    }
    if (_rollbackError.isNotEmpty) return;
    await _readRegistry();
    // The section's own row says which version is installed now.
    await agents?.reveal(name);
  }

  @override
  void dispose() {
    _disposed = true;
    // A closed sheet polls nothing either, so a tick that outlives its model
    // sees both reasons to stop and neither restarts one.
    _visible = false;
    _stopPolling();
    super.dispose();
  }

  /// GET /api/external-agents/registry: the registry as this machine has it.
  /// It fetches nothing, so opening the sheet is not browsing (plan 3).
  Future<void> _readRegistry() async {
    final bridge = _bridge;
    if (bridge == null || _readingRegistry) return;
    _readingRegistry = true;
    _error = null;
    _notify();
    try {
      _apply(await bridge.agentRegistry());
      _unavailable = false;
    } on BridgeFailure catch (failure) {
      _refused(failure);
    } catch (failure) {
      _error = describeFailure(failure);
    } finally {
      _readingRegistry = false;
      _notify();
    }
  }

  /// GET /api/external-agents/registry/install: the install as it stands.
  ///
  /// One read at a time: a tick that arrives while one is in flight is
  /// dropped rather than sent beside it.
  Future<void> _readProgress() async {
    final bridge = _bridge;
    if (bridge == null || _readingProgress) return;
    _readingProgress = true;
    try {
      final answer = await bridge.agentInstall();
      if (answer == null) {
        // The daemon has run none — or it restarted, which loses an install:
        // there is no progress left to read.
        _install = null;
        _stopPolling();
        return;
      }
      final install = RegistryInstall.fromWire(answer);
      _install = install;
      if (!install.ended) return;
      _stopPolling();
      if (install.done) await _finished(install);
    } catch (_) {
      // A read that did not arrive leaves the last progress in place; the
      // next tick reads again.
    } finally {
      _readingProgress = false;
      _notify();
    }
  }

  /// A finished install: the registry is read again, so its rows say the
  /// version now in use, and the Agents section opens the new agent's row,
  /// where Test is (plan 3 Task 8, step 6).
  ///
  /// One completion is acted on once: the sheet meets it in a progress read
  /// or in a registry answer, and a `Refresh` that answers with the same done
  /// install does not open the row a second time.
  Future<void> _finished(RegistryInstall install) async {
    if (!_completions.add('${install.id} ${install.version}')) return;
    await _readRegistry();
    final section = agents;
    if (section == null || install.agent.isEmpty) return;
    await section.reveal(install.agent);
  }

  /// Starts reading the progress, unless there is nothing to read or the
  /// sheet is closed. The timer is one for the whole install, never one per
  /// tick.
  void _startPolling() {
    // A dispose that landed while `open()` was reading the registry leaves the
    // sheet visible and an install running: without this check the timer would
    // be started for a model nothing can stop any more.
    if (_disposed || _bridge == null || _poll != null) return;
    final current = _install;
    if (!_visible || current == null || current.ended) return;
    _poll = Timer.periodic(pollInterval, (_) => unawaited(_tick()));
  }

  Future<void> _tick() async {
    if (_disposed || !_visible) {
      _stopPolling();
      return;
    }
    await _readProgress();
    final current = _install;
    if (current == null || current.ended) _stopPolling();
  }

  void _stopPolling() {
    _poll?.cancel();
    _poll = null;
  }

  /// Puts one registry answer in place: the rows, when it was fetched, and
  /// the install to follow.
  void _apply(AgentRegistry answer) {
    if (answer.source.isNotEmpty) _source = answer.source;
    _platform = answer.platform;
    final at = answer.fetchedAt;
    _fetchedAt = at == null || at == 0
        ? null
        : DateTime.fromMillisecondsSinceEpoch(at);
    _rows = List.unmodifiable([
      for (final agent in answer.agents) RegistryRow.fromWire(agent),
    ]);
    final running = answer.install;
    final install = running == null ? null : RegistryInstall.fromWire(running);
    // A read can answer with an install this sheet has already followed to
    // its end: the answer is older news than the progress read that ended it,
    // so the ended one stays, and a finished install is not drawn running
    // again.
    final ended = _install;
    final older =
        ended != null &&
        ended.ended &&
        install != null &&
        install.id == ended.id &&
        install.version == ended.version;
    if (!older) _install = install;
    // A sheet opened after its install finished meets the completion here and
    // not in a progress read. It is acted on off this turn, so the read that
    // carried this answer has finished before the registry is read again.
    if (install != null && install.done) {
      unawaited(Future<void>.microtask(() => _finished(install)));
    }
  }

  /// A refusal: a 501 is the section's unavailable state, and anything else
  /// is the bridge's words.
  void _refused(BridgeFailure failure) {
    if (failure.status == 501) {
      _unavailable = true;
      _error = null;
      return;
    }
    _error = describeFailure(failure);
  }

  /// The code a refusal carries beside its words, so a 409 is told from
  /// another without reading prose.
  static String? _codeOf(Object error) {
    if (error is! BridgeFailure) return null;
    try {
      final decoded = jsonDecode(error.message);
      if (decoded is Map<String, dynamic>) {
        final code = decoded['code'];
        if (code is String) return code;
      }
    } catch (_) {
      // Not JSON: the body is the message, and carries no code.
    }
    return null;
  }

  /// The words the search is filtered by.
  List<String> get _words => [
    for (final word in _query.toLowerCase().split(RegExp(r'\s+')))
      if (word.isNotEmpty) word,
  ];

  /// Whether [row] holds every word of the search, in its name, its id or its
  /// description.
  static bool _matches(RegistryRow row, List<String> words) {
    if (words.isEmpty) return true;
    final haystack = '${row.name}\n${row.id}\n${row.description}'.toLowerCase();
    for (final word in words) {
      if (!haystack.contains(word)) return false;
    }
    return true;
  }

  /// Whether the chosen run keeps [row]. An update can be installed here too,
  /// so it is kept with the installable ones.
  bool _keeps(RegistryRow row) => switch (_filter) {
    RegistryFilter.all => true,
    RegistryFilter.installable => row.installable,
  };

  /// Which run of the sheet's order [row] belongs to.
  static int _run(RegistryRow row) => switch (row.state) {
    RegistryRowState.installed || RegistryRowState.update => 0,
    RegistryRowState.installable => 1,
    _ => 2,
  };

  void _notify() {
    if (_disposed) return;
    notifyListeners();
  }
}
