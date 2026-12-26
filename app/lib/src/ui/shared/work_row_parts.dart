// The tail and the warning of a work item's row, from what the models say, so
// Work and Now draw one row.

import '../../model/factory_priority.dart';
import '../../model/floor_seen_model.dart' show MovedMark;
import '../../model/merge_phase.dart';
import '../../model/now_model.dart';
import '../../model/row_signals.dart';
import '../kit/kit.dart';

/// How a row moves for its merge: it leaves Ready to merge, and arrives
/// under Merged today.
RowMove rowMoveOf(MergePhase? merge) => switch (merge) {
  MergePhase.leaving => RowMove.leaving,
  MergePhase.arrived => RowMove.arriving,
  _ => RowMove.rest,
};

/// How a Now group moves: with its last rows, when they all leave.
RowMove groupMoveOf(NowGroup group) =>
    group.entries.isNotEmpty &&
        group.entries.every((entry) => entry.merge == MergePhase.leaving)
    ? RowMove.leaving
    : RowMove.rest;

/// The row's tail: [priority] when it is worth a word and the item is not
/// [finished], and the dot for [moved].
RowTail rowTailOf({
  required PriorityInfo priority,
  required bool finished,
  MovedMark? moved,
  RowSet? set,
}) {
  final level = switch (priority.effective) {
    FactoryPriority.urgent => RowPriorityLevel.urgent,
    FactoryPriority.high => RowPriorityLevel.high,
    FactoryPriority.low => RowPriorityLevel.low,
    FactoryPriority.normal => null,
  };
  return RowTail(
    set: set,
    priority: level == null || finished
        ? null
        : RowPriority(level, tooltip: priority.tooltip()),
    moved: moved == null
        ? null
        : RowMoved(when: moved.label, what: moved.tooltip),
  );
}

/// The row's warning from [signals]. A row that needs a person or has stopped
/// ([asks]) says what it asks and nothing else.
RowWarning? rowWarning(List<FactorySignalInfo> signals, {required bool asks}) {
  if (asks) return null;
  final said = rowWarningOf(signals);
  if (said == null) return null;
  final usual = said.usual;
  return usual == null
      ? RowWarning(said.words)
      : RowWarning.longTurn(said.words, time: said.time!, usual: usual);
}

/// What a Now row about [entry] says at the end of its line and, as a
/// warning, in its sentence. *Moved* comes from [moved].
({RowTail tail, RowWarning? warning, String sentence}) nowRowParts(
  NowEntry entry,
  String sentence,
  MovedMark? Function(NowEntry entry)? moved,
) {
  final item = entry.item;
  final warning = rowWarning(
    item?.signals ?? const [],
    asks:
        entry.kind == NowGroupKind.needsYou ||
        entry.kind == NowGroupKind.stopped,
  );
  return (
    tail: rowTailOf(
      priority: entry.priority,
      finished:
          entry.kind == NowGroupKind.doneToday ||
          item?.item.state == 'closed' ||
          item?.item.state == 'discarded',
      moved: moved?.call(entry),
    ),
    warning: warning,
    // A turn running long says what the item is doing.
    sentence: warning?.usual != null ? '' : sentence,
  );
}
