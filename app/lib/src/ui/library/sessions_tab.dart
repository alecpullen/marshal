import 'dart:async';

import '../../model/fleet_store.dart' show describeFailure;
import '../../model/session_access_model.dart';
import '../kit/kit.dart';
import '../sections/section_page.dart';
import 'library_place.dart' show LibraryTabs;

/// The Sessions tab of Library (docs/studio-session-access/design.md §4): the
/// projects this daemon holds, what each one's own agent sessions may do with
/// the Studio's tools, and each session's override of it.
///
/// A project's default and a session's override each replace only the fields
/// they set, so every row here has three settings — inherit, on and off — and
/// says what the value in force is and where it comes from. A save names the
/// version the page read: when the daemon answers that it moved, the value that
/// won is shown and the person's edit is kept, so it can be saved again or
/// discarded.
class SessionsTab extends StatelessWidget {
  const SessionsTab({super.key, required this.model, this.tabs, this.state});

  final SessionAccessModel model;
  final LibraryTabs? tabs;
  final StateKind? state;

  @override
  Widget build(BuildContext context) {
    return SectionPage<ProjectStatus>(
      title: 'Sessions',
      subtitle: "What this daemon's own agent sessions may do",
      model: model,
      tabs: tabs?.items,
      tabIndex: tabs?.index ?? 0,
      onTab: tabs?.onChanged,
      state: state,
      readOnly: true,
      emptyMessage:
          'A project this daemon holds appears here, with what its sessions '
          'may do.',
      detailTitle: (project) => project.root,
      row: (project, onTap) => RowItem(
        name: project.root,
        description: _trustWord(project.trust.wire),
        value: 'Default access',
        onTap: onTap,
      ),
      detail: (context, project) =>
          _ProjectPage(model: model, project: project),
    );
  }

  /// The project's trust, in the words the projects screens use.
  static String _trustWord(String trust) => switch (trust) {
    'trusted' => 'Trusted',
    'untrusted' => 'Not trusted',
    'na' => 'Not applicable',
    _ => 'Trust not reported',
  };
}

/// One connection state, in the design's words (§4). A session that is not
/// connected shows this and no editor; the words are the whole answer.
String _stateWord(String state) => switch (state) {
  'connected' => 'Connected',
  'unavailable' => 'Unavailable',
  'unauthorized' => 'Another project',
  'ambiguous' => 'More than one project',
  'unsupported' => 'No Studio connection',
  _ => state.trim().isEmpty ? 'Unknown' : state,
};

/// One capability the Studio's tools carry, as a row: what it is called, what
/// it lets a session do, and how to read and write it in a stored layer.
enum _Capability {
  read('Read', 'Read the project’s work'),
  createDraft('Create a draft', 'Draft a change for a person to review'),
  editDraft('Edit a draft', 'Change a draft before it is reviewed'),
  answerQuestion('Answer a question', 'Answer an agent’s question'),
  approveAndQueue('Approve and queue', 'Approve a change and start the work'),
  operate('Operate', 'Retry, stop or discard runs');

  const _Capability(this.title, this.description);

  final String title;
  final String description;

  /// This capability's value in a stored layer: null when the layer leaves it
  /// unset, which is what makes it inherited.
  bool? of(MarshalFactoryAccess access) => switch (this) {
    _Capability.read => access.read,
    _Capability.createDraft => access.createDraft,
    _Capability.editDraft => access.editDraft,
    _Capability.answerQuestion => access.answerQuestion,
    _Capability.approveAndQueue => access.approveAndQueue,
    _Capability.operate => access.operate,
  };

  /// The layer with this capability set to [value], and every other field
  /// left exactly as it was. A null [value] clears the field, which is what
  /// makes it inherit again — so the field is written out, never defaulted.
  MarshalFactoryAccess withValue(MarshalFactoryAccess access, bool? value) =>
      MarshalFactoryAccess(
        read: this == _Capability.read ? value : access.read,
        createDraft: this == _Capability.createDraft
            ? value
            : access.createDraft,
        editDraft: this == _Capability.editDraft ? value : access.editDraft,
        answerQuestion: this == _Capability.answerQuestion
            ? value
            : access.answerQuestion,
        approveAndQueue: this == _Capability.approveAndQueue
            ? value
            : access.approveAndQueue,
        approvalAuthority: access.approvalAuthority,
        operate: this == _Capability.operate ? value : access.operate,
        operateAuthority: access.operateAuthority,
      );
}

