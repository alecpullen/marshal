import 'dart:async';

import '../../model/suggestions_model.dart';
import '../kit/kit.dart';

/// The kinds a reviewer may choose, in the order they cycle (ML-02).
const _kinds = ['fact', 'architecture', 'decision'];

/// The recorded disposition of a resolved suggestion, in plain words.
String _disposition(String state) => switch (state) {
  'approved' => 'Approved',
  'covered' => 'Covered',
  'dismissed' => 'Dismissed',
  'undone' => 'Undone',
  _ => state,
};

/// The linked-memory status of an approved suggestion, in plain words.
String _memoryStatus(String? status) => switch (status) {
  'as_approved' => 'In memory as approved',
  'changed' => 'Changed since approval',
  'missing' => 'No longer in project memory',
  _ => "Couldn't verify",
};

/// A recorded resolution time, or "Unavailable" when none was recorded.
String _resolvedAt(String? iso) {
  final at = iso == null ? null : DateTime.tryParse(iso);
  if (at == null) return 'Unavailable';
  final utc = at.toUtc();
  String two(int n) => n.toString().padLeft(2, '0');
  return '${utc.year}-${two(utc.month)}-${two(utc.day)} '
      '${two(utc.hour)}:${two(utc.minute)} UTC';
}

/// The Suggestions section of the Library Memory tab (ML-02, ML-07): pending
/// suggestions to review, separate from resolved history. A pending
/// suggestion can be edited, approved or dismissed; a resolved one opens its
/// detail with its decision, the current state of its linked project memory,
/// and its recorded sources. Undo is offered only for a freshly verified,
/// unchanged approval.
///
/// Built from the kit and tokens only (docs/studio-flutter/design-system.md).
class SuggestionsSection extends StatefulWidget {
  const SuggestionsSection({super.key, required this.model, this.state});

  final SuggestionsModel model;

  /// A state the caller knows and the model cannot, as `SectionPage`'s.
  final StateKind? state;

  @override
  State<SuggestionsSection> createState() => _SuggestionsSectionState();
}

/// Opens one resolved suggestion's detail, live against [model]. Closing the
/// sheet invalidates any citation read and removes visible source text, even
/// when the section that opened it has unmounted in the meantime.
Future<void> showSuggestionDetail(
  BuildContext context,
  SuggestionsModel model,
  int id,
) async {
  try {
    await Sheet.showLive<void>(
      context,
      listenable: model,
      build: (context) {
        final current = _current(model, id);
        return Sheet(
          title: 'Suggestion',
          child: current == null
              ? const StateMessage.empty(
                  message: 'This suggestion is no longer in the list.',
                )
              : _ResolvedDetail(model: model, entry: current),
        );
      },
    );
  } finally {
    model.closeCitation();
  }
}

/// The current version of a resolved row in [model], when it is still there.
SuggestionEntry? _current(SuggestionsModel model, int id) {
  for (final candidate in model.resolved) {
    if (candidate.id == id) return candidate;
  }
  return null;
}

class _SuggestionsSectionState extends State<SuggestionsSection> {
  @override
  void initState() {
    super.initState();
    final model = widget.model;
    if (!model.loading) unawaited(model.load());
  }

  @override
  void didUpdateWidget(SuggestionsSection oldWidget) {
    super.didUpdateWidget(oldWidget);
    final model = widget.model;
    if (model != oldWidget.model) {
      // A new project/model is another scope: the previous scope's visible
      // content and decisions must not survive the switch.
      oldWidget.model.invalidate(clearDecisions: true);
      if (!model.loading) unawaited(model.load());
      return;
    }
    if (widget.state == StateKind.unauthorized &&
        oldWidget.state != StateKind.unauthorized) {
      model.invalidate(clearDecisions: true);
      return;
    }
    // Returning to the live state (a reconnect) refreshes the read.
    if (oldWidget.state != null && widget.state == null) {
      if (!model.loading) unawaited(model.load());
    }
  }

  Future<void> _edit(SuggestionEntry entry) async {
    final answer = await Sheet.show<(String, String)>(
      context,
      Sheet(
        title: 'Edit suggestion',
        child: _EditSheet(entry: entry),
      ),
    );
    if (answer == null || !mounted) return;
    await widget.model.edit(entry, lesson: answer.$1, kind: answer.$2);
  }

  Future<void> _openResolved(SuggestionEntry entry) =>
      showSuggestionDetail(context, widget.model, entry.id);

  @override
  Widget build(BuildContext context) {
    return AnimatedBuilder(
      animation: widget.model,
      builder: (context, _) => _body(context),
    );
  }

