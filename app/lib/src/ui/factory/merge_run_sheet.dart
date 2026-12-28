import '../../model/merge_target.dart'
    show MergeTarget, mergeRunContinue, mergeRunStop;
import '../kit/kit.dart';

/// The question the merge asks when the item's own run is still in a turn:
/// whether merging stops the run or keeps it going (factory reliability,
/// finding 3).
///
/// Stopping is offered first, because a merge finishes a reviewed item: a run
/// that keeps going is the answer the person has to choose, and the item then
/// asks what that run does next.
const mergeRunSheetTitle = 'Merge and finish the work?';
const mergeRunStopLabel = 'Merge and stop the run';
const mergeRunKeepGoingLabel = 'Merge and keep the run going';

/// The sheet [mergeRunSheetTitle] asks in: what lands, and what each answer
/// does to the run that is working.
Sheet mergeRunSheet({
  required int number,
  required String base,
  VoidCallback? onStop,
  VoidCallback? onKeepGoing,
}) => Sheet(
  title: mergeRunSheetTitle,
  actions: [
    Btn.primary(mergeRunStopLabel, onTap: onStop),
    Btn(mergeRunKeepGoingLabel, onTap: onKeepGoing),
  ],
  child: MergeRunSheet(number: number, base: base),
);

/// The words the merge's confirmation carries: the pull request it lands, and
/// the two things that can happen to the run working beside it.
class MergeRunSheet extends StatelessWidget {
  const MergeRunSheet({super.key, required this.number, required this.base});

  /// The reviewed pull request the merge lands.
  final int number;

  /// The branch it lands on.
  final String base;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Text(
          'Pull request #$number merges into $base and the work item '
          'completes.',
          style: e.body,
        ),
        const SizedBox(height: Space.s12),
        Text(
          'Its run still has a worker in a turn. Stopping the run ends that '
          'turn once the merge lands; keeping it going leaves the item asking '
          'what the run does next.',
          style: e.body,
        ),
      ],
    );
  }
}

/// The run choice a person picked in [mergeRunSheet], in the bridge's words, or
/// empty when they closed it without choosing.
String mergeRunChoiceOf(bool? stop) => switch (stop) {
  true => mergeRunStop,
  false => mergeRunContinue,
  null => '',
};

/// Asks what happens to [target]'s active run before a merge is sent, in
/// [mergeRunSheet], and answers the choice in the bridge's words or empty when
/// the person closed it without choosing.
Future<String> askMergeRunChoice(
  BuildContext context,
  MergeTarget target,
) async {
  final stop = await Sheet.show<bool>(
    context,
    mergeRunSheet(
      number: target.number,
      base: target.baseRef,
      onStop: () => Navigator.maybePop(context, true),
      onKeepGoing: () => Navigator.maybePop(context, false),
    ),
  );
  return mergeRunChoiceOf(stop);
}
