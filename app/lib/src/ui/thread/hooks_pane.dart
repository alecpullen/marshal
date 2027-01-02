import 'dart:async';
import 'dart:convert';

import 'package:flutter/services.dart';

import '../../model/hooks_model.dart';
import '../kit/kit.dart';

/// The Hooks pane beside a thread: its agent's hooks, the review of changed
/// definitions, the editor, sample preview and test, retained activity and
/// any blocked completion waiting for an explicit retry.
///
/// It reads and writes only through [HooksModel]; the bridge owns every rule
/// about hooks, trust and approvals.
class HooksPane extends StatefulWidget {
  const HooksPane({super.key, required this.model});

  final HooksModel model;

  @override
  State<HooksPane> createState() => _HooksPaneState();
}

class _HooksPaneState extends State<HooksPane> {
  final _paneFocus = FocusNode(debugLabel: 'hooks-pane');
  final _searchFocus = FocusNode(debugLabel: 'hooks-search');
  final _search = TextEditingController();

  final _id = TextEditingController();
  final _name = TextEditingController();
  final _matcher = TextEditingController();
  final _paths = TextEditingController();
  final _exclude = TextEditingController();
  final _command = TextEditingController();
  final _timeout = TextEditingController();
  final _event = TextEditingController();

  FocusNode? _returnFocus;
  String _query = '';
  String? _selectedKey;
  bool _activityTab = false;
  bool _activityRequested = false;
  bool _activityDeferred = false;
  String? _blockedRequestedTurn;
  String? _sampleKey;
  String? _sampleSeededFor;
  String _sampleSeedText = '';
  ({String? source, String? id})? _pendingOpen;
  bool _editing = false;
  bool _confirmTest = false;
  bool _showDraft = false;
  String? _editorError;
  String? _editingDescription;
  bool _editingEnabled = true;
  int _scopeIndex = 0;
  int _eventIndex = 3;
  int _onErrorIndex = 0;
  int _accessIndex = 0;
  int _seenOpen = 0;
  static const _scopes = ['project', 'global'];
  static const _events = [
    'pre_tool_use',
    'post_tool_use',
    'post_tool_use_failure',
    'turn_end',
  ];
  static const _onErrors = ['warn', 'block'];
  static const _accesses = ['summary', 'full'];

  HooksModel get _model => widget.model;

  @override
  void initState() {
    super.initState();
    if (_model.listing == null && !_model.busy && _model.error == null) {
      unawaited(_model.list());
    }
    _event.text = _sampleFor('turn_end');
    _sampleSeedText = _event.text;
    _model.addListener(_onModelMessage);
    _seenOpen = _model.openGeneration;
    _consumeOpenRequest();
    _maybeLoadBlocked();
  }

  @override
  void didUpdateWidget(HooksPane oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (!identical(oldWidget.model, widget.model)) {
      oldWidget.model.removeListener(_onModelMessage);
      widget.model.addListener(_onModelMessage);
      _seenOpen = widget.model.openGeneration;
      _selectedKey = null;
      _query = '';
      _search.clear();
      _activityTab = false;
      _activityRequested = false;
      _activityDeferred = false;
      _blockedRequestedTurn = null;
      _editing = false;
      _confirmTest = false;
      _showDraft = false;
      _editorError = null;
      _sampleKey = null;
      _sampleSeededFor = null;
      _pendingOpen = null;
      if (widget.model.listing == null &&
          !widget.model.busy &&
          widget.model.error == null) {
        unawaited(widget.model.list());
      }
      _consumeOpenRequest();
      _maybeLoadBlocked();
    }
  }

  void _onModelMessage() {
    if (!mounted) return;
    if (_model.openGeneration != _seenOpen) {
      _seenOpen = _model.openGeneration;
      _consumeOpenRequest();
    }
    if (_activityDeferred && !_model.busy && _activityTab) {
      _activityDeferred = false;
      _requestActivity();
    }
    _applyPendingOpen();
    _maybeLoadBlocked();
    _seedSampleForSelection();
  }

  void _maybeLoadBlocked() {
    if (_model.busy) return;
    final turn = (_model.blockedTurnID ?? '').trim();
    if (turn.isEmpty) {
      _blockedRequestedTurn = null;
      return;
    }
    if (_model.blockedCompletion != null) {
      _blockedRequestedTurn = turn;
      return;
    }
    if (_blockedRequestedTurn == turn) return;
    _blockedRequestedTurn = turn;
    unawaited(_readBlockedTurn(turn));
  }

  /// Reads the blocked turn once. A turn the session no longer retains
  /// (`invalid`) means no blocked completion, not a page-level error.
  Future<void> _readBlockedTurn(String turn) async {
    await _model.loadActivity(turnID: turn);
    if (!mounted) return;
    _model.clearActivityInvalid();
  }

  /// Retries a failed automatic read of the blocked turn. The latch is keyed
  /// on the turn id, so clearing it re-reads only that turn.
  void _retryBlockedRead() {
    _blockedRequestedTurn = null;
    _maybeLoadBlocked();
  }

  /// Refreshes the hook list and releases the blocked-read latch, so a failed
  /// or empty automatic read is tried again once the refresh lands.
  void _refreshHooks() {
    _blockedRequestedTurn = null;
    unawaited(_model.list());
  }

  /// True when the automatic blocked-turn read failed and the pane must show
  /// its error in the blocked area rather than over the whole list.
  bool get _blockedReadFailed {
    final model = _model;
    final turn = (model.blockedTurnID ?? '').trim();
    if (turn.isEmpty || model.blockedCompletion != null) return false;
    if (model.errorAction != 'activity' || model.error == null) return false;
    return model.errorCode != 'invalid';
  }

  /// Seeds the sample event from the selected hook's event once its copy is
  /// known, unless the person has already edited the field.
  void _seedSampleForSelection() {
    final hook = _selectedHook;
    if (hook == null) return;
    _seedSampleFor(hook);
  }

  void _seedSampleFor(HookInfo hook) {
    final key = _keyOf(hook);
    if (_sampleSeededFor == key) return;
    final untouched =
        _sampleSeededFor == null || _event.text == _sampleSeedText;
    _sampleSeededFor = key;
    if (untouched) {
      _event.text = _sampleFor(hook.definition.event);
      _sampleSeedText = _event.text;
    }
  }

  void _clearSelection() {
    setState(() {
      _activityTab = false;
      _selectedKey = null;
      _editing = false;
      _confirmTest = false;
      _editorError = null;
      _showDraft = false;
    });
  }

  /// Reads retained activity once; if another action is in flight the read
  /// waits for it rather than being dropped.
  void _requestActivity() {
    if (_activityRequested) return;
    if (_model.busy) {
      _activityDeferred = true;
      return;
    }
    _activityRequested = true;
    unawaited(_model.loadActivity());
  }

  void _readActivityAgain() {
    _activityRequested = false;
    // Let a failed or empty blocked read be retried beside the activity.
    _blockedRequestedTurn = null;
    _requestActivity();
  }