/// [access] with the named fields replaced: a stored layer is written whole,
/// so every field it does not name is carried unchanged.
MarshalFactoryAccess _layer(
  MarshalFactoryAccess access, {
  bool? read,
  bool? createDraft,
  bool? editDraft,
  bool? answerQuestion,
  bool? approveAndQueue,
  String? approvalAuthority,
  bool? operate,
  String? operateAuthority,
}) => MarshalFactoryAccess(
  read: read ?? access.read,
  createDraft: createDraft ?? access.createDraft,
  editDraft: editDraft ?? access.editDraft,
  answerQuestion: answerQuestion ?? access.answerQuestion,
  approveAndQueue: approveAndQueue ?? access.approveAndQueue,
  approvalAuthority: approvalAuthority ?? access.approvalAuthority,
  operate: operate ?? access.operate,
  operateAuthority: operateAuthority ?? access.operateAuthority,
);

/// What a person chose on one row, as the stored pointer: inherit clears the
/// field.
bool? _valueFor(Choice choice) => switch (choice) {
  Choice.inherit => null,
  Choice.on => true,
  Choice.off => false,
};

/// The choice a stored pointer is drawn as.
Choice _choiceOf(bool? value) => switch (value) {
  null => Choice.inherit,
  true => Choice.on,
  false => Choice.off,
};

/// A project's page: the project default's editor, then its sessions, each one
/// opening its own page.
class _ProjectPage extends StatefulWidget {
  const _ProjectPage({required this.model, required this.project});

  final SessionAccessModel model;
  final ProjectStatus project;

  @override
  State<_ProjectPage> createState() => _ProjectPageState();
}

class _ProjectPageState extends State<_ProjectPage> {
  MarshalAccessView? _view;
  List<SessionSummary>? _sessions;
  final _sessionStates = <String, String>{};
  String? _error;

  /// The session whose own page is open, or null for the project's page.
  String? _open;

  @override
  void initState() {
    super.initState();
    unawaited(_load());
  }

  Future<void> _load() async {
    try {
      final view = await widget.model.projectAccess(widget.project);
      final sessions = await widget.model.sessionsOf(widget.project);
      if (!mounted) return;
      setState(() {
        _view = view;
        _sessions = sessions;
        _error = null;
      });
    } catch (error) {
      if (!mounted) return;
      setState(() => _error = describeFailure(error));
      return;
    }
    unawaited(_readSessionStates());
  }

  /// Each listed session's own state, read beside its row: until the read
  /// answers, the row carries no value rather than a guess.
  Future<void> _readSessionStates() async {
    for (final session in _sessions ?? const <SessionSummary>[]) {
      String word;
      try {
        word = _stateWord(
          (await widget.model.sessionAccess(session.sessionID)).state,
        );
      } catch (_) {
        word = '';
      }
      if (!mounted) return;
      setState(() => _sessionStates[session.sessionID] = word);
    }
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final open = _open;
    final view = _view;
    if (open != null) {
      return _SessionPage(
        model: widget.model,
        project: widget.project,
        sessionId: open,
        sessions: _sessions ?? const <SessionSummary>[],
        projectLayer: view?.default_,
        onBack: () => setState(() => _open = null),
      );
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Label('Project default'),
        const SizedBox(height: Space.s8),
        if (_error != null)
          StateMessage.error(
            message: _error!,
            retry: StateAction(
              'Read it again',
              onTap: () => unawaited(_load()),
            ),
          )
        else if (view == null)
          const StateMessage.loading(lines: 3)
        else if (view.state == 'unsupported')
          // A bridge that is not a daemon has no built-in enrollment, so its
          // sessions have no access of their own to edit here.
          Text(
            'This bridge is not a daemon, so its sessions have no built-in '
            'access here.',
            style: e.body,
          )
        else
          _LayerEditor(
            view: view,
            beneath: null,
            saveLabel: 'Save',
            layerOf: (saved) => saved.default_,
            // This page's own read is what a later save names, so a save hands
            // it back: leaving the page for a session's and returning, or any
            // rebuild while the editor is open, then edits what the daemon
            // answered with rather than the value from before the save.
            onSaved: (stored) => setState(() => _view = stored),
            save: (stored, access) =>
                widget.model.saveDefault(widget.project, stored, access),
          ),
        const SizedBox(height: Space.s20),
        Label('Sessions'),
        const SizedBox(height: Space.s8),
        if ((_sessions ?? const <SessionSummary>[]).isEmpty)
          Text('No session on this project yet.', style: e.small.tint(e.muted))
        else
          Rows([
            for (final session in _sessions!)
              RowItem(
                name: _sessionName(session),
                description: 'Own access',
                value: _sessionStates[session.sessionID],
                onTap: () => setState(() => _open = session.sessionID),
              ),
          ]),
      ],
    );
  }

  /// A session's title when it has one, and otherwise its id.
  static String _sessionName(SessionSummary session) {
    final title = session.title?.trim() ?? '';
    return title.isEmpty ? session.sessionID : title;
  }
}

