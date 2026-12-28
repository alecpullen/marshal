/// What the review page reads off a draft's record (issue drafts I3 to I7).
library;

import '../client/contract.g.dart';
import 'age.dart';
import 'nav_model.dart' show projectName;

export '../client/contract.g.dart' show FactoryItem, FactoryPlanCheck;

/// A draft, by the host that holds it.
typedef DraftRef = ({String host, String id});

/// The thread a draft came from, or null when it came from none.
String? draftThreadID(FactoryItem item) {
  for (final event in item.history) {
    final thread = (event.provenance?.threadID ?? '').trim();
    if (thread.isNotEmpty) return thread;
  }
  return null;
}

/// "From a conversation · Shop · 2d ago": where the draft came from, its
/// project and how old it is.
String draftMeta(FactoryItem item, DateTime now) {
  final created = DateTime.tryParse(item.createdAt);
  final age = created == null ? null : relativeAge(created, now);
  final actor = item.history
      .map((event) => event.provenance?.actor)
      .nonNulls
      .firstOrNull;
  final name = (actor?.name ?? '').trim();
  return [
    if (draftThreadID(item) != null)
      'From a conversation'
    else if (actor?.kind == 'client' && name.isNotEmpty)
      'Sent by $name'
    else if (item.draft.backlogEntryID?.isNotEmpty ?? false)
      'From the backlog',
    projectName(item.projectRoot),
    if (age != null) age == 'now' ? 'just now' : '$age ago',
  ].join(' · ');
}

/// How many tasks the plan has, by its headings.
int planTasks(String plan) =>
    RegExp(r'^#{2,3} Task \d+', multiLine: true).allMatches(plan).length;

/// What the plan check found, in a line.
String planCheckLine(FactoryPlanCheck check) {
  final names = [for (final each in check.missing) each.name];
  final found = switch (names.length) {
    0 => 'Every name it uses was found',
    1 => '1 name not found: ${names.single}',
    _ => '${names.length} names not found: ${names.join(', ')}',
  };
  return (check.truncated ?? false)
      ? '$found. It names more than were looked up'
      : found;
}
