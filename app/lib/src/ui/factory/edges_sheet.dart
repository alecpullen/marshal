import '../kit/kit.dart';

/// The edges one order has (queue spec §5.1): the orders it needs, and the
/// orders it may not run alongside.
typedef Edges = ({List<String> needs, List<String> notAlongside});

/// One other order an edge may name: its id, and the title a person reads.
@immutable
class EdgeCandidate {
  const EdgeCandidate({required this.id, required this.title});

  final String id;
  final String title;
}

/// The order whose edges are being set.
@immutable
class EdgesSubject {
  const EdgesSubject({
    required this.id,
    required this.title,
    this.needs = const [],
    this.notAlongside = const [],
    this.started = false,
  });

  final String id;
  final String title;

  /// What it needs, by the edges it holds now.
  final List<String> needs;

  /// What it may not run alongside, by the edges it holds now.
  final List<String> notAlongside;

  /// Whether the work has started. An order's base is made from its needs, so
  /// from that moment the needs are fixed and only the not-alongside edges can
  /// change (queue spec §5.1).
  final bool started;
}

/// Shows the edges sheet and answers the edges the person kept, or null when
/// the sheet was closed without saving.
///
/// [EdgesSheet] is the sheet's body, so a test can pump it without a route;
/// its actions sit under the list, with the state they report to
/// (`revision_sheet.dart`'s shape).
Future<Edges?> showEdgesSheet(BuildContext context, EdgesSheet sheet) =>
    Sheet.show<Edges>(
      context,
      Sheet(title: EdgesSheet.sheetTitle, child: sheet),
    );

/// An order's needs and not-alongside edges (queue spec §5.1, §8): every other
/// order of the same repository, each with the two edges it may carry.
///
/// The bridge owns the rules — it refuses a cycle and any change to the needs
/// of an order that has started — so this sheet keeps the person's choices and
/// shows the refusal in the bridge's own words under the list rather than
/// deciding either here.
class EdgesSheet extends StatefulWidget {
  const EdgesSheet({
    super.key,
    required this.subject,
    required this.candidates,
    this.onSave,
    this.state,
    this.stateDetail,
    this.staleAge,
    this.onRetry,
  });

  /// The order whose edges these are.
  final EdgesSubject subject;

  /// The other orders of its repository, in the order the sheet lists them.
  final List<EdgeCandidate> candidates;

  /// Saves the edges and answers the bridge's refusal in its words, or null
  /// when it stored them.
  final Future<String?> Function(Edges edges)? onSave;

  /// The edges read's own state: loading, empty, stale, error, unavailable or
  /// unauthorized. Null draws the list.
  final StateKind? state;

  /// What the state says, in words.
  final String? stateDetail;

  /// How old the last read is, when it is stale.
  final String? staleAge;

  /// Reads the other orders again.
  final VoidCallback? onRetry;

  /// Why the needs of a started order cannot change. Shown under the list, and
  /// on each disabled Needs choice.
  static const String needsLockedReason =
      'Its needs were fixed when the work started, because the base the work '
      'runs on was made from them. The not-alongside edges can still change.';

  /// The sheet's title, which `showEdgesSheet` gives the frame it opens in.
  static const String sheetTitle = 'Needs and not alongside';

  @override
  State<EdgesSheet> createState() => _EdgesSheetState();
}

class _EdgesSheetState extends State<EdgesSheet> {
  late final Set<String> _needs = {...widget.subject.needs};
  late final Set<String> _notAlongside = {...widget.subject.notAlongside};

  /// The bridge's refusal of the last save, in its own words.
  String? _failure;

  bool _saving = false;

  bool get _locked => widget.subject.started;

  Future<void> _save() async {
    final save = widget.onSave;
    if (save == null || _saving) return;
    setState(() {
      _saving = true;
      _failure = null;
    });
    final edges = (
      needs: [
        for (final candidate in widget.candidates)
          if (_needs.contains(candidate.id)) candidate.id,
      ],
      notAlongside: [
        for (final candidate in widget.candidates)
          if (_notAlongside.contains(candidate.id)) candidate.id,
      ],
    );
    final failure = await save(edges);
    if (!mounted) return;
    if (failure == null) {
      Navigator.of(context).maybePop(edges);
      return;
    }
    setState(() {
      _saving = false;
      _failure = failure;
    });
  }

  void _toggle(Set<String> edges, String id) {
    setState(() {
      if (!edges.remove(id)) edges.add(id);
      _failure = null;
    });
  }

  @override
  Widget build(BuildContext context) => _body(context);