/// One session's page: its own override's editor, or why there is none.
class _SessionPage extends StatefulWidget {
  const _SessionPage({
    required this.model,
    required this.project,
    required this.sessionId,
    required this.sessions,
    required this.projectLayer,
    required this.onBack,
  });

  final SessionAccessModel model;
  final ProjectStatus project;
  final String sessionId;
  final List<SessionSummary> sessions;

  /// The project's default layer: what this session's own layer inherits.
  final MarshalAccessLayer? projectLayer;

  final VoidCallback onBack;

  @override
  State<_SessionPage> createState() => _SessionPageState();
}

class _SessionPageState extends State<_SessionPage> {
  MarshalAccessView? _view;
  String? _error;
  var _busy = false;

  @override
  void initState() {
    super.initState();
    unawaited(_load());
  }

  Future<void> _load() async {
    try {
      final view = await widget.model.sessionAccess(widget.sessionId);
      if (!mounted) return;
      setState(() {
        _view = view;
        _error = null;
      });
    } catch (error) {
      if (!mounted) return;
      setState(() => _error = describeFailure(error));
    }
  }

  /// The project a person chose for a session that belongs to more than one.
  Future<void> _select(MarshalAccessView view, String projectId) async {
    setState(() => _busy = true);
    try {
      final result = await widget.model.selectProject(
        widget.sessionId,
        view,
        projectId,
      );
      if (!mounted) return;
      setState(() {
        _view = result.stored;
        _busy = false;
      });
    } catch (error) {
      if (!mounted) return;
      setState(() {
        _busy = false;
        _error = describeFailure(error);
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final view = _view;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Align(
          alignment: Alignment.centerLeft,
          child: Btn('Back to the project', onTap: widget.onBack),
        ),
        const SizedBox(height: Space.s16),
        Label('Session'),
        const SizedBox(height: Space.s8),
        Text(_name, style: e.body),
        const SizedBox(height: Space.s4),
        Text(_stateWord(view?.state ?? ''), style: e.small.tint(e.muted)),
        const SizedBox(height: Space.s16),
        if (_error != null)
          StateMessage.error(
            message: _error!,
            retry: StateAction(
              'Read it again',
              onTap: () => unawaited(_load()),
            ),
          )
        else if (view == null)
          const StateMessage.loading(lines: 3)
        else
          ..._body(context, view),
      ],
    );
  }

  List<Widget> _body(BuildContext context, MarshalAccessView view) {
    final e = Ember.of(context);
    switch (view.state) {
      case 'connected':
        return [
          _LayerEditor(
            view: view,
            beneath: widget.projectLayer ?? view.default_,
            saveLabel: 'Save the session’s access',
            layerOf: (saved) => saved.override ?? _emptyLayer(saved),
            onSaved: (stored) => setState(() => _view = stored),
            save: (stored, access) =>
                widget.model.saveOverride(widget.sessionId, stored, access),
          ),
        ];
      case 'ambiguous':
        return [
          Text(
            'This session could be on more than one project. Choose the one it '
            'is on.',
            style: e.body,
          ),
          const SizedBox(height: Space.s8),
          Wrap(
            spacing: Space.s8,
            runSpacing: Space.s8,
            children: [
              for (final candidate in view.candidates ?? const <String>[])
                Btn(
                  candidate,
                  onTap: _busy
                      ? null
                      : () => unawaited(_select(view, candidate)),
                ),
            ],
          ),
        ];
      default:
        return [
          Text(
            'This session has no Studio access to edit here.',
            style: e.body,
          ),
        ];
    }
  }

  /// The layer a write to a session with no override yet answers with: nothing
  /// stored, under the version that write moved to.
  static MarshalAccessLayer _emptyLayer(MarshalAccessView view) =>
      MarshalAccessLayer(
        access: const MarshalFactoryAccess(),
        version: view.overrideVersion ?? '',
      );

  /// The session's title when it has one, and otherwise its id.
  String get _name {
    for (final session in widget.sessions) {
      if (session.sessionID != widget.sessionId) continue;
      final title = session.title?.trim() ?? '';
      if (title.isNotEmpty) return title;
    }
    return widget.sessionId;
  }
}

/// The editor of one stored layer: a row per capability, the approval and
/// operating authorities beside their own rows, and one save that names the
/// version the page read.
class _LayerEditor extends StatefulWidget {
  const _LayerEditor({
    required this.view,
    required this.beneath,
    required this.saveLabel,
    required this.layerOf,
    required this.save,
    this.onSaved,
  });

