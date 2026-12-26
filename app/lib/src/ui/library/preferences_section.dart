import 'dart:async';

import '../../model/preferences_model.dart';
import '../../model/suggestions_model.dart';
import '../kit/kit.dart';

/// The Preferences section of the Library Memory tab (ML-03): pending proposals,
/// active preferences and resolved history, separate from project memories.
///
/// A pending proposal is reviewed, edited, approved or dismissed. An active
/// preference is edited or forgotten. A resolved row is read-only, and a forgotten
/// tombstone keeps no wording say-so. A manual preference is written here, and an
/// ML-02 suggestion is converted here into a separate pending proposal. Built
/// from the kit and tokens only.
class PreferencesSection extends StatefulWidget {
  const PreferencesSection({
    super.key,
    required this.model,
    this.state,
    this.suggestions,
  });

  final PreferencesModel model;
  final StateKind? state;

  /// The project's ML-02 suggestions: a pending one can be converted into a
  /// separate pending preference proposal. Null leaves the control out.
  final SuggestionsModel? suggestions;

  @override
  State<PreferencesSection> createState() => _PreferencesSectionState();
}

class _PreferencesSectionState extends State<PreferencesSection> {
  @override
  void initState() {
    super.initState();
    final model = widget.model;
    if (!model.loaded && !model.loading) unawaited(model.load());
  }

  Future<void> _edit(PreferenceEntry entry) async {
    final answer = await Sheet.show<String>(
      context,
      Sheet(
        title: 'Edit preference',
        child: _PreferenceSheet(text: entry.text),
      ),
    );
    if (answer == null || !mounted) return;
    await widget.model.edit(entry, answer);
  }

  /// Writes a new manual preference: the person's own wording, active at once,
  /// with no model call and no fabricated evidence.
  Future<void> _create() async {
    final answer = await Sheet.show<String>(
      context,
      Sheet(
        title: 'Write a preference',
        child: const _PreferenceSheet(text: ''),
      ),
    );
    if (answer == null || !mounted) return;
    final text = answer.trim();
    if (text.isEmpty) return;
    await widget.model.create(text);
  }

