import '../kit/kit.dart';

/// The label every reason's field carries: one spelling for the acceptance of
/// open findings and for the adoption of a pull request's head.
const reasonLabel = 'Reason';

/// The one shape a command that needs the person's reason is asked in: what
/// sending it does, the reason's field, and the one primary action, drawn
/// disabled with its reason until there are words (design-system.md §7, §9).
///
/// It answers the reason, trimmed, or null when the person closed it without
/// sending. A reason typed before is offered again, which is what lets a
/// refusal by the bridge cost the person no retyping.
class ReasonSheet extends StatefulWidget {
  const ReasonSheet({
    super.key,
    required this.intro,
    required this.hint,
    required this.primary,
    this.required,
    this.blocked,
    this.detail,
    this.reason = '',
  });

  /// What sending the command does, in the person's words.
  final String intro;

  /// What the reason is for: the field's hint.
  final String hint;

  /// The one primary action's label.
  final String primary;

  /// Why the primary is drawn disabled while there are no words, or null when
  /// the reason is optional.
  ///
  /// A discard takes a reason it does not need (factory-authoring 1 §4.3), so
  /// the same shape answers an empty one rather than refusing it: the primary
  /// is never disabled and an empty reason is sent.
  final String? required;

  /// Why the command cannot be sent at all, whatever the person types, or null
  /// when nothing stops it.
  ///
  /// This is a different question from [required]: a required reason asks for
  /// words, and typing them unlocks the send; a blocker is the request the
  /// bridge would refuse no matter what the note says — a draft whose dependent
  /// is not a draft, so it cannot travel with it. Reusing the reason's gate for
  /// it made words unlock a send that had to be refused.
  final String? blocked;

  /// What the command leaves as it is, when one line cannot carry it.
  final String? detail;

  /// The reason the person typed before this sheet opened.
  final String reason;

  @override
  State<ReasonSheet> createState() => _ReasonSheetState();
}

class _ReasonSheetState extends State<ReasonSheet> {
  late final _reason = TextEditingController(text: widget.reason);

  @override
  void dispose() {
    _reason.dispose();
    super.dispose();
  }

  /// The reason, trimmed: what the command carries, and what decides whether
  /// it can be sent at all.
  String get _words => _reason.text.trim();

  void _send() {
    // A blocked command is not sent with any note; an empty required reason is
    // not sent either; an empty optional one travels as the empty string,
    // which is what "no reason given" means.
    if (widget.blocked != null) return;
    if (_words.isEmpty && widget.required != null) return;
    Navigator.maybePop(context, _words);
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final ready = _words.isNotEmpty;
    final detail = widget.detail;
    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Text(widget.intro, style: e.small.tint(e.muted)),
        const SizedBox(height: Space.s12),
        Field(
          label: reasonLabel,
          controller: _reason,
          hint: widget.hint,
          enabled: widget.blocked == null,
          onChanged: (_) => setState(() {}),
          onSubmitted: (_) => _send(),
        ),
        if (detail != null) ...[
          const SizedBox(height: Space.s12),
          Text(detail, style: e.small.tint(e.muted)),
        ],
        const SizedBox(height: Space.s16),
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          crossAxisAlignment: WrapCrossAlignment.center,
          children: [
            _primary(ready),
            Btn('Cancel', onTap: () => Navigator.maybePop(context)),
          ],
        ),
      ],
    );
  }

  /// The one primary action: drawn disabled with its reason (§7, §9).
  ///
  /// A blocker disables it whatever the field holds; otherwise a required
  /// reason holds it until there are words, and an optional one never does.
  Widget _primary(bool ready) {
    final blocked = widget.blocked;
    if (blocked != null) {
      return Tip(
        message: blocked,
        child: Btn.primary(widget.primary, onTap: null),
      );
    }
    final why = widget.required;
    final button = Btn.primary(
      widget.primary,
      onTap: why == null || ready ? _send : null,
    );
    if (why == null || ready) return button;
    return Tip(message: why, child: button);
  }
}
