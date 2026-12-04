import 'dart:async';
import 'dart:convert';

import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';
import 'fleet_store.dart' show describeFailure;
import 'plan_snapshot.dart';

// The routes are functions and their fields stay private, so the parameters
// cannot be initializing formals: Dart has no private named parameter.
// ignore_for_file: prefer_initializing_formals

/// What "Hand to the factory" collects before the review: the plan, the
/// specification, and the files the person selected.
///
/// The plan begins as what the agent last said, because the plan is the
/// agent's answer and not a document the person authors; the person may edit
/// it, and the model never takes a newer answer over their edit by itself.
/// Its routes are functions, so a test drives every one of them with no socket
/// (model/README.md).
class PlanHandoffModel extends ChangeNotifier {
  PlanHandoffModel({
    required this.agentID,
    required String? Function() lastAnswer,
    Future<DiffResult> Function()? changed,
    required Future<PlannerSnapshotReply> Function(
      PlannerSnapshotRequest request,
    )
    capture,
  }) : _lastAnswer = lastAnswer,
       _changed = changed,
       _capture = capture {
    _taken = _lastAnswer() ?? '';
    plan = _taken;
    // The thread's changes are read once, when the model opens: a diff that
    // arrives later is a different plan's work, and a read the bridge refused
    // is an empty list with its words rather than a screen that never settles.
    unawaited(_read());
  }

  /// The planning thread whose plan this is.
  final String agentID;

  /// The thread's newest `final` node: what the agent last answered, and null
  /// while it has answered nothing.
  final String? Function() _lastAnswer;

  /// The thread's changed files and its unified diff, or null for a thread
  /// with no worktree.
  final Future<DiffResult> Function()? _changed;

  final Future<PlannerSnapshotReply> Function(PlannerSnapshotRequest request)
  _capture;

  /// The plan text, verbatim: what the answer said until the person edits it.
  String plan = '';

  /// The specification text, verbatim, and empty until the person writes one.
  String spec = '';

  /// The answer the plan text was taken from, so an edit and a newer answer
  /// are both read against what the thread actually said.
  String _taken = '';

  List<DiffFile> _files = const [];
  String _diff = '';
  final _selected = <String>{};
  String? _failure;
  bool _disposed = false;

  /// Whether the person changed the plan since it was taken from the thread.
  bool get edited => plan != _taken;

  /// Whether the thread has answered again since the plan was taken from it.
  ///
  /// It is offered, never taken: an answer that arrived after the person began
  /// editing must not replace their edit.
  bool get newerAnswer {
    final answer = _lastAnswer() ?? '';
    return answer.isNotEmpty && answer != _taken;
  }

  /// Replaces the plan text with the thread's newest answer, which the screen
  /// confirms first when [edited]: the person's edit is theirs to keep.
  void takeAnswer() {
    final answer = _lastAnswer() ?? '';
    if (answer.isEmpty) return;
    _taken = answer;
    plan = answer;
    notifyListeners();
  }

  /// The thread's changed files, as the model read them once when it opened.
  /// Empty for a thread with no worktree, and for a read that failed, whose
  /// words are in [failure].
  List<DiffFile> get files => _files;

  /// The paths the person selected, in the order they were selected. None is
  /// selected until they choose one.
  Set<String> get selected => Set.unmodifiable(_selected);

  /// Selects [path], or deselects it.
  void toggle(String path) {
    if (!_selected.remove(path)) _selected.add(path);
    notifyListeners();
  }

  /// Replaces the plan text as the person types.
  ///
  /// It notifies because the screen reads two things straight from the text —
  /// the one-line summary under the field and the reason [problem] gives —
  /// and both must follow the keys rather than the next read to land.
  void setPlan(String text) {
    if (text == plan) return;
    plan = text;
    notifyListeners();
  }

  /// Replaces the specification text as the person types, for the same reason
  /// [setPlan] notifies.
  void setSpec(String text) {
    if (text == spec) return;
    spec = text;
    notifyListeners();
  }

