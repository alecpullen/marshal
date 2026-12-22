import '../../model/marshal_briefing.dart';
import '../../model/marshal_watch_model.dart';
import '../kit/kit.dart';

/// What opens a turn Marshal started itself (marshal-always-on D18): when it
/// spoke, and before the first one the person has not seen, a rule saying so.
///
/// It stands where a person's prompt would, so what the bridge sent Marshal is
/// never drawn as something a person said.
class UpdateBlock extends StatelessWidget {
  const UpdateBlock({
    super.key,
    required this.update,
    required this.now,
    this.first = false,
  });

  final MarshalUpdateView update;
  final DateTime now;

  /// Whether this is the first update since the last visit.
  final bool first;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (first) const SinceRule(),
        Padding(
          padding: const EdgeInsets.only(top: Space.s8, bottom: Space.s6),
          child: Text(
            MarshalWatchModel.clock(update.at, now),
            style: e.caption.tint(e.muted),
          ),
        ),
      ],
    );
  }
}

/// The rule between what was here at the last visit and what is new.
class SinceRule extends StatelessWidget {
  const SinceRule({super.key});

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: Space.s12),
      child: Row(
        children: [
          const Expanded(child: Hairline()),
          const SizedBox(width: Space.s12),
          Flexible(
            flex: 0,
            child: Text(
              'Since you were last here',
              style: e.caption.tint(e.accent),
            ),
          ),
          const SizedBox(width: Space.s12),
          const Expanded(child: Hairline()),
        ],
      ),
    );
  }
}

/// What a turn did, under it: what Marshal did on its own and what it began to
/// watch, one quiet line each.
class TurnNotes extends StatelessWidget {
  const TurnNotes({super.key, required this.notes});

  final MarshalTurnNotes notes;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final lines = [
      for (final action in notes.actions) action.title,
      for (final commitment in notes.commitments)
        'Now watching: ${commitment.title}',
    ];
    if (lines.isEmpty) return const SizedBox.shrink();
    return Padding(
      padding: const EdgeInsets.only(bottom: Space.s16),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          const Hairline(),
          const SizedBox(height: Space.s8),
          for (final (index, line) in lines.indexed) ...[
            if (index > 0) const SizedBox(height: Space.s2),
            Text(line, style: e.small.tint(e.muted)),
          ],
        ],
      ),
    );
  }
}
