import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';

/// The plan as the last snapshot froze it (F6 decision 8): the exact text the
/// person approved and the files they selected, with the paths the capture
/// refused.
@immutable
class PlanSnapshot {
  const PlanSnapshot({
    required this.id,
    required this.sha256,
    required this.baseCommit,
    required this.plan,
    required this.spec,
    this.files = const [],
    this.rejected = const [],
  });

  /// The snapshot the bridge froze.
  final String id;

  /// The digest of the capture: the identity a handoff is held to.
  final String sha256;

  /// The commit the capture was taken against. A handoff names it, so the
  /// files it froze are the files of that revision rather than of whatever the
  /// repository holds when the draft is created.
  final String baseCommit;

  /// The plan text, verbatim.
  final String plan;

  /// The specification text, verbatim.
  final String spec;

  /// Every captured file, as the review reports it.
  final List<PlannerSnapshotFile> files;

  /// Every path the capture refused and why. A selected path is either
  /// captured or reported here, never silently dropped.
  final List<PlannerRejection> rejected;

  /// The plan one line, for a title: how many tasks it holds.
  String get summary => planSummary(plan);

  /// Reads a capture's answer as the plan the inspector shows. The plan and
  /// the spec are the artifacts the capture froze, by their kinds; a capture
  /// that froze neither shows no text rather than an invented one.
  factory PlanSnapshot.of(PlannerSnapshotReply reply) => PlanSnapshot(
    id: reply.id,
    sha256: reply.sha256,
    baseCommit: reply.baseCommit,
    plan: _artifact(reply.artifacts, 'plan'),
    spec: _artifact(reply.artifacts, 'spec'),
    files: reply.files,
    rejected: reply.rejected,
  );

  static String _artifact(
    List<PlannerSnapshotArtifact> artifacts,
    String kind,
  ) {
    for (final artifact in artifacts) {
      if (artifact.kind == kind) return artifact.content;
    }
    return '';
  }
}

/// How many tasks a plan text holds, and its first line of prose: what a plan
/// is summarised by before it is read.
String planSummary(String plan) {
  final text = plan.trim();
  if (text.isEmpty) return 'No plan text';
  final tasks = RegExp(
    r'^#{2,3} Task \d+',
    multiLine: true,
  ).allMatches(text).length;
  final first = [
    for (final line in text.split('\n'))
      if (line.trim().isNotEmpty && !line.trim().startsWith('#')) line.trim(),
  ].firstOrNull;
  final count = tasks == 0 ? 'plan' : '$tasks ${tasks == 1 ? 'task' : 'tasks'}';
  return first == null ? count : '$count · $first';
}
