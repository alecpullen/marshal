import '../../model/pulls_model.dart';
import '../../model/work_item_model.dart';
import '../kit/kit.dart';
import '../pulls/pull_facts.dart';

/// The work item's Pull requests tab (F6 decision 6): a card for every pull
/// request the factory recorded for it, in F5's own card and in the item's own
/// order. All of them are shown, not only the one under review: none is
/// dropped, filtered or reordered, because an item can reach several.
///
/// The card is the only way a pull request is shown (§5), so the tab draws
/// what the pulls model holds rather than describing the item's own copy: each
/// card reads its own checks and says what they say now, which the item's
/// snapshot cannot.
///
/// A pull request whose base is another item's branch cannot be merged here
/// until that item lands, so its Merge is replaced by "Merge *need* first",
/// which opens it (factory-queue decision 2).
class PullsTab extends StatelessWidget {
  const PullsTab({
    super.key,
    required this.pulls,
    required this.now,
    this.item,
    this.actionsFor,
    this.onOpenItem,
  });

  final List<PullView> pulls;

  /// What a relative age is measured against.
  final DateTime now;

  /// The item the tab belongs to. Null leaves every card's merge as the host
  /// gave it, which is what a tab with no item to read the base from can say.
  final WorkItemView? item;

  /// What each card's buttons do. Null draws them disabled, as every screen
  /// does without a host.
  final PrActions Function(BuildContext context, PullView pull)? actionsFor;

  /// Opens another work item's thread: what "Merge *need* first" does.
  final void Function(String itemID)? onOpenItem;

  @override
  Widget build(BuildContext context) {
    if (pulls.isEmpty) {
      return StateMessage.empty(
        message:
            'No pull request yet: one appears once the work reaches a push.',
        action: StateAction('Nothing to do', onTap: () {}),
      );
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Label('Pull requests', count: pulls.length),
        const SizedBox(height: Space.s8),
        for (final pull in pulls)
          Padding(
            padding: const EdgeInsets.only(bottom: Space.s12),
            child: PrCard(
              pull: pullFactsOf(pull, now: now),
              actions: _actionsFor(context, pull),
            ),
          ),
      ],
    );
  }

  /// What one card's buttons do: the host's own, with Merge replaced when the
  /// pull request's base is a need that has not merged.
  PrActions _actionsFor(BuildContext context, PullView pull) {
    final actions = actionsFor?.call(context, pull) ?? const PrActions();
    final need = _mergeAfter(pull);
    if (need == null) return actions;
    return PrActions(
      review: actions.review,
      // Merge is replaced, never drawn beside its replacement (§10).
      mergeFirst: PrMergeFirst(
        label: 'Merge ${need.title} first',
        onOpen: onOpenItem == null ? null : () => onOpenItem!(need.id),
      ),
      openOnForge: actions.openOnForge,
      fix: actions.fix,
      fixChoices: actions.fixChoices,
      fullLog: actions.fullLog,
      watch: actions.watch,
      stop: actions.stop,
      openSource: actions.openSource,
    );
  }

  /// The need whose merge lands before this pull request's, or null when it
  /// lands on the target branch and nothing stands in front of it.
  ///
  /// The base is read from the pull request's own record, so a card whose base
  /// is the item's target branch keeps the ordinary Merge even when the item
  /// holds needs: only a pull request based on another item's branch waits.
  WorkItemNeed? _mergeAfter(PullView pull) {
    final item = this.item;
    if (item == null) return null;
    final target = item.targetBranch;
    if (target.isEmpty || pull.base == target) return null;
    for (final need in item.needs) {
      if (need.branch.isNotEmpty && need.branch == pull.base) return need;
    }
    // An integration base is several needs' heads: the first of them that has
    // not merged is what still has to land.
    for (final need in item.stack?.needs ?? const <WorkItemNeed>[]) {
      if (need.blocks) return need;
    }
    // Nothing this build can read matches the base: the merge is left as the
    // host gave it rather than replaced by a guess.
    return null;
  }
}
