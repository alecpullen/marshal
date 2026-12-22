import 'dart:async';

import '../../model/preferences_model.dart';
import '../kit/kit.dart';

/// The Preferences section of the Library Memory tab (ML-03): pending proposals,
/// active preferences and resolved history, separate from project memories.
///
/// A pending proposal is reviewed, edited, approved or dismissed. An active
/// preference is edited or forgotten. A resolved row is read-only, and a forgotten
/// tombstone keeps no wording say-so. Built from the kit and tokens only.
class PreferencesSection extends StatefulWidget {
  const PreferencesSection({super.key, required this.model, this.state});

  final PreferencesModel model;
  final StateKind? state;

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
        child: _EditSheet(entry: entry),
      ),
    );
    if (answer == null || !mounted) return;
    await widget.model.edit(entry, answer);
  }

  @override
  Widget build(BuildContext context) {
    return AnimatedBuilder(
      animation: widget.model,
      builder: (context, _) => _body(context),
    );
  }

  Widget _body(BuildContext context) {
    final model = widget.model;
    final pending = model.pending;
    final active = model.active;
    final resolved = model.resolved;
    final retry = StateAction('Read the preferences again', onTap: model.load);

    final Widget body;
    switch (widget.state) {
      case StateKind.loading:
        body = const StateMessage.loading(lines: 3);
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
        if (model.unavailable != null) {
          body = StateMessage.unavailable(
            host: 'The host ledger',
            lastSeen: 'a minute',
            action: retry,
          );
        } else if (pending.isEmpty && active.isEmpty && resolved.isEmpty) {
          if (model.loading && !model.loaded) {
            body = const StateMessage.loading(lines: 3);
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
        } else {
          body = _groups(context, pending, active, resolved);
        }
    }

    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Label(
          'Preferences',
          count: pending.length + active.length + resolved.length,
        ),
        const SizedBox(height: Space.s8),
        body,
        if (widget.state == null &&
            model.error != null &&
            (pending.isNotEmpty ||
                active.isNotEmpty ||
                resolved.isNotEmpty)) ...[
          const SizedBox(height: Space.s12),
          Text(
            model.error!,
            style: Ember.of(context).small.tint(Ember.of(context).err),
          ),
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
    final busy = model.busy;
    final unavailable = _unavailable(entry);
    return AskCard(
      kind: AskKind.review,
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
          onTap: busy || unavailable
              ? null
              : () => model.approve(entry, entry.text),
          note: unavailable
              ? 'Every cited source turn is unavailable; dismiss it instead'
              : null,
        ),
        AskAction('Dismiss', onTap: busy ? null : () => model.dismiss(entry)),
        AskAction('Edit', onTap: busy ? null : () => _edit(entry)),
      ],
    );
  }

  Widget _activeCard(BuildContext context, PreferenceEntry entry) {
    final model = widget.model;
    final busy = model.busy;
    final manual = entry.origin == 'manual';
    return AskCard(
      kind: AskKind.review,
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
          onTap: busy ? null : () => _edit(entry),
        ),
        AskAction('Forget', onTap: busy ? null : () => model.forget(entry)),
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
          for (final citation
              in source.citations ?? const <PreferenceCitation>[])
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

class _EditSheet extends StatefulWidget {
  const _EditSheet({required this.entry});

  final PreferenceEntry entry;

  @override
  State<_EditSheet> createState() => _EditSheetState();
}

class _EditSheetState extends State<_EditSheet> {
  late final _text = TextEditingController(text: widget.entry.text);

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
