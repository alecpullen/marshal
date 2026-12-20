import '../../model/marshal_activity.dart';
import '../../model/place.dart';
import '../kit/kit.dart';

/// The Activity view's row focus that outlives its panel: a row's source opens
/// another place and disposes the panel, so the shell owns one of these and
/// the rebuilt Activity view returns focus to the row it was opened from
/// (supervisor design D1).
class ActivityFocus {
  final _nodes = <String, FocusNode>{};
  String? _pending;

  FocusNode nodeFor(String id) =>
      _nodes.putIfAbsent(id, () => FocusNode(debugLabel: 'activity $id'));

  /// The row a source was opened from, when it is still waiting for focus.
  String? get pending => _pending;

  /// Remembers [id] as the row the next Activity view focuses.
  void remember(String id) => _pending = id;

  /// Takes the row waiting for focus, clearing it.
  String? take() {
    final id = _pending;
    _pending = null;
    return id;
  }

  /// The focus node already made for [id], if any.
  FocusNode? nodeOf(String id) => _nodes[id];

  void dispose() {
    for (final node in _nodes.values) {
      node.dispose();
    }
    _nodes.clear();
    _pending = null;
  }
}

/// The supervisor's Activity view (supervisor design D2): timestamped
/// assignment changes, authoritative Factory and PR events, approvals,
/// questions and recovery outcomes for the scope.
///
/// Its origin filters narrow the event list alone. A row with a verified
/// destination opens it and returns focus to the row it opened from; one with
/// none is a noninteractive row that names the reason rather than a link that
/// lies. A source that could not be read, a history that is partial and a
/// source time that is missing are said in the words the daemon gave.
class ActivityPanel extends StatefulWidget {
  const ActivityPanel({
    super.key,
    required this.history,
    required this.host,
    this.now,
    this.loading = false,
    this.failure,
    this.onOpen,
    this.onRetry,
    this.focus,
  });

  /// The one scoped history, or null before it was built.
  final MarshalActivityHistory? history;

  /// The host serving the conversation.
  final String host;

  /// What a relative age is measured against.
  final DateTime? now;

  /// Whether the history is still being built.
  final bool loading;

  /// Why the history could not be built, in the bridge's words, or null.
  final String? failure;

  /// Opens a row's source destination.
  final void Function(Place place)? onOpen;

  /// Reads again, for the one action a limit offers.
  final VoidCallback? onRetry;

  /// The row focus that outlives this panel when a place change disposes it.
  /// Null keeps the nodes local to this panel, as a lone view draws them.
  final ActivityFocus? focus;

  @override
  State<ActivityPanel> createState() => _ActivityPanelState();
}

class _ActivityPanelState extends State<ActivityPanel> {
  /// The origin the list is drawn under, or null for every origin: it narrows
  /// the displayed rows alone and keeps the history whole.
  MarshalActivityOrigin? _origin;

  final _scroll = ScrollController();

  /// One focus node per row, so focus returns to the row a source was opened
  /// from once the place is shown again. The shared focus owns them when the
  /// shell passes one, so they outlive this panel.
  final _rowNodes = <String, FocusNode>{};

  String? _returnFocus;

  @override
  void dispose() {
    _scroll.dispose();
    if (widget.focus == null) {
      for (final node in _rowNodes.values) {
        node.dispose();
      }
    }
    super.dispose();
  }