  Widget _body(BuildContext context) {
    final e = Ember.of(context);
    final model = widget.model;
    final pending = model.pending;
    final resolved = model.resolved;
    final retry = StateAction('Read the suggestions again', onTap: model.load);

    final Widget body;
    switch (widget.state) {
      case StateKind.loading:
        body = const StateMessage.loading(shape: LoadingShape.rows, lines: 3);
      case StateKind.empty:
        body = StateMessage.empty(
          message:
              'Nothing to review yet. A reflection queues its project '
              'lessons here.',
          action: retry,
        );
      case StateKind.error:
        body = StateMessage.error(
          message: model.error ?? 'The suggestions could not be read.',
          retry: retry,
        );
      case StateKind.unauthorized:
        body = const StateMessage.unauthorized();
      case StateKind.unavailable:
        body = StateMessage.unavailable(
          host: 'The daemon',
          lastSeen: 'a minute',
          action: retry,
        );
      case StateKind.planned:
        body = const StateMessage.planned(
          name: 'Suggestions',
          note: 'Not built yet',
        );
      case StateKind.stale:
        body = StateMessage.stale(age: 'now');
      case null:
        if (pending.isEmpty && resolved.isEmpty) {
          if (model.loading && !model.loaded) {
            body = const StateMessage.loading(
              shape: LoadingShape.rows,
              lines: 3,
            );
          } else if (model.error != null) {
            body = StateMessage.error(message: model.error!, retry: retry);
          } else {
            body = StateMessage.empty(
              message:
                  'Nothing to review yet. A reflection queues its project '
                  'lessons here.',
              action: retry,
            );
          }
        } else {
          body = _rows(context, pending, resolved);
        }
    }

    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Label('Suggestions', count: pending.length + resolved.length),
        if (widget.state == null && !model.fresh && !model.loading) ...[
          const SizedBox(height: Space.s8),
          StateMessage.stale(age: 'now'),
        ],
        const SizedBox(height: Space.s8),
        body,
        if (widget.state == null &&
            model.error != null &&
            (pending.isNotEmpty || resolved.isNotEmpty)) ...[
          const SizedBox(height: Space.s12),
          Text(model.error!, style: e.small.tint(e.err)),
        ],
      ],
    );
  }

  Widget _rows(
    BuildContext context,
    List<SuggestionEntry> pending,
    List<SuggestionEntry> resolved,
  ) {
    final e = Ember.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (pending.isNotEmpty) ...[
          Label('Pending', count: pending.length),
          const SizedBox(height: Space.s8),
          for (final entry in pending) ...[
            _pendingCard(context, entry),
            const SizedBox(height: Space.s12),
          ],
        ],
        if (resolved.isNotEmpty) ...[
          if (pending.isNotEmpty) const SizedBox(height: Space.s8),
          Label('Resolved', count: resolved.length),
          const SizedBox(height: Space.s8),
          for (final entry in resolved) ...[
            _resolvedRow(context, entry),
            const SizedBox(height: Space.s12),
          ],
        ],
        if (pending.isEmpty && resolved.isEmpty)
          Text('nothing to review', style: e.small.tint(e.muted)),
      ],
    );
  }

  Widget _pendingCard(BuildContext context, SuggestionEntry entry) {
    final e = Ember.of(context);
    final model = widget.model;
    final busy = model.busy;
    final unavailable = !entry.sourceAvailable;
    return AskCard(
      kind: AskKind.review,
      title: entry.lesson,
      body: '${entry.state} · ${entry.kind}',
      detail: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          _Fact(label: 'Original lesson', value: entry.originalLesson),
          if (unavailable) ...[
            const SizedBox(height: Space.s4),
            Text('source unavailable', style: e.small.tint(e.err)),
          ],
          _sources(context, entry),
        ],
      ),
      waiting: _age(entry.updatedAt),
      waitingSince: entry.updatedAt,
      actions: [
        AskAction(
          'Approve',
          primary: true,
          onTap: busy || unavailable ? null : () => model.approve(entry),
          note: unavailable
              ? 'Every cited source turn is unavailable; dismiss it instead'
              : null,
        ),
        AskAction('Edit', onTap: busy ? null : () => _edit(entry)),
        AskAction('Dismiss', onTap: busy ? null : () => model.dismiss(entry)),
      ],
    );
  }

  Widget _resolvedRow(BuildContext context, SuggestionEntry entry) {
    final e = Ember.of(context);
    final model = widget.model;
    final status = switch (entry.state) {
      'approved' => Status.ready,
      'covered' => Status.idle,
      'dismissed' => Status.idle,
      'undone' => Status.idle,
      _ => Status.idle,
    };
    final canUndo =
        entry.state == 'approved' &&
        model.fresh &&
        entry.memoryStatus == 'as_approved' &&
        !model.busy;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        ThreadRow(
          status: status,
          title: entry.lesson,
          kind: ThreadKind.workItem,
          onTap: () => _openResolved(entry),
        ),
        Padding(
          padding: const EdgeInsets.symmetric(horizontal: Space.s8),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(
                '${entry.state} · ${entry.kind}',
                style: e.small.tint(e.muted),
              ),
              if (entry.state == 'approved')
                Text(
                  model.fresh
                      ? _memoryStatus(entry.memoryStatus)
                      : 'Memory status not verified',
                  style: e.small.tint(
                    model.fresh && entry.memoryStatus == 'as_approved'
                        ? e.muted
                        : e.warn,
                  ),
                ),
              if (canUndo) ...[
                const SizedBox(height: Space.s8),
                Align(
                  alignment: Alignment.centerLeft,
                  child: Btn('Undo', onTap: () => model.undo(entry)),
                ),
              ],
            ],
          ),
        ),
      ],
    );
  }

  /// The cited turns and rationale of a pending suggestion, read-only: the
  /// original lesson, rationale and citations are immutable.
  Widget _sources(BuildContext context, SuggestionEntry entry) {
    final e = Ember.of(context);
    final sources = entry.sources ?? const <SuggestionSource>[];
    if (sources.isEmpty) return const SizedBox.shrink();
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        for (final source in sources) ...[
          const SizedBox(height: Space.s8),
          if ((source.sessionID ?? '').isNotEmpty ||
              (source.generation ?? '').isNotEmpty)
            Text(
              [
                source.sessionID ?? '',
                source.generation ?? '',
              ].where((part) => part.isNotEmpty).join(' · '),
              style: e.small.tint(e.muted),
            ),
          for (final citation
              in source.citations ?? const <SuggestionCitation>[])
            Text(
              '${citation.turn} · ${citation.accessible ? 'available' : 'missing'}',
              style: e.small.tint(e.muted),
            ),
          if ((source.rationale ?? '').isNotEmpty)
            Text(source.rationale!, style: e.small.tint(e.muted)),
        ],
      ],
    );
  }

  static String _age(String iso) {
    final at = DateTime.tryParse(iso);
    if (at == null) return 'just now';
    final diff = DateTime.now().toUtc().difference(at.toUtc());
    if (diff.inMinutes < 1) return 'just now';
    if (diff.inMinutes < 60) return '${diff.inMinutes}m';
    if (diff.inHours < 24) return '${diff.inHours}h';
    return '${diff.inDays}d';
  }
}

