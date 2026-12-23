import 'dart:async';

import '../../model/marshal_model.dart';
import '../../model/marshal_reference.dart';
import '../kit/kit.dart';

/// What one attached reference looks like in a composer (supervisor design
/// D3): visible removable chips, the exact block a send will carry, and the
/// one control that opens the picker.
///
/// It draws only what it is given and posts nothing itself: a removal and a
/// pick are the callbacks the screen wired. The preview is the same bounded
/// plain-text block the send calls, so what a person reads is exactly what is
/// sent.
class ReferenceSlot extends StatelessWidget {
  const ReferenceSlot({
    super.key,
    required this.references,
    this.preview = '',
    this.onRemove,
    this.onPick,
    this.failure,
  });

  final List<MarshalReference> references;

  /// The bounded plain-text reference block the next send carries.
  final String preview;

  final void Function(MarshalReference reference)? onRemove;

  /// Opens the picker. Null draws no attach control.
  final VoidCallback? onPick;

  /// Why the last pick could not be attached, in words.
  final String? failure;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final trimmed = preview.trim();
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (references.isNotEmpty) ...[
          Wrap(
            spacing: Space.s8,
            runSpacing: Space.s6,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              for (final reference in references)
                Row(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    ConstrainedBox(
                      constraints: const BoxConstraints(
                        maxWidth: Layout.sidebar,
                      ),
                      child: Pill(
                        reference.label,
                        tooltip: reference.description,
                        mono: true,
                      ),
                    ),
                    if (onRemove != null)
                      IconBtn(
                        Glyphs.xmark_circle_fill,
                        tooltip: 'Remove ${reference.label}',
                        onTap: () => onRemove!(reference),
                      ),
                  ],
                ),
            ],
          ),
          const SizedBox(height: Space.s6),
        ],
        if (trimmed.isNotEmpty) ...[
          Text('Sent with the next message:', style: e.small.tint(e.muted)),
          const SizedBox(height: Space.s4),
          Text(trimmed, style: e.small.tint(e.muted)),
          const SizedBox(height: Space.s6),
        ],
        if (failure != null) ...[
          Text(failure!, style: e.small.tint(e.err)),
          const SizedBox(height: Space.s6),
        ],
        if (onPick != null)
          Align(
            alignment: Alignment.centerLeft,
            child: Btn('Attach a reference', icon: Glyphs.plus, onTap: onPick),
          ),
      ],
    );
  }
}

/// The picker of references already authorized on this conversation's host
/// (supervisor design D3).
///
/// It searches only the candidates it is given — resources the screen already
/// read through an authorized source — and never fetches, grants or widens a
/// task's scope. Choosing one returns it without sending anything; Cancel and
/// Back return nothing and leave the draft exactly as it was.
class ReferencePicker extends StatefulWidget {
  const ReferencePicker({super.key, required this.candidates});

  final List<MarshalReference> candidates;

  @override
  State<ReferencePicker> createState() => _ReferencePickerState();
}

class _ReferencePickerState extends State<ReferencePicker> {
  final _search = TextEditingController();
  String _query = '';

  @override
  void dispose() {
    _search.dispose();
    super.dispose();
  }

  List<MarshalReference> get _shown {
    final query = _query.trim().toLowerCase();
    if (query.isEmpty) return widget.candidates;
    return [
      for (final reference in widget.candidates)
        if (reference.label.toLowerCase().contains(query) ||
            reference.description.toLowerCase().contains(query) ||
            reference.resourceId.toLowerCase().contains(query))
          reference,
    ];
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final shown = _shown;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Field.search(
          controller: _search,
          hint: 'Search the references you can read',
          onChanged: (value) => setState(() => _query = value),
        ),
        const SizedBox(height: Space.s12),
        if (shown.isEmpty)
          Text(
            widget.candidates.isEmpty
                ? 'No authorized reference is offered here.'
                : 'No reference matches.',
            style: e.small.tint(e.muted),
          )
        else
          Rows([
            for (final reference in shown)
              RowItem(
                name: reference.label,
                description: reference.description,
                value: reference.kindWords,
                onTap: () => Navigator.of(context).maybePop(reference),
              ),
          ]),
        const SizedBox(height: Space.s12),
        Align(
          alignment: Alignment.centerLeft,
          child: Btn('Cancel', onTap: () => Navigator.of(context).maybePop()),
        ),
      ],
    );
  }
}

