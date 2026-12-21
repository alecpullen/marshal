import '../../model/fleet_store.dart' show describeFailure;
import '../../model/library_model.dart';
import '../automations/confirm_action.dart';
import '../kit/kit.dart';
import '../sections/section_page.dart';

/// The Learn tab of Library: the session's /learn drafts — evidence-linked
/// project skill proposals — each reviewed with its kind, type, purpose,
/// rationale, cited turns and files (with their availability and staleness),
/// content or diff, destination and shadowing preview, and the edit, apply
/// (confirming the displayed content and destination and acknowledging stale
/// sources), dismiss and revert actions, plus the manual path that makes no
/// model call.
class LearnTab extends StatelessWidget {
  const LearnTab({super.key, required this.model, this.state});

  final LearnModel model;
  final StateKind? state;

  @override
  Widget build(BuildContext context) {
    return SectionPage<SkillDraft>(
      title: 'Learn',
      subtitle: 'Project skill drafts proposed from this session',
      model: model,
      state: state,
      readOnly: true,
      createLabel: 'Create from template',
      blank: LearnModel.blank,
      detailTitle: (draft) =>
          draft.id == 0 ? 'Create from template' : 'Draft ${draft.id}',
      emptyMessage:
          'A draft Marshal proposes from this session appears here for '
          'review. Nothing is written until you apply it.',
      row: (draft, onTap) => RowItem(
        name: draft.kind == 'new' ? 'New skill' : 'Refinement',
        description: draft.purpose ?? '',
        value: _summary(draft),
        onTap: onTap,
      ),
      detail: (context, draft) => draft.id == 0
          ? _Manual(model: model)
          : _Draft(model: model, draft: draft),
    );
  }
}

String _summary(SkillDraft draft) {
  final parts = <String>[draft.status, draft.typeLabel ?? 'Uncategorized'];
  if (draft.stale ?? false) parts.add('stale');
  if (draft.sourceUnavailable ?? false) parts.add('source unavailable');
  final shadow = draft.shadowing;
  if (shadow != null && shadow.isNotEmpty) parts.add('shadows: $shadow');
  return parts.join(' · ');
}

/// One reviewed draft: its evidence, stale warning, content or diff,
/// destination and shadowing preview, and its lifecycle actions.
class _Draft extends StatefulWidget {
  const _Draft({required this.model, required this.draft});

  final LearnModel model;
  final SkillDraft draft;

  @override
  State<_Draft> createState() => _DraftState();
}

class _DraftState extends State<_Draft> {
  late final _content = TextEditingController(text: widget.draft.content ?? '');
  late String _type = widget.draft.type ?? '';
  var _confirming = false;
  var _busy = false;
  String? _error;

  @override
  void dispose() {
    _content.dispose();
    super.dispose();
  }

