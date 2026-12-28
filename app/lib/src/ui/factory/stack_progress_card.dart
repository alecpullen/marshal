import '../../client/contract.g.dart' show FactoryStackMergeState;
import '../../model/stack_merge.dart';
import '../kit/kit.dart';
import '../kit/press.dart';

/// Where a stack merge stands, on every item it covers (factory-merge-stack
/// M9–M10): heading, one sentence, one row per item that opens it, and *Stop
/// after this one* while it is running.
class StackProgressCard extends StatelessWidget {
  const StackProgressCard({
    super.key,
    required this.progress,
    this.onOpenItem,
    this.onStop,
  });

  final StackProgress progress;

  /// Opens an item's page.
  final void Function(String itemID)? onOpenItem;

  /// Ends the stack for what has not been sent: drawn only while it runs.
  final VoidCallback? onStop;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final running = progress.state == StackProgressState.running;
    return Surface(
      level: SurfaceLevel.card,
      padding: const EdgeInsets.all(Space.s16),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        mainAxisSize: MainAxisSize.min,
        children: [
          Text(progress.heading, style: e.title),
          const SizedBox(height: Space.s4),
          Text(progress.sentence, style: e.small.tint(e.muted)),
          const SizedBox(height: Space.s12),
          for (final (index, row) in progress.rows.indexed) ...[
            if (index > 0) const Hairline(),
            _row(context, row),
          ],
          if (running && onStop != null) ...[
            const SizedBox(height: Space.s12),
            Align(
              alignment: Alignment.centerLeft,
              child: Btn('Stop after this one', onTap: onStop),
            ),
          ],
        ],
      ),
    );
  }

  Widget _row(
    BuildContext context,
    ({
      String itemID,
      String title,
      int number,
      FactoryStackMergeState state,
      String line,
    })
    row,
  ) {
    final e = Ember.of(context);
    final stopped =
        row.state == FactoryStackMergeState.factoryStackMergeStopped;
    final merged = row.state == FactoryStackMergeState.factoryStackMergeMerged;
    final status = stopped
        ? Status.failed
        : merged
        ? Status.ready
        : Status.running;
    final rowBody = Row(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Padding(
          padding: const EdgeInsets.only(top: Space.s4),
          child: Dot(status, pulse: !stopped && !merged),
        ),
        const SizedBox(width: Space.s8),
        Expanded(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            mainAxisSize: MainAxisSize.min,
            children: [
              Text(row.title, style: e.bodyStrong),
              const SizedBox(height: Space.s2),
              Text(row.line, style: e.small.tint(stopped ? e.err : e.muted)),
            ],
          ),
        ),
        const SizedBox(width: Space.s8),
        Text('#${row.number}', style: e.monoSmall.tint(e.muted)),
      ],
    );
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: Space.s8),
      child: onOpenItem == null
          ? rowBody
          : Press(
              onTap: () => onOpenItem!(row.itemID),
              builder: (context, state) => rowBody,
            ),
    );
  }
}