/// A resolved suggestion's detail: what was decided, the current state of
/// its linked project memory, and the recorded sources, each fetched on
/// demand and never cached.
class _ResolvedDetail extends StatelessWidget {
  const _ResolvedDetail({required this.model, required this.entry});

  final SuggestionsModel model;
  final SuggestionEntry entry;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final sources = entry.sources ?? const <SuggestionSource>[];
    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        _Fact(label: 'Original lesson', value: entry.originalLesson),
        _Fact(label: 'Reviewed lesson', value: entry.lesson),
        _Fact(label: 'Kind', value: entry.kind),
        _Fact(label: 'Resolution', value: _disposition(entry.state)),
        _Fact(label: 'Resolved', value: _resolvedAt(entry.resolvedAt)),
        if (entry.state == 'approved')
          _Fact(
            label: 'Project memory',
            value: model.fresh
                ? _memoryStatus(entry.memoryStatus)
                : "Couldn't verify",
          ),
        for (var s = 0; s < sources.length; s++)
          _resolvedSource(context, sources[s], s),
        const SizedBox(height: Space.s8),
        Text(
          'The rationale is a source summary, not proof.',
          style: e.small.tint(e.muted),
        ),
      ],
    );
  }

  Widget _resolvedSource(
    BuildContext context,
    SuggestionSource source,
    int sourceIndex,
  ) {
    final e = Ember.of(context);
    final citations = source.citations ?? const <SuggestionCitation>[];
    final verified = source.evidenceVerified ?? false;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        const SizedBox(height: Space.s12),
        if ((source.sessionID ?? '').isNotEmpty ||
            (source.generation ?? '').isNotEmpty)
          Text(
            [
              source.sessionID ?? '',
              source.generation ?? '',
            ].where((part) => part.isNotEmpty).join(' · '),
            style: e.small.tint(e.muted),
          ),
        if (verified && (source.rationale ?? '').isNotEmpty)
          _Fact(label: 'Rationale', value: source.rationale!),
        if (!verified && (source.rationale ?? '').isNotEmpty)
          Padding(
            padding: const EdgeInsets.only(bottom: Space.s8),
            child: Text(
              'Rationale unavailable until every cited turn is verified.',
              style: e.small.tint(e.muted),
            ),
          ),
        for (var c = 0; c < citations.length; c++)
          _citation(context, citations[c], sourceIndex, c),
      ],
    );
  }

  Widget _citation(
    BuildContext context,
    SuggestionCitation citation,
    int sourceIndex,
    int citationIndex,
  ) {
    final e = Ember.of(context);
    final active = model.citationActive(entry.id, sourceIndex, citationIndex);
    return Padding(
      padding: const EdgeInsets.only(bottom: Space.s4),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Wrap(
            spacing: Space.s8,
            runSpacing: Space.s4,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              Text(citation.turn, style: e.small.tint(e.muted)),
              Btn(
                'Open ${citation.turn}',
                onTap: () =>
                    model.openCitation(entry.id, sourceIndex, citationIndex),
              ),
              if (!citation.accessible)
                Text('Source unavailable', style: e.small.tint(e.err)),
            ],
          ),
          if (active) ...[
            const SizedBox(height: Space.s4),
            if (model.evidenceLoading)
              const StateMessage.loading(lines: 1)
            else if (model.evidenceError != null)
              Text(model.evidenceError!, style: e.small.tint(e.err))
            else if (model.evidence != null)
              _evidence(context, model.evidence!, citation.turn),
          ],
        ],
      ),
    );
  }

  Widget _evidence(
    BuildContext context,
    SuggestionEvidence evidence,
    String turn,
  ) {
    final e = Ember.of(context);
    if (!evidence.available || (evidence.text ?? '').isEmpty) {
      return Text('Source unavailable', style: e.small.tint(e.err));
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(
          [
            turn,
            if ((evidence.role ?? '').isNotEmpty) evidence.role!,
          ].join(' · '),
          style: e.small.tint(e.muted),
        ),
        const SizedBox(height: Space.s4),
        Text(evidence.text!, style: e.body),
      ],
    );
  }
}

