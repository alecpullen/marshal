import '../../model/floor_list_model.dart';
import '../../model/factory_hold.dart' show heldGroupTitle;
import '../kit/kit.dart';

/// Who has an item's next move, in the kit's status vocabulary (floor-attention
/// D2), so a programme's progress dots and an item's own dot colour the same
/// way.
///
/// Work and checks use the activity colour. Ready and merged use green.
/// [waitWord] says what the dot means in both the list and the inspector.
Status waitStatus(FloorWaitGroup group) => switch (group) {
  FloorWaitGroup.you => Status.needsYou,
  FloorWaitGroup.working || FloorWaitGroup.checks => Status.running,
  FloorWaitGroup.ready || FloorWaitGroup.merged => Status.ready,
  FloorWaitGroup.queued ||
  FloorWaitGroup.held ||
  FloorWaitGroup.paused => Status.idle,
};

/// The party an item waits on, in words (D2's closed vocabulary).
///
/// It is the row's own word and its item's header word: "Waiting on you", never
/// the generic "Needs you" a thread's status would give.
String waitWord(FloorWaitGroup group) => switch (group) {
  FloorWaitGroup.ready => 'Ready to merge',
  FloorWaitGroup.you => 'Waiting on you',
  FloorWaitGroup.working => 'Agent working',
  FloorWaitGroup.checks => 'Waiting on checks',
  FloorWaitGroup.queued => 'Queued',
  FloorWaitGroup.paused => 'Paused',
  FloorWaitGroup.held => heldGroupTitle,
  FloorWaitGroup.merged => 'Merged',
};

/// The colour of [waitWord]: the one [waitStatus]'s dot takes, so the word
/// beside a dot never disagrees with it.
Color waitColour(Ember e, FloorWaitGroup group) => waitStatus(group).color(e);

/// The stage strip reads in the same order in the list and the item inspector.
const floorStageLabels = ['Plan', 'Implement', 'Checks', 'Review', 'Ready'];

/// A work item's party in the attention list or the inspector. A group header
/// can supply the visible text, leaving a labelled dot on each row.
class FloorWaitLabel extends StatelessWidget {
  const FloorWaitLabel(this.group, {super.key, this.showWord = true});

  final FloorWaitGroup group;
  final bool showWord;

  @override
  Widget build(BuildContext context) {
    final dot = Dot(waitStatus(group), tooltip: waitWord(group));
    if (!showWord) return dot;
    final e = Ember.of(context);
    return Row(
      children: [
        dot,
        const SizedBox(width: Space.s6),
        Expanded(
          child: Text(
            waitWord(group),
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: e.small.tint(waitColour(e, group)),
          ),
        ),
      ],
    );
  }
}