  /// Follows a transcript's management link: open the list, or select the
  /// named hook and inspect it.
  void _consumeOpenRequest() {
    final request = _model.openRequest;
    if (request == null) return;
    _model.clearOpenRequest();
    _pendingOpen = request;
    _applyPendingOpen();
  }

  /// Applies a pending link once the listing that resolves it has landed.
  void _applyPendingOpen() {
    final request = _pendingOpen;
    if (request == null) return;
    final id = (request.id ?? '').trim();
    final source = (request.source ?? '').trim();
    if (id.isEmpty) {
      _pendingOpen = null;
      if (_selectedKey != null || _activityTab || _editing) _clearSelection();
      return;
    }
    if (_model.listing == null) return;
    _pendingOpen = null;
    for (final hook in _model.hooks) {
      if (hook.id == id && (source.isEmpty || hook.source == source)) {
        _openDetail(hook);
        return;
      }
    }
    // Without a source the key can never match a hook, so select nothing and
    // leave the list on screen rather than a header for an unresolvable row.
    if (source.isEmpty) {
      if (_selectedKey != null || _activityTab || _editing) _clearSelection();
      return;
    }
    _returnFocus = FocusManager.instance.primaryFocus ?? _searchFocus;
    setState(() {
      _activityTab = false;
      _selectedKey = '$source:$id';
      _editing = false;
      _confirmTest = false;
      _showDraft = false;
      _editorError = null;
    });
    unawaited(_model.inspect(source, id));
  }

  @override
  void dispose() {
    _model.removeListener(_onModelMessage);
    _paneFocus.dispose();
    _searchFocus.dispose();
    _search.dispose();
    _id.dispose();
    _name.dispose();
    _matcher.dispose();
    _paths.dispose();
    _exclude.dispose();
    _command.dispose();
    _timeout.dispose();
    _event.dispose();
    super.dispose();
  }

  static String _keyOf(HookInfo hook) => '${hook.source}:${hook.id}';

  static String _nameOf(HookInfo hook) {
    final name = hook.definition.name?.trim() ?? '';
    return name.isNotEmpty ? name : hook.id;
  }

  static String _stateWord(String state) => switch (state) {
    'enabled' => 'Enabled',
    'disabled' => 'Disabled',
    'needs_approval' => 'Needs approval',
    'changed' => 'Changed',
    'unavailable' => 'Unavailable',
    'invalid' => 'Invalid',
    _ => state.isEmpty ? 'Unknown' : state,
  };

  bool _isReview(HookInfo hook) => isHookReview(hook);

  String _sampleFor(String? event) => jsonEncode({
    'version': 1,
    'event': (event ?? '').isEmpty ? 'turn_end' : event,
    'session_id': 'sample',
    'turn_index': 1,
    'tool_name': 'file.edit',
    'args': {'path': 'example.txt'},
    'result': {'success': true, 'duration_ms': 1},
    'changes': {
      'modified_files': ['example.txt'],
      'last_step': 1,
    },
    'verification': {
      'status': 'unverified',
      'after_last_edit': false,
      'checks': <Object?>[],
    },
    'continuation': {'used': 0, 'limit': 1},
  });