  /// Converts one pending ML-02 suggestion into a separate pending preference
  /// proposal. The suggestion itself is left unchanged.
  Future<void> _convert() async {
    final suggestions = widget.suggestions;
    if (suggestions == null) return;
    final pending = suggestions.pending;
    if (pending.isEmpty) return;
    final chosen = await Sheet.show<int>(
      context,
      Sheet(
        title: 'Convert a suggestion',
        actions: [Btn('Cancel', onTap: () => Navigator.maybePop(context))],
        child: Rows([
          for (final suggestion in pending)
            RowItem(
              name: suggestion.lesson,
              description: 'Propose it as a personal preference',
              value: 'Convert',
              onTap: () => Navigator.maybePop(context, suggestion.id),
            ),
        ]),
      ),
    );
    if (chosen == null || !mounted) return;
    await widget.model.convert(chosen);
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
    final active = model.active;
    final resolved = model.resolved;
    final anyEntries =
        pending.isNotEmpty || active.isNotEmpty || resolved.isNotEmpty;
    // A stale revision or a busy write disables every control: an action is
    // never sent against a version the ledger no longer holds.
    final blocked = model.busy || model.stale;
    final blockedReason = model.stale
        ? 'Read the list again first'
        : model.busy
        ? 'A change is still being saved'
        : null;
    final retry = StateAction('Read the preferences again', onTap: model.load);
    final suggestions = widget.suggestions;
    final canConvert = suggestions?.pending.isNotEmpty ?? false;

    final Widget body;
    switch (widget.state) {
      case StateKind.loading:
        body = const StateMessage.loading(shape: LoadingShape.rows, lines: 3);
      case StateKind.empty:
        body = StateMessage.empty(
          message:
              'No personal preferences yet. Confirm a reflection proposal, '
              'convert a project suggestion, or write one yourself.',
          action: retry,
        );
      case StateKind.error:
        body = StateMessage.error(
          message: model.error ?? 'The preferences could not be read.',
          retry: retry,
        );
      case StateKind.unauthorized:
        body = const StateMessage.unauthorized();
      case StateKind.unavailable:
        body = StateMessage.unavailable(
          host: 'The host ledger',
          lastSeen: 'a minute',
          action: retry,
        );
      case StateKind.planned:
        body = const StateMessage.planned(
          name: 'Preferences',
          note: 'Not built yet',
        );
      case StateKind.stale:
        body = StateMessage.stale(age: 'a minute');
      case null:
        if (anyEntries) {
          // A reconciliation failure still returns the entries it read: they
          // are shown with the bridge's own sentence, never hidden behind
          // a generic message.
          body = Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              _groups(context, pending, active, resolved),
              if (model.unavailable != null) ...[
                const SizedBox(height: Space.s12),
                StateMessage.unreadable(
                  what: 'The full preference list',
                  reason: model.unavailable!,
                ),
              ],
            ],
          );
        } else if (model.unavailable != null) {
          body = StateMessage.unreadable(
            what: 'The preference ledger',
            reason: model.unavailable!,
            action: retry,
          );
        } else if (model.loading && !model.loaded) {
          body = const StateMessage.loading(shape: LoadingShape.rows, lines: 3);
        } else if (model.error != null) {
          body = StateMessage.error(message: model.error!, retry: retry);
        } else {
          body = StateMessage.empty(
            message:
                'No personal preferences yet. Confirm a reflection '
                'proposal, convert a project suggestion, or write one '
                'yourself.',
            action: retry,
          );
        }
    }

    final convertControl = suggestions == null
        ? const SizedBox.shrink()
        : Btn(
            'Convert a suggestion',
            onTap: canConvert && !blocked ? _convert : null,
            reason: canConvert
                ? blockedReason
                : 'No project suggestion is waiting to be converted',
          );

    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Label(
          'Preferences',
          count: pending.length + active.length + resolved.length,
        ),
        const SizedBox(height: Space.s8),
        body,
        const SizedBox(height: Space.s12),
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          children: [
            Btn(
              'Write a preference',
              onTap: blocked ? null : _create,
              reason: blockedReason,
            ),
            convertControl,
          ],
        ),
        if (widget.state == null && model.stale) ...[
          const SizedBox(height: Space.s12),
          StateMessage.stale(
            age: 'just now',
            detail:
                'A preference changed since it was read. '
                'Read the list again before acting.',
          ),
        ],
        if (widget.state == null && model.error != null && anyEntries) ...[
          const SizedBox(height: Space.s12),
          Text(model.error!, style: e.small.tint(e.err)),
        ],
      ],
    );
  }

  Widget _groups(
    BuildContext context,
    List<PreferenceEntry> pending,
    List<PreferenceEntry> active,
    List<PreferenceEntry> resolved,
  ) {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (pending.isNotEmpty) ...[
          Label('Pending proposals', count: pending.length),
          const SizedBox(height: Space.s8),
          for (final entry in pending) ...[
            _pendingCard(context, entry),
            const SizedBox(height: Space.s12),
          ],
        ],
        if (active.isNotEmpty) ...[
          if (pending.isNotEmpty) const SizedBox(height: Space.s8),
          Label('Active preferences', count: active.length),
          const SizedBox(height: Space.s8),
          for (final entry in active) ...[
            _activeCard(context, entry),
            const SizedBox(height: Space.s12),
          ],
        ],
        if (resolved.isNotEmpty) ...[
          if (pending.isNotEmpty || active.isNotEmpty)
            const SizedBox(height: Space.s8),
          Label('Resolved history', count: resolved.length),
          const SizedBox(height: Space.s8),
          for (final entry in resolved) ...[
            _resolvedRow(entry),
            const SizedBox(height: Space.s12),
          ],
        ],
      ],
    );
  }

  bool _unavailable(PreferenceEntry entry) {
    if (entry.origin != 'reflection') return false;
    final citations = [
      for (final source in entry.sources ?? const <PreferenceSource>[])
        ...?source.citations,
    ];
    return citations.isNotEmpty && citations.every((c) => !c.accessible);
  }

  Widget _pendingCard(BuildContext context, PreferenceEntry entry) {
    final model = widget.model;
    // A stale revision or a busy write disables every control: an action is
    // never sent against a version the ledger no longer holds.
    final blocked = model.busy || model.stale;
    final blockedReason = model.stale
        ? 'Read the list again first'
        : model.busy
        ? 'A change is still being saved'
        : null;
    final unavailable = _unavailable(entry);
    return AskCard(
      kind: AskKind.preference,
      title: entry.text,
      body: 'pending · tentative',
      detail: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          if ((entry.rationale ?? '').isNotEmpty)
            Text(entry.rationale!, style: Ember.of(context).body),
          if (unavailable) ...[
            const SizedBox(height: Space.s4),
            Text(
              'source unavailable',
              style: Ember.of(context).small.tint(Ember.of(context).err),
            ),
          ],
          _sources(entry),
        ],
      ),
      waiting: _age(entry.createdAt),
      waitingSince: entry.createdAt,
      actions: [
        AskAction(
          'Approve',
          primary: true,
          onTap: blocked || unavailable
              ? null
              : () => model.approve(entry, entry.text),
          note: unavailable
              ? 'Every cited source turn is unavailable; dismiss it instead'
              : blockedReason,
        ),
        AskAction(
          'Dismiss',
          onTap: blocked ? null : () => model.dismiss(entry),
          note: blockedReason,
        ),
        AskAction(
          'Edit',
          onTap: blocked ? null : () => _edit(entry),
          note: blockedReason,
        ),
      ],
    );
  }

  Widget _activeCard(BuildContext context, PreferenceEntry entry) {
    final model = widget.model;
    final blocked = model.busy || model.stale;
    final blockedReason = model.stale
        ? 'Read the list again first'
        : model.busy
        ? 'A change is still being saved'
        : null;
    final manual = entry.origin == 'manual';
    return AskCard(
      kind: AskKind.preference,
      title: entry.text,
      body: 'active · ${manual ? 'author: you' : 'confirmed'}',
      detail: manual
          ? null
          : Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                if ((entry.rationale ?? '').isNotEmpty)
                  Text(entry.rationale!, style: Ember.of(context).body),
                _sources(entry),
              ],
            ),
      waiting: _age(entry.updatedAt),
      waitingSince: entry.updatedAt,
      actions: [
        AskAction(
          'Edit',
          primary: true,
          onTap: blocked ? null : () => _edit(entry),
          note: blockedReason,
        ),
        AskAction(
          'Forget',
          onTap: blocked ? null : () => model.forget(entry),
          note: blockedReason,
        ),
      ],
    );
  }

  Widget _resolvedRow(PreferenceEntry entry) {
    if (entry.state == 'forgotten') {
      return ThreadRow(
        status: Status.idle,
        title: 'forgotten · no wording kept',
        kind: ThreadKind.workItem,
      );
    }
    return ThreadRow(
      status: Status.idle,
      title: '${entry.state} · ${entry.text}',
      kind: ThreadKind.workItem,
    );
  }

  Widget _sources(PreferenceEntry entry) {
    final e = Ember.of(context);
    final sources = entry.sources ?? const <PreferenceSource>[];
    if (sources.isEmpty) return const SizedBox.shrink();
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        for (final source in sources) ...[
          const SizedBox(height: Space.s8),
          // The rationale is the card's own: the ledger sets both from the
          // same text, so rendering it here as well would show it twice.
          for (final citation
              in source.citations ?? const <PreferenceCitation>[])
            Text(
              '${citation.turn} · ${citation.accessible ? 'available' : 'missing'}',
              style: e.small.tint(e.muted),
            ),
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

class _PreferenceSheet extends StatefulWidget {
  const _PreferenceSheet({required this.text});

  final String text;

  @override
  State<_PreferenceSheet> createState() => _PreferenceSheetState();
}

class _PreferenceSheetState extends State<_PreferenceSheet> {
  late final _text = TextEditingController(text: widget.text);

  @override
  void dispose() {
    _text.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Field(
          label: 'Preference',
          controller: _text,
          autofocus: true,
          onSubmitted: (value) => Navigator.maybePop(context, value.trim()),
        ),
        const SizedBox(height: Space.s8),
        Text(
          'Active preferences apply across projects on this host as '
          'low-priority defaults, never as permissions.',
          style: Ember.of(context).small.tint(Ember.of(context).muted),
        ),
        const SizedBox(height: Space.s12),
        Row(
          children: [
            Btn.primary(
              'Save',
              onTap: () => Navigator.maybePop(context, _text.text.trim()),
            ),
            const SizedBox(width: Space.s8),
            Btn('Cancel', onTap: () => Navigator.maybePop(context)),
          ],
        ),
      ],
    );
  }
}
