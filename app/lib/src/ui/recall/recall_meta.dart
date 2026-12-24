import '../../model/age.dart';
import '../../model/recall_model.dart' show RecallRef;
import '../../model/work_item_model.dart' show exactTimeLabel;
import '../kit/kit.dart';

/// The line under a recall result naming its conversation, who spoke and how
/// long ago. A result of the open conversation reads "This conversation", one
/// without a title reads "Untitled conversation", and the session id never
/// appears. The exact time sits in the tooltip behind the age.
///
/// The title yields to the speaker and age when the line is narrow: they stay
/// visible beside it rather than being ellipsized with it.
Widget recallMeta(
  BuildContext context,
  RecallRef ref, {
  required DateTime now,
  String? openSessionID,
}) {
  final e = Ember.of(context);
  final at = DateTime.tryParse(ref.createdAt);
  final title = ref.sessionID == openSessionID
      ? 'This conversation'
      : (ref.title?.trim().isNotEmpty ?? false)
      ? ref.title!.trim()
      : 'Untitled conversation';
  final who = switch (ref.role) {
    'user' => 'You',
    'assistant' => 'Agent',
    _ => ref.role,
  };
  final style = e.caption.tint(e.muted);
  final rest = at != null ? ' · $who · ${relativeAge(at, now)}' : ' · $who';
  final row = Row(
    mainAxisSize: MainAxisSize.min,
    children: [
      Flexible(
        child: Text(
          title,
          style: style,
          maxLines: 1,
          overflow: TextOverflow.ellipsis,
        ),
      ),
      Text(rest, style: style, maxLines: 1, softWrap: false),
    ],
  );
  if (at == null) return row;
  return Tip(message: exactTimeLabel(at), onTapOwned: false, child: row);
}
