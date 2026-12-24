import 'dart:async';

import '../../model/project_recall_model.dart';
import '../kit/kit.dart';
import '../recall/recall_meta.dart';

/// Renders project Recall (ML-08): a read-only search over the selected
/// project's stored conversations, opened from the project page.
///
/// It renders only: the model owns the search, pages and exact inspections,
/// and the view calls it. No draft target or quote control is drawn here —
/// quoting stays in the existing in-thread Recall flow.
class ProjectRecallView extends StatefulWidget {
  const ProjectRecallView({
    super.key,
    required this.model,
    required this.hostLabel,
    required this.projectLabel,
    this.state,
    this.now,
  });

  /// The host/project search this view draws.
  final ProjectRecallModel model;

  /// The host the project is on, shown beside the project and in turn detail.
  final String hostLabel;

  /// The project's name, shown beside the host in results and detail.
  final String projectLabel;

  /// The data state, when it is not ready (§7): the screen registry pumps each
  /// state through this.
  final StateKind? state;

  /// The moment ages are measured against; null reads the clock.
  final DateTime? now;

  @override
  State<ProjectRecallView> createState() => _ProjectRecallViewState();
}

class _ProjectRecallViewState extends State<ProjectRecallView> {
  late final TextEditingController _query = TextEditingController(
    text: widget.model.submitted,
  );

  DateTime get _now => widget.now ?? DateTime.now();

  @override
  void initState() {
    super.initState();
    widget.model.addListener(_changed);
  }