/// One labelled fact of a read-only detail.
class _Fact extends StatelessWidget {
  const _Fact({required this.label, required this.value});

  final String label;
  final String value;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Padding(
      padding: const EdgeInsets.only(bottom: Space.s8),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(label, style: e.small.tint(e.muted)),
          const SizedBox(height: Space.s2),
          Text(value, style: e.body),
        ],
      ),
    );
  }
}

/// Editing a pending suggestion: the lesson text and the kind, with the
/// original lesson, rationale and cited turns read-only.
class _EditSheet extends StatefulWidget {
  const _EditSheet({required this.entry});

  final SuggestionEntry entry;

  @override
  State<_EditSheet> createState() => _EditSheetState();
}

class _EditSheetState extends State<_EditSheet> {
  late final _lesson = TextEditingController(text: widget.entry.lesson);
  late String _kind = _kinds.contains(widget.entry.kind)
      ? widget.entry.kind
      : _kinds.first;

  @override
  void dispose() {
    _lesson.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final entry = widget.entry;
    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Field(label: 'Lesson', controller: _lesson),
        const SizedBox(height: Space.s16),
        Text('Kind', style: e.small.tint(e.muted)),
        const SizedBox(height: Space.s8),
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          children: [
            for (final kind in _kinds)
              Btn(
                kind,
                onTap: kind == _kind
                    ? null
                    : () => setState(() => _kind = kind),
              ),
          ],
        ),
        const SizedBox(height: Space.s20),
        _Fact(label: 'Original lesson', value: entry.originalLesson),
        for (final source in entry.sources ?? const <SuggestionSource>[]) ...[
          if ((source.rationale ?? '').isNotEmpty)
            _Fact(label: 'Rationale', value: source.rationale!),
          for (final citation
              in source.citations ?? const <SuggestionCitation>[])
            _Fact(label: 'Cited turn', value: citation.turn),
        ],
        if (!entry.sourceAvailable) ...[
          const SizedBox(height: Space.s8),
          Text('source unavailable', style: e.small.tint(e.err)),
        ],
        const SizedBox(height: Space.s16),
        Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            Btn.primary(
              'Save',
              onTap: () => Navigator.maybePop(context, (_lesson.text, _kind)),
            ),
            const SizedBox(width: Space.s8),
            Btn('Cancel', onTap: () => Navigator.maybePop(context)),
          ],
        ),
      ],
    );
  }
}
