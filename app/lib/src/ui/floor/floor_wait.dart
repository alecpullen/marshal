import '../../model/floor_list_model.dart';
import '../kit/kit.dart';

/// Who has an item's next move, in the kit's status vocabulary (floor-attention
/// D2), so a programme's progress dots and an item's own dot colour the same
/// way.
///
/// Checks and merged share `ready`'s green; [waitWord] is what tells them
/// apart, so a party is never colour alone (§6). The list's rows and the item
/// they open both read these, so a row and its item cannot disagree about who
/// the next move is with.
Status waitStatus(FloorWaitGroup group) => switch (group) {
  FloorWaitGroup.you => Status.needsYou,
  FloorWaitGroup.working => Status.running,
  FloorWaitGroup.ready ||
  FloorWaitGroup.checks ||
  FloorWaitGroup.merged => Status.ready,
  FloorWaitGroup.queued => Status.idle,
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
  FloorWaitGroup.merged => 'Merged',
};

/// The colour of [waitWord]: the one [waitStatus]'s dot takes, so the word
/// beside a dot never disagrees with it.
Color waitColour(Ember e, FloorWaitGroup group) => waitStatus(group).color(e);
