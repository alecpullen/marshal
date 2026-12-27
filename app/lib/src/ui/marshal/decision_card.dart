import '../../model/age.dart';
import '../../model/marshal_watch_model.dart';
import '../kit/kit.dart';

/// One question Marshal asks, where it was asked (marshal-always-on D12–D14,
/// D19): the same `AskCard` every ask is, on a card of its own, because it sits
/// among prose rather than in a list.
///
/// Its buttons are the person's own act, so they are drawn only while the
/// decision is open and work only while the host is answering. A settled one is
/// one line: what was chosen, or why the question no longer stands.
class MarshalDecisionCard extends StatelessWidget {
  const MarshalDecisionCard({
    super.key,
    required this.decision,
    required this.now,
    this.onAnswer,
    this.onOpenItem,
  });

  final MarshalDecisionView decision;
  final DateTime now;

  /// Presses one option, by its id.
  final void Function(String optionId)? onAnswer;

  /// Opens the item an option names.
  final void Function(String itemId)? onOpenItem;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    if (!decision.open) {
      final at = decision.settledAt;
      return Padding(
        padding: const EdgeInsets.only(bottom: Space.s16),
        child: Tip(
          message: decision.question,
          onTapOwned: false,
          child: Text(
            at == null
                ? decision.settled
                : '${decision.settled} · ${MarshalWatchModel.ago(at, now)}',
            style: e.small.tint(e.muted),
          ),
        ),
      );
    }
    final narrow = MediaQuery.sizeOf(context).width < Layout.narrow;
    final actions = _actions();
    final refusal = decision.refusal;
    final blocked = decision.blocked;
    return Padding(
      padding: const EdgeInsets.only(bottom: Space.s16),
      child: Surface(
        tone: SurfaceTone.attention,
        padding: const EdgeInsets.all(Space.s16),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            AskCard(
              kind: AskKind.decision,
              placement: AskPlacement.detail,
              title: decision.question,
              body: decision.why,
              waiting: relativeAge(decision.createdAt, now),
              waitingSince: MarshalWatchModel.clock(decision.createdAt, now),
              detail: refusal != null
                  ? Text(refusal, style: e.small.tint(e.err))
                  : blocked != null
                  ? Text(blocked, style: e.small.tint(e.muted))
                  : null,
              actions: narrow ? const [] : actions,
            ),
            // A phone's answers are full width and one to a line, so a label
            // of any length is read whole (D22).
            if (narrow)
              for (final (index, action) in actions.indexed) ...[
                if (index > 0) const SizedBox(height: Space.s8),
                _stacked(action),
              ],
          ],
        ),
      ),
    );
  }

  List<AskAction> _actions() => [
    for (final (index, option) in decision.options.indexed)
      () {
        final tap = !decision.canAnswer ? null : _press(option);
        final sendingThis = decision.sending == option.id;
        return AskAction(
          sendingThis ? 'Sending…' : option.label,
          primary: index == 0 && option.recommended,
          // A button that names what is under way ("Sending…") needs no
          // reason; the others say why while a send is in flight, and the
          // blocked reason wins whenever the bridge gave one (T4, T5).
          note: decision.sending != null
              ? (sendingThis ? null : 'An answer is already being sent')
              : tap != null
              ? decision.blocked
              : decision.blocked ??
                    (option.opensItem != null && onOpenItem == null
                        ? 'This item cannot be opened here'
                        : 'This decision cannot be answered here'),
          onTap: tap,
        );
      }(),
  ];

  VoidCallback? _press(MarshalOptionView option) {
    final item = option.opensItem;
    if (item != null) {
      final open = onOpenItem;
      return open == null ? null : () => open(item);
    }
    final answer = onAnswer;
    return answer == null ? null : () => answer(option.id);
  }

  static Widget _stacked(AskAction action) {
    final reason = action.onTap == null ? action.note : null;
    final button = action.primary
        ? Btn.primary(
            action.label,
            expand: true,
            onTap: action.onTap,
            reason: reason,
          )
        : Btn(action.label, expand: true, onTap: action.onTap, reason: reason);
    final note = action.onTap == null ? null : action.note;
    return note == null ? button : Tip(message: note, child: button);
  }
}
