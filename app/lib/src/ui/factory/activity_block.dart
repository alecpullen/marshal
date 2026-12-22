import '../../model/age.dart';
import '../../model/work_item_model.dart';
import '../kit/kit.dart';

/// One work item's history in sentences, newest first — the one version both
/// the work item page and the Floor's item view draw (floor-attention D5's
/// "the modal reuses the page's parts", legibility D7).
///
/// It draws the rows and, with [latest], the newest few and the button that
/// opens the whole list. The heading and the sheet around it are the caller's:
/// they differ between a page and a modal, the history does not.
class ActivityBlock extends StatelessWidget {
  const ActivityBlock({
    super.key,
    required this.entries,
    required this.now,
    this.latest = false,
    this.onShowAll,
    this.count = latestActivityCount,
  }) : assert(!latest || onShowAll != null);

  /// The history, oldest first, as the item records it.
  final List<ActivityEntry> entries;

  /// How many [latest] draws.
  final int count;

  /// What a relative age is measured against.
  final DateTime now;

  /// Whether to draw only the newest [latestActivityCount], with the way to the
  /// whole list. False draws every entry, which is what the sheet shows.
  final bool latest;

  /// Opens the whole history. Required with [latest]; the caller decides where
  /// it opens.
  final VoidCallback? onShowAll;

  /// What an item with no history says. It is a sentence rather than nothing, so
  /// an empty history cannot be read as a failed read.
  static const emptyMessage = 'Nothing has happened yet.';

  @override
  Widget build(BuildContext context) {
    if (entries.isEmpty) {
      final e = Ember.of(context);
      return Text(emptyMessage, style: e.body.tint(e.muted));
    }
    final shown = latest
        ? entries.reversed.take(count).toList()
        : entries.reversed.toList();
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Box.flush(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              for (final (index, entry) in shown.indexed) ...[
                if (index > 0) const Hairline(),
                Padding(
                  padding: const EdgeInsets.symmetric(horizontal: Space.s16),
                  child: _ActivityRow(entry: entry, now: now),
                ),
              ],
            ],
          ),
        ),
        if (latest && entries.length > count) ...[
          const SizedBox(height: Space.s8),
          Align(
            alignment: Alignment.centerLeft,
            child: Btn(showAllActivityLabel, onTap: onShowAll),
          ),
        ],
      ],
    );
  }
}

/// One entry, with its age relative to now and the exact time behind it. A time
/// this build cannot read says so rather than claiming an epoch.
class _ActivityRow extends StatelessWidget {
  const _ActivityRow({required this.entry, required this.now});

  final ActivityEntry entry;
  final DateTime now;

  @override
  Widget build(BuildContext context) {
    final at = entry.at;
    return ActivityRow(
      who: entry.who,
      text: entry.text,
      age: at == null ? 'Unknown' : relativeAge(at, now),
      ageTip: at == null ? null : exactTimeLabel(at),
      detail: entry.detail,
    );
  }
}
