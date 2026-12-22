import 'dart:async';

import '../../model/suggestions_model.dart';
import '../kit/kit.dart';

/// The kinds a reviewer may choose, in the order they cycle (ML-02).
const _kinds = ['fact', 'architecture', 'decision'];

/// The Suggestions section of the Library Memory tab (ML-02): pending
/// suggestions to review, separate from resolved history. A pending
/// suggestion can be edited, approved or dismissed; an approved one can be
/// undone while its linked memory is unchanged. A resolved row is readable
/// and carries no automatic action.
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

class _SuggestionsSectionState extends State<SuggestionsSection> {
  @override
  void initState() {
    super.initState();
    final model = widget.model;
    if (!model.loaded && !model.loading) unawaited(model.load());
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
        body = const StateMessage.loading(lines: 3);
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
        body = StateMessage.stale(age: 'a minute');
      case null:
        if (pending.isEmpty && resolved.isEmpty) {
          if (model.loading && !model.loaded) {
            body = const StateMessage.loading(lines: 3);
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
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        ThreadRow(
          status: status,
          title: entry.lesson,
          kind: ThreadKind.workItem,
        ),
        Padding(
          padding: const EdgeInsets.symmetric(horizontal: Space.s8),
          child: Text(
            '${entry.state} · ${entry.kind}',
            style: e.small.tint(e.muted),
          ),
        ),
        if (entry.state == 'approved') ...[
          const SizedBox(height: Space.s8),
          Align(
            alignment: Alignment.centerLeft,
            child: Btn(
              'Undo',
              onTap: model.busy ? null : () => model.undo(entry),
            ),
          ),
        ],
      ],
    );
  }

  /// The cited turns and rationale of a suggestion, read-only: the original
  /// lesson, rationale and citations are immutable.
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
