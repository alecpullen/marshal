import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import '../client/transport.dart' show BridgeFailure;
import 'fleet_store.dart' show describeFailure;
import 'section_model.dart';

/// Which run of Settings › External agents' rows a row belongs to
/// (docs/external-agents/design.md, plan 2 Task 9).
enum AgentRowKind {
  /// An agent Marshal holds, by the name its entry takes.
  configured,

  /// A known agent this machine was found to have, added or not.
  detected,

  /// A project permitted to run an external agent.
  project,
}

/// A command line the person has to correct, in words: a quote left open.
@immutable
class AgentCommandError implements Exception {
  const AgentCommandError(this.message);

  final String message;

  @override
  String toString() => message;
}

/// Anything else the shell would read, a command field never does: a command
/// is split on spaces, and a double quote keeps one. Nothing else is shell
/// syntax — no `;`, no `|`, no variable, no glob — so what a person types is
/// the program and the arguments it is given, and nothing is expanded.
///
/// The first word is the command; the rest are its arguments.
(String, List<String>) splitCommand(String line) {
  final words = <String>[];
  var current = StringBuffer();
  // Whether a word has started, so `""` is one empty argument rather than
  // nothing at all.
  var started = false;
  var quoted = false;
  var escaped = false;
  for (final rune in line.runes) {
    final char = String.fromCharCode(rune);
    if (escaped) {
      // A backslash makes the next character part of the word, so an argument
      // can hold a quote or a backslash of its own.
      current.write(char);
      started = true;
      escaped = false;
      continue;
    }
    if (char == r'\') {
      escaped = true;
      continue;
    }
    if (char == '"') {
      quoted = !quoted;
      started = true;
      continue;
    }
    if (char == ' ' && !quoted) {
      if (started) {
        words.add(current.toString());
        current = StringBuffer();
        started = false;
      }
      continue;
    }
    current.write(char);
    started = true;
  }
  // A quote that is still open is the one thing a command cannot say: the
  // person meant a space it does not name.
  if (quoted) throw const AgentCommandError('Close the quote in the command.');
  if (escaped) {
    // A trailing backslash is itself.
    current.write(r'\');
    started = true;
  }
  if (started) words.add(current.toString());
  if (words.isEmpty) return ('', const []);
  return (words.first, List.unmodifiable(words.skip(1)));
}

/// Whether [row] is Antigravity, by its catalog id or the program it runs.
bool isAntigravityAgent(AgentRow row) {
  if (row.id == 'antigravity' || row.title.toLowerCase() == 'antigravity') {
    return true;
  }
  final command = row.commandLine.trim().split(RegExp(r'\s+')).first;
  return command.split(RegExp(r'[/\\]')).last == 'agy';
}

/// One row of Settings › External agents, immutable (plan 2 Task 9).
///
/// What it holds is what a save writes, in the model's own terms, so `ui/`
/// never imports `client/`. Nothing here is ever a secret's value: a row
/// reports the names a value may go in.
@immutable
class AgentRow {
  const AgentRow({
    required this.kind,
    required this.id,
    required this.title,
    required this.description,
    this.value,
    this.commandLine = '',
    this.envPass = '',
    this.program = '',
    this.programEnv = '',
    this.askMode = '',
    this.actMode = '',
    this.signIn,
    this.docs,
    this.problem,
    this.envNames = const [],
    this.secrets = const [],
    this.keys = const [],
    this.ownSignIn = false,
    this.personal = false,
    this.ownerOnly = false,
    this.person = '',
    this.installed = true,
    this.version = '',
    this.changed = false,
  });

  final AgentRowKind kind;

  /// The entry's name, the known agent's id, or the project's root.
  final String id;

  final String title;

  /// What the row says of itself: a problem, a command line, the programs
  /// that are missing, or a project's root.
  final String description;

  /// Ready, Needs attention, Found, Not installed or Allowed.
  final String? value;

  /// The program and its arguments as one field, which is what a person
  /// edits; [splitCommand] reads it back.
  final String commandLine;

  /// Names separated by spaces.
  final String envPass;

  final String program;
  final String programEnv;

  /// The mode Marshal asks in, and the one it acts in; empty is the agent's
  /// own.
  final String askMode;
  final String actMode;

  /// The program a person runs to sign in, when the agent has one.
  final String? signIn;

  /// Where a detected agent is installed from.
  final String? docs;

  /// Why a turn would be refused now, in the agent's terms.
  final String? problem;

  /// The variables the entry declares, the ones whose values are in the key
  /// store, and the ones the catalog offers — names only, never a value.
  final List<String> envNames;
  final List<String> secrets;
  final List<String> keys;

  /// The agent signs in with the person's own program, so Marshal keeps no
  /// secret for it.
  final bool ownSignIn;

  /// The maker's terms forbid sharing one sign-in between people, so only its
  /// owner can use it.
  final bool personal;

  /// Only the recorded person may use this sign-in.
  final bool ownerOnly;

  /// The login of the person whose sign-in it is, when known.
  final String person;

  /// A detected row whose programs are on this machine. A configured or
  /// project row is one Marshal holds, so it is always true.
  final bool installed;

  /// The version Marshal installed for this agent, or empty when Marshal did
  /// not install it. It is what makes its row say `Installed <version>` and
  /// what a rollback goes back from (plan 3, tasks 6 and 9).
  final String version;

  /// The program is no longer the one Marshal unpacked: several agents update
  /// themselves, and the detail says so (plan 3, task 6).
  final bool changed;

  /// This row with an edited field; the rest of it is unchanged.
  AgentRow copyWith({
    String? title,
    String? commandLine,
    String? envPass,
    String? askMode,
    String? actMode,
  }) => AgentRow(
    kind: kind,
    id: id,
    title: title ?? this.title,
    description: description,
    value: value,
    commandLine: commandLine ?? this.commandLine,
    envPass: envPass ?? this.envPass,
    program: program,
    programEnv: programEnv,
    askMode: askMode ?? this.askMode,
    actMode: actMode ?? this.actMode,
    signIn: signIn,
    docs: docs,
    problem: problem,
    envNames: envNames,
    secrets: secrets,
    keys: keys,
    ownSignIn: ownSignIn,
    personal: personal,
    ownerOnly: ownerOnly,
    person: person,
    installed: installed,
    version: version,
    changed: changed,
  );

  @override
  String toString() => 'AgentRow(${kind.name}/$id, $title)';
}

/// What a test of an agent found, as a screen reads it (plan 2 Task 9).
///
/// A test that failed is this with [error] set: the agent's own words are
/// what the person needs to read, not a refusal.
@immutable
class AgentTest {
  const AgentTest({
    this.name = '',
    this.version = '',
    this.programPath = '',
    this.modes = const [],
    this.needsSignIn = false,
    this.missingEnv = const [],
    this.error,
  });

  /// POST /api/external-agents/probe's answer as a screen reads it.
  factory AgentTest.fromProbe(AgentProbe probe) => AgentTest(
    name: probe.name ?? '',
    version: probe.version ?? '',
    programPath: probe.programPath ?? '',
    modes: List.unmodifiable([
      for (final mode in probe.modes) (mode.id, mode.name ?? mode.id),
    ]),
    needsSignIn: probe.needsSignIn,
    missingEnv: List.unmodifiable(probe.missingEnv ?? const []),
    error: probe.error,
  );

  /// What the agent called itself, and the version it reported.
  final String name;
  final String version;

  /// The program it runs.
  final String programPath;

  /// The modes it offers, by id and by the name it gives them.
  final List<(String id, String name)> modes;

  /// Whether it asked the person to sign in with its own program.
  final bool needsSignIn;

  /// The envPass names that were not set where the test ran.
  final List<String> missingEnv;

  /// Why the test failed, in the agent's words; null when it worked.
  final String? error;

  @override
  String toString() => error == null
      ? 'AgentTest($name $version)'
      : 'AgentTest($name $version, failed)';
}

/// Settings' Agents section (docs/external-agents/design.md, plan 2 Task 9):
/// the agents Marshal holds, the ones this machine was found to have, and the
/// projects permitted to run one.
///
/// A command is one field: it is split into a program and its arguments, with
/// double quotes keeping a space, and nothing else is shell syntax. A value
/// is written and never read back, so the model holds a secret's name and
/// never its value.
class AgentsModel extends SectionModel<AgentRow> {
  AgentsModel(this._bridge) : _fixture = null;

  /// A section with rows and no bridge, for the gallery and the screens the
  /// enforcement tests pump. A write on it says so rather than pretending.
  AgentsModel.fixture(List<AgentRow> rows, {AgentTest? result})
    : _bridge = null,
      _fixture = rows {
    // The rows are there before the first read, as every fixture section's
    // are: a screen pumped with one draws its rows, not its empty state.
    replaceItems(rows);
    if (result != null) _result = result;
  }

  /// What the section says when this daemon's marshal cannot run external
  /// agents at all (a 501): a build older than the feature, so nothing here
  /// can work and a retry cannot change that.
  static const String unavailableMessage =
      "This daemon's marshal cannot run external agents yet.";

  final BridgeClient? _bridge;
  final List<AgentRow>? _fixture;

  bool _unavailable = false;
  String _keyStore = 'keychain';

  AgentTest? _result;
  var _testing = false;

  /// Whether this daemon's marshal cannot run external agents at all, which
  /// is the section's unavailable state.
  bool get unavailable => _unavailable;

  /// Where a secret's value is kept, as the bridge reports it: `keychain`, or
  /// `file`.
  String get keyStore => _keyStore;

  /// The last test of the open row, or null. Cleared when the row changes.
  AgentTest? get result => editing == null ? null : _result;

  /// Whether a test of the open row is in flight.
  bool get testing => _testing;

  @override
  Future<List<AgentRow>> fetch() async {
    final fixed = _fixture;
    if (fixed != null) return fixed;
    final bridge = _requireBridge();
    _unavailable = false;
    final ExternalAgents answer;
    try {
      answer = await bridge.externalAgents();
    } on BridgeFailure catch (failure) {
      if (failure.status != 501) rethrow;
      _unavailable = true;
      return const [];
    }
    _keyStore = answer.keyStore.isEmpty ? 'keychain' : answer.keyStore;
    return _rows(answer);
  }

  @override
  Object keyOf(AgentRow row) => '${row.kind.name}/${row.id}';

  @override
  bool isNew(AgentRow row) =>
      row.kind == AgentRowKind.detected ||
      !items.any((held) => keyOf(held) == keyOf(row));

  /// PUT /api/external-agents: the one entry the open edit is, then the row
  /// as the next read would give it.
  ///
  /// A saved agent keeps its name, so editing its label never renames it; one
  /// being created is named from its label, and `marshal` is a name no entry
  /// may take. The command is split here, so an unclosed quote is refused
  /// before anything is written.
  @override
  Future<AgentRow> persist(AgentRow row) async {
    final bridge = _requireBridge();
    final (command, args) = splitCommand(row.commandLine);
    final name = _nameFor(row);
    final write = ExternalAgentWrite(
      label: row.title,
      command: command,
      args: args,
      envPass: _names(row.envPass),
      program: row.program,
      programEnv: row.programEnv,
      askMode: row.askMode,
      actMode: row.actMode,
    );
    await bridge.setExternalAgents(ExternalAgentsUpdate(agents: {name: write}));
    final commandLine = _commandLine(command, args);
    return AgentRow(
      kind: AgentRowKind.configured,
      id: name,
      title: row.title,
      description: commandLine,
      value: 'Ready',
      commandLine: commandLine,
      envPass: _names(row.envPass).join(' '),
      program: row.program,
      programEnv: row.programEnv,
      askMode: row.askMode,
      actMode: row.actMode,
      signIn: row.signIn,
      docs: row.docs,
      envNames: row.envNames,
      secrets: row.secrets,
      keys: row.keys,
      ownSignIn: row.ownSignIn,
      personal: row.personal,
      ownerOnly: row.ownerOnly,
      person: row.person,
    );
  }

  /// POST /api/external-agents/probe: tests the open edit whole, so an edit
  /// that is not saved is tested as it stands.
  ///
  /// The answer belongs to the edit it was made for: it is kept until the
  /// edit changes, and a test that outlives the edit is dropped.
  Future<void> test() async {
    final open = editing;
    if (open == null || _testing) return;
    final bridge = _requireBridge();
    final of = _fingerprint(open);
    _testing = true;
    _result = null;
    notifyListeners();
    AgentTest answer;
    try {
      answer = AgentTest.fromProbe(
        await bridge.probeExternalAgent(
          AgentProbeRequest(config: _write(open)),
        ),
      );
    } on AgentCommandError catch (error) {
      answer = AgentTest(error: error.message);
    } catch (error) {
      answer = AgentTest(error: describeFailure(error));
    }
    _testing = false;
    final current = editing;
    // The edit moved on while the test ran: what it found is not about what
    // the person is looking at now.
    if (current != null && _fingerprint(current) == of) {
      _result = answer;
    }
    notifyListeners();
  }

  /// Reads the section again and opens [name]'s row, whose detail is where
  /// Test is. It is what a finished registry install does, so the agent it
  /// made or updated is the one in front of the person (plan 3 Task 8).
  ///
  /// A name the read does not hold opens nothing: a save that did not take
  /// leaves the section as it was rather than opening a row that is not there.
  Future<void> reveal(String name) async {
    await load();
    for (final row in items) {
      if (row.kind == AgentRowKind.configured && row.id == name) {
        edit(row);
        return;
      }
    }
  }

  /// PUT /api/external-agents with a null: removes the entry, and the row
  /// with it.
  Future<void> remove(AgentRow row) async {
    await _requireBridge().setExternalAgents(
      ExternalAgentsUpdate(agents: {row.id: null}),
    );
    removed(row);
    if (editing == null) _forgetTest();
  }

  /// PUT /api/external-agents/projects with a false permission: this project
  /// may no longer start an external agent, and its row goes with it.
  Future<void> revoke(AgentRow project) async {
    await _requireBridge().allowExternalAgents(
      ExternalAgentsAllow(root: project.id, allowed: false),
    );
    removed(project);
  }

  /// PUT /api/external-agents/{name}/secrets/{variable}: stores one variable's
  /// value for a saved agent, and forgets the value.
  ///
  /// A secret is set on an agent that is saved: one being added has no name on
  /// the daemon yet, so its fields are offered after Add.
  Future<void> setSecret(AgentRow row, String variable, String value) async {
    if (isNew(row)) return;
    await _requireBridge().setExternalAgentSecret(row.id, variable, value);
    _namesHeld(row, variable, present: true);
  }

  /// DELETE /api/external-agents/{name}/secrets/{variable}: forgets one.
  Future<void> removeSecret(AgentRow row, String variable) async {
    if (isNew(row)) return;
    await _requireBridge().deleteExternalAgentSecret(row.id, variable);
    _namesHeld(row, variable, present: false);
  }

  /// Opens a new custom agent: one nothing is known about, whose name is made
  /// from its label.
  static AgentRow blank() => const AgentRow(
    kind: AgentRowKind.configured,
    id: '',
    title: '',
    description: '',
    installed: false,
  );

  /// Opens a detected agent ready to save: filled from the catalog and
  /// unsaved, under the name its entry would take.
  AgentRow adding(AgentRow detected) => AgentRow(
    kind: AgentRowKind.configured,
    id: detected.id,
    title: detected.title,
    description: detected.commandLine,
    commandLine: detected.commandLine,
    program: detected.program,
    programEnv: detected.programEnv,
    askMode: detected.askMode,
    actMode: detected.actMode,
    signIn: detected.signIn,
    docs: detected.docs,
    envNames: const [],
    secrets: const [],
    keys: detected.keys,
    ownSignIn: detected.ownSignIn,
    personal: detected.personal,
    ownerOnly: detected.ownerOnly,
    person: detected.person,
    installed: false,
  );

  /// Keeps a saved agent where it was, and puts a new configured one at the
  /// end of the configured run rather than after the projects: the three runs
  /// stay the order the read gives them.
  @override
  void store(AgentRow stored) {
    final held = items.any((row) => keyOf(row) == keyOf(stored));
    if (held || stored.kind != AgentRowKind.configured) {
      super.store(stored);
      return;
    }
    final last = items.lastIndexWhere(
      (row) => row.kind == AgentRowKind.configured,
    );
    if (last < 0) {
      super.store(stored);
      return;
    }
    replaceItems(List.unmodifiable([...items]..insert(last + 1, stored)));
  }

  @override
  void edit(AgentRow item) {
    _forgetTest();
    super.edit(item);
  }

  @override
  void change(AgentRow next) {
    _forgetTest();
    super.change(next);
  }

  @override
  void cancel() {
    _forgetTest();
    super.cancel();
  }

  void _forgetTest() {
    _result = null;
  }

  /// The three runs of rows the answer gives: the agents held by title, the
  /// agents found in the order sent, and the projects allowed by path.
  List<AgentRow> _rows(ExternalAgents answer) {
    final configured =
        [
          for (final entry in answer.agents.entries)
            if ((entry.value.accountOf ?? '').isEmpty)
              _configuredRow(entry.key, entry.value),
        ]..sort((a, b) {
          final bytitle = a.title.toLowerCase().compareTo(
            b.title.toLowerCase(),
          );
          return bytitle != 0 ? bytitle : a.id.compareTo(b.id);
        });
    final projects = [for (final root in answer.projects) _projectRow(root)]
      ..sort((a, b) => a.id.compareTo(b.id));
    return List.unmodifiable([
      ...configured,
      for (final detected in answer.detected) _detectedRow(detected),
      ...projects,
    ]);
  }

  AgentRow _configuredRow(String name, ExternalAgent agent) {
    final problem = agent.problem?.trim() ?? '';
    final version = agent.version?.trim() ?? '';
    final commandLine = _commandLine(agent.command, agent.args ?? const []);
    final label = agent.label?.trim() ?? '';
    final title = label.isNotEmpty
        ? label
        : agent.title.isNotEmpty
        ? agent.title
        : name;
    return AgentRow(
      kind: AgentRowKind.configured,
      id: name,
      title: title,
      description: problem.isNotEmpty ? problem : commandLine,
      // A problem is what a person acts on; otherwise an agent Marshal
      // installed says which version it put there, and any other is ready.
      value: problem.isNotEmpty
          ? 'Needs attention'
          : version.isEmpty
          ? 'Ready'
          : 'Installed $version',
      commandLine: commandLine,
      envPass: (agent.envPass ?? const []).join(' '),
      program: agent.program ?? '',
      programEnv: agent.programEnv ?? '',
      askMode: agent.askMode ?? '',
      actMode: agent.actMode ?? '',
      signIn: agent.signIn,
      problem: problem.isEmpty ? null : problem,
      envNames: List.unmodifiable(agent.envNames ?? const []),
      secrets: List.unmodifiable(agent.secrets ?? const []),
      keys: List.unmodifiable(agent.keys ?? const []),
      ownSignIn: agent.ownSignIn ?? false,
      personal: agent.personal ?? false,
      ownerOnly: agent.ownerOnly ?? false,
      person: agent.person ?? '',
      version: version,
      changed: agent.changed ?? false,
    );
  }

  AgentRow _detectedRow(DetectedAgent agent) {
    final missing = List.unmodifiable(agent.missing ?? const <String>[]);
    return AgentRow(
      kind: AgentRowKind.detected,
      id: agent.id,
      title: agent.title,
      description: agent.installed
          ? agent.command
          : missing.isEmpty
          ? 'Not installed'
          : 'Missing ${missing.join(', ')}',
      value: agent.installed ? 'Found' : 'Not installed',
      commandLine: _commandLine(agent.command, agent.args ?? const []),
      program: agent.program ?? '',
      programEnv: agent.programEnv ?? '',
      askMode: agent.askMode ?? '',
      actMode: agent.actMode ?? '',
      signIn: agent.signIn,
      docs: agent.docs,
      envNames: const [],
      secrets: const [],
      keys: List.unmodifiable(agent.keys ?? const []),
      ownSignIn: agent.ownSignIn ?? false,
      personal: agent.personal ?? false,
      installed: agent.installed,
    );
  }

  AgentRow _projectRow(String root) => AgentRow(
    kind: AgentRowKind.project,
    id: root,
    title: _projectName(root),
    description: root,
    value: 'Allowed',
    installed: true,
  );

  /// What a save of [row] names its entry.
  ///
  /// A row the section already holds keeps the name it has, so an edited
  /// label never renames an agent mid-flight. Anything else takes its own id
  /// when it has one — a detected agent's id is the name its entry takes —
  /// and otherwise a name made from its label.
  String _nameFor(AgentRow row) {
    final taken = <String>{
      for (final held in items)
        if (held.kind == AgentRowKind.configured) held.id,
      // Marshal's own name is not an agent's to take.
      'marshal',
    };
    if (row.kind == AgentRowKind.configured &&
        row.id.isNotEmpty &&
        items.any((held) => keyOf(held) == keyOf(row))) {
      return row.id;
    }
    final base = row.id.isNotEmpty ? row.id : _nameFromLabel(row.title);
    if (!taken.contains(base)) return base;
    // A copy is numbered inside the same 32: a name the daemon would refuse
    // is no name at all.
    for (var copy = 2; ; copy++) {
      final suffix = '-$copy';
      final cut = base.length + suffix.length > 32
          ? base.substring(0, 32 - suffix.length)
          : base;
      final name = '$cut$suffix';
      if (!taken.contains(name)) return name;
    }
  }

  /// A label as a name: lower-cased, every other character a dash, trimmed,
  /// and cut at 32.
  static String _nameFromLabel(String label) {
    final dashed = label.toLowerCase().replaceAll(RegExp(r'[^a-z0-9]+'), '-');
    final trimmed = dashed.replaceAll(RegExp(r'^-+|-+$'), '');
    final cut = trimmed.length > 32 ? trimmed.substring(0, 32) : trimmed;
    final name = cut.replaceAll(RegExp(r'-+$'), '');
    // A label with nothing a name may hold still gets one.
    return name.isEmpty ? 'agent' : name;
  }

  /// [held] with [names] where its stored-secret names were: a value is
  /// never held, so a write that is not read back is reported by its name.
  static AgentRow _withSecrets(AgentRow held, List<String> names) => AgentRow(
    kind: held.kind,
    id: held.id,
    title: held.title,
    description: held.description,
    value: held.value,
    commandLine: held.commandLine,
    envPass: held.envPass,
    program: held.program,
    programEnv: held.programEnv,
    askMode: held.askMode,
    actMode: held.actMode,
    signIn: held.signIn,
    docs: held.docs,
    problem: held.problem,
    envNames: held.envNames,
    secrets: List.unmodifiable(names),
    keys: held.keys,
    ownSignIn: held.ownSignIn,
    personal: held.personal,
    ownerOnly: held.ownerOnly,
    person: held.person,
    installed: held.installed,
    version: held.version,
    changed: held.changed,
  );

  /// Records that [variable]'s value is in the key store, or is not, without
  /// keeping the value: the names are all a row reports.
  void _namesHeld(AgentRow row, String variable, {required bool present}) {
    List<String> namesOf(AgentRow held) {
      final names = [
        for (final name in held.secrets)
          if (name != variable) name,
      ];
      if (present) names.add(variable);
      names.sort();
      return names;
    }

    for (final held in items) {
      if (keyOf(held) == keyOf(row)) store(_withSecrets(held, namesOf(held)));
    }
    final open = editing;
    if (open == null || keyOf(open) != keyOf(row)) return;
    final updated = _withSecrets(open, namesOf(open));
    // A secret is not a field of the save, so the edit stays as clean — or as
    // unsaved — as it was.
    if (saveState == SaveState.clean) {
      super.edit(updated);
    } else {
      super.change(updated);
    }
  }

  /// Shows one test answer in the open detail: what a screen fixture seeds so
  /// the signed-in and not-signed-in states render.
  void seedResult(AgentTest result) {
    _result = result;
    notifyListeners();
  }

  /// Whether this host holds a configured Antigravity entry (an account is
  /// one such entry), installed and ready. A detected-but-unadded catalog row
  /// is not one: a project's detail says Antigravity starts the project's own
  /// servers only when the host actually has it allowed there.
  bool get hasAntigravity => items.any(
    (row) =>
        row.kind == AgentRowKind.configured &&
        row.installed &&
        isAntigravityAgent(row),
  );

  /// The edit's own terms, so a test can tell whether it is still the edit it
  /// was made for.
  static String _fingerprint(AgentRow row) => [
    row.title,
    row.commandLine,
    row.envPass,
    row.program,
    row.programEnv,
    row.askMode,
    row.actMode,
  ].join('\u0000');

  /// The one entry a save writes.
  ExternalAgentWrite _write(AgentRow row) {
    final (command, args) = splitCommand(row.commandLine);
    return ExternalAgentWrite(
      label: row.title,
      command: command,
      args: args,
      envPass: _names(row.envPass),
      program: row.program,
      programEnv: row.programEnv,
      askMode: row.askMode,
      actMode: row.actMode,
    );
  }

  /// The names [value] holds, separated by spaces.
  static List<String> _names(String value) => List.unmodifiable([
    for (final name in value.split(RegExp(r'\s+')))
      if (name.isNotEmpty) name,
  ]);

  /// A program and its arguments as the one field a person edits.
  static String _commandLine(String command, List<String> args) => [
    _commandWord(command),
    for (final arg in args) _commandWord(arg),
  ].join(' ');

  /// One word of a command line: quoted and escaped only when it has to be, so
  /// [splitCommand] reads back exactly the word it was given.
  static String _commandWord(String value) {
    final escaped = value.replaceAll(r'\', r'\\').replaceAll('"', r'\"');
    if (escaped.isEmpty) return '""';
    if (!value.contains(' ') && !value.contains('"') && !value.contains(r'\')) {
      return value;
    }
    return '"$escaped"';
  }

  /// A project's own name: the last part of its root.
  static String _projectName(String root) {
    final trimmed = root.replaceAll(RegExp(r'[\\/]+$'), '');
    final cut = trimmed.replaceAll(RegExp(r'^.*[\\/]'), '');
    return cut.isEmpty ? root : cut;
  }

  BridgeClient _requireBridge() {
    final bridge = _bridge;
    if (bridge == null) {
      throw StateError('a fixture section has no bridge');
    }
    return bridge;
  }
}
