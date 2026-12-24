import 'dart:async';

import '../../model/fleet_store.dart' show describeFailure;
import '../../model/recall_model.dart';
import '../kit/kit.dart';
import 'recall_meta.dart';

/// The Recall panel (ML-05): searches the active project's live transcripts
/// and archived generations for one literal phrase, inspects a match with one
/// eligible neighbour each side, and quotes selected turns into the unsent
/// draft of the current session.
///
/// It renders only: every read goes through [RecallSource], the unsent draft
/// is read through [draft], and a quote is written through [onQuote], which
/// sets the thread's draft — quoting never sends.
class RecallPanel extends StatefulWidget {
  const RecallPanel({
    super.key,
    required this.source,
    required this.draft,
    required this.onQuote,
    this.initialQuery = '',
    this.state,
    this.fixture,
    this.openSessionID,
    this.now,
  });

  /// The three recall routes bound to the shown session.
  final RecallSource source;

  /// The current unsent composer text a quote appends to.
  final String Function() draft;

  /// Shows the whole new draft text the server composed after a quote.
  final void Function(String text) onQuote;

  /// The phrase the panel opens with; empty is the opening state.
  final String initialQuery;

  /// The data state, when it is not ready (§7).
  final StateKind? state;

  /// What a fixture seeds the panel with instead of calling the bridge.
  final RecallFixture? fixture;

  /// The open conversation's session id: a result of it is named "This
  /// conversation" rather than by its title.
  final String? openSessionID;

  /// The moment ages are measured against; null reads the clock.
  final DateTime? now;

  @override
  State<RecallPanel> createState() => _RecallPanelState();
}

class _RecallPanelState extends State<RecallPanel> {
  late final TextEditingController _query = TextEditingController(
    text: widget.fixture?.query ?? widget.initialQuery,
  );

  late List<RecallHit> _hits = widget.fixture?.hits ?? const [];
  late List<String> _unavailable = widget.fixture?.unavailable ?? const [];
  late String? _nextCursor = widget.fixture?.nextCursor;
  late bool _loading = widget.fixture?.loading ?? false;
  late String? _failure = widget.fixture?.failure;
  late RecallContextResponse? _inspection = widget.fixture?.inspection;
  late String? _quoteFailure = widget.fixture?.quoteFailure;

  bool _searched = false;
  final _selected = <RecallRef>[];
  int _gen = 0;

  DateTime get _now => widget.now ?? DateTime.now();

  @override
  void dispose() {
    _query.dispose();
    super.dispose();
  }

  void _search() {
    final phrase = _query.text.trim();
    if (phrase.isEmpty) return;
    _gen++;
    final gen = _gen;
    setState(() {
      _loading = true;
      _searched = false;
      _failure = null;
      _inspection = null;
      _quoteFailure = null;
    });
    widget.source
        .search(phrase, null)
        .then(
          (res) {
            if (!mounted || gen != _gen) return;
            setState(() {
              _loading = false;
              _searched = true;
              _hits = res.hits ?? const [];
              _unavailable = res.unavailable ?? const [];
              _nextCursor = res.nextCursor;
            });
          },
          onError: (Object error) {
            if (!mounted || gen != _gen) return;
            setState(() {
              _loading = false;
              _searched = true;
              _failure = describeFailure(error);
            });
          },
        );
  }

  void _loadMoreResults() {
    final phrase = _query.text.trim();
    final cursor = _nextCursor;
    if (phrase.isEmpty || cursor == null || cursor.isEmpty) return;
    _gen++;
    final gen = _gen;
    widget.source
        .search(phrase, cursor)
        .then(
          (res) {
            if (!mounted || gen != _gen) return;
            setState(() {
              _hits = [..._hits, ...(res.hits ?? const <RecallHit>[])];
              _nextCursor = res.nextCursor;
              _unavailable = res.unavailable ?? const [];
            });
          },
          onError: (Object error) {
            if (!mounted || gen != _gen) return;
            setState(() => _failure = describeFailure(error));
          },
        );
  }

  void _open(RecallHit hit) {
    _gen++;
    final gen = _gen;
    setState(() {
      _failure = null;
      _quoteFailure = null;
    });
    widget.source
        .inspect(hit.ref, null)
        .then(
          (res) {
            if (!mounted || gen != _gen) return;
            setState(() => _inspection = res);
          },
          onError: (Object error) {
            if (!mounted || gen != _gen) return;
            setState(() => _failure = describeFailure(error));
          },
        );
  }