  Future<void> _run(Future<void> Function() action) async {
    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      await action();
    } catch (error) {
      if (!mounted) return;
      setState(() {
        _busy = false;
        _error = describeFailure(error);
      });
      return;
    }
    if (!mounted) return;
    setState(() => _busy = false);
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final draft = widget.draft;
    final pending = draft.status == 'pending';
    final stale = draft.stale ?? false;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        _Fact(
          label: 'Kind',
          value: draft.kind == 'new'
              ? 'New project skill'
              : 'Refinement of ${draft.targetSource ?? 'a project skill'}',
        ),
        _Fact(label: 'Type', value: draft.typeLabel ?? 'Uncategorized'),
        if ((draft.purpose ?? '').isNotEmpty)
          _Fact(label: 'Purpose', value: draft.purpose!),
        if ((draft.rationale ?? '').isNotEmpty)
          _Fact(label: 'Rationale', value: draft.rationale!),
        for (final turn in draft.turns ?? const <SkillDraftCitation>[])
          _Fact(
            label: 'Turn ${turn.ref ?? ''}',
            value: (turn.available ?? true)
                ? (turn.text ?? '')
                : 'This source turn is no longer available.',
          ),
        for (final file in draft.files ?? const <SkillDraftCitation>[])
          _Fact(
            label: file.path ?? '',
            value:
                'lines ${file.startLine ?? 1}-${file.endLine ?? 1}'
                '${(file.stale ?? false) ? ' · changed since it was captured' : ''}',
          ),
        if (stale)
          Text(
            'Stale evidence: '
            '${draft.staleReason ?? 'a cited source changed since it was captured'}'
            ' — inspect the final content and confirm it before applying.',
            style: e.small.tint(e.warn),
          ),
        if ((draft.targetPath ?? '').isNotEmpty)
          _Fact(label: 'Destination', value: draft.targetPath!),
        if ((draft.shadowing ?? '').isNotEmpty)
          _Fact(label: 'Shadowing', value: draft.shadowing!),
        if ((draft.content ?? '').isNotEmpty) ...[
          const SizedBox(height: Space.s12),
          Text('Content or diff', style: e.small.tint(e.muted)),
          const SizedBox(height: Space.s4),
          Text(draft.content!, style: e.body),
        ],
        if ((draft.error ?? '').isNotEmpty) ...[
          const SizedBox(height: Space.s12),
          Text(draft.error!, style: e.small.tint(e.err)),
        ],
        if (_error != null) ...[
          const SizedBox(height: Space.s12),
          Text(_error!, style: e.small.tint(e.err)),
        ],
        const SizedBox(height: Space.s16),
        if (pending) ...[
          Field.multiline(label: 'Content or diff', controller: _content),
          const SizedBox(height: Space.s8),
          Wrap(
            spacing: Space.s8,
            runSpacing: Space.s8,
            children: [
              for (final entry in skillTypeLabels.entries)
                Btn(
                  entry.value,
                  onTap: _busy ? null : () => setState(() => _type = entry.key),
                ),
              Btn(
                _busy ? 'Saving' : 'Save edit',
                onTap: _busy
                    ? null
                    : () => _run(
                        () => widget.model.saveEdit(
                          draft,
                          content: _content.text,
                          type: _type,
                        ),
                      ),
              ),
            ],
          ),
          const SizedBox(height: Space.s12),
          if (_confirming)
            ConfirmAction(
              question:
                  'Apply this draft to ${draft.targetPath ?? 'the project skill store'}?',
              loss: stale
                  ? 'The cited sources changed since they were captured: you '
                        'are confirming the displayed content and destination.'
                  : 'It writes the displayed content and destination into '
                        'the trusted project skill store.',
              confirmLabel: 'Apply it',
              onConfirm: () => _run(() => widget.model.apply(draft)),
              onCancel: () => setState(() => _confirming = false),
            )
          else
            Wrap(
              spacing: Space.s8,
              runSpacing: Space.s8,
              children: [
                Btn.primary(
                  _busy ? 'Applying' : 'Apply',
                  onTap: _busy
                      ? null
                      : () => setState(() => _confirming = true),
                ),
                Btn(
                  'Dismiss',
                  onTap: _busy
                      ? null
                      : () => _run(() => widget.model.dismiss(draft)),
                ),
              ],
            ),
        ],
        if (draft.status == 'applied' && (draft.canRevert ?? false))
          Align(
            alignment: Alignment.centerLeft,
            child: Btn(
              'Revert this draft',
              onTap: _busy
                  ? null
                  : () => _run(() => widget.model.revert(draft)),
            ),
          ),
      ],
    );
  }
}

/// The manual path: create one pending project skill draft from a named
/// template, with no model call.
class _Manual extends StatefulWidget {
  const _Manual({required this.model});

  final LearnModel model;

  @override
  State<_Manual> createState() => _ManualState();
}

class _ManualState extends State<_Manual> {
  final _template = TextEditingController(text: 'workflow');
  var _busy = false;
  String? _error;

  @override
  void dispose() {
    _template.dispose();
    super.dispose();
  }

  Future<void> _create() async {
    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      await widget.model.createFromTemplate(_template.text.trim());
    } catch (error) {
      if (!mounted) return;
      setState(() {
        _busy = false;
        _error = describeFailure(error);
      });
      return;
    }
    if (!mounted) return;
    setState(() => _busy = false);
    Navigator.of(context).maybePop();
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Text(
          'The manual path makes no model call: name a template and Marshal '
          'creates one pending project skill draft for you to edit.',
          style: e.small.tint(e.muted),
        ),
        const SizedBox(height: Space.s16),
        Field(label: 'Template', controller: _template, hint: 'workflow'),
        const SizedBox(height: Space.s12),
        Align(
          alignment: Alignment.centerLeft,
          child: Btn(
            _busy ? 'Creating' : 'Create',
            onTap: _busy ? null : _create,
          ),
        ),
        if (_error != null) ...[
          const SizedBox(height: Space.s12),
          Text(_error!, style: e.small.tint(e.err)),
        ],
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