  Widget _body(BuildContext context) {
    final e = Ember.of(context);
    final state = widget.state;
    if (state != null && state != StateKind.stale) {
      return switch (state) {
        StateKind.loading => const StateMessage.loading(lines: 4),
        StateKind.empty => StateMessage.empty(
          message:
              widget.stateDetail ??
              'No other work items in this repository to point an edge at.',
          action: StateAction(
            'Close',
            onTap: () => Navigator.of(context).maybePop(),
          ),
        ),
        StateKind.error => StateMessage.error(
          message:
              widget.stateDetail ??
              'The work items this one can name could not be read.',
          retry: StateAction('Try again', onTap: widget.onRetry ?? () {}),
        ),
        StateKind.unavailable => StateMessage.unavailable(
          host: widget.stateDetail ?? 'This host',
          lastSeen: widget.staleAge,
          action: widget.onRetry == null
              ? null
              : StateAction('Try again', onTap: widget.onRetry!),
        ),
        StateKind.unauthorized => StateMessage.unauthorized(
          host: widget.stateDetail,
        ),
        StateKind.planned => const StateMessage.planned(
          name: 'Edges',
          note: 'Not built yet.',
        ),
        // Handled above: the list is drawn, marked with how old it is.
        StateKind.stale => const SizedBox.shrink(),
      };
    }
    if (widget.candidates.isEmpty) {
      return StateMessage.empty(
        message:
            widget.stateDetail ??
            'No other work items in this repository to point an edge at.',
        action: StateAction(
          'Close',
          onTap: () => Navigator.of(context).maybePop(),
        ),
      );
    }
    final failure = _failure;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        Text(
          'A needed work item runs first. Not alongside keeps two work items '
          'from running at the same time.',
          style: e.small.tint(e.muted),
        ),
        if (state == StateKind.stale) ...[
          const SizedBox(height: Space.s8),
          StateMessage.stale(
            age: widget.staleAge ?? '1m',
            detail: widget.stateDetail,
          ),
        ],
        const SizedBox(height: Space.s12),
        Box.flush(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              for (final (index, candidate) in widget.candidates.indexed) ...[
                if (index > 0) const Hairline(),
                _row(context, candidate),
              ],
            ],
          ),
        ),
        if (_locked) ...[
          const SizedBox(height: Space.s8),
          Text(EdgesSheet.needsLockedReason, style: e.small.tint(e.muted)),
        ],
        if (failure != null) ...[
          const SizedBox(height: Space.s8),
          Text(failure, style: e.small.tint(e.err)),
        ],
        const SizedBox(height: Space.s16),
        // The sheet's actions sit with the state they report to, as the
        // revision sheet's do: a save in flight is acknowledged at once, and a
        // refusal keeps the sheet open on the choices that caused it.
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          children: [
            Btn.primary(
              _saving ? 'Saving…' : 'Save the edges',
              onTap: widget.onSave == null || _saving ? null : _save,
            ),
            Btn(
              'Cancel',
              onTap: _saving ? null : () => Navigator.of(context).maybePop(),
            ),
          ],
        ),
      ],
    );
  }

  /// One other order: its title, and the two edges it may carry. A needs
  /// choice on a started order is disabled under a tooltip saying why.
  Widget _row(BuildContext context, EdgeCandidate candidate) {
    final e = Ember.of(context);
    return Padding(
      padding: const EdgeInsets.symmetric(
        horizontal: Space.s12,
        vertical: Space.s8,
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        mainAxisSize: MainAxisSize.min,
        children: [
          Text(
            candidate.title.trim().isEmpty ? candidate.id : candidate.title,
            maxLines: 2,
            overflow: TextOverflow.ellipsis,
            style: e.bodyStrong,
          ),
          const SizedBox(height: Space.s8),
          Wrap(
            spacing: Space.s8,
            runSpacing: Space.s8,
            children: [
              _choice(
                'Needs',
                chosen: _needs.contains(candidate.id),
                onTap: _locked ? null : () => _toggle(_needs, candidate.id),
                reason: _locked ? EdgesSheet.needsLockedReason : null,
              ),
              _choice(
                'Not alongside',
                chosen: _notAlongside.contains(candidate.id),
                onTap: () => _toggle(_notAlongside, candidate.id),
              ),
            ],
          ),
        ],
      ),
    );
  }

  /// One edge as a toggle: a button that says what it sets, marked with a
  /// check while the order carries it. A disabled choice carries the reason
  /// it cannot be taken (§7, §9).
  Widget _choice(
    String label, {
    required bool chosen,
    required VoidCallback? onTap,
    String? reason,
  }) {
    final button = Btn(
      label,
      icon: chosen ? Glyphs.checkmark : null,
      onTap: onTap,
    );
    return reason == null ? button : Tip(message: reason, child: button);
  }
}