  void _loadNeighbour(RecallContextResponse ctx, String side) {
    _gen++;
    final gen = _gen;
    widget.source
        .inspect(ctx.ref, side)
        .then(
          (res) {
            if (!mounted || gen != _gen) return;
            final current = _inspection;
            if (current == null) return;
            final shown = current.turns ?? const <RecallTurn>[];
            final added = res.turns ?? const <RecallTurn>[];
            setState(() {
              _inspection = RecallContextResponse(
                ref: current.ref,
                turns: side == 'before'
                    ? [...added, ...shown]
                    : [...shown, ...added],
                moreBefore: res.moreBefore,
                moreAfter: res.moreAfter,
              );
            });
          },
          onError: (Object error) {
            if (!mounted || gen != _gen) return;
            setState(() => _failure = describeFailure(error));
          },
        );
  }

  void _quote() {
    if (_selected.isEmpty) return;
    final refs = List<RecallRef>.of(_selected);
    final existing = widget.draft();
    widget.source
        .quote(refs, existing)
        .then(
          (res) {
            if (!mounted) return;
            setState(() => _quoteFailure = null);
            widget.onQuote(res.text);
          },
          onError: (Object error) {
            if (!mounted) return;
            // A refused quote leaves the draft untouched.
            setState(() => _quoteFailure = describeFailure(error));
          },
        );
  }

  bool _same(RecallRef a, RecallRef b) =>
      a.sessionID == b.sessionID &&
      a.generationID == b.generationID &&
      a.generationSeq == b.generationSeq &&
      a.turnSeq == b.turnSeq &&
      a.messageID == b.messageID &&
      a.role == b.role &&
      a.live == b.live;

  bool _isSelected(RecallRef ref) => _selected.any((r) => _same(r, ref));