  /// The page's view: the layer being edited, the effective access, and the
  /// version a save names.
  final MarshalAccessView view;

  /// The layer beneath this one — the project default for a session's
  /// override, and null for the project default itself, which inherits the
  /// built-in default.
  final MarshalAccessLayer? beneath;

  final String saveLabel;

  /// This editor's layer out of a view: the project default's, or the
  /// session's override.
  final MarshalAccessLayer Function(MarshalAccessView view) layerOf;

  /// Told the view a save answered with, so the page that owns the read holds
  /// the version and the value a later save must name. Without it the page
  /// keeps the view it loaded, and the next editor built from it edits — and
  /// saves over — a layer that has already moved.
  final ValueChanged<MarshalAccessView>? onSaved;

  final Future<MarshalAccessSave> Function(
    MarshalAccessView view,
    MarshalFactoryAccess access,
  )
  save;

  @override
  State<_LayerEditor> createState() => _LayerEditorState();
}

class _LayerEditorState extends State<_LayerEditor> {
  late MarshalAccessView _view = widget.view;
  late MarshalFactoryAccess _draft = widget.layerOf(widget.view).access;
  var _saving = false;
  var _conflicted = false;
  String? _error;

  /// The layer this editor writes, as it currently stands.
  MarshalAccessLayer get _stored => widget.layerOf(_view);

  @override
  void didUpdateWidget(covariant _LayerEditor old) {
    super.didUpdateWidget(old);
    // A reloaded page replaces the layer this editor edits — but never while
    // the person's edit is waiting on a conflict, which is theirs to keep or
    // discard.
    if (_conflicted || _saving) return;
    if (widget.layerOf(widget.view).version == _stored.version) return;
    setState(() {
      _view = widget.view;
      _draft = widget.layerOf(widget.view).access;
    });
  }

  /// The draft as it is written: the two authorities belong to their own
  /// capability, so a capability that is not on writes no authority at all.
  MarshalFactoryAccess get _written => MarshalFactoryAccess(
    read: _draft.read,
    createDraft: _draft.createDraft,
    editDraft: _draft.editDraft,
    answerQuestion: _draft.answerQuestion,
    approveAndQueue: _draft.approveAndQueue,
    approvalAuthority: _draft.approveAndQueue == true
        ? _draft.approvalAuthority
        : null,
    operate: _draft.operate,
    operateAuthority: _draft.operate == true ? _draft.operateAuthority : null,
  );

