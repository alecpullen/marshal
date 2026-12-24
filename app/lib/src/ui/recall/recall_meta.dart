import '../../model/age.dart';
import '../../model/recall_model.dart' show RecallRef;
import '../../model/work_item_model.dart' show exactTimeLabel;
import '../kit/kit.dart';

/// The line under a recall result naming its conversation, who spoke and how
/// long ago. A result of the open conversation reads "This conversation", one
/// without a title reads "Untitled conversation", and the session id never
/// appears. The exact time sits in the tooltip behind the age.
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
  final parts = <String>[
    title,
    who,
    if (at != null) relativeAge(at, now),
  ];
  final text = Text(
    parts.join(' · '),
    style: e.caption.tint(e.muted),
    maxLines: 1,
    overflow: TextOverflow.ellipsis,
  );
  if (at == null) return text;
  return Tip(message: exactTimeLabel(at), onTapOwned: false, child: text);
}