  @override
  void didUpdateWidget(ProjectRecallView oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.model != widget.model) {
      oldWidget.model.removeListener(_changed);
      widget.model.addListener(_changed);
      _query.text = widget.model.submitted;
    }
  }

  @override
  void dispose() {
    widget.model.removeListener(_changed);
    _query.dispose();
    super.dispose();
  }

  void _changed() {
    if (!mounted) return;
    final m = widget.model;
    // Access denial and an unsupported host clear the phrase the model holds;
    // the field follows so it never shows a phrase the search no longer has.
    if ((m.accessDenied || m.featureUnavailable) && _query.text.isNotEmpty) {
      _query.text = '';
    }
    setState(() {});
  }

  void _search() {
    final phrase = _query.text.trim();
    if (phrase.isEmpty) return;
    unawaited(widget.model.search(phrase));
  }

  void _retry() {
    final phrase = widget.model.submitted;
    if (phrase.isNotEmpty) _query.text = phrase;
    unawaited(widget.model.retry());
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final m = widget.model;
    return SingleChildScrollView(
      padding: const EdgeInsets.all(Space.s16),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Text(
            '${widget.projectLabel} · ${widget.hostLabel}',
            style: e.small.tint(e.muted),
          ),
          const SizedBox(height: Space.s12),
          Field(
            label: 'Search history',
            hint: 'Phrase',
            controller: _query,
            onSubmitted: (_) => _search(),
          ),
          const SizedBox(height: Space.s12),
          _body(context, m),
        ],
      ),
    );
  }

  Widget _body(BuildContext context, ProjectRecallModel m) {
    final e = Ember.of(context);
    final forced = widget.state;
    if (forced != null) return _stateMessage(forced);
    if (m.accessDenied) {
      return StateMessage.unreadable(
        what: 'Access to past work',
        reason:
            'Access denied for this project on ${widget.hostLabel}. You no '
            'longer have access to its history.',
      );
    }
    if (m.featureUnavailable) {
      return StateMessage.unreadable(
        what: 'Project Recall',
        reason:
            'Not available on ${widget.hostLabel}: this host does not support '
            'searching past work.',
      );
    }
    if (m.disconnected) {
      final phrase = m.submitted;
      return StateMessage.unreadable(
        what: 'The connection to ${widget.hostLabel}',
        reason: phrase.isEmpty
            ? 'Disconnected. The connection closed.'
            : 'Disconnected. Search "$phrase" again to reload the results.',
        action: phrase.isEmpty ? null : StateAction('Try again', onTap: _retry),
      );
    }
    if (m.searchFailure != null) {
      return StateMessage.error(
        message: m.searchFailure!,
        retry: StateAction('Try again', onTap: _retry),
      );
    }
    if (m.loadingInitial) return const StateMessage.loading(lines: 3);
    if (m.detail != null ||
        m.detailFailure != null ||
        (m.loadingDetail && m.detailRef != null)) {
      final detail = m.detail;
      if (detail == null) {
        if (m.detailFailure != null) {
          return StateMessage.error(
            message: m.detailFailure!,
            retry: StateAction(
              'Try again',
              onTap: () => unawaited(m.retryDetail()),
            ),
          );
        }
        return const StateMessage.loading(lines: 3);
      }
      return _detailView(context, m, detail);
    }
    if (m.completeEmpty) {
      return const StateMessage.empty(
        message:
            "No matches in this project's live transcripts and archived "
            'generations.',
      );
    }
    if (m.hits.isNotEmpty ||
        m.unavailable.isNotEmpty ||
        m.sourceUnavailable ||
        m.searched) {
      return _resultsView(context, m);
    }
    return Text(
      "Search this project's live transcripts and archived generations for a "
      'phrase. All stored history is included, from open and closed agents.',
      style: e.small.tint(e.muted),
    );
  }

  Widget _resultsView(BuildContext context, ProjectRecallModel m) {
    final e = Ember.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (m.unavailable.isNotEmpty) ...[
          Text(
            'Partial results — unavailable: '
            '${m.unavailable.map(_corpusLabel).join(', ')}',
            style: e.small.tint(e.warn),
          ),
          const SizedBox(height: Space.s8),
        ],
        if (m.sourceUnavailable) ...[
          const StateMessage.unreadable(
            what: 'This turn',
            reason:
                'Source unavailable: that turn is no longer in this project\'s '
                'history. Run the search again to refresh the matches.',
          ),
          const SizedBox(height: Space.s8),
        ],
        for (final hit in m.hits) ...[
          Box(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                _snippet(context, hit.snippet),
                const SizedBox(height: Space.s4),
                recallMeta(context, hit.ref, now: _now),
                const SizedBox(height: Space.s8),
                Align(
                  alignment: Alignment.centerLeft,
                  child: Btn(
                    'Open',
                    onTap: () => unawaited(m.inspect(hit.ref)),
                  ),
                ),
              ],
            ),
          ),
          const SizedBox(height: Space.s8),
        ],
        if (m.loadingPage) const StateMessage.loading(lines: 2),
        if (m.pageFailure != null) ...[
          StateMessage.error(
            message: m.pageFailure!,
            retry: StateAction(
              'Try again',
              onTap: () => unawaited(m.nextPage()),
            ),
          ),
          const SizedBox(height: Space.s8),
        ],
        if (!m.loadingPage && m.nextCursor != null && m.nextCursor!.isNotEmpty)
          Align(
            alignment: Alignment.centerLeft,
            child: Btn(
              'Load more results',
              onTap: () => unawaited(m.nextPage()),
            ),
          ),
        if (m.loadingDetail) ...[
          const SizedBox(height: Space.s8),
          const StateMessage.loading(lines: 2),
        ],
      ],
    );
  }

  Widget _detailView(
    BuildContext context,
    ProjectRecallModel m,
    RecallContextResponse ctx,
  ) {
    final e = Ember.of(context);
    final turns = ctx.turns ?? const <RecallTurn>[];
    var matched = -1;
    for (var i = 0; i < turns.length; i++) {
      if (turns[i].matched == true) matched = i;
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Align(
          alignment: Alignment.centerLeft,
          child: Btn(
            'Back to results',
            icon: Glyphs.arrow_left,
            onTap: m.closeDetail,
          ),
        ),
        const SizedBox(height: Space.s8),
        Text(
          '${widget.projectLabel} · ${widget.hostLabel}',
          style: e.small.tint(e.muted),
        ),
        const SizedBox(height: Space.s8),
        if (ctx.moreBefore == true) ...[
          Align(
            alignment: Alignment.centerLeft,
            child: Btn(
              'Load earlier turns',
              onTap: m.loadingDetail
                  ? null
                  : () => unawaited(m.expand('before')),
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
                          : matched < 0
                          ? 'Turn'
                          : i < matched
                          ? 'Before'
                          : 'After',
                      style: e.caption.tint(e.muted),
                    ),
                    const SizedBox(width: Space.s4),
                    Expanded(
                      child: recallMeta(context, turns[i].ref, now: _now),
                    ),
                  ],
                ),
                const SizedBox(height: Space.s4),
                Text(turns[i].content, style: e.reading),
              ],
            ),
          ),
          const SizedBox(height: Space.s8),
        ],
        if (ctx.moreAfter == true) ...[
          Align(
            alignment: Alignment.centerLeft,
            child: Btn(
              'Load later turns',
              onTap: m.loadingDetail
                  ? null
                  : () => unawaited(m.expand('after')),
            ),
          ),
          const SizedBox(height: Space.s8),
        ],
        if (m.loadingDetail) const StateMessage.loading(lines: 2),
        if (m.detailFailure != null) ...[
          StateMessage.error(
            message: m.detailFailure!,
            retry: StateAction(
              'Try again',
              onTap: () => unawaited(m.retryDetail()),
            ),
          ),
          const SizedBox(height: Space.s8),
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

  /// The corpus name ML-05 uses, spelled out for the partial warning.
  static String _corpusLabel(String corpus) => switch (corpus) {
    'live' => 'live transcripts',
    'archived' => 'archived generations',
    _ => corpus,
  };

  Widget _stateMessage(StateKind kind) {
    final retry = StateAction('Try again', onTap: _retry);
    return switch (kind) {
      StateKind.loading => const StateMessage.loading(lines: 3),
      StateKind.empty => const StateMessage.empty(
        message:
            "No matches in this project's live transcripts and archived "
            'generations.',
      ),
      StateKind.stale => const StateMessage.stale(age: '4m'),
      StateKind.error => StateMessage.error(
        message: 'This project\'s past work could not be searched.',
        retry: retry,
      ),
      StateKind.unavailable => StateMessage.unavailable(
        host: widget.hostLabel,
        lastSeen: '4m',
        action: retry,
      ),
      StateKind.unauthorized => StateMessage.unauthorized(
        host: widget.hostLabel,
      ),
      StateKind.planned => const StateMessage.planned(
        name: 'Project Recall',
        note: 'Not built yet',
      ),
    };
  }
}