  /// Why the plan cannot be frozen, in plain words, or null. A screen disables
  /// its one action on this rather than letting the bridge refuse it.
  ///
  /// The bounds are the bridge's own: each document is 512 KiB and the two
  /// together are 1 MiB, so a plan this model accepts is one a capture can
  /// hold. It is the first rule that fails that is stated, in this order.
  String? get problem {
    if (plan.trim().isEmpty) return 'The agent has not written a plan yet.';
    final planBytes = utf8.encode(plan).length;
    final specBytes = utf8.encode(spec).length;
    if (planBytes > _textLimit) {
      return 'The plan is over 512 KiB. Shorten it before freezing.';
    }
    if (specBytes > _textLimit) {
      return 'The specification is over 512 KiB. Shorten it before freezing.';
    }
    // The plan states this bound, so it is kept and enforced — but it cannot
    // fire while each document is capped at half of it above: the two largest
    // documents that pass those two rules sum to exactly this bound, never
    // past it. A capture that widens `_textLimit` alone makes it live again.
    if (planBytes + specBytes > _bothLimit) {
      return 'The plan and the specification together are over 1 MiB. '
          'Shorten them before freezing.';
    }
    if (_selected.length > _fileCount) {
      return 'More than 100 files are selected. Select fewer before freezing.';
    }
    return null;
  }

  /// Each document's bound, in bytes: the capture's plan and spec limits.
  static const _textLimit = 512 << 10;

  /// The bound the two documents share.
  static const _bothLimit = 1 << 20;

  /// How many files one capture holds.
  static const _fileCount = 100;

  /// Why the last read or freeze failed, in the bridge's words.
  String? get failure => _failure;

  /// Freezes exactly the text this model holds and the paths the person
  /// selected, and keeps the answer it was taken from.
  ///
  /// Nothing is sent again by itself: a snapshot the person does not use costs
  /// only space, and a freeze the bridge refused waits for the person to try
  /// again rather than replaying on its own.
  Future<PlanSnapshot?> freeze() async {
    final why = problem;
    if (why != null) {
      _failure = why;
      notifyListeners();
      return null;
    }
    try {
      final reply = await _capture(
        PlannerSnapshotRequest(
          plan: plan,
          spec: spec,
          paths: selected.toList(growable: false),
        ),
      );
      _failure = null;
      final snapshot = PlanSnapshot.of(reply);
      notifyListeners();
      return snapshot;
    } catch (error) {
      _failure = describeFailure(error);
      notifyListeners();
      return null;
    }
  }

  /// Reads the thread's changed files once, and keeps what it found.
  ///
  /// A read that lands after the person acted never clears their last failure:
  /// it states its own, or nothing.
  Future<void> _read() async {
    final changed = _changed;
    if (changed == null) return;
    try {
      final result = await changed();
      _files = List.unmodifiable(result.files);
      _diff = result.diff ?? '';
    } catch (error) {
      _files = const [];
      _diff = '';
      _failure = describeFailure(error);
    }
    notifyListeners();
  }

  /// The hunks of [path] in the diff the thread reported: what the file's row
  /// opens, so the person selects what they have read rather than a name
  /// (plan 5, task 7 step 2).
  ///
  /// Empty when the diff did not name the file, which is what a rename or a
  /// binary the bridge counted but did not draw looks like.
  String diffFor(String path) {
    final diff = _diff;
    if (diff.isEmpty) return '';
    final marker = 'diff --git a/$path b/$path';
    final start = diff.indexOf(marker);
    if (start < 0) return '';
    final next = diff.indexOf('diff --git ', start + marker.length);
    final section = next < 0
        ? diff.substring(start)
        : diff.substring(start, next);
    return section.trimRight();
  }

  @override
  void dispose() {
    _disposed = true;
    super.dispose();
  }

  @override
  void notifyListeners() {
    if (_disposed) return;
    super.notifyListeners();
  }
}
