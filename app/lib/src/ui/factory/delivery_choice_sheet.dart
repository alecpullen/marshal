import '../../model/fleet_store.dart' show describeFailure;
import '../../model/work_item_model.dart'
    show handOverLabel, newPullRequestLabel;
import '../kit/kit.dart';

/// What the sheet for [label] is titled: the choice it names, asked as a
/// question, as the adoption's sheet is.
String deliverySheetTitle(String label) => '$label?';

/// What sending [label] does, in the person's words.
String deliverySheetIntro(String label) => switch (label) {
  newPullRequestLabel =>
    'The work goes on in a new pull request, on a new branch off the '
        'target branch. This item’s run continues.',
  handOverLabel =>
    'A new draft item starts from this one’s work, and this item ends.',
  _ => '',
};

/// What the brief is for, as the field's hint.
String deliveryBriefHint(String label) => switch (label) {
  newPullRequestLabel => 'What the new round should do',
  handOverLabel => 'The new item’s plan',
  _ => 'What the choice should do',
};

/// The brief's label, and the helper that says it may be left empty.
const deliveryBriefLabel = 'Brief';
const deliveryBriefOptional =
    'Optional: leave it empty and the choice is sent without one.';

/// Why the primary is drawn disabled while the choice is in flight.
const deliverySending = 'Sending the choice…';

/// The sheet a delivery choice's brief is written in (design C5's shape, as
/// the adoption's sheet is).
///
/// The brief is optional: the primary sends with nothing written as it sends
/// with words. The sheet sends the choice itself and stays open until the
/// bridge has answered — its primary is drawn disabled, with why, while the
/// command is in flight, so nothing is sent twice — and closes when the bridge
/// takes the choice. A refusal is the bridge's own answer, shown in its words
/// with the brief kept, so deciding again costs no retyping.
class DeliveryChoiceSheet extends StatefulWidget {
  const DeliveryChoiceSheet({
    super.key,
    required this.label,
    this.brief = '',
    required this.onSend,
  });

  /// The choice the sheet names, as its card's action is labelled.
  final String label;

  /// The brief the person typed before this sheet opened.
  final String brief;

  /// Sends the choice with the brief, trimmed. A refusal is thrown, as the
  /// store throws it, for the sheet to say.
  final Future<void> Function(String brief) onSend;

  @override
  State<DeliveryChoiceSheet> createState() => _DeliveryChoiceSheetState();
}

class _DeliveryChoiceSheetState extends State<DeliveryChoiceSheet> {
  late final _brief = TextEditingController(text: widget.brief);
  bool _sending = false;
  String? _error;

  @override
  void dispose() {
    _brief.dispose();
    super.dispose();
  }

  /// The brief, trimmed: what the command carries, empty or not.
  String get _words => _brief.text.trim();

  Future<void> _send() async {
    if (_sending) return;
    setState(() {
      _sending = true;
      _error = null;
    });
    try {
      await widget.onSend(_words);
      // The bridge took the choice: the item's screen shows what it does next.
      if (!mounted) return;
      Navigator.maybePop(context);
    } catch (error) {
      // The bridge's own words, where the person took the action (§7); the
      // primary is offered again with the brief still in place.
      if (!mounted) return;
      setState(() {
        _sending = false;
        _error = describeFailure(error);
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final error = _error;
    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Text(deliverySheetIntro(widget.label), style: e.small.tint(e.muted)),
        const SizedBox(height: Space.s12),
        Field.multiline(
          label: deliveryBriefLabel,
          controller: _brief,
          hint: deliveryBriefHint(widget.label),
          enabled: !_sending,
          onChanged: (_) => setState(() {}),
        ),
        const SizedBox(height: Space.s4),
        Text(deliveryBriefOptional, style: e.small.tint(e.muted)),
        if (error != null) ...[
          const SizedBox(height: Space.s12),
          Text(error, style: e.small.tint(e.err)),
        ],
        const SizedBox(height: Space.s16),
        Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            _primary(),
            const SizedBox(width: Space.s8),
            Btn('Cancel', onTap: () => Navigator.maybePop(context)),
          ],
        ),
        // Acknowledged at once, and shown as pending until the bridge answers
        // (§7), as the card beneath shows a command it sent.
        if (_sending) ...[
          const SizedBox(height: Space.s4),
          Text('Sending…', style: e.small.tint(e.muted)),
        ],
      ],
    );
  }

  /// The one primary action: drawn disabled, with why, while the choice is in
  /// flight (§7, §9).
  Widget _primary() {
    final button = Btn.primary(widget.label, onTap: _sending ? null : _send);
    return _sending ? Tip(message: deliverySending, child: button) : button;
  }
}