  Future<void> _save() async {
    if (_saving) return;
    setState(() {
      _saving = true;
      _error = null;
    });
    final written = _written;
    try {
      final result = await widget.save(_view, written);
      if (!mounted) return;
      setState(() {
        _view = result.stored;
        _saving = false;
        _conflicted = result.conflicted;
        // What won is what the next save names; the person's edit stays on the
        // rows until they discard it or save it over the winner.
        _draft = result.conflicted ? written : widget.layerOf(_view).access;
      });
      widget.onSaved?.call(result.stored);
    } catch (error) {
      if (!mounted) return;
      setState(() {
        _saving = false;
        _error = describeFailure(error);
      });
    }
  }

  void _discard() => setState(() {
    _draft = _stored.access;
    _conflicted = false;
  });

  /// Where the value in force comes from, in the words §4 uses: this layer, the
  /// project default beneath it, or the built-in default.
  String _source(_Capability capability) {
    if (capability.of(_stored.access) != null) return 'set here';
    final beneath = widget.beneath;
    if (beneath != null && capability.of(beneath.access) != null) {
      return 'from the project default';
    }
    return 'from the built-in default';
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final effective = _view.effective;
    final words = [
      for (final capability in _Capability.values)
        ChoiceRow(
          name: capability.title,
          description: capability.description,
          value:
              '${capability.of(effective) ?? false ? 'On' : 'Off'}, '
              '${_source(capability)}',
          choice: _choiceOf(capability.of(_draft)),
          onChanged: (choice) => setState(() {
            _draft = capability.withValue(_draft, _valueFor(choice));
          }),
        ),
    ];
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        for (var i = 0; i < words.length; i++) ...[
          if (i > 0) const SizedBox(height: Space.s16),
          words[i],
        ],
        if (_draft.approveAndQueue == true) ...[
          const SizedBox(height: Space.s16),
          Text(
            'Approval authority: ${_authorityWord(_draft.approvalAuthority, 'approval')}',
            style: e.body,
          ),
          const SizedBox(height: Space.s8),
          _authorityButtons(
            _draft.approvalAuthority,
            'approval',
            (authority) => setState(() {
              _draft = _layer(_draft, approvalAuthority: authority);
            }),
          ),
        ],
        if (_draft.operate == true) ...[
          const SizedBox(height: Space.s16),
          Text(
            'Operating authority: ${_authorityWord(_draft.operateAuthority, 'operating')}',
            style: e.body,
          ),
          const SizedBox(height: Space.s8),
          _authorityButtons(
            _draft.operateAuthority,
            'operating',
            (authority) => setState(() {
              _draft = _layer(_draft, operateAuthority: authority);
            }),
          ),
        ],
        if (_error != null) ...[
          const SizedBox(height: Space.s16),
          Text(_error!, style: e.small.tint(e.err)),
        ],
        if (_conflicted) ...[
          const SizedBox(height: Space.s16),
          Text(
            'Someone else changed this. The stored value is shown; save again '
            'to replace it, or discard your edit.',
            style: e.body,
          ),
          const SizedBox(height: Space.s8),
          Align(
            alignment: Alignment.centerLeft,
            child: Btn('Discard the edit', onTap: _discard),
          ),
        ],
        const SizedBox(height: Space.s16),
        Align(
          alignment: Alignment.centerLeft,
          child: Btn.primary(
            _saving ? 'Saving' : widget.saveLabel,
            onTap: _saving ? null : () => unawaited(_save()),
          ),
        ),
      ],
    );
  }

  /// The three authority choices, as the client grant's editor draws them: no
  /// authority, user-directed, and standing.
  Widget _authorityButtons(
    String? current,
    String capabilityWord,
    ValueChanged<String> onChanged,
  ) => Wrap(
    spacing: Space.s8,
    runSpacing: Space.s8,
    children: [
      for (final authority in const ['none', 'user_directed', 'standing'])
        Btn(
          _authorityWord(authority, capabilityWord),
          onTap: authority == (current ?? 'none')
              ? null
              : () => onChanged(authority),
        ),
    ],
  );

  /// One authority's words. "none" is said in the terms of the capability it
  /// belongs to, so approval and operating do not read as each other.
  static String _authorityWord(String? authority, String capability) =>
      switch (authority) {
        'user_directed' => 'User-directed',
        'standing' => 'Standing',
        _ => capability == 'operating' ? 'No operating' : 'No approval',
      };
}