  void _toggle(RecallRef ref) {
    final at = _selected.indexWhere((r) => _same(r, ref));
    if (at >= 0) {
      _selected.removeAt(at);
    } else {
      _selected.add(ref);
    }
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final forced = widget.state;
    final Widget body;
    if (forced != null) {
      body = _stateMessage(forced);
    } else if (_loading) {
      body = const StateMessage.loading(lines: 3);
    } else if (_failure != null) {
      body = StateMessage.error(
        message: _failure!,
        retry: StateAction('Try again', onTap: _search),
      );
    } else if (_inspection != null) {
      body = _inspectionView(context, _inspection!);
    } else if (_hits.isNotEmpty || _unavailable.isNotEmpty) {
      body = _resultsView(context);
    } else if (_searched) {
      body = const StateMessage.empty(
        message:
            "No matches in the project's live transcripts and archived "
            'generations.',
      );
    } else {
      body = Text(
        "Search the active project's live transcripts and archived "
        'generations for a phrase.',
        style: e.small.tint(e.muted),
      );
    }
    return SingleChildScrollView(
      padding: const EdgeInsets.all(Space.s16),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Field(
            label: 'Search history',
            hint: 'Phrase',
            controller: _query,
            onSubmitted: (_) => _search(),
          ),
          const SizedBox(height: Space.s12),
          body,
        ],
      ),
    );
  }

  Widget _stateMessage(StateKind kind) {
    final retry = StateAction('Try again', onTap: _search);
    return switch (kind) {
      StateKind.loading => const StateMessage.loading(lines: 3),
      StateKind.empty => const StateMessage.empty(
        message:
            "No matches in the project's live transcripts and archived "
            'generations.',
      ),
      StateKind.stale => const StateMessage.stale(age: '4m'),
      StateKind.error => StateMessage.error(
        message: 'The history could not be searched.',
        retry: retry,
      ),
      StateKind.unavailable => StateMessage.unavailable(
        host: 'The daemon',
        lastSeen: '4m',
        action: retry,
      ),
      StateKind.unauthorized => const StateMessage.unauthorized(),
      StateKind.planned => const StateMessage.planned(
        name: 'Search history',
        note: 'Not built yet',
      ),
    };
  }

  Widget _resultsView(BuildContext context) {
    final e = Ember.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        // One corpus unreadable still shows the other's hits, plainly marked
        // as partial rather than presented as a complete search.
        if (_unavailable.isNotEmpty) ...[
          Text(
            'Partial results — unavailable: ${_unavailable.join(', ')}',
            style: e.small.tint(e.warn),
          ),
          const SizedBox(height: Space.s8),
        ],
        for (final hit in _hits) ...[
          Box(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                _snippet(context, hit.snippet),
                const SizedBox(height: Space.s4),
                recallMeta(
                  context,
                  hit.ref,
                  now: _now,
                  openSessionID: widget.openSessionID,
                ),
                const SizedBox(height: Space.s8),
                Row(
                  children: [
                    Btn('Open', onTap: () => _open(hit)),
                    const SizedBox(width: Space.s8),
                    Btn(
                      _isSelected(hit.ref) ? 'Selected' : 'Select',
                      selected: _isSelected(hit.ref),
                      onTap: () => setState(() => _toggle(hit.ref)),
                    ),
                  ],
                ),
              ],
            ),
          ),
          const SizedBox(height: Space.s8),
        ],
        if (_nextCursor != null && _nextCursor!.isNotEmpty)
          Align(
            alignment: Alignment.centerLeft,
            child: Btn('Load more results', onTap: _loadMoreResults),
          ),
        if (_quoteFailure != null) ...[
          const SizedBox(height: Space.s8),
          Text('Quote failed: $_quoteFailure', style: e.small.tint(e.err)),
        ],
        if (_selected.isNotEmpty) ...[
          const SizedBox(height: Space.s12),
          Align(
            alignment: Alignment.centerLeft,
            child: Btn.primary('Quote to draft', onTap: _quote),
          ),
        ],
      ],
    );
  }

  Widget _inspectionView(BuildContext context, RecallContextResponse ctx) {
    final e = Ember.of(context);
    final turns = ctx.turns ?? const <RecallTurn>[];
    var matched = 0;
    for (var i = 0; i < turns.length; i++) {
      if (turns[i].matched == true) matched = i;
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (ctx.moreBefore == true) ...[
          Align(
            alignment: Alignment.centerLeft,
            child: Btn(
              'Load earlier turns',
              onTap: () => _loadNeighbour(ctx, 'before'),
            ),
          ),
          const SizedBox(height: Space.s8),
        ],
        for (var i = 0; i < turns.length; i++) ...[
          Box(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Row(
                  children: [
                    Text(
                      i == matched
                          ? 'Match'
                          : i < matched
                          ? 'Before'
                          : 'After',
                      style: e.caption.tint(e.muted),
                    ),
                    const SizedBox(width: Space.s4),
                    Expanded(
                      child: recallMeta(
                        context,
                        turns[i].ref,
                        now: _now,
                        openSessionID: widget.openSessionID,
                      ),
                    ),
                  ],
                ),
                const SizedBox(height: Space.s4),
                Text(turns[i].content, style: e.reading),
                const SizedBox(height: Space.s8),
                Align(
                  alignment: Alignment.centerLeft,
                  child: Btn(
                    _isSelected(turns[i].ref) ? 'Selected' : 'Select',
                    selected: _isSelected(turns[i].ref),
                    onTap: () => setState(() => _toggle(turns[i].ref)),
                  ),
                ),
              ],
            ),
          ),
          const SizedBox(height: Space.s8),
        ],
        if (ctx.moreAfter == true)
          Align(
            alignment: Alignment.centerLeft,
            child: Btn(
              'Load later turns',
              onTap: () => _loadNeighbour(ctx, 'after'),
            ),
          ),
        if (_quoteFailure != null) ...[
          const SizedBox(height: Space.s8),
          Text('Quote failed: $_quoteFailure', style: e.small.tint(e.err)),
        ],
        if (_selected.isNotEmpty) ...[
          const SizedBox(height: Space.s12),
          Align(
            alignment: Alignment.centerLeft,
            child: Btn.primary('Quote to draft', onTap: _quote),
          ),
        ],
      ],
    );
  }

  /// The snippet with the matched phrase styled, and an ellipsis where the
  /// server omitted text on either side.
  Widget _snippet(BuildContext context, RecallSnippet s) {
    final e = Ember.of(context);
    return Text.rich(
      TextSpan(
        style: e.body,
        children: [
          if (s.omittedBefore == true) const TextSpan(text: '… '),
          if (s.before != null) TextSpan(text: s.before),
          TextSpan(text: s.match, style: e.bodyStrong.tint(e.accent)),
          if (s.after != null) TextSpan(text: s.after),
          if (s.omittedAfter == true) const TextSpan(text: ' …'),
        ],
      ),
    );
  }

}

/// Shows the Search history panel as a sheet over the thread. It stays open on
/// its own state while the thread reconnects to the same session; the caller
/// closes it with the thread.
Future<void> showRecallSheet(
  BuildContext context, {
  required RecallSource source,
  required String Function() draft,
  required void Function(String text) onQuote,
  String? openSessionID,
  DateTime? now,
}) => Sheet.show<void>(
  context,
  Sheet(
    title: 'Search history',
    child: RecallPanel(
      source: source,
      draft: draft,
      onQuote: onQuote,
      openSessionID: openSessionID,
      now: now,
    ),
  ),
);
