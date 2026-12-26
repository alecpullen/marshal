import 'dart:async';

import '../../model/agent_registry_model.dart';
import '../../model/age.dart';
import '../kit/kit.dart';

/// The ACP registry (docs/external-agents/design.md, plan 3 Task 9): the agents
/// that speak the protocol, one of them in full, and the one install as it
/// runs.
///
/// Nothing here fetches by itself. Opening reads what this machine already has,
/// so a person may read the list without a request leaving the machine, and
/// `Show the registry` and `Refresh` are the two presses that ask for a new one
/// (plan 3: nothing is fetched until a person asks).
Future<void> showAgentRegistrySheet(
  BuildContext context, {
  required AgentRegistryModel model,
  required String host,
}) async {
  unawaited(model.open());
  await Sheet.show<void>(context, agentRegistrySheet(model: model, host: host));
  model.close();
}

/// The sheet, ready for `Sheet.show` and for the screens the enforcement tests
/// pump.
///
/// [state] names a §7 state the registry's own model cannot reach — the
/// operator's proxy refusing a browser — and `screens.dart` uses it for every
/// one of them.
Sheet agentRegistrySheet({
  required AgentRegistryModel model,
  required String host,
  StateKind? state,
  DateTime Function()? now,
}) => Sheet(
  title: 'Browse agents',
  maxWidth: Layout.reading,
  child: AgentRegistrySheet(model: model, host: host, state: state, now: now),
);

/// The sheet's content: the registry's rows, one row in full, or the install
/// being followed.
class AgentRegistrySheet extends StatefulWidget {
  const AgentRegistrySheet({
    super.key,
    required this.model,
    required this.host,
    this.state,
    this.now,
  });

  final AgentRegistryModel model;

  /// The machine an install runs on, as the confirmation names it: `this
  /// machine` when the daemon is this one, else the host's name.
  final String host;

  /// The §7 state a screen registry case asks for, or null for the model's own.
  final StateKind? state;

  /// The clock the age of a fetch is measured against; the wall clock in the
  /// app, a fixed moment in the tests.
  final DateTime Function()? now;

  @override
  State<AgentRegistrySheet> createState() => _AgentRegistrySheetState();
}

class _AgentRegistrySheetState extends State<AgentRegistrySheet> {
  late final _search = TextEditingController(text: widget.model.query);

  @override
  void dispose() {
    _search.dispose();
    super.dispose();
  }

  AgentRegistryModel get _model => widget.model;

  @override
  Widget build(BuildContext context) {
    return AnimatedBuilder(
      animation: _model,
      builder: (context, _) => _body(context),
    );
  }

  Widget _body(BuildContext context) {
    final forced = widget.state;
    // A named state replaces what the sheet holds, save that stale keeps the
    // last registry and marks it (design-system.md §7).
    if (forced != null && forced != StateKind.stale) return _state(forced);
    final marked = forced == StateKind.stale || _model.stale;
    // A row's detail is the last data too, so a stale read marks it as well.
    if (_model.selected case final row?) {
      return _marked(_detail(context, row), marked: marked);
    }
    // A 501 is not a silence: this daemon answers, and its marshal is older than
    // the registry, so a retry cannot change it.
    if (_model.unavailable) {
      return const StateMessage.planned(
        name: 'The ACP registry',
        note: AgentRegistryModel.unavailableMessage,
      );
    }
    // A read that failed with no rows to fall back on is the error; one that
    // failed with rows kept is stale, and the list marks them.
    if (_model.error case final message? when !_model.stale) {
      return _error(message);
    }
    if (!_model.fetched) {
      if (_model.loading) {
        return const StateMessage.loading(shape: LoadingShape.rows, lines: 4);
      }
      return _intro(context);
    }
    if (_model.empty) return _empty();
    return _list(context, marked: marked);
  }

