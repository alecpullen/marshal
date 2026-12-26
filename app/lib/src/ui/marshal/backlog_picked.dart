import '../../model/backlog_picks.dart';
import '../kit/kit.dart';

/// How many chosen entries are listed before the rest fold away.
const _listed = 4;

/// The backlog entries a new thread's first message carries, each removable
/// before it is sent.
class BacklogPicked extends StatefulWidget {
  const BacklogPicked({
    super.key,
    required this.picks,
    required this.onRemove,
    required this.onRemoveAll,
  });

  final List<BacklogPick> picks;
  final void Function(String id) onRemove;
  final VoidCallback onRemoveAll;

  @override
  State<BacklogPicked> createState() => _BacklogPickedState();
}

class _BacklogPickedState extends State<BacklogPicked> {
  bool _all = false;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final picks = widget.picks;
    if (picks.isEmpty) return const SizedBox.shrink();
    final shown = _all || picks.length <= _listed + 1
        ? picks
        : picks.sublist(0, _listed);
    final one = picks.length == 1;
    return Box(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Row(
            children: [
              Expanded(
                child: Text(
                  '${picks.length} ${backlogNoun(picks)} from the backlog '
                  '${one ? 'goes' : 'go'} with your message',
                  style: e.small.tint(e.muted),
                ),
              ),
              if (!one) ...[
                const SizedBox(width: Space.s8),
                Btn('Remove all', onTap: widget.onRemoveAll),
              ],
            ],
          ),
          for (final pick in shown)
            Row(
              key: ValueKey(pick.id),
              children: [
                Expanded(
                  child: CutText(
                    pick.title,
                    maxLines: 1,
                    style: e.small,
                    // The pick's route stays in the tip, beside the full title
                    // when it is cut, so neither hides the other (T1).
                    tipMessage: pick.where.isEmpty
                        ? null
                        : '${pick.title} — ${pick.where}',
                  ),
                ),
                IconBtn(
                  Glyphs.xmark,
                  tooltip: 'Remove “${pick.title}”',
                  onTap: () => widget.onRemove(pick.id),
                ),
              ],
            ),
          if (shown.length < picks.length ||
              (_all && picks.length > _listed + 1))
            Align(
              alignment: Alignment.centerLeft,
              child: Btn(
                _all ? 'Show fewer' : 'Show all ${picks.length}',
                onTap: () => setState(() => _all = !_all),
              ),
            ),
        ],
      ),
    );
  }
}
