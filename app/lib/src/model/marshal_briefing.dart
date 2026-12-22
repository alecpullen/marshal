import 'package:flutter/foundation.dart';

import 'marshal_watch_model.dart';
import 'stack_store.dart';

/// What one turn of Marshal's conversation led to, drawn after it
/// (marshal-always-on D18, D19).
@immutable
class MarshalTurnNotes {
  const MarshalTurnNotes({
    this.actions = const [],
    this.commitments = const [],
    this.decisions = const [],
  });

  /// What Marshal did on its own while the turn ran, oldest first.
  final List<MarshalActionView> actions;

  /// What it began to watch.
  final List<MarshalCommitmentView> commitments;

  /// What it asked, oldest first.
  final List<MarshalDecisionView> decisions;

  bool get isEmpty =>
      actions.isEmpty && commitments.isEmpty && decisions.isEmpty;
}

/// Marshal's conversation read as a briefing: which turn each decision, action
/// and commitment belongs to.
///
/// The transcript and the watch are two records with no key between them, so
/// they are matched by time: a thing belongs to the last turn that had begun
/// when it was recorded. A turn that reports no time cannot be matched and is
/// passed over.
@immutable
class MarshalBriefing {
  const MarshalBriefing._({
    required this.byTurn,
    required this.unplaced,
    required this.sole,
  });

  factory MarshalBriefing.of(StackStore? store, MarshalWatchModel watch) {
    final turns = [
      for (final id in store?.roots ?? const <String>[])
        if (store!.node(id)?.kind == 'turn')
          (id: id, at: _startOf(store, id, watch)),
    ];
    String? turnAt(DateTime when) {
      String? found;
      for (final turn in turns) {
        final at = turn.at;
        if (at == null) continue;
        if (at.isAfter(when)) break;
        found = turn.id;
      }
      return found;
    }

    final decisions = <String, List<MarshalDecisionView>>{};
    final unplaced = <MarshalDecisionView>[];
    for (final decision in watch.decisions) {
      final turn = turnAt(decision.createdAt);
      if (turn != null) {
        (decisions[turn] ??= []).add(decision);
      } else if (decision.open) {
        // A question whose turn is not in this transcript is still a question.
        unplaced.add(decision);
      }
    }
    final actions = <String, List<MarshalActionView>>{};
    for (final action in watch.actions.reversed) {
      final turn = turnAt(action.at);
      if (turn != null) (actions[turn] ??= []).add(action);
    }
    final commitments = <String, List<MarshalCommitmentView>>{};
    for (final commitment in watch.commitments) {
      final since = commitment.since;
      if (commitment.isFactory || since == null) continue;
      final turn = turnAt(since);
      if (turn != null) (commitments[turn] ??= []).add(commitment);
    }

    // D15: "yes" answers a question only when it is the one question, and the
    // last thing said.
    final open = watch.openDecisions;
    MarshalDecisionView? sole;
    if (open.length == 1) {
      final only = open.single;
      final last = turns.isEmpty ? null : turns.last.id;
      final placed = turnAt(only.createdAt);
      if (placed == last && !_steeredSince(store, last, only.createdAt)) {
        sole = only;
      }
    }
    return MarshalBriefing._(
      byTurn: {
        for (final id in {
          ...decisions.keys,
          ...actions.keys,
          ...commitments.keys,
        })
          id: MarshalTurnNotes(
            actions: actions[id] ?? const [],
            commitments: commitments[id] ?? const [],
            decisions: decisions[id] ?? const [],
          ),
      },
      unplaced: unplaced,
      sole: sole,
    );
  }

  /// What each turn led to, by the turn's id.
  final Map<String, MarshalTurnNotes> byTurn;

  /// The open decisions no turn here raised, drawn after the last one.
  final List<MarshalDecisionView> unplaced;

  /// The one decision a bare "yes" answers, or null.
  final MarshalDecisionView? sole;

  /// The option [text] presses, or null when it is a message like any other.
  String? pressedBy(String text) {
    if (text.trim().toLowerCase() != 'yes') return null;
    final decision = sole;
    if (decision == null || !decision.canAnswer) return null;
    return decision.recommended?.id;
  }

  /// The turn that raised [decisionId], or null.
  String? turnOf(String decisionId) {
    for (final MapEntry(key: turn, value: notes) in byTurn.entries) {
      if (notes.decisions.any((d) => d.id == decisionId)) return turn;
    }
    return null;
  }

  static DateTime? _startOf(
    StackStore store,
    String turn,
    MarshalWatchModel watch,
  ) {
    for (final id in store.node(turn)?.children ?? const <String>[]) {
      final node = store.node(id);
      final message = node?.message;
      if (message != null && message.role == 'user') {
        // An update's time is the bridge's own, which is the clock every
        // decision and action is written by.
        final update = watch.updateFor(message.content);
        if (update != null) return update.at;
      }
      final at = message?.at ?? node?.step?.startedAt;
      if (at != null && at > 0) return _ms(at);
    }
    return null;
  }

  /// Whether the person said something in [turn] after [when]. A message with
  /// no time might have been, so it counts.
  static bool _steeredSince(StackStore? store, String? turn, DateTime when) {
    if (store == null || turn == null) return false;
    bool said(WireMessage? message) {
      if (message == null || message.role != 'user') return false;
      if ((message.contentType ?? '').trim().toLowerCase() != 'steering') {
        return false;
      }
      final at = message.at;
      return at == null || at <= 0 || _ms(at).isAfter(when);
    }

    bool walk(WireNode? node) {
      if (node == null) return false;
      if (said(node.message)) return true;
      return (node.children ?? const <String>[]).any(
        (id) => walk(store.node(id)),
      );
    }

    return walk(store.node(turn));
  }

  static DateTime _ms(int at) =>
      DateTime.fromMillisecondsSinceEpoch(at, isUtc: true);
}