  /// [content] under the age of the registry it was read at, when the last read
  /// did not arrive.
  Widget _marked(Widget content, {required bool marked}) {
    if (!marked) return content;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        StateMessage.stale(age: _age()),
        const SizedBox(height: Space.s16),
        content,
      ],
    );
  }

  /// One of §7's states, named by a screen registry case.
  Widget _state(StateKind kind) => switch (kind) {
    StateKind.loading => const StateMessage.loading(
      shape: LoadingShape.rows,
      lines: 4,
    ),
    StateKind.empty => _empty(),
    StateKind.error => _error(
      _model.error ?? 'The registry could not be read.',
    ),
    StateKind.unavailable => StateMessage.unavailable(
      host: widget.host,
      lastSeen: _age(),
      action: StateAction('Read the registry again', onTap: _read),
    ),
    StateKind.unauthorized => StateMessage.unauthorized(host: widget.host),
    StateKind.planned => const StateMessage.planned(
      name: 'The ACP registry',
      note: 'Not built yet',
    ),
    StateKind.stale => _list(context, marked: true),
  };

  void _read() => unawaited(_model.fetch());

  /// What the registry is, and where it is, before anything has been read: one
  /// line, the address, and the press that fetches it.
  Widget _intro(BuildContext context) {
    final e = Ember.of(context);
    final notice = _model.notice;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Text(
          'The ACP registry lists agents that speak the protocol Marshal uses. '
          'It is run by the protocol’s maintainers, not by Marshal.',
          style: e.body,
        ),
        const SizedBox(height: Space.s12),
        // As text to copy: this is an address a person may want to check, not
        // an action the Studio takes.
        Text(_model.source, style: e.mono),
        const SizedBox(height: Space.s16),
        Align(
          alignment: Alignment.centerLeft,
          child: Btn.primary(
            _model.loading ? 'Reading the registry' : 'Show the registry',
            onTap: _model.loading ? null : _read,
          ),
        ),
        if (notice != null) ...[
          const SizedBox(height: Space.s12),
          Text(notice, style: e.small.tint(e.warn)),
        ],
      ],
    );
  }

  /// The rows, the search, the two choices, the age of the last fetch and the
  /// one install as it runs.
  Widget _list(BuildContext context, {required bool marked}) {
    final e = Ember.of(context);
    final age = _age();
    final running = _tracked();
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Field(
          label: 'Search',
          hint: 'codex',
          controller: _search,
          onChanged: (words) => _model.query = words,
        ),
        const SizedBox(height: Space.s12),
        // Two views of the one list: every agent, or the ones a press could
        // install here (design-system.md §5, Tabs).
        Tabs(
          tabs: [
            for (final filter in RegistryFilter.values) TabItem(filter.label),
          ],
          index: _model.filter.index,
          onChanged: (index) => _model.filter = RegistryFilter.values[index],
        ),
        const SizedBox(height: Space.s12),
        Wrap(
          alignment: WrapAlignment.spaceBetween,
          crossAxisAlignment: WrapCrossAlignment.center,
          spacing: Space.s12,
          runSpacing: Space.s8,
          children: [
            Text(
              _model.fetchedAt == null ? 'Not fetched yet' : 'Fetched $age ago',
              style: e.small.tint(e.muted),
            ),
            Btn(
              _model.loading ? 'Fetching' : 'Refresh',
              onTap: _model.loading ? null : _read,
            ),
          ],
        ),
        if (marked) ...[
          const SizedBox(height: Space.s12),
          StateMessage.stale(age: age),
        ],
        if (running != null) ...[
          const SizedBox(height: Space.s16),
          _install(context, running),
        ],
        const SizedBox(height: Space.s16),
        Rows([
          for (final row in _model.rows)
            RowItem(
              name: row.name,
              description: row.description.isEmpty ? row.id : row.description,
              value: _valueOf(row, running),
              onTap: () => _model.select(row),
            ),
        ]),
        if (_model.notice case final notice?) ...[
          const SizedBox(height: Space.s12),
          Text(notice, style: e.small.tint(e.warn)),
        ],
      ],
    );
  }

  /// What a row says: the install's own state while it runs, else what the
  /// registry knows of it.
  String _valueOf(RegistryRow row, RegistryInstall? running) {
    if (running != null && running.id == row.id) return running.label;
    return row.value;
  }

  /// One agent in full: what it is, where it comes from, what Marshal checks,
  /// and the one press that installs it.
  Widget _detail(BuildContext context, RegistryRow row) {
    final e = Ember.of(context);
    final own = _trackedOf(row);
    // Only an install that is still running blocks another: one that failed
    // has ended, and every row — its own included — may be installed again.
    final elsewhere =
        own == null && (_model.installing || (_tracked()?.running ?? false));
    final label = _installLabel(row);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Text(row.name, style: e.title),
        if (row.description.isNotEmpty) ...[
          const SizedBox(height: Space.s4),
          Text(row.description, style: e.body),
        ],
        const SizedBox(height: Space.s16),
        _facts(context, row),
        const SizedBox(height: Space.s16),
        ..._words(context, row),
        if (own != null) ...[
          const SizedBox(height: Space.s16),
          _install(context, own),
        ],
        // A failed install keeps its own press: the failure is what the person
        // reads, and installing again is what they do about it.
        if (label != null && (own == null || own.failed)) ...[
          const SizedBox(height: Space.s16),
          Align(
            alignment: Alignment.centerLeft,
            child: _installButton(label, row, blocked: elsewhere),
          ),
        ],
        const SizedBox(height: Space.s20),
        Align(
          alignment: Alignment.centerLeft,
          child: Btn('Back to the list', onTap: () => _model.select(null)),
        ),
      ],
    );
  }

  /// The press that installs, which is the whole confirmation: nothing else is
  /// asked. While another install runs it is disabled, and its tooltip says
  /// why.
  Widget _installButton(
    String label,
    RegistryRow row, {
    required bool blocked,
  }) {
    final button = Btn.primary(
      label,
      onTap: blocked ? null : () => unawaited(_model.install(row)),
    );
    if (!blocked) return button;
    return Tip(message: 'One install runs at a time.', child: button);
  }

  /// The words a row's state carries (plan 3 Task 9, step 3). Each one says
  /// what Marshal does and does not check; none of them calls a download
  /// verified or safe.
  List<Widget> _words(BuildContext context, RegistryRow row) {
    final e = Ember.of(context);
    final host = widget.host;
    switch (row.state) {
      case RegistryRowState.installable:
        return [_checks(e, host)];
      case RegistryRowState.update:
        return [
          _checks(e, host),
          const SizedBox(height: Space.s12),
          Text(
            'Your settings for it are kept. Version '
            '${row.installed} stays, to go back to.',
            style: e.small.tint(e.muted),
          ),
        ];
      case RegistryRowState.installed:
        return [
          Text(
            'Marshal installed version '
            '${row.installed.isEmpty ? row.version : row.installed}.',
            style: e.body.tint(e.muted),
          ),
        ];
      case RegistryRowState.byHand:
        return [
          if (row.command.isNotEmpty) ...[
            Text('Run it by hand, in a terminal:', style: e.body.tint(e.muted)),
            const SizedBox(height: Space.s4),
            Text(row.command, style: e.mono),
            const SizedBox(height: Space.s12),
          ],
          Text('Then add it with Custom agent.', style: e.body.tint(e.muted)),
        ];
      case RegistryRowState.noChecksum:
        return [
          Text(
            'The registry gives no checksum for this machine’s download, so '
            'Marshal cannot tell that it got the right file.',
            style: e.body,
          ),
        ];
      case RegistryRowState.signsInItself:
        return [
          Text(
            'Claude Code is yours to install and sign in to. Marshal runs the '
            'copy you have.',
            style: e.body,
          ),
          const SizedBox(height: Space.s8),
          Text(
            'Install it and sign in with its own program, then add it with '
            'Custom agent.',
            style: e.small.tint(e.muted),
          ),
        ];
      case RegistryRowState.noBuild:
        return [
          Text(
            'The registry lists no build for '
            '${_model.platform.isEmpty ? 'this machine' : _model.platform}.',
            style: e.body.tint(e.muted),
          ),
        ];
      case RegistryRowState.unknown:
        return [
          Text(
            'This build does not know how to install this one.',
            style: e.body.tint(e.muted),
          ),
        ];
    }
  }

  /// What Marshal checks, and what it never does.
  Widget _checks(Ember e, String host) => Text(
    'Marshal checks that the download is the one the registry lists. It does '
    'not check what the program does. It will run on $host as you.',
    style: e.body,
  );

  /// Where an agent comes from and what it is, as facts a person may copy.
  Widget _facts(BuildContext context, RegistryRow row) {
    final download = Uri.tryParse(row.archive);
    final size = _model.progress;
    final facts = <Widget>[
      if (row.authors.isNotEmpty)
        _fact(context, 'Publisher', row.authors.join(', ')),
      _fact(context, 'Version', row.version, mono: true),
      if (row.license.isNotEmpty) _fact(context, 'License', row.license),
      if (row.licenseURL.isNotEmpty)
        _fact(context, 'License address', row.licenseURL, mono: true),
      if (row.repository.isNotEmpty)
        _fact(context, 'Repository', row.repository, mono: true),
      if (download != null && download.host.isNotEmpty)
        _fact(context, 'Downloaded from', download.host),
      if (row.archive.isNotEmpty)
        _fact(context, 'Address', row.archive, mono: true),
      if (size != null && size.id == row.id && size.total > 0)
        _fact(context, 'Size', _size(size.total), mono: true),
      row.sha256.isEmpty
          ? _fact(context, 'Checksum', 'None for this machine')
          : _fact(context, 'Checksum', row.sha256, mono: true),
    ];
    return Box(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          for (final (index, fact) in facts.indexed) ...[
            if (index > 0) const SizedBox(height: Space.s12),
            fact,
          ],
        ],
      ),
    );
  }

  Widget _fact(
    BuildContext context,
    String label,
    String value, {
    bool mono = false,
  }) {
    final e = Ember.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(label, style: e.small.tint(e.muted)),
        const SizedBox(height: Space.s2),
        Text(value, style: mono ? e.mono : e.body),
      ],
    );
  }

  /// The one install as it runs: how much has arrived, its state in words, and
  /// the press that ends it. Its row says the state in words too, so the list
  /// and this panel read the same.
  Widget _install(BuildContext context, RegistryInstall install) {
    final e = Ember.of(context);
    final arrived = install.total > 0
        ? '${_size(install.received)} of ${_size(install.total)}'
        : _size(install.received);
    return Box(
      tone: install.failed ? BoxTone.failing : BoxTone.plain,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Meter(
            label: _nameOf(install),
            value: arrived,
            fraction: install.fraction ?? 0,
            tooltip: '${install.label}, $arrived',
          ),
          const SizedBox(height: Space.s8),
          Text(
            install.failed && install.error.isNotEmpty
                ? install.error
                : install.label,
            style: e.small.tint(install.failed ? e.err : e.muted),
          ),
          if (install.running) ...[
            const SizedBox(height: Space.s12),
            Align(
              alignment: Alignment.centerLeft,
              child: Btn('Cancel', onTap: () => unawaited(_model.cancel())),
            ),
          ],
        ],
      ),
    );
  }

  /// The install to show while one runs, or the one that failed and still has
  /// something to say. A finished or cancelled one leaves the list to the rows.
  RegistryInstall? _tracked() {
    final install = _model.progress;
    if (install == null || install.done || install.cancelled) return null;
    return install;
  }

  /// The install being followed, when it is [row]'s.
  RegistryInstall? _trackedOf(RegistryRow row) {
    final install = _tracked();
    return install != null && install.id == row.id ? install : null;
  }

  /// The agent an install names, as the registry lists it: its name when the
  /// list still holds it, else the id the install carries.
  String _nameOf(RegistryInstall install) {
    for (final row in _model.rows) {
      if (row.id == install.id) return row.name;
    }
    return install.id;
  }

  /// The one press that installs [row], in the words its state asks for.
  String? _installLabel(RegistryRow row) => switch (row.state) {
    RegistryRowState.installable => 'Install ${row.name} ${row.version}',
    RegistryRowState.update => 'Update to ${row.version}',
    _ => null,
  };

  Widget _empty() => StateMessage.empty(
    message: 'No agent matches.',
    action: StateAction(
      'Show every agent',
      onTap: () {
        _search.clear();
        _model
          ..query = ''
          ..filter = RegistryFilter.all;
      },
    ),
  );

  Widget _error(String message) => StateMessage.error(
    message: message,
    retry: StateAction('Read the registry again', onTap: _read),
  );

  /// How long ago the registry was fetched, in the design system's words.
  String _age() {
    final at = _model.fetchedAt;
    if (at == null) return 'a minute';
    return relativeAge(at, (widget.now ?? DateTime.now)());
  }
}

/// Bytes as the design system writes them: MB to one decimal, or GB.
String _size(int count) {
  const mb = 1024 * 1024;
  const gb = 1024 * mb;
  if (count >= gb) return '${(count / gb).toStringAsFixed(1)} GB';
  return '${(count / mb).toStringAsFixed(1)} MB';
}
