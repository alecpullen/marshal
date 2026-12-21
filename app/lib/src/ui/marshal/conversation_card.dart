import '../../model/age.dart';
import '../../model/marshal_cards.dart';
import '../../model/place.dart';
import '../kit/kit.dart';

/// One conversation card, as the shared transcript draws it beside the row its
/// evidence was attached to (supervisor design D1-D3, plan 08-conversation-
/// cards task 2): compact submission progress, a pull request and its checks,
/// or what blocks the work — with when it was observed, where its source
/// opens and the review it links to.
///
/// It is the same widget for an inline card beside the transcript and for the
/// card the panel's Work, Needs you and Activity rows open, so the two
/// surfaces never describe one card differently. Every link is a [Place] the
/// model validated, and nothing here dispatches an action: *Discuss* is the
/// shell's callback and adds a removable reference to the coordinator
/// without sending anything.
class ConversationCard extends StatelessWidget {
  const ConversationCard({
    super.key,
    required this.card,
    this.now,
    this.onOpen,
    this.onDiscuss,
  });

  final MarshalCard card;

  /// What a relative age is measured against.
  final DateTime? now;

  /// Opens the card's source or review, when one was validated.
  final void Function(Place place)? onOpen;

  /// Adds this card as a removable reference to the coordinator's draft
  /// (supervisor design D3). Null leaves *Discuss* out rather than drawing
  /// a control that goes nowhere.
  final void Function(MarshalCard card)? onDiscuss;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final at = card.at;
    final age = at == null ? null : relativeAge(at, now ?? DateTime.now());
    return Box(
      tone: card.kind == MarshalCardKind.blocker
          ? BoxTone.attention
          : BoxTone.plain,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Row(
            children: [
              Pill(_kindWords(card), tooltip: _kindTip(card)),
              if (!card.current) ...[
                const SizedBox(width: Space.s8),
                const Pill(
                  'Earlier',
                  tooltip:
                      'Recorded when this call answered, not the state now',
                ),
              ],
              const SizedBox(width: Space.s8),
              Expanded(
                child: Text(
                  card.title,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: e.strong,
                ),
              ),
              if (age != null) ...[
                const SizedBox(width: Space.s8),
                Tip(
                  message: 'When this was observed',
                  child: Text(age, style: e.monoSmall.tint(e.muted)),
                ),
              ],
            ],
          ),
          if (_line(card) case final line?) ...[
            const SizedBox(height: Space.s8),
            Text(line, style: e.small.tint(e.muted)),
          ],
          if (card.evidence == MarshalCardEvidence.submitResult) ...[
            const SizedBox(height: Space.s4),
            Text(
              'As the call answered it; this is not what the item holds now.',
              style: e.small.tint(e.muted),
            ),
          ],
          const SizedBox(height: Space.s8),
          Wrap(
            spacing: Space.s8,
            runSpacing: Space.s8,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              if (card.source != null && onOpen != null)
                Btn(
                  card.kind == MarshalCardKind.pull ? 'Open on Floor' : 'Open',
                  onTap: () => onOpen!(card.source!),
                ),
              if (card.review != null &&
                  onOpen != null &&
                  card.review != card.source)
                Btn(
                  card.review!.kind == PlaceKind.pulls
                      ? 'Review'
                      : card.review!.kind == PlaceKind.inbox
                      ? 'Needs you'
                      : 'Open',
                  onTap: () => onOpen!(card.review!),
                ),
              if (onDiscuss != null)
                Btn('Discuss', onTap: () => onDiscuss!(card)),
            ],
          ),
        ],
      ),
    );
  }

  /// The one line the card adds: submission progress, a check's name, the
  /// refusal, the worker's role or the stored state.
  static String? _line(MarshalCard card) {
    switch (card.kind) {
      case MarshalCardKind.submission:
        final total = card.total;
        if (total <= 0) return null;
        return '${card.approved} of $total approved';
      case MarshalCardKind.blocker:
        final detail = card.detail.trim();
        if (detail.isNotEmpty) return detail;
        final state = card.state.trim();
        return state.isEmpty ? null : state;
      case MarshalCardKind.worker:
        final role = card.workerRole.trim();
        final state = card.state.trim();
        if (role.isNotEmpty && state.isNotEmpty) return '$role · $state';
        return role.isEmpty ? (state.isEmpty ? null : state) : role;
      case MarshalCardKind.pull:
        final check = card.checkName.trim();
        final state = card.state.trim();
        if (check.isNotEmpty && state.isNotEmpty) return '$check · $state';
        return check.isEmpty ? (state.isEmpty ? null : state) : check;
      case MarshalCardKind.work:
        final state = card.state.trim();
        return state.isEmpty ? null : state;
    }
  }

  static String _kindWords(MarshalCard card) => switch (card.kind) {
    MarshalCardKind.submission => 'Submission',
    MarshalCardKind.work => 'Work',
    MarshalCardKind.pull => 'Pull request',
    MarshalCardKind.blocker => 'Blocked',
    MarshalCardKind.worker => 'Worker',
  };

  static String _kindTip(MarshalCard card) => switch (card.evidence) {
    MarshalCardEvidence.reference =>
      'Attached to this conversation as a reference',
    MarshalCardEvidence.handoff => 'From a recorded handoff',
    MarshalCardEvidence.submissionLink => 'From a verified submission link',
    MarshalCardEvidence.submitResult =>
      'From a completed submission call, validated against the store',
  };
}

/// The cards attached to one transcript row, drawn above the row they belong
/// to and never moved to a parent message (plan 08-conversation-cards
/// task 1 step 10).
class ConversationCards extends StatelessWidget {
  const ConversationCards({
    super.key,
    required this.cards,
    this.now,
    this.onOpen,
    this.onDiscuss,
  });

  final List<MarshalCard> cards;
  final DateTime? now;
  final void Function(Place place)? onOpen;
  final void Function(MarshalCard card)? onDiscuss;

  @override
  Widget build(BuildContext context) {
    if (cards.isEmpty) return const SizedBox.shrink();
    return Padding(
      padding: const EdgeInsets.only(bottom: Space.s8),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          for (var i = 0; i < cards.length; i++) ...[
            if (i > 0) const SizedBox(height: Space.s8),
            ConversationCard(
              key: ValueKey(cards[i].key.key),
              card: cards[i],
              now: now,
              onOpen: onOpen,
              onDiscuss: onDiscuss,
            ),
          ],
        ],
      ),
    );
  }
}