/// Opens the reference picker and returns what the person chose, or null on
/// Cancel and Back.
Future<MarshalReference?> showReferencePicker(
  BuildContext context, {
  required List<MarshalReference> candidates,
}) => Sheet.show<MarshalReference>(
  context,
  Sheet(
    title: 'Attach a reference',
    child: ReferencePicker(candidates: candidates),
  ),
);

/// The reference slot over a Marshal conversation's model: the chips of the
/// open task or draft, the preview of the block it will send and the picker
/// of the references the conversation may already name.
///
/// Attaching sends nothing: it stores a chip only. A target outside the
/// conversation's scope is refused and the previous draft is left as it was.
class MarshalReferenceBar extends StatefulWidget {
  const MarshalReferenceBar({super.key, required this.model, this.more});

  final MarshalModel model;

  /// Further already-authorized references the screen read from other sources:
  /// the host's pending intake submissions and the pull requests' checks
  /// (supervisor design D3). The picker still offers only what the
  /// conversation's scope already allows; null offers only the model's own.
  final List<MarshalReference> Function()? more;

  @override
  State<MarshalReferenceBar> createState() => _MarshalReferenceBarState();
}

class _MarshalReferenceBarState extends State<MarshalReferenceBar> {
  String? _failure;

  Future<void> _pick() async {
    final failure = await attachMarshalReference(
      context,
      model: widget.model,
      more: widget.more,
    );
    if (mounted) setState(() => _failure = failure);
  }

  @override
  Widget build(BuildContext context) {
    final model = widget.model;
    return ReferenceSlot(
      references: model.references,
      preview: model.referencePreview,
      failure: _failure,
      onRemove: (reference) {
        model.removeReference(reference);
        if (_failure != null) setState(() => _failure = null);
      },
      onPick: () => unawaited(_pick()),
    );
  }
}

/// The already authorized references this conversation may name, read from
/// the host's own catalogue when it was not read yet: the host-qualified
/// projects the catalogue offers, the serving host, the worker/session
/// links of the open task's assignments, and any further references the
/// screen already read — the host's pending intake submissions and the
/// pull requests' checks (supervisor design D3). Only the references the
/// current scope already allows are offered, and each typed identity is
/// offered once.
///
/// Items and pull requests arrive from the Floor's *Ask Marshal* and from
/// *Discuss with Marshal*.
Future<List<MarshalReference>> _candidates(
  MarshalModel model,
  List<MarshalReference> Function()? more,
) async {
  if (model.offersTargets &&
      model.availableTargets.isEmpty &&
      !model.readingTargets) {
    await model.readTargets();
  }
  final candidates = <MarshalReference>[
    for (final target in model.availableTargets)
      MarshalReference(
        kind: MarshalReferenceKind.project,
        host: target.host.trim().isEmpty ? model.host : target.host,
        projectId: target.projectId,
        resourceId: target.projectId,
        name: target.name,
      ),
    if (model.host.trim().isNotEmpty)
      MarshalReference(
        kind: MarshalReferenceKind.host,
        host: model.host.trim(),
        // The host is the identity; an empty resource id keeps the host
        // from repeating itself in the block line.
        resourceId: '',
      ),
    for (final row in model.assignments)
      if (row.threadId != null && row.threadId!.trim().isNotEmpty)
        MarshalReference(
          kind: MarshalReferenceKind.workerSession,
          host: row.host.trim().isEmpty ? model.host : row.host.trim(),
          projectId: row.projectId,
          resourceId: row.threadId!.trim(),
        ),
    ...?more?.call(),
  ];
  final offered = <String>{};
  return [
    for (final candidate in candidates)
      if (model.allowsReference(candidate) && offered.add(candidate.key))
        candidate,
  ];
}

/// Offers what this conversation may name and attaches what is chosen. It
/// answers why a choice could not be attached, or null.
Future<String?> attachMarshalReference(
  BuildContext context, {
  required MarshalModel model,
  List<MarshalReference> Function()? more,
}) async {
  final candidates = await _candidates(model, more);
  if (!context.mounted) return null;
  final chosen = await showReferencePicker(context, candidates: candidates);
  if (chosen == null) return null;
  return model.attachReference(chosen)
      ? null
      : 'That reference is outside what Marshal can see here.';
}
