import 'dart:async';

import 'package:flutter/foundation.dart';

import 'factory_store.dart';
import 'marshal_model.dart';
import 'marshal_reference.dart' show MarshalReferenceKind;
import 'marshal_supervisor.dart';
import 'marshal_work.dart';

/// The work Marshal's links open into: one [MarshalWork] for the supervisor's
/// newest snapshot, built again when that moves.
///
/// It polls nothing. The supervisor follows the stores, and this projects what
/// they hold, so a detail opened from a card is drawn from the same read.
class MarshalProjection extends ChangeNotifier {
  MarshalProjection({
    required this.model,
    required this.supervisor,
    this.factory,
    this.identityOf,
  }) {
    supervisor.addListener(_project);
    _project();
  }

  final MarshalModel model;
  final MarshalSupervisor supervisor;
  final FactoryStore? factory;
  final MarshalIdentityOf? identityOf;

  MarshalWork? _work;
  SupervisorSnapshot? _from;
  int _seq = 0;
  bool _disposed = false;

  /// The newest projection, or null before the first is built. A newer snapshot
  /// keeps the last one until its own is ready, so an open detail does not
  /// blink.
  MarshalWork? get work => _work;

  /// The item [id] names on [host], or null when no scope covers it.
  MarshalWorkItem? itemOn(String host, String id) {
    for (final item in _work?.items ?? const <MarshalWorkItem>[]) {
      if (item.id != id) continue;
      if (item.host.isEmpty || item.host == host) return item;
    }
    return null;
  }

  /// The submission of this conversation's own that [item] is a draft of, or
  /// null: only a verified set is something a person can review and approve.
  MarshalSubmission? proposalOf(MarshalWorkItem item) {
    if (item.state != 'draft' || item.submissionId.isEmpty) return null;
    final submission = _work?.submissionOf(
      item.instance,
      item.submissionId,
      projectId: item.projectId,
      projectRoot: item.projectRoot,
    );
    return submission == null || !submission.verified ? null : submission;
  }

  void _project() {
    if (_disposed) return;
    final snapshot = supervisor.snapshot;
    if (snapshot == null || identical(snapshot, _from)) return;
    _from = snapshot;
    final seq = ++_seq;
    unawaited(_build(snapshot, seq));
  }

  Future<void> _build(SupervisorSnapshot snapshot, int seq) async {
    final factory = this.factory;
    try {
      final work = await buildMarshalWork(
        snapshot: snapshot,
        summaries: factory?.items() ?? const [],
        details: [
          if (factory != null)
            for (final host in factory.hosts)
              for (final item in factory.items(host: host))
                if (factory.isFull(host, item.id)) ?factory.byId(host, item.id),
        ],
        sessionId: model.task?.sessionId ?? '',
        linked: linkedSubmissions(model, snapshot.scope),
        progress: {
          if (factory != null)
            for (final host in factory.hosts)
              if (_instanceOf(snapshot, host) case final instance
                  when instance.isNotEmpty)
                for (final item in factory.items(host: host))
                  if (factory.progressOf(host, item.id) case final read?
                      when read.known)
                    (instance, item.id): read,
        },
        identityOf: identityOf,
      );
      if (_disposed || seq != _seq) return;
      _work = work;
      notifyListeners();
    } catch (_) {
      // A link then opens the item itself, which needs no projection.
    }
  }

  /// The submissions this conversation attached: each typed identity resolved
  /// to the proven daemon by the scope's own entries.
  static Iterable<MarshalSubmissionLink> linkedSubmissions(
    MarshalModel model,
    MarshalScope scope,
  ) sync* {
    for (final reference in model.references) {
      if (reference.kind != MarshalReferenceKind.submission) continue;
      final projectId = reference.projectId.trim();
      final id = reference.resourceId.trim();
      if (projectId.isEmpty || id.isEmpty) continue;
      final host = reference.host.trim();
      for (final entry in scope.entries) {
        if (entry.projectId != projectId) continue;
        if (host.isNotEmpty && entry.host != host) continue;
        yield MarshalSubmissionLink(
          instance: entry.instance,
          projectId: projectId,
          id: id,
        );
        break;
      }
    }
  }

  static String _instanceOf(SupervisorSnapshot snapshot, String alias) {
    if (alias == snapshot.scope.servingHost) {
      return snapshot.scope.servingInstance;
    }
    for (final entry in snapshot.scope.entries) {
      if (entry.host == alias) return entry.instance;
    }
    for (final host in snapshot.hosts) {
      if (host.host == alias) return host.instance;
    }
    return '';
  }

  @override
  void dispose() {
    _disposed = true;
    supervisor.removeListener(_project);
    super.dispose();
  }
}