  void _openDetail(HookInfo hook, {bool inspect = true}) {
    _returnFocus = FocusManager.instance.primaryFocus ?? _searchFocus;
    setState(() {
      _activityTab = false;
      _selectedKey = _keyOf(hook);
      _editing = false;
      _confirmTest = false;
      _showDraft = false;
      _editorError = null;
    });
    _seedSampleFor(hook);
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted) _paneFocus.requestFocus();
    });
    if (inspect) unawaited(_model.inspect(hook.source, hook.id));
  }

  void _back() {
    final target = _returnFocus ?? _searchFocus;
    setState(() {
      _selectedKey = null;
      _editing = false;
      _confirmTest = false;
      _editorError = null;
    });
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      target.requestFocus();
    });
  }

  void _startEdit(HookInfo? hook) {
    _editingDescription = hook?.definition.description;
    _editingEnabled = hook?.definition.enabled ?? true;
    if (hook == null) {
      _id.text = '';
      _name.text = '';
      _matcher.text = '';
      _paths.text = '';
      _exclude.text = '';
      _command.text = '';
      _timeout.text = '5000';
      _scopeIndex = 0;
      _eventIndex = 3;
      _onErrorIndex = 0;
      _accessIndex = 0;
    } else {
      final d = hook.definition;
      _id.text = d.id ?? hook.id;
      _name.text = d.name ?? '';
      _matcher.text = d.matcher ?? '';
      _paths.text = (d.paths ?? const <String>[]).join(', ');
      _exclude.text = (d.exclude ?? const <String>[]).join(', ');
      _command.text = d.command ?? '';
      _timeout.text = '${d.timeoutMS ?? 5000}';
      _scopeIndex = hook.source == 'global' ? 1 : 0;
      _eventIndex = switch (d.event) {
        'pre_tool_use' => 0,
        'post_tool_use' => 1,
        'post_tool_use_failure' => 2,
        _ => 3,
      };
      _onErrorIndex = d.onError == 'block' ? 1 : 0;
      _accessIndex = d.dataAccess == 'full' ? 1 : 0;
    }
    setState(() {
      _editing = true;
      _editorError = null;
      _confirmTest = false;
    });
  }

  static List<String> _splitList(String raw) => [
    for (final part in raw.split(','))
      if (part.trim().isNotEmpty) part.trim(),
  ];

  HookDefinition _definitionFromForm() => HookDefinition(
    id: _id.text.trim(),
    name: _name.text.trim().isEmpty ? null : _name.text.trim(),
    description: _editingDescription,
    event: _events[_eventIndex],
    matcher: _matcher.text.trim().isEmpty ? null : _matcher.text.trim(),
    paths: _splitList(_paths.text).isEmpty ? null : _splitList(_paths.text),
    exclude: _splitList(_exclude.text).isEmpty
        ? null
        : _splitList(_exclude.text),
    command: _command.text.trim(),
    timeoutMS: int.tryParse(_timeout.text.trim()),
    dataAccess: _accesses[_accessIndex],
    onError: _onErrors[_onErrorIndex],
    // Saving replaces the whole entry, so keep the existing definition's
    // disabled state and description instead of re-enabling or erasing them.
    enabled: _editingEnabled,
  );

  String? _validateForm() {
    final id = _id.text.trim();
    if (id.isEmpty) return 'The hook needs an ID.';
    if (!RegExp(r'^[A-Za-z0-9._-]+$').hasMatch(id)) {
      return 'The ID may contain only letters, digits, dots, underscores and hyphens.';
    }
    if (_command.text.trim().isEmpty) return 'The hook needs a command.';
    final timeout = int.tryParse(_timeout.text.trim());
    if (timeout == null || timeout <= 0) {
      return 'The timeout must be a positive whole number of milliseconds.';
    }
    return null;
  }

  Future<void> _save() async {
    final problem = _validateForm();
    if (problem != null) {
      setState(() => _editorError = problem);
      return;
    }
    setState(() {
      _editorError = null;
      _confirmTest = false;
    });
    // Read the form once: saving the exact definition validation checked, so
    // an edit made while validation is in flight is never saved unchecked.
    final scope = _scopes[_scopeIndex];
    final definition = _definitionFromForm();
    final validated = await _model.submit(
      HooksRequest(action: 'validate', scope: scope, definition: definition),
    );
    if (!mounted) return;
    if (!validated) {
      setState(
        () => _editorError = 'Wait for the current hook action to finish.',
      );
      return;
    }
    if (_model.error != null) {
      setState(() => _editorError = _model.error);
      return;
    }
    final saved = await _model.submit(
      HooksRequest(action: 'save', scope: scope, definition: definition),
    );
    if (!mounted) return;
    if (!saved) {
      setState(
        () => _editorError = 'Wait for the current hook action to finish.',
      );
      return;
    }
    if (_model.error != null) {
      setState(() => _editorError = _model.error);
    } else {
      setState(() => _editing = false);
    }
  }

  static bool _matchesQuery(HookInfo hook, String needle) {
    if (needle.isEmpty) return true;
    final haystack = [
      hook.id,
      hook.source,
      hook.definition.name ?? '',
      hook.definition.event ?? '',
      hook.definition.command ?? '',
    ].join(' ').toLowerCase();
    return haystack.contains(needle);
  }

  Future<void> _bulkReview(String decision) async {
    final needle = _query.trim().toLowerCase();
    final byKey = <String, HookInfo>{};
    for (final hook in _model.hooks) {
      if (_isReview(hook) && _matchesQuery(hook, needle)) {
        byKey[_keyOf(hook)] = hook;
      }
    }
    final selections = [
      for (final hook in byKey.values)
        HookSelection(
          source: hook.source,
          id: hook.id,
          fingerprint: hook.fingerprint ?? '',
          decision: decision,
        ),
    ];
    if (selections.isEmpty) return;
    await _model.review(selections);
  }

  Future<void> _reviewOne(HookInfo hook, String decision) => _model.review([
    HookSelection(
      source: hook.source,
      id: hook.id,
      fingerprint: hook.fingerprint ?? '',
      decision: decision,
    ),
  ]);

  @override
  Widget build(BuildContext context) {
    return Focus(
      focusNode: _paneFocus,
      onKeyEvent: (node, event) {
        if (event is KeyDownEvent &&
            event.logicalKey == LogicalKeyboardKey.escape &&
            (_selectedKey != null || _editing)) {
          _back();
          return KeyEventResult.handled;
        }
        return KeyEventResult.ignored;
      },
      child: AnimatedBuilder(
        animation: _model,
        builder: (context, _) => _body(context),
      ),
    );
  }

  Widget _body(BuildContext context) {
    final model = _model;
    if (model.errorCode == 'unauthorized') {
      return const Center(child: StateMessage.unauthorized());
    }
    final selected = _selectedHook;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        _header(context, selected),
        const Hairline(),
        Expanded(
          child: SingleChildScrollView(
            padding: const EdgeInsets.fromLTRB(
              Layout.pageSide,
              Space.s12,
              Layout.pageSide,
              Space.s24,
            ),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                if (model.blockedCompletion case final blocked?) ...[
                  _blockedCard(context, blocked),
                  const SizedBox(height: Space.s16),
                ] else if (_blockedReadFailed) ...[
                  _blockedReadError(context),
                  const SizedBox(height: Space.s16),
                ],
                if (_statusBanner(context)) ...[
                  _banner(context),
                  const SizedBox(height: Space.s12),
                ],
                if (_activityTab)
                  _activityView(context)
                else if (selected != null)
                  _detailView(context, selected)
                else if (_editing)
                  _editorView(context, null)
                else
                  _listView(context),
              ],
            ),
          ),
        ),
      ],
    );
  }

  HookInfo? get _selectedHook {
    final key = _selectedKey;
    if (key == null) return null;
    for (final hook in _model.hooks) {
      if (_keyOf(hook) == key) return hook;
    }
    final inspected = _model.inspected;
    if (inspected != null && _keyOf(inspected) == key) return inspected;
    return null;
  }

  String? get _editBlockedReason {
    final model = _model;
    if (model.busy) return 'Wait for the current hook action to finish';
    if (model.unavailable) {
      return 'Hook management is not available for this agent';
    }
    if (model.stale) return 'Refresh the hooks first';
    return null;
  }

  String? get _busyReason =>
      _model.busy ? 'Wait for the current hook action to finish' : null;

  Widget _header(BuildContext context, HookInfo? selected) {
    final e = Ember.of(context);
    final model = _model;
    final shown = _inspectedFor(selected) ?? selected;
    final title = _editing && selected == null
        ? 'New hook'
        : shown == null
        ? 'Hooks'
        : _nameOf(shown);
    return Padding(
      padding: const EdgeInsets.fromLTRB(
        Space.s8,
        Space.s8,
        Layout.pageSide,
        Space.s8,
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Row(
            children: [
              if (_selectedKey != null || _editing) ...[
                IconBtn(Glyphs.back, tooltip: 'Back to hooks', onTap: _back),
                const SizedBox(width: Space.s4),
              ],
              Expanded(child: CutText(title, maxLines: 1, style: e.title)),
              const SizedBox(width: Space.s8),
              IconBtn(
                Glyphs.arrow_clockwise,
                tooltip: 'Refresh hooks',
                onTap: model.busy ? null : _refreshHooks,
              ),
              if (!_activityTab && _selectedKey == null && !_editing) ...[
                const SizedBox(width: Space.s4),
                Btn(
                  'New hook',
                  icon: Glyphs.plus,
                  reason: _editBlockedReason,
                  onTap: model.unavailable || model.stale || model.busy
                      ? null
                      : () => _startEdit(null),
                ),
              ],
            ],
          ),
          const SizedBox(height: Space.s8),
          Tabs(
            tabs: [
              TabItem('Hooks', count: model.hooks.length),
              TabItem('Activity', count: model.activity.length),
            ],
            index: _activityTab ? 1 : 0,
            oneLine: true,
            onChanged: (index) {
              setState(() => _activityTab = index == 1);
              if (index == 1) _requestActivity();
            },
          ),
        ],
      ),
    );
  }

  /// The one stale/error/unavailable line above the content. Returns whether
  /// it drew something.
  bool _statusBanner(BuildContext context) {
    final model = _model;
    if (model.errorCode == 'unauthorized' || model.listing == null) {
      return false;
    }
    // A stale list, an unavailable/denied refusal or a transport loss all keep
    // their reason visible above the data they concern.
    if (model.stale || model.unavailable) return true;
    if (model.error != null && model.errorCode != 'changed') {
      // A preview/test refusal is shown in the sample card beside its hook,
      // not as a page-level error over the list.
      if (model.errorAction == 'preview' || model.errorAction == 'test') {
        return false;
      }
      // An activity read's error belongs to the Activity tab or the blocked
      // area, never above a healthy hook list. An `invalid` refusal (the turn
      // exists but is not blocked) keeps its reason above the list so it can
      // be retried by a refresh.
      if (model.errorAction == 'activity' && model.errorCode != 'invalid') {
        return false;
      }
      return true;
    }
    return false;
  }

  Widget _banner(BuildContext context) {
    final e = Ember.of(context);
    final model = _model;
    if (model.stale) {
      return Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          StateMessage.stale(
            age: 'now',
            detail: 'Refresh before changing hooks',
          ),
          if (model.error != null) ...[
            const SizedBox(height: Space.s4),
            Text(model.error!, style: e.small.tint(e.muted)),
          ],
          const SizedBox(height: Space.s8),
          Btn('Refresh', onTap: model.busy ? null : _refreshHooks),
        ],
      );
    }
    if (model.unavailable) {
      return StateMessage.unreadable(
        what: 'Hook management',
        reason:
            model.error ??
            'This agent does not allow hook management from Studio.',
        action: StateAction(
          'Try again',
          onTap: model.busy ? () {} : _refreshHooks,
          enabled: !model.busy,
        ),
      );
    }
    if (model.error != null && model.errorCode != 'changed') {
      return StateMessage.error(
        message: model.error!,
        retry: StateAction(
          'Try again',
          onTap: model.busy ? () {} : _refreshHooks,
          enabled: !model.busy,
        ),
      );
    }
    return const SizedBox.shrink();
  }

  Widget _listView(BuildContext context) {
    final e = Ember.of(context);
    final model = _model;
    if (model.listing == null) {
      if (model.unavailable) {
        return StateMessage.unreadable(
          what: 'Hooks',
          reason:
              model.error ??
              'This agent does not allow hook management from Studio.',
          action: StateAction(
            'Try again',
            onTap: _refreshHooks,
            enabled: !model.busy,
          ),
        );
      }
      if (model.error != null) {
        return StateMessage.error(
          message: model.error!,
          retry: StateAction(
            'Try again',
            onTap: _refreshHooks,
            enabled: !model.busy,
          ),
        );
      }
      return const StateMessage.loading(lines: 4);
    }
    final all = model.hooks;
    if (all.isEmpty) {
      return StateMessage.empty(
        message: 'No hooks are configured for this agent.',
        action: StateAction('Read hooks again', onTap: _refreshHooks),
      );
    }
    final needle = _query.trim().toLowerCase();
    bool matches(HookInfo hook) => _matchesQuery(hook, needle);

    final review = [
      for (final h in all)
        if (_isReview(h) && matches(h)) h,
    ];
    final builtin = [
      for (final h in all)
        if (h.source == 'builtin' && !_isReview(h) && matches(h)) h,
    ];
    final global = [
      for (final h in all)
        if (h.source == 'global' && !_isReview(h) && matches(h)) h,
    ];
    final project = [
      for (final h in all)
        if (h.source != 'builtin' &&
            h.source != 'global' &&
            !_isReview(h) &&
            matches(h))
          h,
    ];
    final groups = [
      ('Needs review', review),
      ('Built-in', builtin),
      ('Global', global),
      ('Project', project),
    ];
    final shown = groups.fold<int>(0, (sum, g) => sum + g.$2.length);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        _settingsCard(context),
        const SizedBox(height: Space.s16),
        Field.search(
          controller: _search,
          focusNode: _searchFocus,
          hint: 'Search hooks by name or ID',
          onChanged: (value) => setState(() => _query = value),
        ),
        const SizedBox(height: Space.s12),
        if (shown == 0)
          const StateMessage.empty(message: 'Nothing matches that search.')
        else
          for (final (name, hooks) in groups)
            if (hooks.isNotEmpty) ...[
              Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Label(name, count: hooks.length),
                  if (name == 'Needs review') ...[
                    const SizedBox(height: Space.s4),
                    Wrap(
                      spacing: Space.s8,
                      runSpacing: Space.s8,
                      children: [
                        Btn(
                          'Approve all',
                          reason: _editBlockedReason,
                          onTap: model.busy || model.stale || model.unavailable
                              ? null
                              : () => unawaited(_bulkReview('approve')),
                        ),
                        Btn(
                          'Decline all',
                          reason: _editBlockedReason,
                          onTap: model.busy || model.stale || model.unavailable
                              ? null
                              : () => unawaited(_bulkReview('decline')),
                        ),
                      ],
                    ),
                  ],
                ],
              ),
              const SizedBox(height: Space.s8),
              for (final hook in hooks) ...[
                _hookRow(context, hook),
                const SizedBox(height: Space.s8),
              ],
              const SizedBox(height: Space.s12),
            ],
        if (model.diagnostics.isNotEmpty) ...[
          const SizedBox(height: Space.s8),
          Label('Diagnostics', count: model.diagnostics.length),
          const SizedBox(height: Space.s8),
          for (final line in model.diagnostics)
            Padding(
              padding: const EdgeInsets.only(bottom: Space.s4),
              child: Text(line, style: e.small.tint(e.muted)),
            ),
        ],
      ],
    );
  }

  /// The user's global hook settings: the master switch, visibility and the
  /// shared continuation limit. Writes wait while the view is stale or the
  /// agent refuses management.
  Widget _settingsCard(BuildContext context) {
    final e = Ember.of(context);
    final model = _model;
    final blocked = model.busy || model.stale || model.unavailable;
    const visibilities = ['minimal', 'normal', 'detailed'];
    final visibility = model.visibility;
    final visibilityIndex = visibilities.indexOf(visibility);
    final continuations = model.maxContinuations.clamp(1, 5);
    return Box(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Label('Global hook settings', count: null),
          const SizedBox(height: Space.s8),
          Row(
            children: [
              Expanded(child: Text('Hooks master switch', style: e.small)),
              Toggle(
                value: model.enabled,
                onChanged: blocked
                    ? null
                    : (value) => unawaited(model.saveGlobal(enabled: value)),
                tooltip: model.enabled
                    ? 'Hooks are on for every project'
                    : 'Hooks are off until you turn them on',
              ),
            ],
          ),
          const SizedBox(height: Space.s12),
          Text('Transcript visibility', style: e.small.tint(e.muted)),
          const SizedBox(height: Space.s6),
          IgnorePointer(
            ignoring: blocked,
            child: Segmented(
              labels: visibilities,
              index: visibilityIndex < 0 ? 1 : visibilityIndex,
              onChanged: (i) =>
                  unawaited(model.saveGlobal(visibility: visibilities[i])),
            ),
          ),
          const SizedBox(height: Space.s12),
          Text('Shared continuations per turn', style: e.small.tint(e.muted)),
          const SizedBox(height: Space.s6),
          IgnorePointer(
            ignoring: blocked,
            child: Segmented(
              labels: const ['1', '2', '3', '4', '5'],
              index: continuations - 1,
              onChanged: (i) =>
                  unawaited(model.saveGlobal(maxContinuations: i + 1)),
            ),
          ),
          if (blocked && (model.stale || model.unavailable)) ...[
            const SizedBox(height: Space.s8),
            Text(
              model.stale
                  ? 'Refresh before changing these settings.'
                  : 'These settings cannot be changed for this agent.',
              style: e.small.tint(e.muted),
            ),
          ],
        ],
      ),
    );
  }

  Widget _hookRow(BuildContext context, HookInfo hook) {
    final e = Ember.of(context);
    final definition = hook.definition;
    return Box(
      onTap: () => _openDetail(hook),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Expanded(child: Text(_nameOf(hook), style: e.bodyStrong)),
              const SizedBox(width: Space.s8),
              Flexible(
                child: Pill(
                  _stateWord(hook.state),
                  status: hook.effective
                      ? Status.ready
                      : _isReview(hook)
                      ? Status.needsYou
                      : null,
                ),
              ),
            ],
          ),
          const SizedBox(height: Space.s4),
          Text(
            '${hook.source}:${hook.id}  ·  ${definition.event ?? ''}'
            '${definition.matcher?.trim().isNotEmpty == true ? '  ·  ${definition.matcher}' : ''}'
            '${(definition.command ?? '').trim().isNotEmpty ? '  ·  ${definition.command}' : ''}',
            style: e.small.tint(e.muted),
          ),
          if ((hook.reason ?? '').trim().isNotEmpty) ...[
            const SizedBox(height: Space.s4),
            Text(hook.reason!.trim(), style: e.small.tint(e.muted)),
          ],
        ],
      ),
    );
  }

  /// The inspected copy only when it belongs to the selected row; a stale
  /// inspect reply for an earlier selection must not present another hook.
  HookInfo? _inspectedFor(HookInfo? selected) {
    final inspected = _model.inspected;
    if (inspected == null || selected == null) return null;
    return _keyOf(inspected) == _keyOf(selected) ? inspected : null;
  }

  Widget _detailView(BuildContext context, HookInfo hook) {
    final model = _model;
    final info = _inspectedFor(hook) ?? hook;
    if (_editing) return _editorView(context, hook);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (model.busy && model.inspected == null)
          const StateMessage.loading(lines: 4)
        else ...[
          _detailCard(context, info),
          const SizedBox(height: Space.s16),
          _reviewCard(context, info),
          const SizedBox(height: Space.s16),
          _sampleCard(context, info),
        ],
      ],
    );
  }

  Widget _detailCard(BuildContext context, HookInfo info) {
    final e = Ember.of(context);
    final model = _model;
    final d = info.definition;
    final last = info.lastResult;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Row(
          children: [
            Expanded(child: Label('Inspect', count: null)),
            if (info.canWrite)
              Btn(
                'Edit',
                reason: _editBlockedReason,
                onTap: model.stale || model.unavailable || model.busy
                    ? null
                    : () => _startEdit(info),
              ),
          ],
        ),
        const SizedBox(height: Space.s8),
        Rows([
          RowItem(
            name: 'State',
            description: (info.reason ?? '').trim().isNotEmpty
                ? info.reason!.trim()
                : 'Configured and effective state',
            value: _stateWord(info.state),
          ),
          RowItem(
            name: 'Preference source',
            description: 'Where the enabled value comes from',
            value: (info.preferenceSource ?? '').trim().isEmpty
                ? 'Unknown'
                : info.preferenceSource!.trim(),
          ),
          RowItem(
            name: 'Approval',
            description: (info.fingerprint ?? '').trim().isEmpty
                ? 'No fingerprint reported'
                : 'Fingerprint ${info.fingerprint}',
            value: (info.approval ?? '').trim().isEmpty
                ? 'Not reported'
                : info.approval!.trim(),
          ),
          RowItem(
            name: 'Capabilities',
            description: 'What this hook may do',
            value: [
              if (info.canRun) 'Runs commands',
              if (info.canWrite) 'Edits files',
              if (!info.canRun && !info.canWrite) 'Observes only',
            ].join(' · '),
          ),
          if ((info.settings ?? const []).isNotEmpty)
            RowItem(
              name: 'Settings',
              description: info.settings!.join(', '),
              value: '${info.settings!.length}',
            ),
          if ((info.trigger ?? '').trim().isNotEmpty)
            RowItem(
              name: 'Trigger',
              description: info.trigger!.trim(),
              value: 'Fires',
            ),
          if ((info.silence ?? '').trim().isNotEmpty)
            RowItem(
              name: 'Silence',
              description: info.silence!.trim(),
              value: 'Quiet',
            ),
          if ((info.sideEffects ?? '').trim().isNotEmpty)
            RowItem(
              name: 'Side effects',
              description: info.sideEffects!.trim(),
              value: 'Reported',
            ),
          if (info.limit != null)
            RowItem(
              name: 'Limit',
              description: 'Interventions allowed for this turn',
              value: '${info.limit}',
            ),
          if ((info.compatibility ?? '').trim().isNotEmpty)
            RowItem(
              name: 'Compatibility',
              description: info.compatibility!.trim(),
              value: 'Legacy mode',
            ),
          RowItem(
            name: 'Event',
            description: d.matcher?.trim().isNotEmpty == true
                ? 'Matcher ${d.matcher}'
                : 'No tool matcher',
            value: d.event ?? 'Unknown',
          ),
          if ((d.paths ?? const <String>[]).isNotEmpty)
            RowItem(
              name: 'Paths',
              description: d.paths!.join(' · '),
              value: '${d.paths!.length}',
            ),
          if ((d.exclude ?? const <String>[]).isNotEmpty)
            RowItem(
              name: 'Exclusions',
              description: d.exclude!.join(' · '),
              value: '${d.exclude!.length}',
            ),
          RowItem(
            name: 'Command',
            description: (d.command ?? '').trim().isEmpty
                ? 'No command reported'
                : d.command!.trim(),
            value: 'Runs',
            mono: true,
          ),
          if ((info.scriptPath ?? '').trim().isNotEmpty)
            RowItem(
              name: 'Script',
              description: info.scriptPath!.trim(),
              value: (info.scriptDigest ?? '').trim().isEmpty
                  ? 'Present'
                  : info.scriptDigest!,
              mono: true,
            ),
          RowItem(
            name: 'Access',
            description: 'How much of the event the hook receives',
            value: (d.dataAccess ?? 'summary').trim().isEmpty
                ? 'summary'
                : d.dataAccess!,
          ),
          RowItem(
            name: 'Failure policy',
            description: 'What a failed execution does',
            value: (d.onError ?? 'warn').trim().isEmpty ? 'warn' : d.onError!,
          ),
          RowItem(
            name: 'Timeout',
            description: 'Process time allowed',
            value: '${d.timeoutMS ?? 5000} ms',
          ),
          RowItem(
            name: 'Working directory',
            description: (info.workingDirectory ?? '').trim().isEmpty
                ? 'Project root'
                : info.workingDirectory!.trim(),
            value: 'cwd',
            mono: true,
          ),
          if ((info.sourceFile ?? '').trim().isNotEmpty)
            RowItem(
              name: 'Source file',
              description: info.sourceFile!.trim(),
              value: info.source,
              mono: true,
            ),
          RowItem(
            name: 'Last result',
            description: last == null
                ? 'This hook has not run in this thread yet'
                : 'Matched: ${last.matched ? 'yes' : 'no'}'
                      '${last.category?.trim().isNotEmpty == true ? ' · ${last.category}' : ''}',
            value: last == null
                ? 'None'
                : (last.decision?.trim().isNotEmpty == true
                      ? last.decision!
                      : last.category ?? 'Recorded'),
          ),
        ]),
        const SizedBox(height: Space.s12),
        Row(
          children: [
            Toggle(
              value: info.effective,
              onChanged: model.stale || model.unavailable || model.busy
                  ? null
                  : (value) => unawaited(
                      model.toggle(
                        source: info.source,
                        id: info.id,
                        enabled: value,
                      ),
                    ),
              tooltip: 'Enabled for you (personal override)',
            ),
            const SizedBox(width: Space.s8),
            Expanded(
              child: Text(
                info.effective
                    ? 'Enabled for you. This personal override never changes the definition.'
                    : 'Disabled for you. This personal override never changes the definition.',
                style: e.small.tint(e.muted),
              ),
            ),
          ],
        ),
      ],
    );
  }

  Widget _reviewCard(BuildContext context, HookInfo info) {
    final e = Ember.of(context);
    final model = _model;
    final previous = info.previous;
    final changed =
        _isReview(info) ||
        previous != null ||
        (info.scriptDiff ?? '').trim().isNotEmpty;
    if (!changed) return const SizedBox.shrink();
    final diff = _definitionDiff(previous, info.definition);
    final scriptDiff = (info.scriptDiff ?? '').trim();
    final digest = (info.scriptDigest ?? '').trim();
    return Box(
      tone: _isReview(info) ? BoxTone.attention : BoxTone.plain,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Label('Review changes', count: null),
          const SizedBox(height: Space.s8),
          if (previous == null)
            Text(
              'No previous definition was recorded for comparison.',
              style: e.small.tint(e.muted),
            )
          else if (diff.isEmpty)
            Text(
              'The executable definition is unchanged; only display fields moved.',
              style: e.small.tint(e.muted),
            )
          else
            Rows([
              for (final line in diff)
                RowItem(
                  name: line.split(':').first,
                  description: line.split(':').skip(1).join(':').trim(),
                ),
            ]),
          if (scriptDiff.isNotEmpty) ...[
            const SizedBox(height: Space.s12),
            Text('Script changes', style: e.small.tint(e.muted)),
            const SizedBox(height: Space.s8),
            DiffView(diff: scriptDiff),
          ] else if (digest.isNotEmpty) ...[
            const SizedBox(height: Space.s12),
            Text(
              'Previous script contents are unavailable. Current script digest: $digest',
              style: e.small.tint(e.muted),
            ),
          ],
          if ((info.scriptText ?? '').trim().isNotEmpty) ...[
            const SizedBox(height: Space.s12),
            Label('Script', count: null),
            const SizedBox(height: Space.s8),
            Text(info.scriptText!.trim(), style: e.mono),
          ],
          const SizedBox(height: Space.s12),
          Wrap(
            spacing: Space.s8,
            runSpacing: Space.s8,
            children: [
              Btn(
                'Approve ${_nameOf(info)}',
                reason: _editBlockedReason,
                onTap: model.busy || model.stale || model.unavailable
                    ? null
                    : () => unawaited(_reviewOne(info, 'approve')),
              ),
              Btn(
                'Decline ${_nameOf(info)}',
                reason: _editBlockedReason,
                onTap: model.busy || model.stale || model.unavailable
                    ? null
                    : () => unawaited(_reviewOne(info, 'decline')),
              ),
            ],
          ),
        ],
      ),
    );
  }

  List<String> _definitionDiff(
    HookDefinition? previous,
    HookDefinition current,
  ) {
    if (previous == null) return const [];
    final lines = <String>[];
    void add(String name, String? before, String? after) {
      final a = (before ?? '').trim();
      final b = (after ?? '').trim();
      if (a == b) return;
      lines.add('$name: $a → $b');
    }

    add('ID', previous.id, current.id);
    add('Name', previous.name, current.name);
    add('Event', previous.event, current.event);
    add('Matcher', previous.matcher, current.matcher);
    add('Command', previous.command, current.command);
    add('Timeout', '${previous.timeoutMS ?? ''}', '${current.timeoutMS ?? ''}');
    add('Access', previous.dataAccess, current.dataAccess);
    add('Policy', previous.onError, current.onError);
    add(
      'Paths',
      (previous.paths ?? const <String>[]).join(','),
      (current.paths ?? const <String>[]).join(','),
    );
    add(
      'Exclude',
      (previous.exclude ?? const <String>[]).join(','),
      (current.exclude ?? const <String>[]).join(','),
    );
    return lines;
  }

  Widget _sampleCard(BuildContext context, HookInfo info) {
    final e = Ember.of(context);
    final model = _model;
    final mine = _sampleKey == _keyOf(info);
    final result = mine ? model.result?.result : null;
    final sampleError =
        mine && model.error != null && model.errorKey == _keyOf(info);
    final executionError = sampleError && model.errorCode == 'execution';
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Label('Sample event', count: null),
        const SizedBox(height: Space.s8),
        Field.multiline(
          label: 'Sample event JSON',
          controller: _event,
          mono: true,
          hint: '{"version":1,"event":"turn_end"}',
        ),
        const SizedBox(height: Space.s8),
        Text(
          'Preview explains filters, trust and effective state without running '
          'anything. Testing runs the real command and can change files on '
          'this host.',
          style: e.small.tint(e.muted),
        ),
        const SizedBox(height: Space.s8),
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          children: [
            Btn(
              'Preview sample',
              reason: _busyReason,
              onTap: model.busy
                  ? null
                  : () {
                      _sampleKey = _keyOf(info);
                      unawaited(
                        model.preview(
                          source: info.source,
                          id: info.id,
                          eventJson: _event.text,
                        ),
                      );
                    },
            ),
            Btn(
              'Test hook',
              reason: _editBlockedReason,
              onTap: model.busy || model.stale || model.unavailable
                  ? null
                  : () => setState(() => _confirmTest = true),
            ),
          ],
        ),
        if (_confirmTest) ...[
          const SizedBox(height: Space.s8),
          Box(
            tone: BoxTone.attention,
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  'Testing runs the real hook command with real side effects on '
                  'this host. Nothing is simulated.',
                  style: e.small,
                ),
                const SizedBox(height: Space.s8),
                Wrap(
                  spacing: Space.s8,
                  runSpacing: Space.s8,
                  children: [
                    Btn.primary(
                      'Run test for real',
                      reason: _busyReason,
                      onTap: model.busy
                          ? null
                          : () {
                              setState(() => _confirmTest = false);
                              _sampleKey = _keyOf(info);
                              unawaited(
                                model.test(
                                  source: info.source,
                                  id: info.id,
                                  eventJson: _event.text,
                                ),
                              );
                            },
                    ),
                    Btn(
                      'Cancel',
                      onTap: () => setState(() => _confirmTest = false),
                    ),
                  ],
                ),
              ],
            ),
          ),
        ],
        if (result != null || sampleError) ...[
          const SizedBox(height: Space.s12),
          if (sampleError) ...[
            Text(
              '${executionError ? 'Execution error' : 'Hook error'}: ${model.error}',
              style: e.small.tint(e.err),
            ),
            const SizedBox(height: Space.s8),
          ],
          if (result != null)
            Rows([
              RowItem(
                name: 'Matched',
                description: result.filters?.isNotEmpty == true
                    ? 'Filters: ${result.filters!.join(' · ')}'
                    : 'Event and filters',
                value: result.matched ? 'Yes' : 'No',
              ),
              RowItem(
                name: 'Decision',
                description: (result.reason ?? '').trim().isNotEmpty
                    ? result.reason!.trim()
                    : 'From the hook',
                value: (result.decision ?? '').trim().isEmpty
                    ? 'None'
                    : result.decision!.trim(),
              ),
              RowItem(
                name: 'Duration',
                description: 'Time the hook execution took',
                value: result.durationMS == null
                    ? 'Unknown'
                    : '${result.durationMS} ms',
              ),
              RowItem(
                name: 'Exit code',
                description: 'Process exit status, when a process ran',
                value: result.exitCode == null
                    ? 'Unknown'
                    : '${result.exitCode}',
              ),
              RowItem(
                name: 'Parsing',
                description: 'How stdout was read',
                value: (result.parsing ?? '').trim().isEmpty
                    ? 'Not reported'
                    : result.parsing!.trim(),
              ),
              RowItem(
                name: 'Category',
                description: 'Result category',
                value: (result.category ?? '').trim().isEmpty
                    ? 'Unknown'
                    : result.category!.trim(),
              ),
              if ((result.feedback ?? '').trim().isNotEmpty)
                RowItem(
                  name: 'Feedback',
                  description: result.feedback!.trim(),
                  value: 'Finding',
                ),
            ]),
        ],
      ],
    );
  }

  Widget _editorView(BuildContext context, HookInfo? hook) {
    final e = Ember.of(context);
    final model = _model;
    final busy = model.busy;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Row(
          children: [
            Expanded(
              child: Label(
                hook == null ? 'New hook' : 'Edit hook',
                count: null,
              ),
            ),
            Btn('Cancel', onTap: () => setState(() => _editing = false)),
          ],
        ),
        const SizedBox(height: Space.s12),
        Text('Scope', style: e.small.tint(e.muted)),
        const SizedBox(height: Space.s6),
        Segmented(
          labels: _scopes,
          index: _scopeIndex,
          onChanged: (i) => setState(() => _scopeIndex = i),
        ),
        const SizedBox(height: Space.s12),
        Field(label: 'ID', controller: _id, hint: 'format-go'),
        const SizedBox(height: Space.s12),
        Field(label: 'Name', controller: _name, hint: 'Format Go files'),
        const SizedBox(height: Space.s12),
        Text('Event', style: e.small.tint(e.muted)),
        const SizedBox(height: Space.s6),
        Segmented(
          labels: _events,
          index: _eventIndex,
          onChanged: (i) => setState(() => _eventIndex = i),
        ),
        const SizedBox(height: Space.s12),
        Field(
          label: 'Tool matcher',
          controller: _matcher,
          hint: 'file.edit|file.write',
        ),
        const SizedBox(height: Space.s12),
        Field(label: 'Paths', controller: _paths, hint: '**/*.go, cmd/**'),
        const SizedBox(height: Space.s12),
        Field(label: 'Exclude', controller: _exclude, hint: 'vendor/**'),
        const SizedBox(height: Space.s12),
        Field.multiline(
          label: 'Command',
          controller: _command,
          mono: true,
          hint: '.marshal/hooks/format.sh',
        ),
        const SizedBox(height: Space.s12),
        Field(label: 'Timeout (ms)', controller: _timeout, hint: '5000'),
        const SizedBox(height: Space.s12),
        Text('Failure policy', style: e.small.tint(e.muted)),
        const SizedBox(height: Space.s6),
        Segmented(
          labels: _onErrors,
          index: _onErrorIndex,
          onChanged: (i) => setState(() => _onErrorIndex = i),
        ),
        const SizedBox(height: Space.s12),
        Text('Data access', style: e.small.tint(e.muted)),
        const SizedBox(height: Space.s6),
        Segmented(
          labels: _accesses,
          index: _accessIndex,
          onChanged: (i) => setState(() => _accessIndex = i),
        ),
        const SizedBox(height: Space.s12),
        if (_editorError != null) ...[
          Text(_editorError!, style: e.small.tint(e.err)),
          const SizedBox(height: Space.s8),
        ],
        if (model.error != null) ...[
          Text(model.error!, style: e.small.tint(e.err)),
          const SizedBox(height: Space.s8),
        ],
        Text(
          'Saving writes the definition only. A new or changed command still '
          'needs applicable approval before it runs.',
          style: e.small.tint(e.muted),
        ),
        const SizedBox(height: Space.s12),
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          children: [
            Btn(
              'Validate',
              reason: _busyReason,
              onTap: busy
                  ? null
                  : () => unawaited(
                      model.validate(
                        _scopes[_scopeIndex],
                        _definitionFromForm(),
                      ),
                    ),
            ),
            Btn.primary(
              'Save hook',
              reason: _editBlockedReason,
              onTap: busy || model.stale || model.unavailable
                  ? null
                  : () => unawaited(_save()),
            ),
          ],
        ),
      ],
    );
  }

  /// The automatic blocked-turn read failed: show the cause in the blocked
  /// area with a retry that performs the same turn-scoped read, not a list
  /// refresh.
  Widget _blockedReadError(BuildContext context) {
    final e = Ember.of(context);
    final model = _model;
    return Box(
      tone: BoxTone.failing,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Expanded(child: Text('Blocked completion', style: e.bodyStrong)),
              const SizedBox(width: Space.s8),
              Pill('Unreadable', status: Status.failed),
            ],
          ),
          const SizedBox(height: Space.s4),
          Text(
            model.error ?? 'The blocked completion could not be read.',
            style: e.small.tint(e.muted),
          ),
          const SizedBox(height: Space.s8),
          Btn(
            'Read blocked completion again',
            reason: _busyReason,
            onTap: model.busy ? null : _retryBlockedRead,
          ),
        ],
      ),
    );
  }

  Widget _blockedCard(BuildContext context, BlockedCompletion blocked) {
    final e = Ember.of(context);
    final model = _model;
    final failed = blocked.failed ?? const <HookSelection>[];
    final changes = blocked.preservedChanges ?? const <String>[];
    final freshness = (blocked.freshness ?? '').trim();
    return Box(
      tone: BoxTone.failing,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Expanded(child: Text('Blocked completion', style: e.bodyStrong)),
              const SizedBox(width: Space.s8),
              Pill('Blocked', status: Status.failed),
            ],
          ),
          if ((blocked.cause ?? '').trim().isNotEmpty) ...[
            const SizedBox(height: Space.s4),
            Text(blocked.cause!.trim(), style: e.small.tint(e.muted)),
          ],
          if (failed.isNotEmpty) ...[
            const SizedBox(height: Space.s8),
            Text(
              'Failed hooks: ${failed.map((s) => '${s.source}:${s.id}').join(' · ')}',
              style: e.small,
            ),
            const SizedBox(height: Space.s8),
            Wrap(
              spacing: Space.s8,
              runSpacing: Space.s8,
              children: [
                for (final selection in failed)
                  Btn(
                    'View ${selection.id}',
                    onTap: () {
                      final hook = _findHook(selection.source, selection.id);
                      if (hook != null) {
                        _openDetail(hook);
                        return;
                      }
                      // The failed hook may not be in the listing yet: select
                      // its key so the inspected copy appears when it lands.
                      _returnFocus =
                          FocusManager.instance.primaryFocus ?? _searchFocus;
                      setState(() {
                        _activityTab = false;
                        _selectedKey = '${selection.source}:${selection.id}';
                        _editing = false;
                        _confirmTest = false;
                        _showDraft = false;
                        _editorError = null;
                      });
                      unawaited(_model.inspect(selection.source, selection.id));
                    },
                  ),
              ],
            ),
          ],
          if (changes.isNotEmpty) ...[
            const SizedBox(height: Space.s8),
            Text(
              'Preserved changes: ${changes.join(' · ')}',
              style: e.small.tint(e.muted),
            ),
          ],
          if (!blocked.changesKnown) ...[
            const SizedBox(height: Space.s4),
            Text(
              'Workspace changes are unknown; evaluation must run again.',
              style: e.small.tint(e.warn),
            ),
          ],
          if (freshness.isNotEmpty && freshness != 'fresh') ...[
            const SizedBox(height: Space.s4),
            Text(
              'Freshness: $freshness. Review before retrying.',
              style: e.small.tint(e.warn),
            ),
          ],
          if ((blocked.draft ?? '').trim().isNotEmpty) ...[
            const SizedBox(height: Space.s8),
            Btn(
              _showDraft ? 'Hide draft' : 'Show draft',
              onTap: () => setState(() => _showDraft = !_showDraft),
            ),
            if (_showDraft) ...[
              const SizedBox(height: Space.s8),
              Box(child: Text(blocked.draft!.trim(), style: e.small)),
            ],
          ],
          const SizedBox(height: Space.s8),
          Wrap(
            spacing: Space.s8,
            runSpacing: Space.s8,
            children: [
              if (blocked.canRetry)
                Btn.primary(
                  'Retry check',
                  reason: _busyReason,
                  onTap: model.busy
                      ? null
                      : () => unawaited(model.retry(turnID: blocked.turnID)),
                ),
              Btn('Manage hooks', onTap: _clearSelection),
            ],
          ),
          if (model.error != null && model.errorAction == 'retry') ...[
            const SizedBox(height: Space.s8),
            Text(model.error!, style: e.small.tint(e.err)),
          ],
        ],
      ),
    );
  }

  HookInfo? _findHook(String source, String id) {
    for (final hook in _model.hooks) {
      if (hook.source == source && hook.id == id) return hook;
    }
    final inspected = _model.inspected;
    if (inspected != null && inspected.source == source && inspected.id == id) {
      return inspected;
    }
    return null;
  }

  Widget _activityView(BuildContext context) {
    final e = Ember.of(context);
    final model = _model;
    final activity = model.activity;
    final activityError = model.errorAction == 'activity' ? model.error : null;
    if (model.busy && activity.isEmpty) {
      return const StateMessage.loading(lines: 4);
    }
    if (activityError != null && activity.isEmpty) {
      return StateMessage.error(
        message: activityError,
        retry: StateAction(
          'Read activity again',
          onTap: model.busy ? () {} : _readActivityAgain,
        ),
      );
    }
    if (activity.isEmpty) {
      return StateMessage.empty(
        message: 'No retained hook activity for this thread.',
        action: StateAction(
          'Read activity again',
          onTap: model.busy ? () {} : _readActivityAgain,
        ),
      );
    }
    final totals = model.totals;
    // A failed read while records are already held must still show its error
    // state: the held records are stale and must not look freshly read. When
    // the failure is already shown in the blocked area, it is not repeated.
    final showError = activityError != null && !_blockedReadFailed;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (showError) ...[
          StateMessage.error(
            message: activityError,
            retry: StateAction(
              'Read activity again',
              onTap: model.busy ? () {} : _readActivityAgain,
            ),
          ),
          const SizedBox(height: Space.s16),
        ],
        if (totals != null) ...[
          Label('Totals', count: null),
          const SizedBox(height: Space.s8),
          Rows([
            RowItem(
              name: 'Executions',
              description: 'Retained hook records',
              value: '${totals.count}',
            ),
            RowItem(
              name: 'Failures',
              description: 'Execution errors and unavailable hooks',
              value: '${totals.failures}',
            ),
            RowItem(
              name: 'Timeouts',
              description: 'Checks that ran out of time',
              value: '${totals.timeouts}',
            ),
            RowItem(
              name: 'Later verified',
              description: 'Interventions followed by a fresh pass',
              value: '${totals.subsequentlyVerified}',
            ),
          ]),
          const SizedBox(height: Space.s16),
        ],
        Label('Activity', count: activity.length),
        const SizedBox(height: Space.s8),
        for (final record in activity) ...[
          Box(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Row(
                  children: [
                    Expanded(
                      child: Text(
                        '${record.source}:${record.id}',
                        style: e.bodyStrong,
                      ),
                    ),
                    const SizedBox(width: Space.s8),
                    Pill(
                      record.category?.trim().isNotEmpty == true
                          ? record.category!.trim()
                          : 'recorded',
                      status: switch ((record.category ?? '')
                          .trim()
                          .toLowerCase()) {
                        'error' || 'timeout' => Status.failed,
                        _ => null,
                      },
                    ),
                  ],
                ),
                const SizedBox(height: Space.s4),
                Text(
                  '${record.event}  ·  step ${record.step}  ·  '
                  '${record.durationMS} ms  ·  budget ${record.used}/${record.limit}'
                  '${record.intervention ? '  ·  intervened' : ''}',
                  style: e.small.tint(e.muted),
                ),
                if ((record.reason ?? '').trim().isNotEmpty) ...[
                  const SizedBox(height: Space.s4),
                  Text(record.reason!.trim(), style: e.small.tint(e.muted)),
                ],
              ],
            ),
          ),
          const SizedBox(height: Space.s8),
        ],
      ],
    );
  }
}