  /// Opens [row]'s source, then returns focus to the row it was opened from
  /// once the place has been shown (supervisor design D1). The shared focus
  /// keeps the row when the navigation disposes this panel, so the rebuilt
  /// Activity view focuses it.
  void _open(MarshalActivity row) {
    final place = row.place;
    if (place == null) return;
    _returnFocus = row.id;
    widget.focus?.remember(row.id);
    widget.onOpen?.call(place);
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      final id = widget.focus?.take() ?? _returnFocus;
      _returnFocus = null;
      if (id == null) return;
      _rowNode(id).requestFocus();
    });
  }

  FocusNode _rowNode(String id) =>
      widget.focus?.nodeFor(id) ??
      _rowNodes.putIfAbsent(id, () => FocusNode(debugLabel: 'activity $id'));

  @override
  Widget build(BuildContext context) {
    final history = widget.history;
    if (history == null) {
      if (!widget.loading && widget.failure != null) {
        return Padding(
          padding: const EdgeInsets.all(Space.s12),
          child: StateMessage.error(
            message: widget.failure!,
            retry: StateAction('Read again', onTap: widget.onRetry ?? () {}),
          ),
        );
      }
      return const Padding(
        padding: EdgeInsets.all(Space.s12),
        child: StateMessage.loading(lines: 4),
      );
    }
    final e = Ember.of(context);
    final rows = [
      for (final row in history.rows)
        if (_origin == null || row.origin == _origin) row,
    ];
    _restoreFocus(context, rows);
    return ListView(
      controller: _scroll,
      padding: const EdgeInsets.all(Space.s12),
      children: [
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          children: [
            Btn(
              'All',
              selected: _origin == null,
              onTap: () => setState(() => _origin = null),
            ),
            for (final (origin, label) in const [
              (MarshalActivityOrigin.audit, 'Audit'),
              (MarshalActivityOrigin.item, 'Factory'),
              (MarshalActivityOrigin.assignment, 'Assignments'),
              (MarshalActivityOrigin.pull, 'Pull requests'),
            ])
              Btn(
                label,
                selected: _origin == origin,
                onTap: () => setState(() => _origin = origin),
              ),
          ],
        ),
        const SizedBox(height: Space.s12),
        Label('Recent activity', count: rows.length),
        const SizedBox(height: Space.s8),
        if (rows.isEmpty)
          Text(
            'No activity has been observed in this scope yet.',
            style: e.small.tint(e.muted),
          )
        else
          for (final row in rows) _row(context, row),
        ..._limits(context, history),
      ],
    );
  }

  /// The row focus that was waiting when this panel was built: scheduled for
  /// the frame after its row exists, so a place change that disposed the old
  /// panel still returns focus to the row it opened from (supervisor D1).
  void _restoreFocus(BuildContext context, List<MarshalActivity> rows) {
    final focus = widget.focus;
    final pending = focus?.pending;
    if (pending == null) return;
    if (!rows.any((row) => row.id == pending)) return;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      final id = focus?.take();
      if (id == null) return;
      _rowNode(id).requestFocus();
    });
  }

  /// One event row: its words, the source it names, the age of its source
  /// time, and the link to its source when the daemon gave one.
  Widget _row(BuildContext context, MarshalActivity row) {
    final node = _rowNode(row.id);
    final linked = row.place != null && widget.onOpen != null;
    return Focus(
      focusNode: node,
      child: Rows([
        RowItem(
          name: row.text,
          description: _words(row),
          value: row.ageWords ?? 'No source time',
          onTap: linked ? () => _open(row) : null,
        ),
      ]),
    );
  }

  /// What a row says beyond its words: its origin, kind, detail, who and
  /// project, its host, and — for a row with no destination — why it has none.
  String _words(MarshalActivity row) {
    final parts = <String>[
      _originWords(row.origin),
      if (row.kind.isNotEmpty) row.kind,
      if (row.detail.isNotEmpty) row.detail,
      if (row.who.isNotEmpty) row.who,
      if (row.project.isNotEmpty) row.project,
      if (row.host.isNotEmpty) row.host,
      if (!row.linked) row.linkReason ?? 'No destination is linked',
    ];
    return parts.where((part) => part.isNotEmpty).join(' · ');
  }

  /// The failure state and source limits of one history, and its recovery
  /// control: an incomplete history says so, never reading as the whole.
  List<Widget> _limits(BuildContext context, MarshalActivityHistory history) {
    final e = Ember.of(context);
    final lines = <String>[
      if (history.failure != null)
        'This history may be incomplete: ${history.failure}',
      if (history.failure == null && history.partial)
        'This history may be incomplete: it covers less than the scope.',
      if (history.limited) 'This history covers less than the scope.',
      if (history.cachedOnly)
        'This history was last read and could not be refreshed, so it may be '
            'out of date.',
      if (history.missingAges) 'Some events carry no source time.',
      for (final source in history.unavailable) 'Unavailable: $source',
    ];
    if (lines.isEmpty) return const [];
    return [
      const SizedBox(height: Space.s8),
      for (final line in lines)
        Padding(
          padding: const EdgeInsets.only(bottom: Space.s4),
          child: Text(line, style: e.small.tint(e.muted)),
        ),
      if (widget.onRetry != null) ...[
        const SizedBox(height: Space.s4),
        Align(
          alignment: Alignment.centerLeft,
          child: Btn('Read again', onTap: widget.onRetry),
        ),
      ],
    ];
  }

  static String _originWords(MarshalActivityOrigin origin) => switch (origin) {
    MarshalActivityOrigin.audit => 'Audit',
    MarshalActivityOrigin.item => 'Factory',
    MarshalActivityOrigin.assignment => 'Assignment',
    MarshalActivityOrigin.pull => 'Pull request',
  };
}
